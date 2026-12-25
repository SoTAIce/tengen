package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

func TestSync(t *testing.T) {
	e := setup(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		return gitIn(t, dir, args...)
	}
	up, other := filepath.Join(t.TempDir(), "up.git"), filepath.Join(t.TempDir(), "other")
	git(e.repo, "init", "-q", "--bare", "-b", "main", up)
	var repo store.Repo
	e.must("POST", "/api/repos", map[string]string{"path": e.repo}, &repo)
	path := "/api/repos/" + repo.ID
	look := func() (s Sync) {
		t.Helper()
		e.must("POST", path+"/look", map[string]bool{"ask": true}, &s)
		return
	}
	if s := look(); s.Name != "" || s.Head == "" {
		t.Errorf("only here: %+v", s)
	}
	git(e.repo, "remote", "add", "origin", "https://me:tok3n@github.com/o/r.git")
	git(e.repo, "config", "url."+up+".insteadOf", "https://me:tok3n@github.com/o/r.git")
	s := look()
	if s.Name != "o/r" || s.Page != "https://github.com/o/r" || s.Up != 1 || s.Error != nil || s.At.IsZero() {
		t.Fatalf("%+v %+v", s, s.Error)
	}
	// Only what the user has seen is uploaded.
	if err := e.call("POST", path+"/upload", map[string]any{"head": "123"}, nil); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Error(err)
	}
	head := s.Head
	s = Sync{} // what is left out would stay as it was
	if e.must("POST", path+"/upload", map[string]any{"head": head}, &s); s.Up != 0 || git(up, "rev-parse", "main") != s.Head {
		t.Errorf("%+v", s)
	}

	// Something new there, and work that is not saved.
	git(e.repo, "clone", "-q", up, other)
	os.WriteFile(filepath.Join(other, "new.txt"), []byte("n"), 0o644)
	git(other, "add", "-A")
	git(other, "commit", "-qm", "theirs")
	git(other, "push", "-q", "origin", "main")
	os.WriteFile(filepath.Join(e.repo, "a.txt"), []byte("mine\n"), 0o644)
	if s = look(); s.Down != 1 || s.Downs[0].Subject != "theirs" || s.Unsaved != 1 {
		t.Errorf("%+v", s)
	}
	if e.hub.Snapshot().Sync[repo.ID].Down != 1 {
		t.Error("clients do not see it")
	}
	if err := e.call("POST", path+"/update", nil, nil); err == nil || !strings.Contains(err.Error(), "dirty") || read(t, e.repo, "a.txt") != "mine\n" {
		t.Error(err)
	}
	git(e.repo, "checkout", "-q", "a.txt")
	s = Sync{}
	if e.must("POST", path+"/update", nil, &s); s.Down != 0 || read(t, e.repo, "new.txt") != "n" {
		t.Errorf("%+v", s)
	}

	// A result is applied here, but uploaded only when the user says so.
	var made []store.Workspace
	e.must("POST", "/api/workspaces", map[string]any{"repoId": repo.ID, "name": "w", "agents": []map[string]any{{"agent": "fake", "count": 1}}, "prompt": "x"}, &made)
	e.until("the work", func(State) bool { return exists(made[0].Path, "task.txt") })
	e.must("POST", "/api/workspaces/"+made[0].ID+"/accept", map[string]any{}, nil)
	e.until("what is not uploaded", func(s State) bool { return s.Sync[repo.ID].Up > 0 })
	s = e.hub.Snapshot().Sync[repo.ID]
	w, _, _ := e.hub.workspace(made[0].ID)
	if s.Head != w.Applied[0].After || s.Files != 1 || git(up, "rev-parse", "main") == s.Head {
		t.Errorf("%+v %+v", s, w.Applied)
	}
	if len(s.Of) != 1 || s.Of[0] != made[0].ID {
		t.Errorf("not said whose it is: %v", s.Of)
	}
	// Meanwhile somebody else uploads: not into main then, but to a branch.
	os.WriteFile(filepath.Join(other, "more.txt"), []byte("m"), 0o644)
	git(other, "add", "-A")
	git(other, "commit", "-qm", "faster")
	git(other, "push", "-q", "origin", "main")
	if err := e.call("POST", path+"/upload", map[string]any{"head": s.Head}, nil); err == nil || !strings.Contains(err.Error(), "behind") {
		t.Error(err)
	}
	if s = look(); s.Up == 0 || s.Down != 1 {
		t.Errorf("%+v", s)
	}
	if err := e.call("POST", path+"/upload", map[string]any{"head": s.Head}, nil); err == nil || !strings.Contains(err.Error(), "both") {
		t.Error(err)
	}
	if err := e.call("POST", path+"/update", nil, nil); err == nil || !strings.Contains(err.Error(), "both") {
		t.Error(err)
	}
	head, s = s.Head, Sync{}
	if e.must("POST", path+"/upload", map[string]any{"head": head, "aside": true}, &s); !strings.HasPrefix(s.Aside, "tengen/"+time.Now().Format("0102")+"-") || git(up, "rev-parse", s.Aside) != s.Head {
		t.Errorf("%+v", s)
	}
	// It is not asked all the time, and a plain folder not at all.
	git(e.repo, "config", "--unset", "url."+up+".insteadOf")
	git(e.repo, "remote", "set-url", "origin", "http://127.0.0.1:9/o/r")
	s = Sync{}
	if e.must("POST", path+"/look", map[string]bool{}, &s); s.Error != nil {
		t.Errorf("asked again: %+v", s.Error)
	}
	if s = look(); s.Error == nil || s.Error.Code != "offline" || s.Up == 0 {
		t.Errorf("%+v", s)
	}
	if raw := string(must(encode(e.hub.Snapshot()))); strings.Contains(raw, "tok3n") {
		t.Error("tells the token")
	}
}

