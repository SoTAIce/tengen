package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"narwhal/internal/status"
	"narwhal/internal/store"
)

// Stands in for Claude Code and Codex, depending on its name. It answers with
// its model and what it was asked, and stops when Escape is pressed.
const fakeTalker = `#!/bin/bash
say() { printf '\033]7501;state=%s\033\\' "$1"; }
me=${0##*/}; model=default; id=; mode=
while [ $# -gt 0 ]; do case "$1" in
--model) model=$2; shift 2;; --session-id|--resume|resume) id=$2; shift 2;; -c|--mcp-config|--allowedTools|--allowedTools|--disallowedTools|--ask-for-approval) shift 2;; --permission-mode|--sandbox) mode=$2; shift 2;; --) shift; break;; *) break;; esac; done
[ -n "$id" ] || id=$NARWHAL_TERMINAL_ID
if [ $me = claude ]; then log="$DATA/projects/p/$id.jsonl"; else log="$DATA/sessions/rollout-$id.jsonl"; fi
mkdir -p "${log%/*}"; now() { date -u +%Y-%m-%dT%H:%M:%S.%NZ; }
j() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | sed ':a;N;$!ba;s/\n/\\n/g'; }
[ $me = claude ] || [ -e "$log" ] || printf '{"type":"session_meta","payload":{"id":"%s","timestamp":"%s","cwd":"%s"}}\n' "$id" "$(now)" "$PWD" > "$log"
turn() {
  say working
  if [ $me = claude ]; then printf '{"type":"user","timestamp":"%s","message":{"content":"%s"}}\n' "$(now)" "$(j "$1")" >> "$log"
  else printf '{"type":"event_msg","timestamp":"%s","payload":{"type":"user_message","message":"%s"}}\n' "$(now)" "$(j "$1")" >> "$log"; fi
  case "$1" in slow*) if IFS= read -rsn1 -t 30 k && [ "$k" = $'\e' ]; then say idle; return; fi;; esac
  a="$me $model: $(j "${1%%$'\n'*}")"; case $mode in plan|read-only) a="$a (plan)";; esac; case "$1" in *narwhal*) a="$a (may ask others)";; esac; case "$1" in *"$me: "*|*"Code: "*|*"Codex: "*) a="$a (knows the past)";; esac
  if [ $me = claude ]; then printf '{"type":"assistant","timestamp":"%s","message":{"id":"%s","model":"%s","content":[{"type":"text","text":"%s"}]}}\n' "$(now)" "$RANDOM" "$model" "$a" >> "$log"
  else printf '{"type":"event_msg","timestamp":"%s","payload":{"type":"task_complete","last_agent_message":"%s"}}\n' "$(now)" "$a" >> "$log"; fi
  say done
}
[ -n "$1" ] && turn "$1"
while IFS= read -r line; do turn "$line"; done
`

