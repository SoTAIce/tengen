package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tengen/internal/store"
)

// farAway makes places on GitHub that are folders in truth.
func farAway(t *testing.T, e *env) (conf string, put func(name string, files ...string) string) {
	conf = filepath.Join(t.TempDir(), "gitconfig")
	os.WriteFile(conf, []byte("[user]\n\tname = T\n\temail = t@example.com\n"), 0o600)
	t.Setenv("GIT_CONFIG_GLOBAL", conf)
	t.Setenv("GIT_ASKPASS", "")
	return conf, func(name string, files ...string) string {
		up := filepath.Join(t.TempDir(), "up.git")
		gitIn(t, e.repo, "init", "-q", "--bare", "-b", "main", up)
		gitIn(t, e.repo, "config", "--file", conf, "url."+up+".insteadOf", "https://github.com/"+name+".git")
		if len(files) > 0 {
			dir := t.TempDir()
			gitIn(t, dir, "init", "-q", "-b", "main")
			for _, f := range files {
				os.WriteFile(filepath.Join(dir, f), []byte(f), 0o644)
			}
			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-qm", "first")
			gitIn(t, dir, "push", "-q", up, "main")
		}
		return up
	}
}

// ended waits for a download.
func (e *env) ended(id string) (out Download) {
	e.t.Helper()
	e.until("a download", func(State) bool {
		for _, d := range e.hub.Snapshot().Downloads {
			if d.ID == id && (d.Error != nil || d.RepoID != "") {
				out = d
				return true
			}
		}
		return false
	})
	return
}

// Unless the user says otherwise, downloads go where the folders of the user are.
func TestDownloadNextToOthers(t *testing.T) {
	me := must(filepath.EvalSymlinks(t.TempDir()))
	t.Setenv("HOME", me)
	t.Setenv("USERPROFILE", me)
	usual := filepath.Join(me, "Tengen")
	e := setup(t)
	_, put := farAway(t, e)
	put("octo/app", "a.txt")
	place := func(want string) {
		t.Helper()
		if got := e.hub.Snapshot().DownloadTo; got != want {
			t.Errorf("%s, not %s", got, want)
		}
	}
	place(usual)
	add := func(at ...string) (r store.Repo) {
		t.Helper()
		dir := filepath.Join(at...)
		os.MkdirAll(dir, 0o755)
		e.must("POST", "/api/repos", map[string]string{"path": dir}, &r)
		return
	}
	code := must(filepath.EvalSymlinks(t.TempDir()))
	add(code, "mine")
	place(code)
	add(e.repo, "inside") // of a repository, where nothing else belongs
	place(code)
	var got Got
	e.must("POST", "/api/clone", Get{From: "octo/app"}, &got)
	d := e.ended(got.Download.ID)
	if d.Error != nil || d.Path != filepath.Join(code, "app") {
		t.Fatalf("%+v", d)
	}
	other := must(filepath.EvalSymlinks(t.TempDir()))
	e.must("PUT", "/api/downloads", map[string]string{"dir": other}, nil)
	place(other)
	e.must("PUT", "/api/downloads", map[string]string{"dir": ""}, nil)
	place(code)
	// Older versions did not write down what they have downloaded.
	old := filepath.Join(usual, "old")
	os.MkdirAll(old, 0o755)
	gitIn(t, old, "init", "-q", "-b", "main")
	gitIn(t, old, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "first")
	r := add(old)
	if err := e.hub.knowGot(); err != nil {
		t.Error(err)
	}
	for _, x := range e.hub.allRepos() {
		if x.Got != (x.ID == r.ID || x.ID == d.RepoID) {
			t.Errorf("%+v", x)
		}
	}
	place(code)
}

