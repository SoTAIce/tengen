package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/status"
	"tengen/internal/store"
)

// thumb is a paired phone without a server between. It returns what does an act.
func thumb(h *Hub) (r *remote, do func(a remoteAct, locked bool) remoteDid) {
	key := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	r = h.remote
	r.phone = &paired{ID: "p", Sign: b64.EncodeToString(must(key.PublicKey.Bytes())), Keys: keys{random(32), random(32)}}
	return r, func(a remoteAct, locked bool) remoteDid {
		if a.ID == "" {
			a.ID = b64.EncodeToString(random(6))
		}
		if a.Mark == "" {
			a.Mark = r.mark
		}
		says := remoteSays{Type: "act", Body: string(must(encode(a)))}
		if !locked {
			says.Sig = b64.EncodeToString(must(ecdsa.SignASN1(rand.Reader, key, hashed("act", "p", says.Body))))
		}
		r.act(*r.phone, says)
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, d := range r.did {
			if d.ID == a.ID {
				return d
			}
		}
		return remoteDid{}
	}
}

func TestPhoneSays(t *testing.T) {
	e := team(t, true, false)
	r, do := thumb(e.hub)
	heard := func() string { raw, _ := os.ReadFile(filepath.Join(e.data, "told")); return string(raw) }
	e.until("rest", func(s State) bool { return s.Terminals[0].Status.State != status.Working })

	say := remoteAct{Do: "say", Card: e.lead, Who: e.lead, Text: "make it blue"}
	for why, a := range map[string]remoteAct{
		"late":     {Do: "say", Card: e.lead, Who: e.lead, Text: "x", Mark: "old"},
		"command":  {Do: "say", Card: e.lead, Who: e.lead, Text: " \u200b!rm -rf x"},
		"command ": {Do: "say", Card: e.lead, Who: e.lead, Text: "/permissions"},
		"gone":     {Do: "say", Card: e.lead, Who: "nobody", Text: "x"},
		"gone ":    {Do: "say", Card: "nobody", Who: e.lead, Text: "x"},
		"long":     {Do: "say", Card: e.lead, Who: e.lead, Text: strings.Repeat("字", mostSaid+1)},
		"changed":  {Do: "go", Card: e.lead, Who: e.lead, Item: "x"},
	} {
		if d := do(a, false); d.OK || d.Why != strings.TrimSpace(why) {
			t.Errorf("%s: %+v", why, d)
		}
	}
	if d := do(say, true); d.Why != "lock" {
		t.Errorf("without a finger: %+v", d)
	}
	r.phone.Off = true
	if d := do(say, false); d.Why != "off" {
		t.Errorf("switched off: %+v", d)
	}
	r.phone.Off = false
	time.Sleep(300 * time.Millisecond)
	if heard() != "" {
		t.Fatalf("it was told %q", heard())
	}
	say.ID = "one"
	for range 3 { // it is sent again until the phone gets the result
		if d := do(say, false); !d.OK {
			t.Fatalf("%+v", d)
		}
	}
	e.until("message", func(State) bool { return strings.Contains(heard(), "make it blue") })
	time.Sleep(500 * time.Millisecond)
	if n := strings.Count(heard(), "make it blue"); n != 1 {
		t.Errorf("told %d times", n)
	}

	// To a helper that has finished. Its lead gets to know it.
	id := e.begin(ToolArgs{Task: "echo one", Name: "asks"})
	e.ok("one", "wait", ToolArgs{})
	if d := do(remoteAct{Do: "say", Card: e.lead, Who: id, Text: "echo two"}, false); !d.OK {
		t.Fatalf("%+v", d)
	}
	e.until("more", func(State) bool { return strings.Contains(e.talk(id), "did it: two") })
	x := e.hub.remoteTalk(e.lead, id)
	if x.Who != id || len(x.Crew) != 2 || x.Crew[1].Name != "asks" || !x.Crew[0].Lead || x.Name != "the task" || len(x.Rounds) != 2 {
		t.Fatalf("%+v", x)
	}
	if a, b := x.Rounds[0], x.Rounds[1]; a.From != "lead" || !strings.Contains(a.Answer, "did it: one") || !strings.Contains(b.Answer, "did it: two") || len(b.Events) != 1 || b.Events[0].Kind != "you-more" || b.Events[0].Text != "echo two" {
		t.Errorf("%+v", x.Rounds)
	}
	x = e.hub.remoteTalk(e.lead, "")
	var kinds []string
	for _, y := range x.Rounds {
		for _, z := range y.Events {
			kinds = append(kinds, z.Kind+" "+z.Who)
		}
	}
	contains(t, "events", strings.Join(kinds, ","), "start asks", "done asks", "you-more asks")
	if x := e.hub.remoteTalk("nobody", ""); !x.Gone {
		t.Errorf("%+v", x)
	}

	// One that asks something has to get that first.
	ask := filepath.Join(e.data, "ask")
	os.WriteFile(ask, []byte(fakeAsk), 0o755)
	id = e.begin(ToolArgs{Task: ask + " 'npm install x'", Name: "waits"})
	e.until("question", func(State) bool { return len(e.hub.remoteItems()) == 1 && e.hub.remoteItems()[0].Kind == "command" })
	if d := do(remoteAct{Do: "say", Card: e.lead, Who: id, Text: "hello"}, false); d.Why != "first" {
		t.Errorf("%+v", d)
	}
	contains(t, "log", string(must(os.ReadFile(filepath.Join(e.home, "remote.log")))), `"do":"say","about":"the task：make it blue"}`)
}

