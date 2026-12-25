package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/store"
)

// A lead tells the user how it wants to split a task before anybody starts. The
// user can give each part to somebody else, put parts together or take them out,
// and only what they have agreed to can be started.

const partsForm = "one line for each helper, with :: between the fields: name :: agent :: what comes out :: why it needs a helper of its own, and how hard it is :: model, if not the default"

// partsRepo is added if there are several repositories.
const partsRepo = " or default :: the repository in which it works, one of "

var (
	bullet = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)、])\s+`)
	number = regexp.MustCompile(`\d+`)
)

// partsOf reads what a lead has written about its helpers.
func (h *Hub) partsOf(lead store.Terminal, text string) ([]store.Part, error) {
	var out []store.Part
	names, most, form := h.repoNames(lead.WorkspaceID), 5, partsForm
	if names != nil {
		most, form = 6, partsForm+partsRepo+strings.Join(names, ", ")
	}
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(bullet.ReplaceAllString(l, ""))
		if l == "" {
			continue
		}
		f := strings.Split(l, "::")
		for i := range f {
			f[i] = strings.Trim(strings.TrimSpace(f[i]), "*`")
		}
		if len(f) < 4 || len(f) > most || f[0] == "" || f[2] == "" || f[3] == "" {
			return nil, fmt.Errorf("cannot read %q. Write in parts %s", l, form)
		}
		p := store.Part{Name: shorten(f[0], 40), What: f[2], Why: f[3]}
		model := ""
		if names != nil {
			last := f[len(f)-1]
			_, repo, err := h.place(lead.WorkspaceID, last)
			if len(f) < 5 || last == "" || err != nil {
				return nil, fmt.Errorf("say at the end of %q in which repository it is done, one of %s. Write in parts %s", l, strings.Join(names, ", "), form)
			}
			p.Repo, f = h.called(repo), f[:len(f)-1]
		}
		if len(f) == 5 && !strings.EqualFold(f[4], "default") {
			model = f[4]
		}
		id, model := h.agents.Named(f[1], model)
		m, err := h.memberFor(lead, id, model)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		p.Agent, p.Model = m.Agent, m.Model
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, errors.New("say in parts who does what, " + form + ". If you need no helper, submit no plan: do the task yourself")
	}
	return out, nil
}

// memberFor finds who of the team is meant.
func (h *Hub) memberFor(lead store.Terminal, id, model string) (store.Member, error) {
	member := store.Member{}
	var names, asked []string
	for _, m := range lead.Team {
		if m.Agent == id {
			if member.Agent == "" || model != "" && m.Model == model {
				member = m
			}
			if m.As != "" {
				asked = append(asked, "@"+m.As+" is "+cmp.Or(m.Model, "default"))
			}
		}
		names = append(names, m.Agent)
	}
	if model == "" && len(asked) > 1 {
		return member, fmt.Errorf("the user has named several models of %s, so say which one this is for with model: %s", id, strings.Join(asked, ", "))
	}
	if member.Agent == "" {
		return member, fmt.Errorf("%q is not in your team, choose one of: %s", id, strings.Join(names, ", "))
	}
	if model == "default" {
		if slices.ContainsFunc(lead.Team, func(m store.Member) bool { return m.Agent == id && m.Model == "" }) {
			member.Model = ""
		}
	} else if model != "" {
		member.Model = model
	}
	return member, h.agents.CheckMember(member)
}

func (h *Hub) proposePlan(ctx context.Context, lead store.Terminal, text, list string) (string, error) {
	parts, err := h.partsOf(lead, list)
	if err != nil {
		return "", err
	}
	if n := len(h.crewOf(h.top(lead).ID)) + len(parts); n > maxHelpers {
		return "", fmt.Errorf("a task can have %d helpers at most", maxHelpers)
	}
	p := store.Proposal{Text: text, Parts: parts, At: time.Now()}
	if err := h.editTerminal(lead.ID, func(t *store.Terminal) { t.Proposal, t.PlanState, t.PlanReply = &p, "pending", "" }); err != nil {
		return "", err
	}
	h.mu.Lock()
	h.unread[lead.ID] = true
	h.mu.Unlock()
	h.changed()
	mine := func(t store.Terminal) bool { return t.Proposal != nil && t.Proposal.At.Equal(p.At) }
	var now store.Terminal
	var gone error
	err = h.until(ctx, func() bool {
		now, gone = h.terminal(lead.ID)
		return gone != nil || !mine(now)
	})
	if err != nil {
		h.editTerminal(lead.ID, func(t *store.Terminal) {
			if mine(*t) {
				dropProposal(t)
			}
		})
		h.changed()
		return "", err
	}
	if gone != nil {
		return "", gone
	}
	if now.Proposal != nil || now.PlanReply == "" {
		return "", errors.New("another plan replaced this one")
	}
	return now.PlanReply, nil
}