func TestChat(t *testing.T) {
	e := setup(t)
	data := t.TempDir()
	for _, k := range []string{"DATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(k, data)
	}
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		os.WriteFile(filepath.Join(bin, name), []byte(fakeTalker), 0o755)
	}
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":"%s/claude"},"codex":{"command":"%s/codex"}}}`, bin, bin)), 0o600)
	e.start()

	// A conversation needs no folder.
	var made []store.Workspace
	e.must("POST", "/api/workspaces", NewTask{RepoID: Scratch, Prompt: "first", Agents: []AgentCount{{Agent: "claude", Count: 1, Model: "opus"}}}, &made)
	ws := made[0].ID
	path := "/api/workspaces/" + ws + "/chat"
	chat := func() (out []string) {
		var turns []ChatTurn
		e.must("GET", path, nil, &turns)
		for _, x := range turns {
			out = append(out, x.Agent+"|"+x.Ask+"|"+x.Answer)
		}
		return
	}
	expect := func(want ...string) {
		t.Helper()
		var got []string
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if got = chat(); strings.Join(got, "\n") == strings.Join(want, "\n") {
				return
			}
		}
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	settled := func() TerminalView {
		t.Helper()
		var x TerminalView
		e.until("rest", func(s State) bool {
			x = s.Terminals[len(s.Terminals)-1]
			return x.Running && x.Status.State == status.Done && x.Queued == nil
		})
		return x
	}
	say := func(text, agent, model string) {
		t.Helper()
		e.must("POST", path, store.Message{Text: text, Agent: agent, Model: model}, nil)
	}
	all := []string{"claude|first|claude opus: first"}
	expect(all...)
	settled()

	say("second", "", "opus")
	all = append(all, "claude|second|claude opus: second")
	expect(all...)
	settled()

	// Another model, same conversation.
	say("third", "claude", "haiku")
	all = append(all, "claude|third|claude haiku: third")
	expect(all...)
	if x := settled(); x.Model != "haiku" || len(e.hub.Snapshot().Terminals) != 1 {
		t.Errorf("%+v", x)
	}

	// While it works, a change waits; an interruption lets it through.
	say("slow", "claude", "haiku")
	e.until("work", func(s State) bool { return s.Terminals[0].Status.State == status.Working })
	say("lost", "claude", "opus")
	e.must("DELETE", "/api/workspaces/"+ws+"/queue", nil, nil)
	say("fourth", "codex", "")
	x := e.until("queue", func(s State) bool { return s.Terminals[0].Queued != nil }).Terminals[0]
	if x.Queued.Text != "fourth" || x.Status.State != status.Working {
		t.Errorf("%+v", x)
	}
	e.must("POST", "/api/terminals/"+x.ID+"/interrupt", struct{}{}, nil)
	all = append(all, "claude|slow|", "codex|fourth|codex default: fourth (knows the past)")
	expect(all...)

	// And back, with everything in between known.
	settled()
	say("fifth", "claude", "")
	all = append(all, "claude|fifth|claude default: fifth (knows the past)")
	expect(all...)
	settled()

	// Put away, renamed, and back again with the next message.
	task := "/api/tasks/" + made[0].TaskID
	yes, name := true, "  another \n name "
	e.must("PATCH", task, TaskEdit{Name: &name, Archived: &yes, Pinned: &yes}, nil)
	if s := e.hub.Snapshot(); !s.Workspaces[1].Archived || !s.Workspaces[1].Pinned || s.Workspaces[1].Name != "another name" || s.Workspaces[0].Archived || s.Terminals[len(s.Terminals)-1].Running {
		t.Errorf("%+v", s.Workspaces)
	}
	if empty := " "; e.call("PATCH", task, TaskEdit{Name: &empty}, nil) == nil || e.call("PATCH", "/api/tasks/none", TaskEdit{Pinned: &yes}, nil) == nil {
		t.Error("accepted a bad edit")
	}
	say("sixth", "claude", "")
	all = append(all, "claude|sixth|claude default: sixth")
	expect(all...)
	settled()
	if e.hub.Snapshot().Workspaces[1].Archived {
		t.Error("goes on in the archive")
	}
	last := func() string { s := e.hub.Snapshot(); return s.Terminals[len(s.Terminals)-1].ID }
	e.must("PATCH", task, TaskEdit{Archived: &yes}, nil)
	e.must("POST", "/api/terminals/"+last()+"/restart", map[string]bool{"resume": true}, nil)
	if e.hub.Snapshot().Workspaces[1].Archived {
		t.Error("runs in the archive")
	}
	e.until("restart", func(s State) bool { return s.Terminals[len(s.Terminals)-1].Running })
	say("slow", "claude", "")
	e.until("work again", func(s State) bool { return s.Terminals[len(s.Terminals)-1].Status.State == status.Working })
	if e.call("PATCH", task, TaskEdit{Archived: &yes}, nil) == nil {
		t.Error("stopped an agent at work without asking")
	}
	e.must("POST", "/api/terminals/"+e.hub.Snapshot().Terminals[2].ID+"/interrupt", struct{}{}, nil)

	for _, bad := range []store.Message{{Text: " "}, {Text: "x", Agent: "nobody"}, {Text: "x", Model: "-bad"}} {
		if e.call("POST", path, bad, nil) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := e.call("POST", "/api/workspaces/"+ws+"/accept", struct{}{}, nil); err == nil {
		t.Error("applied files without a folder to go to")
	}
	// A second one without a folder shares nothing with the first.
	e.must("POST", "/api/workspaces", NewTask{RepoID: Scratch, Prompt: "other", Agents: []AgentCount{{Agent: "codex", Count: 1}}}, &made)
	if made[0].ID == ws || made[0].Path == e.hub.Snapshot().Workspaces[1].Path || len(e.hub.Snapshot().Repos) != 1 {
		t.Errorf("%+v", made)
	}
}

// A plan is made without the right to change files, and carried out in the same
// conversation once the user approves it.
func TestPlanning(t *testing.T) {
	e := setup(t)
	data := t.TempDir()
	for _, k := range []string{"DATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(k, data)
	}
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		os.WriteFile(filepath.Join(bin, name), []byte(fakeTalker), 0o755)
	}
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":"%s/claude"},"codex":{"command":"%s/codex"},"mine":{"command":"%s/claude"}}}`, bin, bin, bin)), 0o600)
	e.start()
	if e.call("POST", "/api/workspaces", NewTask{RepoID: Scratch, Prompt: "x", Planning: true, Agents: []AgentCount{{Agent: "mine", Count: 1}}}, nil) == nil {
		t.Error("accepted an agent that nothing keeps from changing files")
	}
	var made []store.Workspace
	e.must("POST", "/api/workspaces", NewTask{RepoID: Scratch, Prompt: "first", Planning: true, Delegate: true, Agents: []AgentCount{{Agent: "claude", Count: 1}}}, &made)
	path := "/api/workspaces/" + made[0].ID + "/chat"
	var want []string
	step := func(add string) TerminalView {
		t.Helper()
		want = append(want, add)
		var x TerminalView
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			var turns []ChatTurn
			e.must("GET", path, nil, &turns)
			var got []string
			for _, y := range turns {
				got = append(got, y.Agent+"|"+y.Ask+"|"+y.Answer)
			}
			all := e.hub.Snapshot().Terminals
			if x = all[len(all)-1]; strings.Join(got, "\n") == strings.Join(want, "\n") && x.Status.State == status.Done {
				return x
			}
			if time.Now().After(end) {
				t.Fatalf("got  %q\nwant %q", got, want)
			}
		}
	}
	say := func(m store.Message) { t.Helper(); e.must("POST", path, m, nil) }
	on, off := true, false
	if x := step("claude|first|claude default: first (plan)"); !x.Planning || x.Briefed || len(e.hub.Tools(x.Terminal)) != 0 {
		t.Errorf("%+v", x)
	}
	say(store.Message{Text: "change it"}) // stays a plan
	step("claude|change it|claude default: change it (plan)")
	say(store.Message{Text: "go", Plan: &off})
	if x := step("claude|go|claude default: go (may ask others)"); x.Planning || !x.Briefed || len(e.hub.Snapshot().Terminals) != 1 {
		t.Errorf("%+v", x)
	}
	say(store.Message{Text: "next", Plan: &on})
	step("claude|next|claude default: next (plan)")
	say(store.Message{Text: "you", Agent: "codex"}) // whoever takes over is bound by it as well
	if x := step("codex|you|codex default: you (plan) (knows the past)"); !x.Planning {
		t.Errorf("%+v", x)
	}
}
