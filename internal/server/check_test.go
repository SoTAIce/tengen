package server

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/status"
	"tengen/internal/store"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

func exists(elem ...string) bool { _, err := os.Stat(filepath.Join(elem...)); return err == nil }

func put(t *testing.T, text string, elem ...string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(elem...), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// alone starts a conversation with one agent and waits for its answer.
func (e *teamEnv) alone(prompt string) store.Workspace {
	e.t.Helper()
	made := must(e.hub.CreateTask(NewTask{RepoID: e.ws.RepoID, Name: prompt, Prompt: prompt, Agents: []AgentCount{{Agent: "codex", Count: 1}}}))
	x := must(e.hub.talker(made[0].ID))
	e.until("its answer", func(State) bool { v, _ := e.hub.view(x.ID); return v.Answer != "" })
	return made[0]
}

func (e *teamEnv) set(edit RepoEdit) {
	e.t.Helper()
	edit.BaseBranch = must(e.hub.repo(e.ws.RepoID)).BaseBranch
	if err := e.hub.EditRepo(e.ws.RepoID, edit); err != nil {
		e.t.Fatal(err)
	}
}

func (e *teamEnv) accept(id string, anyway bool) (out AcceptResult) {
	e.t.Helper()
	e.must("POST", "/api/workspaces/"+id+"/accept", map[string]bool{"anyway": anyway}, &out)
	return
}

func TestCheckBeforeAccept(t *testing.T) {
	for _, folder := range []bool{true, false} {
		t.Run(fmt.Sprintf("folder=%v", folder), func(t *testing.T) { testCheck(t, folder) })
	}
}

func testCheck(t *testing.T, folder bool) {
	e := team(t, folder, false)
	runs := filepath.Join(t.TempDir(), "runs")
	command := "echo x >> " + runs + `; [ -z "$CI" ] || printf '\033[31mlooking\033[0m\n'; ! grep -rq BAD . --include='*.txt'`
	times := func() int { raw, _ := os.ReadFile(runs); return strings.Count(string(raw), "x") }
	e.set(RepoEdit{Check: &command})
	put(t, "BAD", e.ws.Path, "b.txt")
	got := e.accept(e.ws.ID, false)
	if got.Accepted || got.Check == nil || got.Check.OK || got.Check.Code != 1 || got.Check.Output != "looking" || exists(e.dir, "b.txt") {
		t.Errorf("%+v %+v", got, got.Check)
	}
	if e.accept(e.ws.ID, false); times() != 1 {
		t.Error("nothing has changed, but it ran again:", times())
	}
	put(t, "good", e.ws.Path, "b.txt")
	if got = e.accept(e.ws.ID, false); !got.Accepted || !got.Check.OK || times() != 2 || read(t, e.dir, "b.txt") != "good" {
		t.Errorf("%+v %+v %d", got, got.Check, times())
	}
	contains(t, "the record", must(e.hub.Record(e.ws.RepoID)).Text, "- Check: `echo x", "passed")

	// Each of two results is fine, but not both of them together.
	both := "[ ! -e one.txt ] || [ ! -e two.txt ]"
	e.set(RepoEdit{Check: &both})
	one, two := e.alone("echo 1 > one.txt"), e.alone("echo 2 > two.txt")
	if got = e.accept(one.ID, false); !got.Accepted {
		t.Errorf("%+v", got.Check)
	}
	if got = e.accept(two.ID, false); got.Accepted || exists(e.dir, "two.txt") {
		t.Error("checked without what has come in since")
	}
	if got = e.accept(two.ID, true); !got.Accepted || !exists(e.dir, "two.txt") {
		t.Error("the user cannot insist")
	}
	contains(t, "the record", must(e.hub.Record(e.ws.RepoID)).Text, "failed, applied anyway")
}

func TestCheckTakesTooLong(t *testing.T) {
	defer func(d time.Duration) { checkLimit = d }(checkLimit)
	checkLimit = 300 * time.Millisecond
	e := team(t, true, false)
	nap := fmt.Sprintf("sleep 47.%d", os.Getpid())
	command := "echo begun; " + nap + " & " + nap
	e.set(RepoEdit{Check: &command})
	put(t, "x", e.ws.Path, "b.txt")
	begun := time.Now()
	got := e.accept(e.ws.ID, false)
	if got.Accepted || got.Check.OK || got.Check.Code != -1 || !strings.Contains(got.Check.Output, "begun") || !strings.Contains(got.Check.Output, "Stopped after") || time.Since(begun) > 4*time.Second {
		t.Errorf("%+v %s", got.Check, time.Since(begun))
	}
	if out, _ := exec.Command("pgrep", "-f", nap).Output(); len(out) > 0 {
		t.Errorf("left running: %s", out)
	}
	// A server that it leaves behind does not keep it from ending.
	command = nap + " & echo fine"
	e.set(RepoEdit{Check: &command})
	checkLimit = 20 * time.Second
	if got = e.accept(e.ws.ID, false); !got.Accepted {
		t.Errorf("%+v", got.Check)
	}
}

// The agent is told once that the check fails, and the user sees one turn.
func TestCheckWhenDone(t *testing.T) {
	e := team(t, true, false)
	command := "echo why; [ ! -e bad.txt ]"
	e.set(RepoEdit{Check: &command})
	w := e.alone("echo x > bad.txt")
	x := must(e.hub.talker(w.ID))
	log := func() (out string) {
		for _, l := range must(e.hub.terminal(x.ID)).Log {
			out += l.Kind + " "
		}
		return
	}
	e.until("the check", func(State) bool { return log() == "check " })
	go e.hub.checkEnd(x.ID) // it stops again
	e.until("the end", func(State) bool { v, _ := e.hub.view(x.ID); return v.Unread })
	if now, _, _ := e.hub.workspace(w.ID); now.Check == nil || now.Check.OK || log() != "check " {
		t.Errorf("%+v %q", now.Check, log())
	}
	contains(t, "its command line", e.argv(), "The check is `echo why; [ ! -e bad.txt ]`: run it yourself")
	ok := e.alone("echo x > good.txt")
	e.until("the end", func(State) bool { v, _ := e.hub.view(must(e.hub.talker(ok.ID)).ID); return v.Unread })
	if now, _, _ := e.hub.workspace(ok.ID); now.Check == nil || !now.Check.OK {
		t.Errorf("%+v", now.Check)
	}
	// Who has changed nothing is not checked.
	idle := e.alone("echo hello")
	e.until("the end", func(State) bool { v, _ := e.hub.view(must(e.hub.talker(idle.ID)).ID); return v.Unread })
	if now, _, _ := e.hub.workspace(idle.ID); now.Check != nil {
		t.Errorf("%+v", now.Check)
	}
}

func TestUndo(t *testing.T) {
	for _, folder := range []bool{true, false} {
		t.Run(fmt.Sprintf("folder=%v", folder), func(t *testing.T) { testUndo(t, folder) })
	}
}

func testUndo(t *testing.T, folder bool) {
	e := team(t, folder, false)
	undo := func(id string) error { return e.call("POST", "/api/workspaces/"+id+"/undo", nil, nil) }
	if undo(e.ws.ID) == nil {
		t.Error("nothing was applied yet")
	}
	// A team, whose work arrives as one commit.
	h := e.begin(ToolArgs{Task: "echo new > new.txt; echo 1 > a.txt", Name: "n"})
	e.ok("did it", "wait", ToolArgs{})
	e.ok("new.txt", "merge", ToolArgs{Helper: h})
	e.accept(e.ws.ID, false)
	// Something else comes later, and has to stay.
	other := e.alone("echo other > other.txt")
	e.accept(other.ID, false)
	if folder { // also what the user does
		put(t, "mine", e.dir, "mine.txt")
	}
	if err := undo(e.ws.ID); err != nil {
		t.Fatal(err)
	}
	if exists(e.dir, "new.txt") || read(t, e.dir, "a.txt") != "1\n2\n3\n4\n5\n" || !exists(e.dir, "other.txt") || folder && !exists(e.dir, "mine.txt") {
		t.Error("not as it was before", gitOr(e, folder))
	}
	w, _, _ := e.hub.workspace(e.ws.ID)
	if w.Accepted || len(w.Applied) != 0 || w.AcceptedAt != nil {
		t.Errorf("%+v", w)
	}
	record := must(e.hub.Record(e.ws.RepoID)).Text
	contains(t, "the record", record, "Taken back on", "other.txt")
	if strings.Index(record, "Taken back") > strings.Index(record, "other.txt") {
		t.Error("the wrong entry:", record)
	}
	// Its files are there to be put right and applied again.
	var d struct{ Files []struct{ Path string } }
	e.must("GET", "/api/workspaces/"+e.ws.ID+"/diff", nil, &d)
	if fmt.Sprint(d.Files) != "[{a.txt} {new.txt}]" {
		t.Error(d.Files)
	}
	put(t, "better\n", e.ws.Path, "new.txt")
	if got := e.accept(e.ws.ID, false); !got.Accepted || read(t, e.dir, "new.txt") != "better\n" || read(t, e.dir, "a.txt") != "1\n" || !exists(e.dir, "other.txt") {
		t.Error("cannot be applied again")
	}
	// One agent, twice.
	if err := undo(other.ID); err != nil || exists(e.dir, "other.txt") || !exists(e.dir, "new.txt") {
		t.Error(err)
	}
	if e.accept(other.ID, false); read(t, e.dir, "other.txt") != "other\n" {
		t.Error("not there again")
	}
	// Somebody has worked on it since then.
	next := e.alone("echo changed > other.txt")
	e.accept(next.ID, false)
	if err := undo(other.ID); err == nil || !strings.Contains(err.Error(), "changed since then: other.txt") || read(t, e.dir, "other.txt") != "changed\n" {
		t.Error(err)
	}
	if err := undo(next.ID); err != nil || read(t, e.dir, "other.txt") != "other\n" {
		t.Error(err)
	}
	if !folder {
		if s := gitIn(t, e.dir, "status", "--porcelain"); s != "" {
			t.Error(s)
		}
		if s := gitIn(t, e.dir, "log", "--format=%an %s"); strings.Contains(s, "Tengen") || !strings.HasPrefix(s, "T Undo: echo changed") {
			t.Error(s)
		}
		if s := gitIn(t, e.dir, "worktree", "list"); strings.Contains(s, "undo") {
			t.Error(s)
		}
	}
}

func gitOr(e *teamEnv, folder bool) string {
	out, _ := exec.Command("ls", e.dir).Output()
	return string(out)
}

// Others do not see how a team has passed its work around.
func TestPushOfTeam(t *testing.T) {
	e := team(t, false, false)
	bare := filepath.Join(t.TempDir(), "o.git")
	gitIn(t, e.dir, "init", "-q", "--bare", bare)
	gitIn(t, e.dir, "remote", "add", "origin", bare)
	seen := func() string { return gitIn(t, e.dir, "--git-dir="+bare, "log", e.ws.Branch, "--format=%an %s") }
	push := func() error { return e.call("POST", "/api/workspaces/"+e.ws.ID+"/push", nil, nil) }
	work := func(n int) {
		h := e.begin(ToolArgs{Task: fmt.Sprintf("echo %d > f%d.txt", n, n)})
		e.ok("did it", "wait", ToolArgs{})
		e.ok("Now in your folder", "merge", ToolArgs{Helper: h})
	}
	work(1)
	work(2)
	if err := push(); err != nil || seen() != "T the task\nT five\nT init" {
		t.Error(err, seen())
	}
	if err := push(); err != nil || strings.Count(seen(), "\n") != 2 {
		t.Error("nothing new:", err, seen())
	}
	work(3)
	if err := push(); err != nil || seen() != "T the task\nT the task\nT five\nT init" {
		t.Error(err, seen())
	}
	// Something came into main, and then the result was applied.
	other := e.alone("echo other > other.txt")
	e.accept(other.ID, false)
	if got := e.accept(e.ws.ID, false); !got.Accepted {
		t.Error(got)
	}
	if err := push(); err != nil || strings.Contains(seen(), "Tengen") || !strings.Contains(gitIn(t, e.dir, "--git-dir="+bare, "ls-tree", "--name-only", e.ws.Branch), "other.txt") {
		t.Error(err, seen())
	}
	work(4)
	if err := push(); err != nil || strings.Contains(seen(), "Tengen") || !strings.Contains(gitIn(t, e.dir, "--git-dir="+bare, "ls-tree", "--name-only", e.ws.Branch), "f4.txt") {
		t.Error(err, seen())
	}
	if got := e.accept(e.ws.ID, false); !got.Accepted || !exists(e.dir, "f4.txt") || strings.Contains(gitIn(t, e.dir, "log", "--format=%an"), "Tengen") {
		t.Error(got, gitIn(t, e.dir, "log", "--format=%an %s"))
	}
}

func TestSetupRunsAgain(t *testing.T) {
	e := setup(t)
	repo := must(e.hub.AddRepo(e.repo))
	if err := e.hub.EditRepo(repo.ID, RepoEdit{BaseBranch: "main", Setup: "exit 3"}); err != nil {
		t.Fatal(err)
	}
	made := must(e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: "p", Agents: []AgentCount{{Agent: "fake", Count: 1}}}))
	st := e.until("exit", func(s State) bool { return len(s.Terminals) == 1 && s.Terminals[0].ExitCode != nil })
	e.hub.EditRepo(repo.ID, RepoEdit{BaseBranch: "main", Setup: "echo x >> prepared.txt"})
	if err := e.hub.Restart(st.Terminals[0].ID, false); err != nil {
		t.Fatal(err)
	}
	e.until("done", func(s State) bool { return s.Terminals[0].Status.State == status.Done })
	if read(t, made[0].Path, "prepared.txt") != "x\n" {
		t.Error("the agent began without its setup")
	}
	if err := e.hub.Restart(st.Terminals[0].ID, true); err != nil || read(t, made[0].Path, "prepared.txt") != "x\n" {
		t.Error("prepared again for a conversation that goes on", err)
	}
}

