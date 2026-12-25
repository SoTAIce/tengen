package server

import (
	"cmp"
	"path"
	"strings"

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
	mostText = 60_000  // characters of one thing
	mostSent = 180_000 // bytes of all of them; the dashboard takes 256 KiB, and encryption makes it a third longer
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
		x.about(t)
		out = append(out, x)
	}
	return fitting(out)
}

// about fills in what is asked.
func (x *remoteItem) about(t TerminalView) {
	switch {
	case t.Status.Kind == "plan" && t.Proposal != nil:
		x.Kind, x.ID, x.Text, x.More = "plan", t.ID+"."+t.Proposal.At.UTC().Format("20060102T150405.000000000"), t.Proposal.Text, len(t.Parts) > 0
		for _, p := range t.Proposal.Parts {
			x.Parts = append(x.Parts, remotePart{p.Name, p.What, p.Why, sources[p.Agent], p.Model})
		}
	case t.Menu == nil:
		x.Kind, x.ID, x.Text, x.Cut = "other", t.ID+"."+t.Status.Kind, t.Status.Msg, true
	case t.Status.Kind == "permission":
		x.ID, x.Why = t.Menu.ID, t.Menu.Why
		x.permission(t.Menu, t.Status.Msg)
	default:
		x.ID, x.Kind, x.Text, x.Cut, x.Multi = t.Menu.ID, "question", t.Menu.Text, t.Menu.Cut, t.Menu.Multi
		for _, o := range t.Menu.Options {
			x.Options = append(x.Options, remoteOption{o.Label, o.More, o.Write})
		}
	}
}

func (x *remoteItem) permission(m *term.Prompt, msg string) {
	r, err := readRequest(m, msg)
	switch {
	case err != nil: // whatever it is, this is what stands on the screen
		x.Kind, x.Text, x.Cut = "tool", m.Text, true
	case r.file:
		x.Kind, x.File, x.Text = "file", r.what, m.Text
	default:
		x.Kind, x.Text = "command", cmp.Or(r.whole, r.what)
	}
}

// fitting shortens what is too much to be sent. It is marked then, for nobody
// can agree to what they have not seen.
func fitting(list []remoteItem) []remoteItem {
	left := mostSent
	for i := range list {
		x := &list[i]
		if s := cutAt(x.Text, mostText); s != x.Text {
			x.Text, x.Cut = s, true
		}
		raw, _ := encode(x)
		if len(raw) > left {
			x.Text, x.Options, x.Parts, x.Cut = "", nil, nil, true
			raw, _ = encode(x)
		}
		left = max(left-len(raw), 0)
		if left == 0 {
			return list[:i]
		}
	}
	return list
}
