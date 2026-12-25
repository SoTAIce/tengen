package server

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"

	"tengen/internal/store"
	"tengen/internal/term"
)

// remoteItem is something that waits for the user, with all that they have to
// see before they can decide.
type remoteItem struct {
	ID      string `json:"id"`   // of this one time that it is asked
	Kind    string `json:"kind"` // command, file, tool, question, plan or other
	Card    string `json:"card"` // the conversation, as the dashboard knows it
	Project string `json:"project"`
	Talk    string `json:"talk"`          // what the conversation is called
	Who     string `json:"who,omitempty"` // the helper, empty for the one that the user talks to
	Lead    bool   `json:"lead,omitempty"`
	Agent   string `json:"agent"` // claude, codex or gemini
	Model   string `json:"model,omitempty"`
	Text    string `json:"text"`            // the command, the change or the question
	File    string `json:"file,omitempty"`  // that is to be changed
	Why     string `json:"why,omitempty"`   // what the agent says it is for
	Judge   string `json:"judge,omitempty"` // why the user has to decide, see TerminalView
	Cut     bool   `json:"cut,omitempty"`   // Text is not all of it
	Multi   bool   `json:"multi,omitempty"`
	// Options are those of a question. What a permission offers is not shown: the
	// phone will only have its own two buttons for that.
	Options []remoteOption `json:"options,omitempty"`
	Parts   []remotePart   `json:"parts,omitempty"` // of a plan
	More    bool           `json:"more,omitempty"`  // helpers are to be added to those there are
	Can     []string       `json:"can,omitempty"`   // what the phone may do: allow, deny, answer, agree, return
	Warn    []string       `json:"warn,omitempty"`  // of what, see phoneRisk
	Never   string         `json:"never,omitempty"` // why it cannot be allowed there, see phoneRisk; also cut, lasting, reading or here

	// What is needed to do it. The phone does not get this.
	terminal string
	menu     string
	yes, no  int
	plan     time.Time
}

type remoteOption struct {
	Label string `json:"label"`
	More  string `json:"more,omitempty"`
	Write bool   `json:"write,omitempty"`
}

type remotePart struct {
	Name  string `json:"name"`
	What  string `json:"what,omitempty"`
	Why   string `json:"why,omitempty"`
	Agent string `json:"agent"`
	Model string `json:"model,omitempty"`
}

const (
	mostText = 40_000  // characters of one thing
	mostSent = 120_000 // bytes of all of them. With mostTalk it has to fit into the 256 KiB that the dashboard takes, and encryption makes it a third longer
)