// dropProposal goes back to what was agreed before, if anything.
func dropProposal(t *store.Terminal) {
	t.Proposal, t.PlanState = nil, ""
	if len(t.Parts) > 0 {
		t.PlanState = "approved"
	}
}

// DecidePlan is the user's answer to a plan. They may have changed who does the
// parts; nil leaves them as they were proposed.
func (h *Hub) DecidePlan(id string, approve bool, note string, edited []store.Part, at time.Time) error {
	note = strings.TrimSpace(note)
	lead, err := h.terminal(id)
	if err != nil {
		return err
	}
	p := lead.Proposal
	if lead.PlanState != "pending" || p == nil {
		return errors.New("there is no plan to decide on")
	}
	if !at.IsZero() && !at.Equal(p.At) {
		return errors.New("the plan has changed meanwhile, look at it again")
	}
	more := len(lead.Parts) > 0 // whom to add
	parts := slices.Clone(p.Parts)
	if approve && edited != nil {
		if len(edited) != len(parts) {
			return errors.New("the plan has changed meanwhile, look at it again")
		}
		for i, e := range edited {
			if e.Agent != parts[i].Agent || e.Model != parts[i].Model {
				if e.By == "" {
					if err := h.agents.CheckMember(store.Member{Agent: e.Agent, Model: e.Model}); err != nil {
						return err
					}
				}
				parts[i].Agent, parts[i].Model = e.Agent, e.Model
			}
			switch e.By {
			case "", "lead", "nobody":
				parts[i].By = e.By
			default:
				n, err := strconv.Atoi(e.By)
				if err != nil || n < 1 || n > len(edited) || n == i+1 || edited[n-1].By != "" {
					return fmt.Errorf("part %d cannot go together with %q", i+1, e.By)
				}
				parts[i].By = strconv.Itoa(len(lead.Parts) + n)
			}
		}
	}
	if !approve && note == "" && !more {
		return errors.New("say what should change")
	}
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		t := store.Find(d.Terminals, func(t *store.Terminal) bool { return t.ID == id })
		if t == nil {
			return errNotFound
		}
		if t.PlanState != "pending" || t.Proposal == nil || !t.Proposal.At.Equal(p.At) {
			return errors.New("there is no plan to decide on")
		}
		if !approve {
			t.PlanReply = "The user wants changes: " + note + "\nAdjust the plan and submit it again."
			dropProposal(t)
			if more {
				t.PlanReply = "The user does not want these additional helpers. Go on with those you have, or do it yourself."
				if note != "" {
					t.PlanReply += " They say: " + note
				}
			} else {
				t.PlanState = "changes"
			}
			return nil
		}
		at := time.Now()
		first := len(t.Parts) + 1
		t.Parts = append(slices.Clone(t.Parts), parts...)
		t.Plan = strings.TrimSpace(t.Plan + "\n\n" + planText(p.Text, parts, first))
		t.PlanState, t.PlanAt, t.Proposal = "approved", &at, nil
		if note != "" {
			t.PlanNote = strings.TrimSpace(t.PlanNote + "\n" + note)
		}
		t.PlanReply = planReply(*t, first, !slices.Equal(parts, p.Parts), note)
		return nil
	})
}

// planText is an agreed plan for people to read.
func planText(text string, parts []store.Part, first int) string {
	zh := isHan(text + parts[0].Name + parts[0].What)
	pick := func(en, zhs string) string {
		if zh {
			return zhs
		}
		return en
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(text) + "\n")
	for i, p := range parts {
		who := agent.Known(p.Agent)
		if p.Model != "" {
			who += " " + p.Model
		}
		switch p.By {
		case "":
		case "lead":
			who = pick("the lead", "负责人自己做")
		case "nobody":
			who = pick("not to be done, the user has taken it out", "用户去掉了，不做")
		default:
			who = pick("together with part "+p.By, "和第 "+p.By+" 部分由同一个帮手做")
		}
		if p.Repo != "" {
			who += pick(", in ", "，在 ") + p.Repo
		}
		fmt.Fprintf(&b, "\n%d. **%s**%s%s%s%s%s", first+i, p.Name, pick(": ", "："), strings.TrimRight(p.What, ".。"), pick(" (", "（"), who, pick(")", "）"))
	}
	return b.String()
}

