package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/status"
	"tengen/internal/store"
)

// helperWrites replaces what the helper does after it was asked.
func (e *teamEnv) helperWrites(script string) {
	head, _, _ := strings.Cut(fakeHelper, "out=$(eval")
	os.WriteFile(filepath.Join(e.home, "helper"), []byte(head+script+"\nexec sleep 60\n"), 0o755)
}

const (
	saysFirst = `printf '{"type":"event_msg","payload":{"type":"agent_message"}}\n{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"I will look at the files first."}]}}}\n' >> "$log"` + "\n"
	hitsLimit = `printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null,"error":{"message":"You have hit your usage limit.","codex_error_info":"usage_limit_exceeded"}}}\n' >> "$log"` + "\n"
)

func quickly(t *testing.T) {
	was := answerGrace
	answerGrace = 300 * time.Millisecond
	t.Cleanup(func() { answerGrace = was })
}

// What a CLI says about its own failure is no answer, even if it calls that done.
func TestFailureIsNoAnswer(t *testing.T) {
	quickly(t)
	e := team(t, true, true)
	e.hub.editTerminal(e.lead, func(x *store.Terminal) { x.Team = append(x.Team, store.Member{Agent: "claude"}) })
	go func() {
		for e.hub.DecidePlan(e.lead, true, "", nil, time.Time{}) != nil {
			time.Sleep(50 * time.Millisecond)
		}
	}()
	e.ok("approved", "plan", ToolArgs{Plan: "p", Parts: "one :: codex :: a page :: big"})
	e.helperWrites(saysFirst + hitsLimit + "say done")
	e.refused("submit a plan with that part again", "start", ToolArgs{Part: "1", Task: "true", Agent: "claude"})
	e.ok("Started", "start", ToolArgs{Part: "1", Task: "true"})
	got := e.ok("failed: You have hit your usage limit", "wait", ToolArgs{})
	if strings.Contains(got, "has finished") || !strings.Contains(got, "Its plan is used up") {
		t.Error(got)
	}
	x := e.hub.Snapshot().Terminals[1]
	if x.Status.State != status.Error || !x.Limit || x.Answer != "" || x.Failed == "" {
		t.Errorf("%+v", x)
	}
	if last := e.lastEvent(); last.Kind != "failed" || last.With != "limit" {
		t.Errorf("%+v", last)
	}
	e.ok("failed: You have hit", "wait", ToolArgs{}) // it still says so later
	e.refused("not handed over anything", "brief", ToolArgs{Helper: x.ID})
	e.ok("Started", "start", ToolArgs{Part: "1", Task: "true", Agent: "claude"}) // without a new plan
}

func (e *teamEnv) lastEvent() store.Event {
	x := must(e.hub.terminal(e.lead))
	return x.Log[len(x.Log)-1]
}

// A helper that the user stops has not finished with what it said so far.
func TestStoppedIsNoAnswer(t *testing.T) {
	quickly(t)
	e := team(t, true, false)
	e.helperWrites(saysFirst + "trap 'say idle' INT\nsay working; while :; do sleep .1; done")
	h := e.begin(ToolArgs{Task: "true"})
	e.until("what it says", func(s State) bool { e.hub.Result(h); return s.Terminals[1].Answer != "" })
	e.must("POST", "/api/terminals/"+h+"/interrupt", nil, nil)
	s := must(e.hub.session(h))
	s.Stop() // the stand-in does not know the key
	got := e.ok("The user has stopped helper", "wait", ToolArgs{})
	if strings.Contains(got, "look at the files") || e.lastEvent().Text != stoppedByUser {
		t.Error(got, e.lastEvent())
	}
}

func TestConflictHoldsTheLeadBack(t *testing.T) {
	e := team(t, false, false)
	h := e.begin(ToolArgs{Task: "sed -i s/1/ONE/ a.txt"})
	e.ok("finished", "wait", ToolArgs{})
	file := filepath.Join(e.ws.Path, "a.txt")
	os.WriteFile(file, []byte("one\n2\n3\n4\n5\n"), 0o644)
	e.ok("onflict", "merge", ToolArgs{Helper: h})
	lead := must(e.hub.terminal(e.lead))
	held := func() string { return strings.Join(e.hub.missingSince(lead, time.Now().Add(-time.Hour)), " ") }
	if !strings.Contains(held(), "conflict markers in a.txt") {
		t.Error(held())
	}
	add := exec.Command("git", "add", "a.txt")
	add.Dir = e.ws.Path
	if err := add.Run(); err != nil {
		t.Fatal(err)
	}
	// Git takes it for solved then.
	if !strings.Contains(held(), "conflict markers in a.txt") {
		t.Error("after git add:", held())
	}
	if _, err := e.hub.AcceptAll(e.ws.ID, true); err == nil {
		t.Error("applied conflict markers")
	}
	os.WriteFile(file, []byte("ONE\n2\n3\n4\n5\n"), 0o644)
	if strings.Contains(held(), "markers") {
		t.Error(held())
	}
}

// A lead that does not react loses nothing.
func TestNewsStay(t *testing.T) {
	e := team(t, true, false)
	e.begin(ToolArgs{Task: "echo important"})
	told := func() int {
		raw, _ := os.ReadFile(filepath.Join(e.data, "told"))
		return strings.Count(string(raw), "news from your helpers")
	}
	e.until("three calls", func(State) bool { return told() == 3 })
	time.Sleep(6 * wakeAfter)
	if n := told(); n != 3 {
		t.Error("told", n, "times")
	}
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "go on", Model: "opus"}); err != nil {
		t.Fatal(err)
	}
	e.until("another call", func(State) bool { return told() > 3 })
	e.ok("did it: important", "wait", ToolArgs{})
}

func TestStuck(t *testing.T) {
	tick, long := quietTick, quietFor
	quietTick, quietFor = 60*time.Millisecond, 8
	t.Cleanup(func() { quietTick, quietFor = tick, long })
	e := team(t, true, false)
	e.helperWrites(saysFirst + `while [ ! -e "$CODEX_HOME/more" ]; do sleep .05; done
for i in 1 2 3 4 5 6 7 8 9; do printf '{"type":"event_msg","timestamp":"2026-12-25T00:00:0%dZ","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["sh","-c","npm test"]}}}\n' $i >> "$log"; done
while [ ! -e "$CODEX_HOME/end" ]; do sleep .05; done
printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"ok"}}\n' >> "$log"; say done`)
	h := e.begin(ToolArgs{Task: "true"})
	of := func(s State) TerminalView { return s.Terminals[1] }
	st := e.until("nothing happens", func(s State) bool { return of(s).Stuck != nil && of(s).Unread })
	if x := of(st).Stuck; x.Times != 0 || time.Since(x.Since) > 5*time.Second {
		t.Errorf("%+v", x)
	}
	if st.Terminals[0].Stuck != nil {
		t.Error("the lead only waits")
	}
	e.hub.MarkSeen(h)
	time.Sleep(10 * quietTick)
	if of(e.hub.Snapshot()).Unread {
		t.Error("told twice")
	}
	os.WriteFile(filepath.Join(e.data, "more"), nil, 0o644)
	e.until("the same again and again", func(s State) bool { x := of(s).Stuck; return x != nil && x.Times == 9 && x.On == "npm test" })
	os.WriteFile(filepath.Join(e.data, "end"), nil, 0o644)
	e.until("the end", func(s State) bool { return of(s).Stuck == nil && of(s).Answer == "ok" })
}