func TestLeftOverOfHelpers(t *testing.T) {
	e := team(t, true, false)
	h := e.begin(ToolArgs{Task: "echo precious > p.txt", Name: "a part"})
	e.ok("did it", "wait", ToolArgs{})
	remove := func(force string) error { return e.call("DELETE", "/api/workspaces/"+e.ws.ID+force, nil, nil) }
	if err := remove(""); err == nil || !strings.Contains(err.Error(), "not taken over: a part (p.txt)") {
		t.Error(err)
	}
	if _, err := e.hub.terminal(h); err != nil {
		t.Error("gone already")
	}
	if err := remove("?force=1"); err != nil {
		t.Error(err)
	}
}

// A task that was stopped stays so, until the user says something.
func TestStopTask(t *testing.T) {
	e := team(t, true, false)
	stuck := "#!/bin/bash\nstty -icanon -echo min 1\nprintf '\\033]7501;state=working\\033\\\\'\nwhile read -r -n1 -d '' c; do [ \"$c\" = $'\\033' ] && printf '\\033]7501;state=idle\\033\\\\'; done\n"
	os.WriteFile(filepath.Join(e.home, "helper"), []byte(stuck), 0o755)
	defer func(d time.Duration) { answerGrace = d }(answerGrace)
	answerGrace = 300 * time.Millisecond
	h := e.begin(ToolArgs{Task: "long", Name: "x"})
	e.until("work", func(s State) bool { return s.Terminals[1].Status.State == status.Working })
	os.Remove(filepath.Join(e.data, "told"))
	e.must("POST", "/api/tasks/"+e.ws.TaskID+"/stop", nil, nil)
	if e.call("POST", "/api/tasks/nobody/stop", nil, nil) == nil {
		t.Error("stopped what is not there")
	}
	e.until("the end of the helper", func(State) bool { return !e.hub.isActive(h) })
	time.Sleep(6 * wakeAfter)
	told := func() string { raw, _ := os.ReadFile(filepath.Join(e.data, "told")); return string(raw) }
	if told() != "" {
		t.Error("goes on by itself:", told())
	}
	x := must(e.hub.terminal(e.lead))
	if last := x.Log[len(x.Log)-1]; last.Kind != "failed" || last.Text != stoppedByUser || len(x.News) != 1 || !strings.Contains(x.News[0], "The user has stopped helper "+h) {
		t.Errorf("%+v", x)
	}
	e.must("POST", "/api/terminals/"+e.lead+"/send", map[string]string{"text": "hm"}, nil)
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "go on", Model: "opus"}); err != nil {
		t.Fatal(err)
	}
	e.until("the news", func(State) bool { return strings.Contains(told(), "news from your helpers") })
}