// The phone can only agree to a plan that it has shown, and whole.
func TestPhoneAgreesToPlan(t *testing.T) {
	e := setup(t)
	data := t.TempDir()
	for _, k := range []string{"DATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(k, data)
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeTalker), 0o755)
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), fmt.Appendf(nil, `{"agents":{"claude":{"command":"%s/claude"}}}`, bin), 0o600)
	e.start()
	_, do := thumb(e.hub)
	var made []store.Workspace
	e.must("POST", "/api/workspaces", NewTask{RepoID: Scratch, Prompt: "first", Planning: true, Agents: []AgentCount{{Agent: "claude", Count: 1}}}, &made)
	id := must(e.hub.talker(made[0].ID)).ID
	var x *remoteTalk
	plan := func() string {
		t.Helper()
		was := ""
		if x != nil {
			was = x.Plan
		}
		e.until("plan", func(State) bool { x = e.hub.remoteTalk(id, id); return x.Plan != "" && x.Plan != was })
		return x.Plan
	}
	first := plan()
	if d := do(remoteAct{Do: "say", Card: id, Who: id, Text: "smaller"}, false); !d.OK {
		t.Fatalf("%+v", d)
	}
	second := plan()
	if d := do(remoteAct{Do: "go", Card: id, Who: id, Item: first}, false); d.Why != "changed" {
		t.Errorf("the plan before: %+v", d)
	}
	if !must(e.hub.terminal(id)).Planning {
		t.Fatal("it has begun")
	}
	if d := do(remoteAct{Do: "go", Card: id, Who: id, Item: second, Text: "in blue"}, false); !d.OK {
		t.Fatalf("%+v", d)
	}
	e.until("work", func(State) bool { x = e.hub.remoteTalk(id, id); return len(x.Rounds) == 3 && x.Rounds[2].Answer != "" })
	if must(e.hub.terminal(id)).Planning || x.Plan != "" || !strings.HasPrefix(x.Rounds[2].Ask, "同意这个计划，开始做。") || !strings.HasSuffix(x.Rounds[2].Ask, "in blue") {
		t.Errorf("%+v", x)
	}
	for i := range 9 {
		e.until("rest", func(s State) bool { return s.Terminals[0].Status.State == status.Done })
		if err := e.hub.Say(made[0].ID, store.Message{Text: fmt.Sprint("more ", i)}); err != nil {
			t.Fatal(err)
		}
		e.until("answer", func(State) bool { return len(must(e.hub.Chat(made[0].ID))) == 4+i })
	}
	if x = e.hub.remoteTalk(id, ""); len(x.Rounds) != mostRounds || !x.More || x.Rounds[9].Ask != "more 8" {
		t.Errorf("%d %+v", len(x.Rounds), x)
	}
}
