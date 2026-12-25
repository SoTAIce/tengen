package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/status"
	"tengen/internal/store"
)

// A helper that works until it is told something, stops with Escape, and knows
// /compact. "side" is what codex exec fork answers.
const talksBack = `log2() { printf '{"type":"event_msg","payload":%s}\n' "$1" >> "$log"; }
size() { log2 "{\"type\":\"token_count\",\"info\":{\"total_token_usage\":{\"input_tokens\":$1},\"last_token_usage\":{\"total_tokens\":$1},\"model_context_window\":200000}}"; }
stty -icanon -echo min 1
log2 '{"type":"task_started"}'; size 90000; say working
line=
while IFS= read -r -n1 -d '' c; do
  case "$c" in
  $'\033') log2 '{"type":"turn_aborted"}'; say idle; line=;;
  $'\r'|$'\n')
    echo "$line" >> "$CODEX_HOME/heard"
    case "$line" in
    /compact*) say working; log2 '{"type":"task_started"}'; printf '{"type":"compacted","payload":{}}\n' >> "$log"; size 7000; log2 '{"type":"task_complete"}'; say done;;
    *) log2 "{\"type\":\"user_message\",\"message\":\"$line\"}"; log2 '{"type":"task_started"}'; say working
       case "$line" in *finish*|*"exactly where"*) log2 "{\"type\":\"task_complete\",\"last_agent_message\":\"all of it\"}"; say done;; esac;;
    esac; line=;;
  *) line="$line$c";;
  esac
done
`

func (e *teamEnv) talker() string {
	e.helperWrites("[ \"$1\" = exec ]\n" + talksBack)
	raw, _ := os.ReadFile(filepath.Join(e.home, "helper"))
	side := `#!/bin/bash
if [ "$1" = exec ]; then
  echo "$@" >> "$CODEX_HOME/side"; q=$(cat); echo "$q" >> "$CODEX_HOME/side"
  case "$q" in *fail*) echo '{"type":"turn.failed","error":{"message":"no luck"}}'; exit 1;; *slow*) sleep 1;; esac
  echo '{"type":"item.completed","item":{"type":"agent_message","text":"**42**"}}'; exit
fi
`
	os.WriteFile(filepath.Join(e.home, "helper"), []byte(side+strings.TrimPrefix(string(raw), "#!/bin/bash\n")), 0o755)
	h := e.begin(ToolArgs{Task: "true", Name: "x"})
	e.until("work", func(s State) bool {
		e.hub.Result(h)
		x := s.Terminals[1]
		return x.Status.State == status.Working && x.Status.Reported && x.Context != nil && x.Context.Used == 90000
	})
	return h
}

func (e *teamEnv) heard() string {
	raw, _ := os.ReadFile(filepath.Join(e.data, "heard"))
	return string(raw)
}

func TestTellAtWork(t *testing.T) {
	quickly(t)
	e := team(t, true, false)
	h := e.talker()
	e.refused("Stop it before", "message", ToolArgs{Helper: h, Message: "x", Model: "default"})
	e.ok("reads that after its present step", "message", ToolArgs{Helper: h, Message: "use blue"})
	e.until("the message", func(State) bool { return strings.Contains(e.heard(), "use blue") })
	if last := e.lastEvent(); last.Kind != "tell" || last.Text != "use blue" {
		t.Errorf("%+v", last)
	}
	e.ok("reads that", "message", ToolArgs{Helper: h, Message: "now finish"})
	e.ok("all of it", "wait", ToolArgs{})
}

func TestStopHelper(t *testing.T) {
	quickly(t)
	e := team(t, true, false)
	h := e.talker()
	e.ok("has stopped", "stop", ToolArgs{Helper: h, Reason: "not needed"})
	if x := e.hub.Snapshot().Terminals[1]; x.Running || x.Halted || x.Owes || e.hub.isActive(h) {
		t.Errorf("%+v", x)
	}
	if last := e.lastEvent(); last.Kind != "stop" || last.Text != "not needed" {
		t.Errorf("%+v", last)
	}
	if got := e.ok("No helper is at work", "wait", ToolArgs{}); strings.Contains(got, "failed") {
		t.Error(got)
	}
	e.refused("not at work", "stop", ToolArgs{Helper: h, Reason: "again"})
	e.helperWrites(`printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"after all"}}\n' >> "$log"; say done`)
	e.ok("goes on", "message", ToolArgs{Helper: h, Message: "true"})
	e.ok("after all", "wait", ToolArgs{})
}

// What the user says to a lead that waits for its helpers must not wait too.
func TestUserEndsWait(t *testing.T) {
	quickly(t)
	e := team(t, true, false)
	os.WriteFile(filepath.Join(e.home, "lead"), []byte("#!/bin/bash\nprintf '\\033]7501;state=working\\033\\\\'\nwhile read -r line; do echo \"$line\" >> \"$CODEX_HOME/told\"; done\n"), 0o755)
	if err := e.hub.Restart(e.lead, false); err != nil {
		t.Fatal(err)
	}
	e.until("lead at work", func(s State) bool { x := s.Terminals[0]; return x.Status.State == status.Working && x.Status.Reported })
	e.talker()
	got := make(chan string)
	go func() { s, _ := e.tool("wait", ToolArgs{}); got <- s }()
	e.until("it waits", func(State) bool {
		e.hub.crew.mu.Lock()
		defer e.hub.crew.mu.Unlock()
		return e.hub.crew.reading[e.lead] > 0
	})
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "make it blue", Model: "opus"}); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if !strings.Contains(s, "make it blue") || !strings.Contains(s, "Still at work") {
			t.Error(s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waits")
	}
}