// planReply tells a lead what holds now.
func planReply(t store.Terminal, first int, changed bool, note string) string {
	s := "The user approved the plan"
	if changed {
		s += " with changes to who does what"
	}
	s += "."
	if note != "" {
		s += " They add: " + note + "\n"
	}
	s += " This holds now:"
	helpers := 0
	for i, p := range t.Parts[first-1:] {
		s += fmt.Sprintf("\n%d. %s: ", first+i, p.Name)
		switch p.By {
		case "":
			helpers++
			s += p.Agent + ", model " + cmp.Or(p.Model, "default")
			if p.Repo != "" {
				s += ", in " + p.Repo
			}
		case "lead":
			s += "you do this yourself"
		case "nobody":
			s += "not to be done, the user has taken it out"
		default:
			s += "done by the helper of part " + p.By + " as well, so put it into that task"
		}
	}
	if helpers == 0 {
		return s + "\nStart no helper. Do the task yourself now."
	}
	return s + "\nStart now, each helper with the number of its part. For any other helper you need the consent of the user first: submit a plan with only the parts that are added."
}

// agreedPart finds the part of the plan for which a helper is started, and puts
// what was agreed into a.
func (h *Hub) agreedPart(lead store.Terminal, a *ToolArgs) (int, store.Member, error) {
	none := store.Member{}
	has := map[int]store.Terminal{} // who does a part, unless it has failed
	full := map[int]bool{}          // whose plan was used up over it
	for _, t := range h.helpers(lead.ID) {
		failed := false
		for _, e := range lead.Log {
			if e.Helper == t.ID {
				failed = e.Kind == "failed"
				full[t.Part] = failed && e.With == "limit"
			}
		}
		if t.Part > 0 && !failed {
			has[t.Part] = t
		}
	}
	var open []string
	n, fits := 0, 0
	for i, p := range lead.Parts {
		if _, taken := has[i+1]; taken || p.By != "" {
			continue
		}
		open = append(open, fmt.Sprintf("%d (%s, %s)", i+1, p.Name, p.Agent))
		if a.Name != "" && a.Name == p.Name {
			n, fits = i+1, 1
			break
		} else if a.Agent == "" || a.Agent == p.Agent {
			n = i + 1
			fits++
		}
	}
	if s := number.FindString(a.Part); s != "" {
		n, _ = strconv.Atoi(s)
		fits = 1
	}
	const add = "For another helper you need the consent of the user first: submit a plan with only the parts that are added, and say why those you have cannot do it"
	switch {
	case len(open) == 0 && a.Part == "":
		return 0, none, errors.New("all helpers that the user has agreed to have been started. Give them more to do with message. " + add)
	case fits != 1:
		return 0, none, errors.New("say with part which part of the plan this is: " + strings.Join(open, ", "))
	case n < 1 || n > len(lead.Parts):
		return 0, none, fmt.Errorf("the plan has no part %d. %s", n, add)
	}
	p := lead.Parts[n-1]
	switch t, taken := has[n]; {
	case p.By == "lead":
		return 0, none, fmt.Errorf("the user wants you to do part %d yourself", n)
	case p.By == "nobody":
		return 0, none, fmt.Errorf("the user has taken part %d out, leave it", n)
	case p.By != "":
		return 0, none, fmt.Errorf("the user wants part %d to be done by the helper of part %s. Put it into that task, or send it there with message", n, p.By)
	case taken:
		return 0, none, fmt.Errorf("part %d is with helper %s already. Give it more to do with message", n, label(t))
	}
	member := store.Member{Agent: p.Agent, Model: p.Model}
	for _, m := range lead.Team {
		if m.Agent == p.Agent && m.Model == p.Model {
			member.As = m.As
		}
	}
	a.Name, a.Why, a.Repo = p.Name, p.Why, p.Repo
	if a.Agent != "" && a.Agent != p.Agent {
		if room, ok := h.agents.Room(p.Agent, p.Model); (!ok || !room.Full()) && !full[n] {
			return 0, none, fmt.Errorf("the user has agreed that %s does part %d. If it has to be somebody else, submit a plan with that part again", p.Agent, n)
		}
		other, err := h.memberFor(lead, a.Agent, a.Model)
		if err != nil {
			return 0, none, err
		}
		member, a.Why = other, ""
	}
	a.Agent, a.Model = member.Agent, member.Model
	return n, member, h.agents.CheckMember(member)
}
