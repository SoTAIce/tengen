package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tengen/internal/store"
)

// An Antigravity from before the program was renamed is told the new name once.
func TestToldNewName(t *testing.T) {
	e := setup(t)
	e.hub.Close()
	log := filepath.Join(e.home, "argv")
	os.WriteFile(filepath.Join(e.home, "agy"), []byte("#!/bin/bash\n[ \"$1\" = --help ] || printf '%s\\n' \"$@\" >> '"+log+"'\nsleep 20\n"), 0o755)
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(`{"agents":{"antigravity":{"command":"`+filepath.Join(e.home, "agy")+`"}}}`), 0o600)
	e.start()
	repo := must(e.hub.AddRepo(e.repo, false))
	made := must(e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: "first", Agents: []AgentCount{{Agent: "antigravity", Count: 1}}, Delegate: true}))
	x := must(e.hub.talker(made[0].ID))
	if x.Command != ourName {
		t.Errorf("%q", x.Command)
	}
	say := func(text string) string {
		os.Remove(log)
		y := must(e.hub.terminal(x.ID))
		y.Prompt, y.SessionID = text, "s1"
		if err := e.hub.relaunch(y, true); err != nil {
			t.Fatal(err)
		}
		var got string
		e.until("its command line", func(State) bool { raw, _ := os.ReadFile(log); got = string(raw); return strings.Contains(got, text) })
		return got
	}
	if len(e.hub.Tools(x)) == 0 {
		t.Skip("no other agent is installed here")
	}
	if strings.Contains(say("second"), "is called tengen now") {
		t.Error("a new one is told")
	}
	e.hub.editTerminal(x.ID, func(t *store.Terminal) { t.Command = "" })
	if got := say("third"); !strings.Contains(got, "third\n\n[Tengen] The command narwhal is called tengen now") {
		t.Error(got)
	}
	if strings.Contains(say("fourth"), "is called tengen now") {
		t.Error("told twice")
	}
}
