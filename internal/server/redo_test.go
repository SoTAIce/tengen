package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

// redoable is a team whose helpers can fork. What they write is in $DATA/v, so
// that it is something else when they do it again.
func redoable(t *testing.T, folder bool) *teamEnv {
	t.Helper()
	e := team(t, folder, false)
	t.Setenv("DATA", e.data)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "codex"), []byte(fakeRewinder), 0o755)
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":%q},"codex":{"command":"%s/codex"}}}`,
		filepath.Join(e.home, "lead"), bin)), 0o600)
	e.start()
	if err := e.hub.Restart(e.lead, false); err != nil {
		t.Fatal(err)
	}
	e.until("lead", func(s State) bool { return s.Terminals[0].Running && s.Terminals[0].Status.State == "done" })
	e.now("old")
	return e
}

const writes = "cat $DATA/v > one.txt; cat one.txt"

func (e *teamEnv) now(text string) { put(e.t, text+"\n", e.data, "v") }

func (e *teamEnv) copyOf(id string) store.Workspace {
	e.t.Helper()
	w, _, err := e.hub.workspace(must(e.hub.terminal(id)).WorkspaceID)
	if err != nil {
		e.t.Fatal(err)
	}
	return w
}

// all is what a helper has: its files, its branch and its conversation.
func (e *teamEnv) all(id string) string {
	e.t.Helper()
	w := e.copyOf(id)
	b := &backEnv{e.env, w, e.data}
	return b.files() + "\n" + e.talk(id)
}

func (e *teamEnv) talk(id string) string {
	e.t.Helper()
	var out []string
	for _, x := range must(e.hub.Result(id)) {
		out = append(out, x.Ask+" -> "+x.Answer)
	}
	return strings.Join(out, "\n")
}

func (e *teamEnv) redoView(id string, i int) (v RedoView) {
	e.t.Helper()
	e.must("GET", "/api/terminals/"+id+"/redo?"+e.which(id, i), nil, &v)
	return
}

func (e *teamEnv) which(id string, i int) string {
	if i < 0 {
		return "back=1"
	}
	return "turn=" + must(e.hub.Result(id))[i].ID
}

func (e *teamEnv) redo(id string, i int, to RedoTo) error {
	e.t.Helper()
	if to.Back = i < 0; i >= 0 {
		to.Turn = must(e.hub.Result(id))[i].ID
	}
	return e.call("POST", "/api/terminals/"+id+"/redo", to, nil)
}

func (e *teamEnv) mustRedo(id string, i int, to RedoTo) {
	e.t.Helper()
	if err := e.redo(id, i, to); err != nil {
		e.t.Fatal(err)
	}
}

func (e *teamEnv) has(dir, name, want string) {
	e.t.Helper()
	got, _ := os.ReadFile(filepath.Join(dir, name))
	if string(got) != want {
		e.t.Errorf("%s: %q, want %q", name, got, want)
	}
}

// rests waits until a helper is done, and then as the lead.
func (e *teamEnv) rests(id, want string) string {
	e.t.Helper()
	e.until("rest", func(State) bool { return !e.hub.isActive(id) })
	return e.ok(want, "wait", ToolArgs{})
}

func has(t *testing.T, s string, all ...string) {
	t.Helper()
	for _, x := range all {
		if yes := !strings.HasPrefix(x, "!"); strings.Contains(s, strings.TrimPrefix(x, "!")) != yes {
			t.Errorf("%q: %v in %q", x, !yes, s)
		}
	}
}

func TestRedo(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Run(fmt.Sprint("folder=", folder), func(t *testing.T) { testRedo(t, folder) })
	}
}