func TestAsksFirst(t *testing.T) {
	list := "agent.mjs setup\n\n  Git  Push \nnode collector/agent.mjs watch"
	for command, want := range map[string]bool{
		"node agent.mjs setup": true, `cd x && node "agent.mjs"   setup --all`: true, "git push origin main": true, "GIT PUSH": true, "node collector/agent.mjs watch": true,
		"node agent.mjs doctor": false, "git pull": false, "": false, "setup": false,
	} {
		if got := asksFirst(list, command); got != want {
			t.Errorf("%q: %v", command, got)
		}
	}
	if asksFirst("", "anything") || asksFirst("\n \n", "anything") {
		t.Error("no list")
	}
}

func TestGuessCheck(t *testing.T) {
	for want, files := range map[string]map[string]string{
		"":                              {"a.txt": ""},
		"npm test":                      {"package.json": `{"scripts":{"test":"vitest run"}}`, "test/a.test.mjs": ""},
		"node --test":                   {"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`, "test/a.test.mjs": ""},
		"go vet ./... && go test ./...": {"go.mod": ""},
		"python -m pytest":              {"tests/test_a.py": ""},
	} {
		dir := t.TempDir()
		for name, text := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
			put(t, text, dir, name)
		}
		if got := guessCheck(dir); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