func TestOnlyTheUserUploads(t *testing.T) {
	e := team(t, false, false)
	up := filepath.Join(t.TempDir(), "up.git")
	gitIn(t, e.dir, "init", "-q", "--bare", "-b", "main", up)
	gitIn(t, e.dir, "remote", "add", "origin", up)
	gitIn(t, e.dir, "push", "-q", "origin", "main")
	path := "/api/repos/" + e.ws.RepoID
	w := e.alone("git push origin HEAD:main > said.txt 2>&1; git push origin HEAD:other >> said.txt 2>&1; git fetch origin && echo K=1 > .env && git add -f .env && git commit -qm one && git rm -q .env && git commit -qm two && echo x > done.txt")
	contains(t, "what git said", read(t, w.Path, "said.txt"), "only-the-user-uploads-in-tengen")
	if gitIn(t, e.dir, "--git-dir="+up, "branch", "--format=%(refname:short)") != "main" {
		t.Error("an agent has uploaded something")
	}
	// What was committed and taken out again does not get into the history.
	e.accept(w.ID, false)
	if got := gitIn(t, e.dir, "log", "--name-only", "--format=", "origin/main..main"); strings.Contains(got, ".env") || !strings.Contains(got, "done.txt") {
		t.Error(got)
	}
	s := e.until("what is not uploaded", func(s State) bool { return s.Sync[e.ws.RepoID].Up == 1 }).Sync[e.ws.RepoID]

	// It is still known after a restart, without anybody asking.
	e.hub.Close()
	e.start()
	e.until("the same after a restart", func(st State) bool { return st.Sync[e.ws.RepoID].Up == 1 && st.Sync[e.ws.RepoID].Head == s.Head })

	// Taken back after it was uploaded: others still have it.
	e.must("POST", path+"/upload", map[string]any{"head": s.Head}, nil)
	e.must("POST", "/api/workspaces/"+w.ID+"/undo", nil, nil)
	if x, _, _ := e.hub.workspace(w.ID); x.Undone == "" || x.Undone != gitIn(t, e.dir, "rev-parse", "main") {
		t.Errorf("%+v", x)
	}
	e.accept(w.ID, false)
	if x, _, _ := e.hub.workspace(w.ID); x.Undone != "" {
		t.Errorf("%+v", x)
	}
	// This was not uploaded, so that nobody has to hear of it.
	e.must("POST", "/api/workspaces/"+w.ID+"/undo", nil, nil)
	if x, _, _ := e.hub.workspace(w.ID); x.Undone != "" {
		t.Errorf("%+v", x)
	}
}

