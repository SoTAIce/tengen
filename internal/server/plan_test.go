package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"tengen/internal/status"
	"tengen/internal/store"
)

func TestPlan(t *testing.T) {
	e := team(t, true, true)
	answers := make(chan string, 1)
	propose := func(parts string) *store.Proposal {
		t.Helper()
		go func() {
			s, err := e.tool("plan", ToolArgs{Plan: "Of medium size.", Parts: parts})
			answers <- fmt.Sprint(s, err)
		}()
		s := e.until("plan", func(s State) bool {
			x := s.Terminals[0]
			return x.Status.State == status.Blocked && x.Status.Kind == "plan" && x.Unread && x.Proposal != nil
		})
		return s.Terminals[0].Proposal
	}
	path := "/api/terminals/" + e.lead + "/plan"
	decide := func(approve bool, note string, parts []store.Part) error {
		return e.call("POST", path, map[string]any{"approve": approve, "note": note, "parts": parts}, nil)
	}
	told := func(want ...string) {
		t.Helper()
		contains(t, "what the lead is told", <-answers, want...)
	}

	e.refused("submit a plan first", "start", ToolArgs{Agent: "codex", Task: "true"})
	e.refused("submit no plan", "plan", ToolArgs{Plan: "just me"})
	e.refused("cannot read", "plan", ToolArgs{Plan: "x", Parts: "api :: codex :: the api"})
	e.refused("not in your team", "plan", ToolArgs{Plan: "x", Parts: "api :: gemini :: the api :: hard"})

	p := propose("1. **api** :: gpt :: the api :: stands alone\n\n- page :: codex :: the page :: another file :: big")
	want := []store.Part{{Name: "api", What: "the api", Why: "stands alone", Agent: "codex", Model: "small"}, {Name: "page", What: "the page", Why: "another file", Agent: "codex", Model: "big"}}
	if fmt.Sprint(p.Parts) != fmt.Sprint(want) {
		t.Fatalf("%+v", p.Parts)
	}
	if decide(false, "", nil) == nil {
		t.Error("asked for changes without saying which")
	}
	e.must("POST", path, map[string]any{"approve": false, "note": "smaller"}, nil)
	told("wants changes: smaller")
	if e.refused("submit a plan first", "start", ToolArgs{Task: "true", Part: "1"}); decide(true, "", nil) == nil {
		t.Error("decided twice")
	}

	// The answer to a plan does not count for another one, even in the same words.
	same := "a :: codex :: one :: w"
	old := propose(same)
	e.must("POST", path, map[string]any{"approve": false, "note": "again", "at": old.At}, nil)
	told("wants changes: again")
	now := propose(same)
	for _, approve := range []bool{true, false} {
		if err := e.call("POST", path, map[string]any{"approve": approve, "note": "late", "at": old.At}, nil); err == nil || !strings.Contains(err.Error(), "has changed meanwhile") {
			t.Error("a late answer counts:", err)
		}
	}
	e.must("POST", path, map[string]any{"approve": false, "note": "in time", "at": now.At}, nil)
	told("wants changes: in time")

	// The user moves parts around.
	p = propose("a :: codex :: one :: w\nb :: codex :: two :: w\nc :: codex :: three :: w\nd :: codex :: four :: w\ne :: codex :: five :: w")
	edit := func(f func(q []store.Part)) []store.Part {
		q := append([]store.Part{}, p.Parts...)
		f(q)
		return q
	}
	for name, bad := range map[string][]store.Part{
		"other plan":  p.Parts[:2],
		"itself":      edit(func(q []store.Part) { q[0].By = "1" }),
		"nowhere":     edit(func(q []store.Part) { q[0].By = "9" }),
		"in a circle": edit(func(q []store.Part) { q[0].By, q[1].By = "2", "1" }),
		"no agent":    edit(func(q []store.Part) { q[0].Agent = "sh" }),
	} {
		if decide(true, "", bad) == nil {
			t.Error("accepted:", name)
		}
	}
	if err := decide(true, "blue", edit(func(q []store.Part) {
		q[1].By, q[2].By, q[3].By, q[4].Model, q[0].Name = "1", "lead", "nobody", "other", "forged"
	})); err != nil {
		t.Fatal(err)
	}
	told("approved the plan with changes", "They add: blue", "1. a: codex, model small", "2. b: done by the helper of part 1", "3. c: you do this", "4. d: not to be done", "5. e: codex, model other")
	x := must(e.hub.terminal(e.lead))
	contains(t, "the plan", x.Plan, "Of medium size.", "1. **a**: one (codex (OpenAI GPT) small)", "together with part 1")
	if x.PlanNote != "blue" || x.PlanState != "approved" {
		t.Errorf("%+v", x)
	}

	// Only what was agreed can start, and as it was agreed.
	e.refused("helper of part 1", "start", ToolArgs{Task: "true", Part: "2"})
	e.refused("do part 3 yourself", "start", ToolArgs{Task: "true", Part: "3"})
	e.refused("taken part 4 out", "start", ToolArgs{Task: "true", Part: "4"})
	e.refused("has no part 6", "start", ToolArgs{Task: "true", Part: "6"})
	e.refused("say with part", "start", ToolArgs{Task: "true", Agent: "codex"})
	one := strings.Fields(e.ok("Started helper", "start", ToolArgs{Task: "echo 1 > one.txt", Part: "part 1", Name: "whatever", Model: "huge"}))[2]
	if h := must(e.hub.terminal(one)); h.Name != "a" || h.Model != "small" || h.Part != 1 || h.Why != "w" {
		t.Errorf("%+v", h)
	}
	e.ok("did it", "wait", ToolArgs{})
	e.refused("already", "start", ToolArgs{Task: "true", Part: "1"})
	last := strings.Fields(e.ok("Started helper", "start", ToolArgs{Task: "true", Agent: "codex"}))[2] // the only one left
	if h := must(e.hub.terminal(last)); h.Part != 5 || h.Model != "other" {
		t.Errorf("%+v", h)
	}
	e.ok("did it", "wait", ToolArgs{})
	e.refused("consent of the user", "start", ToolArgs{Task: "true", Agent: "codex"})

	// More helpers only if the user wants them.
	propose("f :: codex :: six :: w")
	e.must("POST", path, map[string]any{"approve": false}, nil)
	told("does not want these additional helpers")
	e.refused("consent of the user", "start", ToolArgs{Task: "true", Agent: "codex"})
	p = propose("f :: codex :: six :: w\ng :: codex :: seven :: w")
	if err := decide(true, "", edit(func(q []store.Part) { q[1].By = "1" })); err != nil {
		t.Fatal(err)
	}
	told("6. f: codex", "7. g: done by the helper of part 6")
	x = must(e.hub.terminal(e.lead))
	if len(x.Parts) != 7 || !strings.Contains(x.Plan, "1. **a**") || !strings.Contains(x.Plan, "6. **f**") {
		t.Errorf("%+v", x)
	}
	e.ok("Started helper", "start", ToolArgs{Task: "true", Part: "6"})
	e.ok("did it", "wait", ToolArgs{})
	// A failed one can be started again.
	e.hub.note(e.lead, one, "failed", "x")
	e.ok("Started helper", "start", ToolArgs{Task: "true", Part: "1"})
	e.ok("did it", "wait", ToolArgs{})

	// After a restart nothing waits any more, but what was agreed still holds.
	ctx, gone := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		e.hub.CallTool(ctx, e.lead, "plan", ToolArgs{Plan: "more", Parts: "h :: codex :: eight :: w"})
		close(ended)
	}()
	e.until("plan", func(s State) bool { return s.Terminals[0].Proposal != nil })
	e.hub.Close()
	gone()
	<-ended
	e.start()
	if x = must(e.hub.terminal(e.lead)); x.PlanState != "approved" || x.Proposal != nil || len(x.Parts) != 7 {
		t.Errorf("%+v", x)
	}
}

func TestPlanAllByLead(t *testing.T) {
	e := team(t, true, true)
	answer := make(chan string, 1)
	go func() {
		s, _ := e.tool("plan", ToolArgs{Plan: "很小", Parts: "改标题 :: codex :: 新标题 :: 简单 :: default"})
		answer <- s
	}()
	p := e.until("plan", func(s State) bool { return s.Terminals[0].Proposal != nil }).Terminals[0].Proposal
	p.Parts[0].By = "lead"
	e.must("POST", "/api/terminals/"+e.lead+"/plan", map[string]any{"approve": true, "parts": p.Parts}, nil)
	contains(t, "the answer", <-answer, "Start no helper")
	contains(t, "the plan", must(e.hub.terminal(e.lead)).Plan, "1. **改标题**：新标题（负责人自己做）")
}
