package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tengen/internal/store"
)

func TestLeadChoosesModels(t *testing.T) {
	e := team(t, true, false)
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "models.json"), []byte(`{"codex":[{"id":"big","name":"Big","about":"Our most capable model."},{"id":"small","name":"Small","about":"Fast model for easier tasks."}]}`), 0o600)
	os.WriteFile(filepath.Join(e.home, "defaults.json"), []byte(`{"codex":"big"}`), 0o600)
	e.start()
	set := func(auto bool, team ...store.Member) {
		e.hub.editTerminal(e.lead, func(x *store.Terminal) { x.AutoModel, x.Team = auto, team })
	}
	about := func(tool, name string) string {
		for _, x := range e.hub.Tools(must(e.hub.terminal(e.lead))) {
			if x.Name == tool {
				if _, s, ok := strings.Cut(string(x.InputSchema), `"`+name+`":{"description":"`); ok {
					return s[:strings.Index(s, `"`)]
				}
			}
		}
		return ""
	}
	// The user has the first word.
	for _, c := range []struct {
		auto bool
		m    store.Member
	}{{false, store.Member{Agent: "codex"}}, {true, store.Member{Agent: "codex", Model: "small"}}, {true, store.Member{Agent: "codex", As: "Codex"}}} {
		if set(c.auto, c.m); strings.Contains(about("start", "model"), "big") || about("message", "model") != "" {
			t.Errorf("%+v: the lead may choose: %s", c, about("start", "model"))
		}
	}
	set(true, store.Member{Agent: "codex"})
	contains(t, "what it may choose from", about("start", "model"), "big (the default): Our most capable model; small: Fast model", "not how important it is", "the stronger of these two")
	e.refused("say with why", "start", ToolArgs{Agent: "codex", Task: "true", Model: "small"})
	a := strings.Fields(e.ok("Started helper", "start", ToolArgs{Agent: "codex", Task: "echo light", Model: "Small", Why: "only looks it up", Name: "a"}))[2]
	e.ok("did it: light", "wait", ToolArgs{})
	x, lead := must(e.hub.terminal(a)), must(e.hub.terminal(e.lead))
	if x.Model != "small" || x.Why != "only looks it up" || lead.Log[0].With != "small only looks it up" || lead.Log[0].Text != "echo light" {
		t.Errorf("%+v %+v", x, lead.Log)
	}
	// It was not good enough.
	n := len(e.argv())
	e.ok("goes on", "message", ToolArgs{Helper: a, Message: "echo again", Model: "default", Why: "harder than it looked"})
	e.ok("did it: again", "wait", ToolArgs{})
	contains(t, "the command line", e.argv()[n:], "--model big resume "+a)
	x, lead = must(e.hub.terminal(a)), must(e.hub.terminal(e.lead))
	if x.Model != "big" || x.Why != "harder than it looked" || lead.Log[0].With != "small only looks it up" {
		t.Errorf("%+v", x)
	}
	kinds := ""
	for _, l := range lead.Log {
		kinds += l.Kind + " "
	}
	if kinds != "start done model more done " || lead.Log[2].Text != "big harder than it looked" {
		t.Error(kinds, lead.Log[2])
	}
	n = len(e.argv())
	e.ok("goes on", "message", ToolArgs{Helper: a, Message: "echo more"})
	e.ok("did it: more", "wait", ToolArgs{})
	contains(t, "it keeps that model", e.argv()[n:], "--model big")
	e.refused("not a model name", "message", ToolArgs{Helper: a, Message: "x", Model: "a b"})

	// Without a choice nothing changes.
	b := strings.Fields(e.ok("Started helper", "start", ToolArgs{Agent: "codex", Task: "echo plain", Name: "b"}))[2]
	e.ok("did it: plain", "wait", ToolArgs{})
	if y := must(e.hub.terminal(b)); y.Model != "" || y.Why != "" {
		t.Errorf("%+v", y)
	}
	if err := e.hub.EditTask(e.ws.TaskID, TaskEdit{AutoModel: new(bool)}); err != nil || must(e.hub.terminal(e.lead)).AutoModel {
		t.Error("cannot be switched off", err)
	}
}
