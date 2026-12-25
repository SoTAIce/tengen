package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tengen/internal/status"
	"tengen/internal/store"
)

// A command waits until the agent rests, and is typed where the CLI would take
// it for an ordinary message otherwise.
func TestCommands(t *testing.T) {
	fake := strings.NewReplacer(`[ -n "$1" ] && turn "$1"`, `echo ready; was=$model; [ -n "$1" ] && { model="$model given"; turn "$1"; }; model="$was typed"`,
		`--model) model=$2; shift 2;;`, `--model) model=$2; shift 2;; --effort) model="$model $2"; shift 2;; -c) case "$2" in model_reasoning*) model="$model ${2//\"/}";; esac; shift 2;;`).Replace(fakeTalker)
	for _, name := range []string{"claude", "codex"} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			data, bin := t.TempDir(), t.TempDir()
			for _, k := range []string{"DATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
				t.Setenv(k, data)
			}
			os.WriteFile(filepath.Join(bin, name), []byte(fake), 0o755)
			e.hub.Close()
			os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"%s":{"command":"%s/%[1]s"}}}`, name, bin)), 0o600)
			e.start()
			var made []store.Workspace
			e.must("POST", "/api/workspaces", NewTask{RepoID: Scratch, Prompt: "first", Agents: []AgentCount{{Agent: name, Count: 1}}}, &made)
			path := "/api/workspaces/" + made[0].ID + "/chat"
			say := func(text string) { t.Helper(); e.must("POST", path, store.Message{Text: text}, nil) }
			answer := func(want string) {
				t.Helper()
				e.until(want, func(s State) bool {
					x := s.Terminals[0]
					return x.Running && x.Status.State == status.Done && x.Queued == nil && x.Answer == want
				})
			}
			answer(name + " default given: first")
			id := e.hub.Snapshot().Terminals[0].ID

			say("slow")
			e.until("work", func(s State) bool { return s.Terminals[0].Status.State == status.Working })
			say("/goal all of it")
			if x := e.until("it waits", func(s State) bool { return s.Terminals[0].Queued != nil }).Terminals[0]; x.Queued.Text != "/goal all of it" {
				t.Errorf("%+v", x.Queued)
			}
			e.must("POST", "/api/terminals/"+id+"/interrupt", struct{}{}, nil)
			answer(name + " default typed: /goal all of it")

			if err := e.hub.SetEffort(id, "enormous"); err == nil {
				t.Error("there is no such effort")
			}
			e.must("PUT", "/api/terminals/"+id+"/effort", map[string]string{"effort": "high"}, nil)
			say("/review it")
			if name == "claude" {
				answer("claude default high given: /review it")
			} else {
				answer(`codex default model_reasoning_effort=high typed: /review it`)
			}
			e.must("PUT", "/api/terminals/"+id+"/effort", map[string]string{}, nil)
			say("/home/me/a.txt is new") // which is no command
			answer(name + " default given: /home/me/a.txt is new")
		})
	}
}