func TestDownload(t *testing.T) {
	e := setup(t)
	_, put := farAway(t, e)
	put("octo/app", "a.txt")
	put("octo/empty")
	put("octo/side", "s.txt")
	dir := filepath.Join(t.TempDir(), "放这里")
	e.must("PUT", "/api/downloads", map[string]string{"dir": dir}, nil)
	dir, _ = filepath.EvalSymlinks(dir)
	if got := e.hub.Snapshot().DownloadTo; got != dir {
		t.Error(got)
	}
	for _, bad := range []string{"some", e.home, filepath.Join(e.home, "x"), e.repo} {
		if err := e.call("PUT", "/api/downloads", map[string]string{"dir": bad}, nil); err == nil {
			t.Error(bad)
		}
	}

	var got Got
	if err := e.call("POST", "/api/clone", Get{From: "file:///etc"}, nil); err == nil || !strings.Contains(err.Error(), "address") {
		t.Error(err)
	}
	e.must("POST", "/api/clone", Get{From: "https://github.com/octo/app/tree/main"}, &got)
	if got.Download == nil || got.Download.Name != "octo/app" {
		t.Fatalf("%+v", got)
	}
	d := e.ended(got.Download.ID)
	if d.Error != nil || d.Path != filepath.Join(dir, "app") || !exists(dir, "app", "a.txt") {
		t.Fatalf("%+v %+v", d, d.Error)
	}
	e.until("its name", func(State) bool { return e.hub.Snapshot().Sync[d.RepoID].Name == "octo/app" })
	e.must("DELETE", "/api/clone/"+d.ID, nil, nil)
	if n := len(e.hub.Snapshot().Downloads); n != 0 {
		t.Error(n)
	}

	// It is there now, in the list or only in its folder, whatever it is called.
	again := func(from string) (g Got) {
		t.Helper()
		e.must("POST", "/api/clone", Get{From: from}, &g)
		return
	}
	if g := again("git@github.com:Octo/app.git"); g.Repo == nil || g.Repo.ID != d.RepoID {
		t.Errorf("%+v", g)
	}
	e.must("DELETE", "/api/repos/"+d.RepoID, nil, nil)
	os.Rename(filepath.Join(dir, "app"), filepath.Join(dir, "other name"))
	if g := again("octo/app"); g.Repo == nil || g.Repo.Path != filepath.Join(dir, "other name") {
		t.Errorf("%+v", g)
	}

	// Nothing in it: the user decides.
	d = e.ended(again("octo/empty").Download.ID)
	if d.Error == nil || d.Error.Code != "empty" || d.Path == "" || d.RepoID != "" {
		t.Fatalf("%+v", d)
	}
	var repo store.Repo
	e.must("POST", "/api/repos", map[string]any{"path": d.Path, "begin": true}, &repo)
	if repo.BaseBranch != "main" {
		t.Errorf("%+v", repo)
	}

	// For a conversation that is there already.
	e.must("POST", "/api/repos", map[string]string{"path": e.repo}, &repo)
	var made []store.Workspace
	e.must("POST", "/api/workspaces", map[string]any{"repoId": repo.ID, "prompt": "x", "agents": []map[string]any{{"agent": "fake", "count": 1}}}, &made)
	g, w := Got{}, made[0].ID
	e.must("POST", "/api/clone", Get{From: "octo/side", For: w}, &g)
	if d = e.ended(g.Download.ID); d.Error != nil {
		t.Fatal(d.Error)
	}
	if p := e.hub.places(w); len(p) != 2 || p[1].RepoID != d.RepoID || !exists(p[1].Path, "s.txt") {
		t.Errorf("%+v", p)
	}
	if err := e.call("POST", "/api/clone", Get{From: "octo/side", For: "none"}, nil); err == nil {
		t.Error("for nobody")
	}
}

func TestDownloadIsCancelled(t *testing.T) {
	e := setup(t)
	farAway(t, e)
	asked := make(chan bool, 9)
	web := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked <- true; <-r.Context().Done() }))
	defer web.Close()
	dir := t.TempDir()
	e.must("PUT", "/api/downloads", map[string]string{"dir": dir}, nil)
	var one, two Got
	from := strings.Replace(web.URL, "://", "://me:s3cret@", 1) + "/octo/slow.git"
	e.must("POST", "/api/clone", Get{From: from}, &one)
	e.must("POST", "/api/clone", Get{From: web.URL + "/octo/slow"}, &two)
	if one.Download.ID != two.Download.ID || strings.Contains(one.Download.From, "s3cret") {
		t.Errorf("%+v %+v", one.Download, two.Download)
	}
	<-asked
	e.must("DELETE", "/api/clone/"+one.Download.ID, nil, nil)
	e.until("the end", func(State) bool { return len(e.hub.Snapshot().Downloads) == 0 })
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error(left)
	}
	// The end of the program is the end of a download.
	e.must("POST", "/api/clone", Get{From: from}, &one)
	<-asked
	e.hub.Close()
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error(left)
	}
}

