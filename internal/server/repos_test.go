package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tengen/internal/store"
)

// another adds a second repository to the list.
func (e *teamEnv) another(name string) store.Repo {
	e.t.Helper()
	dir := filepath.Join(e.t.TempDir(), name)
	os.MkdirAll(dir, 0o755)
	gitIn(e.t, dir, "init", "-q", "-b", "main")
	gitIn(e.t, dir, "config", "user.name", "T")
	gitIn(e.t, dir, "config", "user.email", "t@example.com")
	put(e.t, "1\n2\n3\n", dir, "b.txt")
	gitIn(e.t, dir, "add", "-A")
	gitIn(e.t, dir, "commit", "-qm", "start")
	return must(e.hub.AddRepo(dir, false))
}

func (e *teamEnv) both(prompt string, more ...string) (store.Workspace, []store.Workspace) {
	e.t.Helper()
	var made []store.Workspace
	e.must("POST", "/api/workspaces", map[string]any{"repoId": e.ws.RepoID, "more": more, "name": "both", "prompt": prompt, "agents": []map[string]any{{"agent": "codex", "count": 1}}}, &made)
	x := must(e.hub.talker(made[0].ID))
	e.until("its answer", func(State) bool { v, _ := e.hub.view(x.ID); return v.Answer != "" })
	return made[0], e.hub.sides(made[0].ID)
}

const inSecond = `for d in "$TENGEN_HOME"/worktrees/second-*/*; do `

func TestSeveralRepositories(t *testing.T) {
	e := team(t, false, false)
	second := e.another("second")
	if err := e.hub.EditRepo(second.ID, RepoEdit{BaseBranch: "main", Setup: `echo "$TENGEN_REPO_PATH" > ready.txt`}); err != nil {
		t.Fatal(err)
	}
	w, sides := e.both("echo here > here.txt; "+inSecond+"echo there > $d/there.txt; cat $d/ready.txt; done", second.ID)
	if len(sides) != 1 || sides[0].RepoID != second.ID || sides[0].With != w.ID || sides[0].TaskID != w.TaskID {
		t.Fatalf("%+v", sides)
	}
	side := sides[0]
	contains(t, "how it was started", e.argv(), "--add-dir="+side.Path)
	contains(t, "what it was told", e.argv(), "second: "+side.Path)
	if read(t, side.Path, "there.txt") != "there\n" || read(t, side.Path, "ready.txt") != second.Path+"\n" {
		t.Error("the other one was not prepared")
	}
	os.Remove(filepath.Join(side.Path, "ready.txt"))

	// If one of them is not ready nothing is applied.
	check := "test -e needed.txt"
	if err := e.hub.EditRepo(second.ID, RepoEdit{BaseBranch: "main", Check: &check}); err != nil {
		t.Fatal(err)
	}
	if got := e.accept(w.ID, false); got.Accepted || got.Check == nil || got.WorkspaceID != side.ID || exists(e.dir, "here.txt") {
		t.Errorf("%+v", got)
	}
	put(t, "x", side.Path, "needed.txt")
	put(t, "mine\n", second.Path, "b.txt")
	if err := e.call("POST", "/api/workspaces/"+w.ID+"/accept", map[string]bool{}, nil); err == nil || !strings.Contains(err.Error(), "uncommitted") || exists(e.dir, "here.txt") {
		t.Error("the user has changes in one of them:", err)
	}
	gitIn(t, second.Path, "checkout", "-q", "b.txt")
	if got := e.accept(w.ID, false); !got.Accepted || !exists(e.dir, "here.txt") || !exists(second.Path, "there.txt") || exists(e.dir, "there.txt") {
		t.Errorf("%+v", got)
	}
	contains(t, "the record of the other one", read(t, e.hub.recordDir(second.ID), "record.md"), "there.txt")

	// And taken back together, but not what was applied later in one of them.
	put(t, "more\n", side.Path, "later.txt")
	e.accept(w.ID, false)
	e.must("POST", "/api/workspaces/"+w.ID+"/undo", nil, nil)
	if exists(second.Path, "later.txt") || !exists(second.Path, "there.txt") || !exists(e.dir, "here.txt") {
		t.Error("took back too much, or too little")
	}
	e.must("POST", "/api/workspaces/"+w.ID+"/undo", nil, nil)
	if exists(second.Path, "there.txt") || exists(e.dir, "here.txt") {
		t.Error("not taken back in both")
	}
	if err := e.call("POST", "/api/workspaces/"+w.ID+"/undo", nil, nil); err == nil {
		t.Error("nothing is left")
	}

	if err := e.call("DELETE", "/api/repos/"+second.ID, nil, nil); err == nil {
		t.Error("removed while it is in use")
	}
	put(t, "x", side.Path, "not saved.txt")
	if err := e.call("DELETE", "/api/workspaces/"+w.ID, nil, nil); err == nil {
		t.Error("threw away work in the other one")
	}
	e.must("DELETE", "/api/workspaces/"+w.ID+"?force=1", nil, nil)
	if exists(side.Path, "") || exists(w.Path, "") || len(e.hub.places(side.ID)) != 0 {
		t.Error("left behind")
	}
}

