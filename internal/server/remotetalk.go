package server

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// The phone can open a conversation: read what was said last, say something to
// the agent or to one of its helpers, and agree to a plan. The dashboard only
// keeps the latest message for the phone, so each one holds all that is shown,
// and not only what is new.

const (
	mostTalk   = 55_000 // bytes of one conversation
	mostRounds = 10
	mostEvents = 12                      // of one round
	talkBusy   = 1500 * time.Millisecond // how often it is read again while they work
	talkQuiet  = 4 * time.Second
)

// remoteTalk is what is known about the conversation that the phone has open.
type remoteTalk struct {
	Card    string         `json:"card"` // what the phone has asked for
	Who     string         `json:"who"`  // whose part of it follows
	Project string         `json:"project"`
	Name    string         `json:"name"`
	Crew    []remoteMember `json:"crew"` // the one that the user talks to comes first
	Rounds  []remoteRound  `json:"rounds"`
	More    bool           `json:"more,omitempty"`   // there is more before that
	Queued  string         `json:"queued,omitempty"` // what is sent when it has finished
	Bad     string         `json:"bad,omitempty"`    // why that could not be sent
	Busy    bool           `json:"busy,omitempty"`   // somebody can be stopped
	Tokens  int            `json:"tokens,omitempty"`
	Plan    string         `json:"plan,omitempty"` // of the plan that waits for a yes, a hash of it
	Gone    bool           `json:"gone,omitempty"` // there is no such conversation, all else is empty
	Long    bool           `json:"long,omitempty"` // the plan is too long to be shown whole
	Mute    bool           `json:"mute,omitempty"` // what this one says cannot be read
}

type remoteMember struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Lead  bool   `json:"lead,omitempty"` // of a team
	Agent string `json:"agent"`
	Model string `json:"model,omitempty"`
	State string `json:"state"` // needs_you, waiting, working, stopped, error, done or idle
}

type remoteRound struct {
	Ask    string        `json:"ask,omitempty"`
	From   string        `json:"from,omitempty"` // who has asked, if not the user: lead or tengen
	Answer string        `json:"answer,omitempty"`
	Agent  string        `json:"agent"`
	Start  int64         `json:"start,omitempty"`
	End    int64         `json:"end,omitempty"`
	Steps  int           `json:"steps,omitempty"`
	Now    string        `json:"now,omitempty"`   // the last of them, while it goes on
	Live   bool          `json:"live,omitempty"`  // it goes on
	State  string        `json:"state,omitempty"` // how it has ended, if not well: failed, limit, unfinished or halted
	Cut    bool          `json:"cut,omitempty"`   // more was said than is here
	Events []remoteEvent `json:"events,omitempty"`
}

// remoteEvent is a store.Event for the phone.
type remoteEvent struct {
	Kind string `json:"kind"`
	Who  string `json:"who,omitempty"` // the helper, on the page of its lead
	Text string `json:"text,omitempty"`
	At   int64  `json:"at"`
}

// inWords are the events that the phone has words for.
var inWords = []string{"start", "ask", "reply", "more", "tell", "done", "failed", "merge", "stop", "you", "you-reply", "you-more", "allow", "always", "deny", "answer", "lead-allow", "lead-deny", "check", "record"}

// open is a conversation on the phone.
type openTalk struct {
	card, who string
	got       *remoteTalk
	at        time.Time
	soon      time.Time // until then something is expected to happen
}

// talkFor returns what the phone gets to see of a conversation, read anew if it
// is time.
func (r *remote) talkFor() *remoteTalk {
	r.mu.Lock()
	o := r.talk
	r.mu.Unlock()
	if o.card == "" {
		return nil
	}
	if every := talkQuiet; o.got != nil {
		if o.got.Busy || r.now().Before(o.soon) {
			every = talkBusy
		}
		if age := r.now().Sub(o.at); age >= 0 && age < every {
			return o.got
		}
	}
	got := r.h.remoteTalk(o.card, o.who)
	r.mu.Lock()
	if r.talk.card == o.card && r.talk.who == o.who {
		r.talk.got, r.talk.at = got, r.now()
	}
	r.mu.Unlock()
	return got
}

// reread lets the conversation be read again at once.
func (r *remote) reread() {
	r.mu.Lock()
	r.talk.got, r.talk.soon = nil, r.now().Add(15*time.Second)
	r.mu.Unlock()
	nudge(r.wake)
}