func TestBranchHasAnotherName(t *testing.T) {
	e := team(t, false, false)
	up := filepath.Join(t.TempDir(), "up.git")
	gitIn(t, e.dir, "init", "-q", "--bare", "-b", "main", up)
	gitIn(t, e.dir, "remote", "add", "origin", up)
	gitIn(t, e.dir, "push", "-q", "-u", "origin", "main")
	path := "/api/repos/" + e.ws.RepoID
	w := e.alone("echo x > done.txt")
	gitIn(t, up, "branch", "-m", "main", "trunk")
	gitIn(t, up, "symbolic-ref", "HEAD", "refs/heads/trunk")
	e.accept(w.ID, false)
	head := gitIn(t, e.dir, "rev-parse", "main")
	if err := e.call("POST", path+"/upload", map[string]any{"head": head}, nil); err == nil || !strings.Contains(err.Error(), "gone trunk") {
		t.Error(err)
	}
	if got := gitIn(t, up, "branch", "--format=%(refname:short)"); got != "trunk" {
		t.Error("made the old one again:", got)
	}
	var s Sync
	if e.must("POST", path+"/follow", map[string]string{"to": "trunk"}, &s); s.Error != nil || s.Branch != "trunk" || s.Here != "main" || s.Up != 1 {
		t.Errorf("%+v %+v", s, s.Error)
	}
	// And here.
	gitIn(t, e.dir, "branch", "-m", "main", "trunk")
	if err := e.call("POST", path+"/look", map[string]bool{"ask": true}, nil); err == nil || !strings.Contains(err.Error(), "nobase trunk") {
		t.Error(err)
	}
	if s := e.hub.Snapshot().Sync[e.ws.RepoID]; s.Error == nil || s.Error.Code != "nobase" {
		t.Errorf("clients do not see it: %+v", s)
	}
	s = Sync{}
	if e.must("POST", path+"/follow", map[string]string{"to": "trunk"}, &s); s.Error != nil || s.Branch != "trunk" || s.Here != "" || s.Up != 1 {
		t.Errorf("%+v %+v", s, s.Error)
	}
	w2 := e.alone("echo y > more.txt")
	if e.accept(w2.ID, false); !exists(e.dir, "more.txt") {
		t.Error("not applied")
	}
}

func TestRemovedAndAddedAgain(t *testing.T) {
	e := setup(t)
	for _, folder := range []bool{false, true} {
		dir := e.repo
		if folder {
			dir = t.TempDir()
			put(t, "1", dir, "a.txt")
		}
		repo := must(e.hub.AddRepo(dir, false))
		check := "true"
		if err := e.hub.EditRepo(repo.ID, RepoEdit{BaseBranch: repo.BaseBranch, Check: &check}); err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(e.hub.recordDir(repo.ID), 0o755)
		put(t, "- what was done", e.hub.recordDir(repo.ID), "record.md")
		if err := e.hub.RemoveRepo(repo.ID); err != nil || len(e.hub.Snapshot().Repos) != 0 {
			t.Fatal(err)
		}
		again := must(e.hub.AddRepo(dir, false))
		if again.ID != repo.ID || again.Check != "true" || read(t, e.hub.recordDir(again.ID), "record.md") != "- what was done" {
			t.Errorf("%+v", again)
		}
		if err := e.hub.RemoveRepo(repo.ID); err != nil {
			t.Fatal(err)
		}
	}
	empty := t.TempDir()
	gitIn(t, empty, "init", "-q", "-b", "main")
	if _, err := e.hub.AddRepo(empty, false); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Error(err)
	}
	if repo, err := e.hub.AddRepo(empty, true); err != nil || repo.BaseBranch != "main" {
		t.Error(repo, err)
	}
}