// A repository can come later. The agent is started again, because it can only
// work in folders that it was started with.
func TestAddedLater(t *testing.T) {
	e := team(t, false, false)
	second, third := e.another("second"), e.another("third")
	w, _ := e.both("echo here > here.txt")
	var side store.Workspace
	e.must("POST", "/api/workspaces/"+w.ID+"/repos", map[string]string{"repoId": second.ID}, &side)
	var again store.Workspace
	if e.must("POST", "/api/workspaces/"+w.ID+"/repos", map[string]string{"repoId": second.ID}, &again); again.ID != side.ID {
		t.Error("it is there twice")
	}
	if err := e.call("POST", "/api/workspaces/"+side.ID+"/repos", map[string]string{"repoId": third.ID}, nil); err == nil {
		t.Error("one of the others has no agent")
	}
	e.must("POST", "/api/workspaces/"+w.ID+"/chat", map[string]string{"text": "and the other", "agent": "codex"}, nil)
	e.until("the new folder", func(State) bool {
		x, _ := e.hub.talker(w.ID)
		return len(x.Dirs) == 1 && strings.Contains(e.argv(), "and the other")
	})
	contains(t, "started again", e.argv(), `writable_roots=["`+side.Path+`"]`, "and the other", "[Tengen] The repositories of this conversation have changed.")
	if n := strings.Count(e.argv(), "second: "+side.Path); n != 1 {
		t.Errorf("told %d times", n)
	}
	// Taken out again, as nothing was done in it.
	e.must("DELETE", "/api/workspaces/"+side.ID, nil, nil)
	if len(e.hub.sides(w.ID)) != 0 || !exists(w.Path, "here.txt") {
		t.Error("not only the other one is gone")
	}
}

func TestTeamInSeveralRepositories(t *testing.T) {
	e := team(t, false, false)
	second := e.another("second")
	side := must(e.hub.AddSide(e.ws.ID, second.ID))
	put(t, "from lead\n", side.Path, "shared.txt")
	e.refused("say with repo", "start", ToolArgs{Agent: "codex", Task: "true"})
	e.refused("not one of the repositories", "start", ToolArgs{Agent: "codex", Task: "true", Repo: "nowhere"})
	name := filepath.Base(e.dir)
	one := e.begin(ToolArgs{Task: "echo a > one.txt", Name: "first", Repo: name})
	two := e.begin(ToolArgs{Task: "cat shared.txt; echo b > two.txt", Name: "second", Repo: "Second"})
	e.ok("did it", "wait", ToolArgs{})
	e.ok("did it", "wait", ToolArgs{})
	e.ok("Now in your folder: one.txt", "merge", ToolArgs{Helper: one})
	e.ok("Now in "+side.Path+": two.txt", "merge", ToolArgs{Helper: two})
	if !exists(e.ws.Path, "one.txt") || !exists(side.Path, "two.txt") || exists(e.ws.Path, "two.txt") {
		t.Error("in the wrong place")
	}
	e.ok("second", "brief", ToolArgs{})
	// More to do, on top of what is there now.
	put(t, "x\n", side.Path, "newer.txt")
	e.ok("goes on", "message", ToolArgs{Helper: two, Message: "more"})
	x := must(e.hub.terminal(two))
	copied, _, _ := e.hub.workspace(x.WorkspaceID)
	if copied.Parent != side.ID || !exists(copied.Path, "newer.txt") {
		t.Errorf("%+v", copied)
	}
	// A note on a line of the other one says where that is.
	e.must("POST", "/api/workspaces/"+side.ID+"/notes", map[string]any{"file": "two.txt", "side": "new", "line": 1, "body": "shorter"}, nil)
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/notes/send", map[string]string{"terminalID": e.lead}, nil)
	e.until("the note", func(State) bool {
		raw, _ := os.ReadFile(filepath.Join(e.data, "told"))
		return strings.Contains(string(raw), filepath.Join(side.Path, "two.txt")+":1")
	})
	if got := e.accept(e.ws.ID, false); !got.Accepted || !exists(e.dir, "one.txt") || !exists(second.Path, "two.txt") {
		t.Errorf("%+v", got)
	}
	if got := gitIn(t, second.Path, "log", "--format=%an %s"); got != "T the task\nT start" {
		t.Error("the history shows how they worked: " + got)
	}
	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if exists(copied.Path, "") {
		t.Error("left behind")
	}
}

func TestPlanInSeveralRepositories(t *testing.T) {
	e := team(t, false, true)
	second := e.another("second")
	must(e.hub.AddSide(e.ws.ID, second.ID))
	e.refused("in which repository", "plan", ToolArgs{Plan: "p", Parts: "One :: codex :: what :: why"})
	e.refused("in which repository", "plan", ToolArgs{Plan: "p", Parts: "One :: codex :: what :: why :: default :: elsewhere"})
	done := make(chan string)
	go func() {
		out, err := e.tool("plan", ToolArgs{Plan: "p", Parts: "One :: codex :: what :: why :: default :: second"})
		done <- out + errText(err)
	}()
	e.until("the plan", func(State) bool { x, _ := e.hub.terminal(e.lead); return x.Proposal != nil })
	if p := must(e.hub.terminal(e.lead)).Proposal.Parts[0]; p.Repo != "second" {
		t.Errorf("%+v", p)
	}
	e.must("POST", "/api/terminals/"+e.lead+"/plan", map[string]any{"approve": true}, nil)
	contains(t, "the reply", <-done, "in second")
	e.ok("of second", "start", ToolArgs{Part: "1", Task: "echo x > x.txt"})
}

func errText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}