func TestGitHubAccount(t *testing.T) {
	good, asked := "s3cret", 0
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Header.Get("Authorization") != "Bearer "+good {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/user" {
			w.Write([]byte(`{"login":"octo"}`))
			return
		}
		var out []map[string]any
		n := 100
		if r.URL.Query().Get("page") != "1" {
			n = 3
		}
		for i := range n {
			out = append(out, map[string]any{"full_name": fmt.Sprintf("octo/r%s-%d", r.URL.Query().Get("page"), i), "private": i == 0, "pushed_at": "2026-12-01T00:00:00Z", "description": nil})
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer web.Close()
	t.Setenv("TENGEN_GITHUB_API", web.URL)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	e := setup(t)
	conf, _ := farAway(t, e)
	dir := t.TempDir()
	helper, kept, log := filepath.Join(dir, "helper"), filepath.Join(dir, "kept"), filepath.Join(dir, "log")
	// Like the manager of Git: a window only if it may, and what was approved stays.
	os.WriteFile(helper, []byte(`#!/bin/sh
in=$(cat); echo "$1" >> `+log+`
case $1 in
get) if [ -e `+kept+` ]; then cat `+kept+`; elif [ "$GCM_INTERACTIVE" != never ] && [ -e `+dir+`/new ]; then echo window >> `+log+`; echo username=octo; echo password=$(cat `+dir+`/new); fi;;
store) echo "$in" | grep = > `+kept+`;;
erase) rm -f `+kept+`;;
esac
exit 0
`), 0o755)

	var g GitHub
	e.must("GET", "/api/github", nil, &g)
	if g.On || asked != 0 || exists(log) {
		t.Errorf("asked before the user has said so: %+v", g)
	}
	if err := e.call("POST", "/api/github", map[string]bool{}, nil); err == nil || !strings.Contains(err.Error(), "nologin") {
		t.Error(err)
	}
	gitIn(t, e.repo, "config", "--file", conf, "credential.helper", helper)
	if err := e.call("POST", "/api/github", map[string]bool{}, nil); err == nil || !strings.Contains(err.Error(), "login") { // the window was closed
		t.Error(err)
	}
	os.WriteFile(filepath.Join(dir, "new"), []byte(good), 0o600)
	e.must("POST", "/api/github", map[string]bool{}, &g)
	if !g.On || g.Login != "octo" || len(g.Repos) != 103 || g.Repos[0].Name != "octo/r1-0" || !g.Repos[0].Private || g.More {
		t.Errorf("%+v", g)
	}
	if e.hub.Snapshot().GitHub != "octo" {
		t.Error("clients do not see it")
	}
	before := asked
	gitIn(t, e.repo, "remote", "add", "origin", "https://github.com/octo/r1-5.git")
	var repo store.Repo
	e.must("POST", "/api/repos", map[string]string{"path": e.repo}, &repo)
	if e.must("GET", "/api/github", nil, &g); asked != before || g.Repos[5].RepoID != repo.ID {
		t.Error("asked again, or does not know what is here", g.Repos[5])
	}
	e.must("GET", "/api/github?fresh", nil, &g)
	if asked == before || g.Error != nil {
		t.Error("did not ask again")
	}

	// The sign-in is nowhere in what Tengen keeps or shows.
	raw, _ := json.Marshal(e.hub.Snapshot())
	files, _ := filepath.Glob(filepath.Join(e.home, "*.json"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		raw = append(raw, b...)
	}
	if strings.Contains(string(raw), good) {
		t.Error("it shows the sign-in")
	}

	// It does not work any more: the list stays, and only the user can bring up
	// a window.
	os.Remove(log)
	good = "better"
	g = GitHub{}
	e.must("GET", "/api/github?fresh", nil, &g)
	if s, _ := os.ReadFile(log); !g.On || g.Error == nil || g.Error.Code != "login" || len(g.Repos) != 103 || strings.Contains(string(s), "window") {
		t.Errorf("%+v %+v %s", g.Error, len(g.Repos), s)
	}
	os.WriteFile(filepath.Join(dir, "new"), []byte(good), 0o600)
	g = GitHub{}
	if e.must("POST", "/api/github", map[string]bool{}, &g); g.Error != nil || !g.On {
		t.Errorf("%+v", g)
	}
	os.Remove(log)
	e.must("POST", "/api/github", map[string]bool{"other": true}, &g)
	if s, _ := os.ReadFile(log); string(s) != "get\nerase\nget\nwindow\nstore\n" {
		t.Errorf("%s", s)
	}

	e.must("DELETE", "/api/github", nil, nil)
	g = GitHub{}
	if e.must("GET", "/api/github", nil, &g); g.On || len(g.Repos) != 0 || !exists(kept) {
		t.Errorf("%+v", g)
	}
}