func testRedo(t *testing.T, folder bool) {
	e := redoable(t, folder)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	two := e.begin(ToolArgs{Task: "echo two > two.txt; echo two", Name: "two"})
	e.until("both", func(State) bool { return !e.hub.isActive(one) && !e.hub.isActive(two) })
	other, home := e.all(two), e.copyOf(one)

	// Not merged: the lead hears of the new answer only.
	if v := e.redoView(one, 0); v.Turns != 1 || v.Files != 1 || v.Merged || v.Working || v.Lead || v.Ask != writes {
		t.Errorf("%+v", v)
	}
	e.now("new")
	e.mustRedo(one, 0, RedoTo{Note: "be brief"})
	news := e.rests(one, "new")
	has(t, news, "do its part again from its beginning", "The user says about that: be brief", "has finished. Its answer:\nnew", "Its answer:\ntwo", "!Its answer:\nold", "!out of your folder")
	e.has(home.Path, "one.txt", "new\n")
	if got := e.talk(one); got != writes+"\n\nNow that you do this again: be brief -> new" {
		t.Error(got)
	}
	if e.all(two) != other || len(e.hub.helpers(e.lead)) != 2 {
		t.Error("another helper has changed", e.all(two))
	}

	// Merged, and nobody has built on it.
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.ok("two.txt", "merge", ToolArgs{Helper: two})
	other = e.all(two)
	put(t, "lead\n", e.ws.Path, "lead.txt")
	if v := e.redoView(one, 0); !v.Merged || len(v.Over) > 0 || v.Lead || len(v.Others) > 0 {
		t.Errorf("%+v", v)
	}
	e.now("newer")
	e.mustRedo(one, 0, RedoTo{})
	if _, err := os.Stat(filepath.Join(e.ws.Path, "one.txt")); err == nil {
		t.Error("the lead still has the earlier file")
	}
	e.has(e.ws.Path, "two.txt", "two\n")
	e.has(e.ws.Path, "lead.txt", "lead\n")
	has(t, e.rests(one, "newer"), "are out of your folder again", "!on top of")
	if got := e.talk(one); !strings.HasSuffix(got, "-> newer") || strings.Contains(got, "again: be brief") {
		t.Error(got)
	}
	has(t, read(t, e.data, "sessions/rollout-"+must(e.hub.terminal(one)).SessionID+".jsonl"), "It still holds:", "- be brief")
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.has(e.ws.Path, "one.txt", "newer\n")

	// And back: the lead has again what it had then.
	if v := e.redoView(one, -1); v.Turns != 1 || !v.Merged {
		t.Errorf("%+v", v)
	}
	e.mustRedo(one, -1, RedoTo{})
	e.has(e.ws.Path, "one.txt", "new\n")
	e.has(e.ws.Path, "lead.txt", "lead\n")
	has(t, e.ok("brought back", "wait", ToolArgs{}), "in your folder again", "No other helper is at work")
	has(t, e.talk(one), "be brief -> new")
	e.mustRedo(one, -1, RedoTo{}) // and forth
	e.has(e.ws.Path, "one.txt", "newer\n")
	e.ok("brought back", "wait", ToolArgs{})
	if x := e.hub.Snapshot().Terminals; len(x) != 3 || e.all(two) != other {
		t.Errorf("%d %q %q", len(x), e.all(two), other)
	}

	// The project has it, and gets what the helper does next as well.
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/accept", struct{}{}, nil)
	e.has(e.dir, "one.txt", "newer\n")
	if v := e.redoView(one, 0); !v.Merged || !v.Applied {
		t.Errorf("%+v", v)
	}
	e.now("last")
	e.mustRedo(one, 0, RedoTo{})
	e.rests(one, "last")
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/accept", struct{}{}, nil)
	e.has(e.dir, "one.txt", "last\n")
	e.mustRedo(one, -1, RedoTo{})
	e.has(e.ws.Path, "one.txt", "newer\n")
	e.ok("brought back", "wait", ToolArgs{})
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/accept", struct{}{}, nil)
	e.has(e.dir, "one.txt", "newer\n")
	e.has(e.dir, "two.txt", "two\n")

	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if left, _ := filepath.Glob(filepath.Join(e.home, "worktrees", "*", "*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(e.home, "marks", "*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if !folder {
		if refs := gitIn(t, e.dir, "for-each-ref", "refs/tengen/marks"); refs != "" {
			t.Error("left behind:", refs)
		}
	}
}

// Others have built on it, in the same file or in another one.
func TestRedoBuiltOn(t *testing.T) {
	e := redoable(t, false)
	one := e.begin(ToolArgs{Task: "sed -i \"s/1/$(cat $DATA/v)/\" a.txt; cat $DATA/v > one.txt; cat a.txt | head -1", Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	e.ok("a.txt", "merge", ToolArgs{Helper: one})
	two := e.begin(ToolArgs{Task: "sed -i s/5/five/ a.txt; echo two > two.txt; echo two", Name: "two"})
	e.ok("two", "wait", ToolArgs{})
	e.ok("a.txt", "merge", ToolArgs{Helper: two})
	other := e.all(two)
	if v := e.redoView(one, 0); !v.Merged || len(v.Over) > 0 || fmt.Sprint(v.Others) != "[two]" {
		t.Errorf("%+v", v)
	}
	e.now("new")
	e.mustRedo(one, 0, RedoTo{})
	e.has(e.ws.Path, "a.txt", "1\n2\n3\n4\nfive\n")
	has(t, e.rests(one, "new"), "check whether their work still fits: two")
	e.ok("a.txt", "merge", ToolArgs{Helper: one})
	e.has(e.ws.Path, "a.txt", "new\n2\n3\n4\nfive\n")

	// Now somebody changes the same line.
	three := e.begin(ToolArgs{Task: "sed -i 's/new/new and three/' a.txt; echo three", Name: "three"})
	e.ok("three", "wait", ToolArgs{})
	e.ok("a.txt", "merge", ToolArgs{Helper: three})
	before := gitIn(t, e.ws.Path, "rev-parse", "HEAD")
	if v := e.redoView(one, 0); !v.Merged || fmt.Sprint(v.Over) != "[a.txt]" {
		t.Errorf("%+v", v)
	}
	e.now("newest")
	e.mustRedo(one, 0, RedoTo{})
	if gitIn(t, e.ws.Path, "rev-parse", "HEAD") != before {
		t.Error("the files of the lead have changed")
	}
	has(t, e.rests(one, "new and three"), "stay in your folder", "(a.txt)", "on top of what you have now")
	has(t, read(t, e.data, "sessions/rollout-"+must(e.hub.terminal(one)).SessionID+".jsonl"), "earlier attempt at this")
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.has(e.ws.Path, "one.txt", "newest\n")
	e.has(e.ws.Path, "a.txt", "new and three\n2\n3\n4\nfive\n")
	if e.all(two) != other {
		t.Error("another helper has changed", e.all(two))
	}

	// What was there before comes back, in the files of the lead too.
	e.mustRedo(one, -1, RedoTo{})
	e.has(e.ws.Path, "one.txt", "new\n")
	e.has(e.ws.Path, "a.txt", "new and three\n2\n3\n4\nfive\n")
	has(t, e.ok("brought back", "wait", ToolArgs{}), "one")
}

// A later piece is done again without the ones before it.
func TestRedoLater(t *testing.T) {
	e := redoable(t, false)
	one := e.begin(ToolArgs{Task: "echo first > first.txt; echo first", Name: "one"})
	e.ok("first", "wait", ToolArgs{})
	e.ok("first.txt", "merge", ToolArgs{Helper: one})
	e.ok("goes on", "message", ToolArgs{Helper: one, Message: writes})
	e.ok("old", "wait", ToolArgs{})
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.ok("goes on", "message", ToolArgs{Helper: one, Message: "echo third > third.txt; echo third"})
	e.ok("third", "wait", ToolArgs{})
	var talk []ChatTurn
	e.must("GET", "/api/terminals/"+one+"/result", nil, &talk)
	if len(talk) != 3 || talk[0].Back != "files" || talk[1].Back != "files" || talk[2].Back != "files" {
		t.Errorf("%+v", talk)
	}
	if v := e.redoView(one, 1); v.Turns != 2 || !v.Merged || v.Ask != writes {
		t.Errorf("%+v", v)
	}
	e.now("new")
	e.mustRedo(one, 1, RedoTo{Note: "with care"})
	has(t, e.rests(one, "new"), "do again what it was asked with: "+writes, "Work that it got later is put away as well")
	if got := e.talk(one); got != "echo first > first.txt; echo first -> first\n"+writes+"\n\nNow that you do this again: with care -> new" {
		t.Error(got)
	}
	e.has(e.ws.Path, "first.txt", "first\n")
	if _, err := os.Stat(filepath.Join(e.ws.Path, "one.txt")); err == nil {
		t.Error("the lead still has the earlier file")
	}
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.has(e.ws.Path, "one.txt", "new\n")
	e.now("newer")
	e.mustRedo(one, 1, RedoTo{Note: "and fast"}) // the earlier note is no part of the request
	e.rests(one, "newer")
	if got := e.talk(one); !strings.HasSuffix(got, writes+"\n\nNow that you do this again: and fast -> newer") {
		t.Error(got)
	}

	// All of it from the first task.
	e.mustRedo(one, 0, RedoTo{})
	e.rests(one, "first")
	if got := e.talk(one); got != "echo first > first.txt; echo first -> first" {
		t.Error(got)
	}
	e.mustRedo(one, -1, RedoTo{})
	has(t, e.talk(one), "and fast -> newer")
	e.has(e.ws.Path, "first.txt", "first\n")

	// A fork that fails leaves all as it is.
	e.ok("brought back", "wait", ToolArgs{})
	was, lead := e.all(one), gitIn(t, e.ws.Path, "rev-parse", "HEAD")
	put(t, "", e.data, "nofork")
	if err := e.redo(one, 1, RedoTo{}); err == nil {
		t.Error("went on without a fork")
	}
	if e.all(one) != was || gitIn(t, e.ws.Path, "rev-parse", "HEAD") != lead || e.hub.isActive(one) {
		t.Error("something has changed", e.all(one))
	}
}

func TestRedoAtWork(t *testing.T) {
	e := redoable(t, false)
	one := e.begin(ToolArgs{Task: "sleep 20; " + writes, Name: "one"})
	e.until("work", func(State) bool { return len(must(e.hub.Result(one))) == 1 })
	e.must("POST", "/api/terminals/"+one+"/say", map[string]string{"text": "mind the gap"}, nil)
	e.ok("mind the gap", "wait", ToolArgs{})
	got := make(chan string)
	go func() { s, _ := e.tool("wait", ToolArgs{}); got <- s }()
	time.Sleep(300 * time.Millisecond)
	if v := e.redoView(one, 0); !v.Working {
		t.Errorf("%+v", v)
	}
	first := must(e.hub.Result(one))[0].ID
	e.mustRedo(one, 0, RedoTo{})
	select {
	case s := <-got:
		has(t, s, "do its part again", "Still at work", "!failed", "!No other helper")
	case <-time.After(10 * time.Second):
		t.Fatal("the lead was not told")
	}
	if !e.hub.isActive(one) {
		t.Error("taken for finished")
	}
	e.until("second", func(State) bool {
		x := must(e.hub.Result(one))
		return len(x) == 1 && x[0].ID != first
	})
	has(t, e.hub.pinned(must(e.hub.terminal(one))).SessionID, "new-")
	has(t, read(t, e.data, "sessions/rollout-"+e.hub.pinned(must(e.hub.terminal(one))).SessionID+".jsonl"), "- mind the gap")
	for _, x := range must(e.hub.terminal(e.lead)).Log {
		if x.Kind == "failed" || x.Kind == "done" {
			t.Errorf("%+v", x)
		}
	}
	e.mustRedo(one, -1, RedoTo{}) // which rests then
	if x := must(e.hub.Result(one)); len(x) != 1 || x[0].ID != first {
		t.Errorf("%+v", x)
	}
	if e.hub.isActive(one) || must(e.hub.terminal(one)).Owes {
		t.Error("nobody works on it")
	}
	has(t, e.ok("brought back", "wait", ToolArgs{}), "No other helper is at work", "!failed")
}

// The lead must not write while its files change.
func TestRedoWhileLeadWorks(t *testing.T) {
	e := redoable(t, false)
	os.WriteFile(filepath.Join(e.home, "lead"), []byte("#!/bin/bash\nprintf '\\033]7501;state=working\\033\\\\'\nwhile read -r line; do echo \"$line\" >> \"$DATA/told\"; done\n"), 0o755)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	if err := e.hub.Restart(e.lead, false); err != nil {
		t.Fatal(err)
	}
	e.until("busy", func(s State) bool { return s.Terminals[0].Status.State == "working" })
	if v := e.redoView(one, 0); v.Lead {
		t.Error("nothing of the lead would change")
	}
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	if v := e.redoView(one, 0); !v.Lead {
		t.Errorf("%+v", v)
	}
	if err := e.redo(one, 0, RedoTo{}); err == nil || !strings.Contains(err.Error(), "stop the lead first") {
		t.Error(err)
	}
	e.has(e.ws.Path, "one.txt", "old\n")
	e.now("new")
	e.mustRedo(one, 0, RedoTo{Stop: true})
	e.rests(one, "new")
}

func TestRedoNested(t *testing.T) {
	e := redoable(t, true)
	if err := e.hub.editTerminal(e.lead, func(t *store.Terminal) { t.Levels = 2 }); err != nil {
		t.Fatal(err)
	}
	call := fmt.Sprintf(`call() { curl -s -H 'Authorization: Bearer %s' -d "$2" %s/api/terminals/$TENGEN_TERMINAL_ID/tools/$1; }; `, token, e.url)
	mid := e.begin(ToolArgs{Name: "mid", Task: call + `s=$(call start '{"agent":"codex","name":"deep","task":"cat $DATA/v > deep.txt; echo deep"}'); id=$(echo "$s" | grep -oE 'helper.[0-9a-f]+' | cut -c8-); call wait '{}' >/dev/null; call merge "{\"helper\":\"$id\"}" >/dev/null; cat deep.txt`})
	e.ok("old", "wait", ToolArgs{})
	deep := e.hub.crewOf(mid)[0]
	place := e.copyOf(deep.ID)
	if err := e.redo(deep.ID, 0, RedoTo{}); err == nil || !strings.Contains(err.Error(), "handed over already") {
		t.Error(err)
	}
	if v := e.redoView(mid, 0); fmt.Sprint(v.Crew) != "[deep]" {
		t.Errorf("%+v", v)
	}
	e.now("new")
	e.mustRedo(mid, 0, RedoTo{})
	e.rests(mid, "new")
	now := e.hub.crewOf(mid)
	if len(now) != 1 || now[0].ID == deep.ID {
		t.Fatalf("%+v", now)
	}
	e.has(e.copyOf(mid).Path, "deep.txt", "new\n")
	e.has(place.Path, "deep.txt", "old\n") // until it cannot come back any more
	e.mustRedo(mid, -1, RedoTo{})
	if back := e.hub.crewOf(mid); len(back) != 1 || back[0].ID != deep.ID || e.talk(deep.ID) == "" {
		t.Fatalf("%+v", back)
	}
	e.has(e.copyOf(mid).Path, "deep.txt", "old\n")
	e.mustRedo(mid, 0, RedoTo{})
	e.rests(mid, "new")
	// Those of the lead, of mid, of its helper and of the one that can come back.
	if left, _ := filepath.Glob(filepath.Join(e.home, "worktrees", "*", "*")); len(left) != 4 {
		t.Errorf("copies: %v", left)
	}
	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if left, _ := filepath.Glob(filepath.Join(e.home, "worktrees", "*", "*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestRedoInterrupted(t *testing.T) {
	e := redoable(t, false)
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	was, head, h := e.all(one), gitIn(t, e.ws.Path, "rev-parse", "HEAD"), e.hub
	r, err := h.findRedo(one, RedoTo{})
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]place{}
	for _, w := range []store.Workspace{r.copied, r.home} {
		places[w.ID] = must(h.markPlace(w, "s", time.Minute))
	}
	if err := h.marks.begin(r.copied.ID, going{ID: "s", Before: places}); err != nil {
		t.Fatal(err)
	}
	if err := h.swapFiles(r, RedoTo{}, &shelf{ID: "s"}, r.mark.Places[r.copied.ID]); err != nil || e.all(one) == was {
		t.Fatal(err)
	}
	if gitIn(t, e.ws.Path, "rev-parse", "HEAD") == head {
		t.Fatal("the lead has kept it")
	}
	h.Close()
	e.start()
	if e.hub.marks.mended == nil {
		t.Fatal("nobody saw it")
	}
	<-e.hub.marks.mended
	if e.all(one) != was || gitIn(t, e.ws.Path, "rev-parse", "HEAD") != head || e.copyOf(one).Merged == "" || len(e.copyOf(one).Took) != 1 {
		t.Errorf("%s %+v", e.all(one), e.copyOf(one))
	}
}

func TestRedoRefused(t *testing.T) {
	e := redoable(t, false)
	if _, err := e.hub.CanRedo(e.lead, RedoTo{}); err == nil {
		t.Error("the lead is no helper")
	}
	one := e.begin(ToolArgs{Task: writes, Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	if err := e.redo(one, -1, RedoTo{}); err == nil || !strings.Contains(err.Error(), "nothing to bring back") {
		t.Error(err)
	}
	if err := e.call("POST", "/api/terminals/"+one+"/redo", RedoTo{Turn: "x"}, nil); err == nil {
		t.Error("there is no such request")
	}
	// One from a version that did not note how things were.
	e.hub.marks.edit(e.copyOf(one).ID, func(x *history) { x.Marks = nil })
	if err := e.redo(one, 0, RedoTo{}); err == nil || !strings.Contains(err.Error(), "not known") {
		t.Error(err)
	}
}

// The lead has resolved conflicts itself when it took the files over.
func TestRedoAfterConflict(t *testing.T) {
	e := redoable(t, false)
	one := e.begin(ToolArgs{Task: "sed -i \"s/1/$(cat $DATA/v)/\" a.txt; echo x > one.txt; head -1 a.txt", Name: "one"})
	e.ok("old", "wait", ToolArgs{})
	put(t, "lead\n2\n3\n4\n5\n", e.ws.Path, "a.txt")
	e.ok("changed on both sides: a.txt", "merge", ToolArgs{Helper: one})
	if err := e.redo(one, 0, RedoTo{}); err == nil || !strings.Contains(err.Error(), "conflict markers in a.txt") {
		t.Error(err)
	}
	put(t, "lead and old\n2\n3\n4\n5\n", e.ws.Path, "a.txt")
	v := e.redoView(one, 0)
	if !v.Merged {
		t.Errorf("%+v", v)
	}
	e.now("new")
	e.mustRedo(one, 0, RedoTo{})
	e.rests(one, "")
	a, _ := os.ReadFile(filepath.Join(e.ws.Path, "a.txt"))
	_, err := os.Stat(filepath.Join(e.ws.Path, "one.txt"))
	t.Logf("%+v %q %v", v, a, err)
	if over := len(v.Over) > 0; over && (string(a) != "lead and old\n2\n3\n4\n5\n" || err != nil) || !over && (string(a) != "lead\n2\n3\n4\n5\n" || err == nil) {
		t.Error("neither with nor without the earlier result")
	}
}