// members are the agents of a conversation: the one that the user talks to, and
// all below it.
func (h *Hub) members(s State, card string) (w store.Workspace, out []TerminalView) {
	x, err := h.terminal(card)
	if err != nil {
		return
	}
	lead, err := h.talker(h.top(x).WorkspaceID) // another agent may have taken over
	if err != nil {
		return
	}
	i := slices.IndexFunc(s.Workspaces, func(w store.Workspace) bool { return w.ID == lead.WorkspaceID && !w.Archived })
	j := slices.IndexFunc(s.Terminals, func(t TerminalView) bool { return t.ID == lead.ID })
	if i < 0 || j < 0 {
		return
	}
	w, out = s.Workspaces[i], []TerminalView{s.Terminals[j]}
	for n := 0; n < len(out) && n < 50; n++ {
		for _, t := range s.Terminals {
			if t.Parent == out[n].ID && t.Agent != agent.Shell {
				out = append(out, t)
			}
		}
	}
	return
}

func (h *Hub) remoteTalk(card, who string) *remoteTalk {
	s := h.Snapshot()
	w, crew := h.members(s, card)
	x := &remoteTalk{Card: card, Crew: []remoteMember{}, Rounds: []remoteRound{}}
	if len(crew) == 0 {
		x.Gone = true
		return x
	}
	states, lead, names := h.agentStates(s), crew[0], map[string]string{}
	x.Name, x.Who = w.Name, lead.ID
	for _, r := range s.Repos {
		if r.ID == w.RepoID && !r.Scratch {
			x.Project = path.Base(strings.ReplaceAll(r.Name, `\`, "/"))
		}
	}
	at := lead
	for i, t := range crew {
		m := remoteMember{ID: t.ID, Lead: i == 0 && len(crew) > 1 || isLead(t.Terminal), Agent: sources[t.Agent], Model: t.Model, State: states[t.ID].state}
		if i > 0 {
			m.Name = t.Name
		}
		if t.ID == who {
			at, x.Who = t, who
		}
		names[t.ID] = cmp.Or(t.Name, h.agents.Get(t.Agent).Name)
		x.Busy = x.Busy || m.State == "working" || m.State == "needs_you"
		x.Crew = append(x.Crew, m)
	}
	if t := lead.Queued; t != nil && at.ID == lead.ID {
		x.Queued, x.Bad = shorten(t.Text, 1000), shorten(t.Error, 300)
	}
	x.rounds(h, at, states[at.ID].state, crew, names)
	h.feed.mu.Lock()
	for _, t := range crew {
		for _, u := range h.feed.used[t.ID] {
			x.Tokens += u.In + u.Out
		}
	}
	h.feed.mu.Unlock()
	return x
}

// rounds fills in what was said to and by one of them.
func (x *remoteTalk) rounds(h *Hub, at TerminalView, state string, crew []TerminalView, names map[string]string) {
	x.Mute = !result.Supported(at.Agent)
	type round struct {
		result.Turn
		agent string
	}
	var all []round
	from := []store.Terminal{at.Terminal}
	if at.Parent == "" {
		from = h.talkers(at.WorkspaceID)
	}
	for _, t := range from {
		turns, err := h.Result(t.ID)
		if err != nil || len(turns) == 0 && t.Prompt != "" {
			turns = []result.Turn{{Ask: agent.WithoutNote(t.Prompt), Start: t.StartedAt}}
		}
		for _, y := range turns {
			all = append(all, round{y, t.Agent})
		}
	}
	events := h.eventsOf(at, crew, names)
	left := mostTalk
	for i := len(all) - 1; i >= 0; i-- {
		y, last := all[i], i == len(all)-1
		if len(all)-i > mostRounds {
			x.More = true
			break
		}
		r := remoteRound{Agent: sources[y.agent], Start: milli(y.Start), End: milli(y.End), Steps: len(y.Steps), Live: last && slices.Contains([]string{"working", "needs_you", "waiting"}, state)}
		most := 6000
		if last {
			most = 12_000
		}
		r.Ask, r.Answer = cutAt(y.Ask, 2000), cutAt(y.Answer, most)
		r.Cut = r.Answer != y.Answer
		switch {
		case strings.HasPrefix(y.Ask, "[Tengen] "):
			r.Ask, r.From = "", "tengen"
		case at.Parent != "" && !slices.ContainsFunc(events, func(e remoteEvent) bool { return e.Kind == "you-more" && strings.HasPrefix(y.Ask, e.Text) }):
			r.From = "lead"
		}
		switch {
		case r.Live:
			if n := len(y.Steps); n > 0 {
				r.Now = shorten(strings.Join(strings.Fields(y.Steps[n-1].Text), " "), 200)
			}
		case y.Limit:
			r.State = "limit"
		case y.Failed != "":
			r.State = "failed"
		case last && at.Halted:
			r.State = "halted"
		case y.Unfinished:
			r.State = "unfinished"
		}
		until := int64(1) << 62
		if !last {
			until = milli(all[i+1].Start)
		}
		for _, e := range events {
			if (e.At >= r.Start || i == 0) && e.At < until && !(e.Kind == "you-more" && strings.HasPrefix(y.Ask, e.Text)) {
				r.Events = append(r.Events, e)
			}
		}
		r.Events = r.Events[max(0, len(r.Events)-mostEvents):]
		raw, _ := encode(r)
		if last && len(raw) > left {
			r.Answer, r.Cut = cutAt(y.Answer, 2000), true
			raw, _ = encode(r)
		}
		if len(raw) > left {
			x.More = true
			break
		}
		left -= len(raw)
		x.Rounds = append(x.Rounds, r)
		if last && at.Parent == "" && at.Planning && y.Answer != "" && !y.Unfinished && y.Failed == "" && !r.Live && r.State == "" {
			if x.Long = r.Cut; !r.Cut {
				x.Plan = itemHash(y.Answer)
			}
		}
	}
	slices.Reverse(x.Rounds)
}

func milli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// eventsOf lists what went on around one of them.
func (h *Hub) eventsOf(at TerminalView, crew []TerminalView, names map[string]string) (out []remoteEvent) {
	add := func(e store.Event, who string) {
		if slices.Contains(inWords, e.Kind) {
			out = append(out, remoteEvent{e.Kind, who, shorten(e.Text, 300), milli(e.At)})
		}
	}
	for _, e := range at.Log {
		who := ""
		if e.Helper != "" {
			who = cmp.Or(names[e.Helper], "?")
		}
		add(e, who)
	}
	for _, t := range crew {
		if t.ID != at.Parent {
			continue
		}
		for _, e := range t.Log {
			if e.Helper == at.ID && !slices.Contains([]string{"start", "done", "failed"}, e.Kind) {
				add(e, "")
			}
		}
	}
	slices.SortStableFunc(out, func(a, b remoteEvent) int { return cmp.Compare(a.At, b.At) })
	return
}

// isOrder tells whether a CLI would take a message for a command. With "!" some
// of them run what follows at once, without asking anybody.
func isOrder(text string) bool {
	text = strings.TrimLeftFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsGraphic(r) })
	return strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") || strings.HasPrefix(text, "&")
}

// say passes on what the user has written on the phone, or that they agree to
// the plan of an agent.
func (r *remote) say(a remoteAct) (about, why, detail string) {
	h := r.h
	w, crew := h.members(h.Snapshot(), a.Card)
	i := slices.IndexFunc(crew, func(t TerminalView) bool { return t.ID == a.Who })
	if i < 0 {
		return "", "gone", ""
	}
	t, text := crew[i], strings.TrimSpace(a.Text)
	about = shorten(strings.Join(strings.Fields(cmp.Or(t.Name, w.Name)+"："+text), " "), 200)
	switch {
	case len([]rune(text)) > mostSaid:
		return about, "long", ""
	case t.Running && t.Status.State == status.Blocked:
		return about, "first", ""
	case t.Compacting || t.Rewinding:
		return about, "busy", ""
	}
	m := store.Message{Text: text, Agent: t.Agent, Model: t.Model}
	if a.Do == "go" {
		if now := h.remoteTalk(a.Card, a.Who); i != 0 || now.Plan == "" || now.Plan != a.Item {
			return about, "changed", ""
		}
		no := false
		m.Plan, m.Text = &no, "同意这个计划，开始做。"
		if text != "" {
			m.Text += "\n\n" + text
		}
	} else if text == "" || isOrder(text) {
		return about, "command", ""
	}
	if i > 0 {
		_, why, detail = failed("", h.TellHelper(t.ID, text))
		return
	}
	if t.Queued != nil && t.Queued.Error == "" {
		return about, "queue", "" // it would take the place of that
	}
	if _, why, detail = failed("", h.Say(w.ID, m)); why == "" {
		if now, err := h.terminal(t.ID); err == nil && now.Queued != nil && now.Queued.Text == m.Text {
			detail = "queued"
		}
	}
	return
}