// remoteItems lists what waits for the user, the oldest question of each
// conversation first.
func (h *Hub) remoteItems() []remoteItem {
	s := h.Snapshot()
	states := h.agentStates(s)
	repos, places, all := map[string]store.Repo{}, map[string]store.Workspace{}, map[string]TerminalView{}
	for _, r := range s.Repos {
		repos[r.ID] = r
	}
	for _, w := range s.Workspaces {
		places[w.ID] = w
	}
	for _, t := range s.Terminals {
		all[t.ID] = t
	}
	out := []remoteItem{}
	for _, t := range s.Terminals {
		if states[t.ID].state != "needs_you" || sources[t.Agent] == "" {
			continue
		}
		top := t
		for n := 0; top.Parent != "" && n < 10; n++ {
			top = all[top.Parent]
		}
		w, known := places[top.WorkspaceID]
		if !known || w.Archived {
			continue
		}
		x := remoteItem{Card: top.ID, Talk: w.Name, Lead: isLead(t.Terminal), Agent: sources[t.Agent], Model: t.Model, Judge: t.Judge,
			Project: path.Base(strings.ReplaceAll(repos[w.RepoID].Name, `\`, "/"))}
		if repos[w.RepoID].Scratch {
			x.Project = ""
		}
		if t.Parent != "" {
			x.Who = t.Name
		}
		x.terminal = t.ID
		x.about(t, places[t.WorkspaceID].Path)
		out = append(out, x)
	}
	return fitting(out)
}

// about fills in what is asked.
func (x *remoteItem) about(t TerminalView, dir string) {
	switch {
	case t.Status.Kind == "plan" && t.Proposal != nil:
		x.Kind, x.ID, x.Text, x.More = "plan", t.ID+"."+t.Proposal.At.UTC().Format("20060102T150405.000000000"), t.Proposal.Text, len(t.Parts) > 0
		x.plan, x.Can = t.Proposal.At, []string{"agree", "return"}
		for _, p := range t.Proposal.Parts {
			x.Parts = append(x.Parts, remotePart{p.Name, p.What, p.Why, sources[p.Agent], p.Model})
		}
	case t.Menu == nil:
		x.Kind, x.ID, x.Text, x.Never = "other", t.ID+"."+t.Status.Kind, t.Status.Msg, "here"
		if t.Status.Kind == "permission" || t.Status.Kind == "question" { // what it asks is read a moment later
			x.Never = "reading"
		}
	case t.Status.Kind == "permission":
		x.ID, x.menu, x.Why = t.Menu.ID, t.Menu.ID, t.Menu.Why
		x.permission(t.Menu, t.Status.Msg, dir)
	default:
		x.ID, x.Kind, x.Text, x.Cut, x.Multi = t.Menu.ID, "question", t.Menu.Text, t.Menu.Cut, t.Menu.Multi
		x.menu, x.Can = t.Menu.ID, []string{"answer"}
		if t.Status.Kind != "question" { // to sign in, or whether a folder is trusted
			x.Can, x.Never = nil, "here"
		}
		all := t.Menu.Text
		for _, o := range t.Menu.Options {
			x.Options = append(x.Options, remoteOption{o.Label, o.More, o.Write})
			all += "\n" + o.Label + " " + o.More
		}
		if x.Never == "" && (lasting.MatchString(all) || permitWords.MatchString(t.Menu.Text)) {
			x.Can, x.Never = nil, "lasting"
		}
	}
	if x.Cut {
		x.unseen()
	}
}

// unseen takes back what nobody may agree to who has not seen all of it.
func (x *remoteItem) unseen() {
	x.Cut = true
	x.Can = slices.DeleteFunc(slices.Clone(x.Can), func(s string) bool { return s != "deny" && s != "return" })
	x.Never = cmp.Or(x.Never, "cut")
}

func (x *remoteItem) permission(m *term.Prompt, msg, dir string) {
	r, err := readRequest(m, msg)
	x.yes, x.no = r.once, noIn(m)
	if x.no >= 0 {
		x.Can = []string{"deny"}
	}
	switch {
	case err != nil: // whatever it is, this is what stands on the screen
		x.Kind, x.Text, x.Never = "tool", m.Text, "unsure"
		if x.Cut = m.Cut; m.Cut {
			x.Never = "cut"
		}
	case r.file:
		x.Kind, x.File, x.Text, x.Never = "file", r.what, m.Text, phoneFile(r.what, dir)
	default:
		x.Kind, x.Text = "command", cmp.Or(r.whole, r.what)
		x.Warn, x.Never = phoneRisk(r.what, dir)
		if x.Never == "" && r.whole != "" {
			x.Warn, x.Never = phoneRisk(r.whole, dir)
		}
	}
	if x.Never == "" && x.yes >= 0 {
		x.Can = append(x.Can, "allow")
	}
}

// fitting shortens what is too much to be sent. It is marked then, for nobody
// can agree to what they have not seen.
func fitting(list []remoteItem) []remoteItem {
	left := mostSent
	for i := range list {
		x := &list[i]
		if s := cutAt(x.Text, mostText); s != x.Text {
			x.Text = s
			x.unseen()
		}
		raw, _ := encode(x)
		if len(raw) > left {
			x.Text, x.Options, x.Parts = "", nil, nil
			x.unseen()
			raw, _ = encode(x)
		}
		left = max(left-len(raw), 0)
		if left == 0 {
			return list[:i]
		}
	}
	return list
}

// noIn is the option of a menu that says no, or -1 if that is not certain.
func noIn(m *term.Prompt) int {
	at := -1
	for i, o := range m.Options {
		if noOption.MatchString(o.Label) && !o.Write {
			if at >= 0 {
				return -1
			}
			at = i
		}
	}
	if m.Multi {
		return -1
	}
	return at
}