func TestAside(t *testing.T) {
	quickly(t)
	e := team(t, true, false)
	h := e.talker()
	ask := func(q string) store.Aside {
		t.Helper()
		n := len(must(e.hub.terminal(h)).Asides)
		e.must("POST", "/api/terminals/"+h+"/aside", map[string]string{"text": q}, nil)
		st := e.until("an answer", func(s State) bool { return len(s.Terminals[1].Asides) > n && s.Terminals[1].Asking == nil })
		return st.Terminals[1].Asides[n]
	}
	if a := ask("what now?"); a.Answer != "**42**" || a.Error != "" || a.Ask != "what now?" {
		t.Errorf("%+v", a)
	}
	raw, _ := os.ReadFile(filepath.Join(e.data, "side"))
	if s := string(raw); !strings.Contains(s, "exec fork "+h+" --ephemeral") || !strings.Contains(s, "what now?") || !strings.Contains(s, "--model small") {
		t.Error(s)
	}
	at := must(e.hub.terminal(h)).Asides[0].At
	for _, closed := range []bool{true, false} {
		e.must("PUT", "/api/terminals/"+h+"/aside", map[string]any{"at": at, "closed": closed}, nil)
		if a := must(e.hub.terminal(h)).Asides[0]; a.Closed != closed || a.Answer != "**42**" {
			t.Errorf("%+v", a)
		}
	}
	if err := e.hub.CloseAside(h, at.Add(time.Second), true); err == nil {
		t.Error("closed one that is not there")
	}
	if a := ask("fail"); a.Error != "no luck" || a.Answer != "" {
		t.Errorf("%+v", a)
	}
	e.must("POST", "/api/terminals/"+h+"/aside", map[string]string{"text": "slow"}, nil)
	if err := e.hub.Aside(h, "another"); err == nil {
		t.Error("two at once")
	}
	if err := e.hub.Compact(h, ""); err == nil {
		t.Error("both at once")
	}
	if e.heard() != "" || !e.hub.isActive(h) {
		t.Error("the work was disturbed", e.heard())
	}
}

func TestCompact(t *testing.T) {
	quickly(t)
	e := team(t, true, false)
	h := e.talker()
	e.must("POST", "/api/terminals/"+h+"/compact", map[string]string{}, nil)
	if err := e.hub.TellHelper(h, "x"); err == nil {
		t.Error("spoken to in the middle of it")
	}
	if err := e.hub.Compact(h, ""); err == nil {
		t.Error("twice")
	}
	got := e.ok("all of it", "wait", ToolArgs{}) // it went on by itself
	if strings.Contains(got, "stopped") || !strings.HasPrefix(e.heard(), "/compact\n[Tengen] You were interrupted") {
		t.Error(got, e.heard())
	}
	st := e.until("the end", func(s State) bool { return !s.Terminals[1].Compacting })
	if c := st.Terminals[1].Context; c == nil || c.Used != 7000 || c.Room != 200000 {
		t.Errorf("%+v", c)
	}
	turns := must(e.hub.Result(h))
	if n := len(turns); n != 1 || turns[0].Compacted != 1 || turns[0].Answer != "all of it" {
		t.Errorf("%+v", turns)
	}
	var kinds []string
	for _, x := range must(e.hub.terminal(e.lead)).Log {
		kinds = append(kinds, x.Kind+" "+x.Text)
	}
	if s := strings.Join(kinds, "|"); !strings.Contains(s, "|compact 90000 7000|") || strings.Contains(s, "failed") {
		t.Error(s)
	}
	// One that has ended is opened for it, and closed again.
	e.until("its end", func(s State) bool { return !s.Terminals[1].Running })
	os.Remove(filepath.Join(e.data, "heard"))
	e.must("POST", "/api/terminals/"+h+"/compact", map[string]string{}, nil)
	e.until("closed again", func(s State) bool { return !s.Terminals[1].Compacting && !s.Terminals[1].Running })
	if turns := must(e.hub.Result(h)); e.heard() != "/compact\n" || turns[len(turns)-1].Compacted != 2 {
		t.Error(e.heard(), turns)
	}
	if err := e.hub.SetCompactAt(h, 5); err == nil {
		t.Error("much too small")
	}
	e.must("PUT", "/api/terminals/"+h+"/compact", map[string]int{"at": 150000}, nil)
	e.ok("goes on", "message", ToolArgs{Helper: h, Message: "true"})
	e.until("the limit", func(s State) bool { return s.Terminals[1].CompactSet == 150000 })
	argv, _ := os.ReadFile(filepath.Join(e.data, "argv"))
	if !strings.Contains(string(argv), "model_auto_compact_token_limit=150000") {
		t.Error(string(argv))
	}
}
