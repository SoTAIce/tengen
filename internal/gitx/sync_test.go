package gitx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type pair struct {
	t        *testing.T
	up, mine string // a bare repository, and a clone of it
	else1    string // the clone of somebody else
}

func (p *pair) git(dir string, args ...string) string {
	p.t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		p.t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

func (p *pair) commit(dir, file, text string) {
	p.t.Helper()
	os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o755)
	if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
	p.git(dir, "add", "-f", file)
	p.git(dir, "commit", "-qm", "change "+file)
}

// theirs is a commit that somebody else has uploaded.
func (p *pair) theirs(file, text string) {
	p.t.Helper()
	p.commit(p.else1, file, text)
	p.git(p.else1, "push", "-q", "origin", "main")
}

func newPair(t *testing.T) *pair {
	d := t.TempDir()
	p := &pair{t, filepath.Join(d, "up.git"), filepath.Join(d, "mine"), filepath.Join(d, "else")}
	p.git(d, "init", "-q", "--bare", "-b", "main", p.up)
	p.git(d, "clone", "-q", p.up, p.else1)
	p.git(p.else1, "checkout", "-q", "-B", "main")
	p.commit(p.else1, ".gitignore", ".env\n")
	p.theirs("a.txt", "1\n")
	p.git(d, "clone", "-q", p.up, p.mine)
	return p
}

func (p *pair) fetch() Remote {
	p.t.Helper()
	r := RemoteOf(p.mine, "main")
	if err := Fetch(context.Background(), p.mine, r, false); err != nil {
		p.t.Fatal(err)
	}
	return r
}

func code(err error) string {
	if s := (*SyncError)(nil); errors.As(err, &s) {
		return s.Code
	}
	if err != nil {
		return "? " + err.Error()
	}
	return ""
}

func (p *pair) file(name string) string {
	raw, err := os.ReadFile(filepath.Join(p.mine, name))
	if err != nil {
		return "-"
	}
	return string(raw)
}

func TestForward(t *testing.T) {
	for name, c := range map[string]struct {
		before func(p *pair)
		want   string
		check  func(p *pair) bool
	}{
		"clean":       {func(p *pair) { p.theirs("b.txt", "2") }, "", func(p *pair) bool { return p.file("b.txt") == "2" }},
		"nothing new": {func(p *pair) {}, "", nil},
		"unsaved work": {func(p *pair) {
			p.theirs("b.txt", "2")
			os.WriteFile(p.mine+"/a.txt", []byte("mine"), 0o644)
		}, "dirty", func(p *pair) bool { return p.file("a.txt") == "mine" && p.file("b.txt") == "-" }},
		"a new file in the way": {func(p *pair) {
			p.theirs("b.txt", "2")
			os.WriteFile(p.mine+"/b.txt", []byte("mine"), 0o644)
		}, "covers", func(p *pair) bool { return p.file("b.txt") == "mine" }},
		"an ignored file in the way": {func(p *pair) {
			p.theirs(".env", "theirs")
			os.WriteFile(p.mine+"/.env", []byte("KEY=mine"), 0o644)
		}, "covers", func(p *pair) bool { return p.file(".env") == "KEY=mine" }},
		"both":      {func(p *pair) { p.theirs("b.txt", "2"); p.commit(p.mine, "c.txt", "3") }, "both", func(p *pair) bool { return p.file("b.txt") == "-" }},
		"only here": {func(p *pair) { p.commit(p.mine, "c.txt", "3") }, "", func(p *pair) bool { return p.file("c.txt") == "3" }},
		"on another branch": {func(p *pair) { p.theirs("b.txt", "2"); p.git(p.mine, "switch", "-qc", "other") }, "", func(p *pair) bool {
			return p.file("b.txt") == "-" && p.git(p.mine, "show", "main:b.txt") == "2" && CurrentBranch(p.mine) == "other"
		}},
		"in another worktree": {func(p *pair) {
			p.theirs("b.txt", "2")
			p.git(p.mine, "switch", "-qc", "other")
			p.git(p.mine, "worktree", "add", "-q", p.mine+"-2", "main")
		}, "elsewhere", nil},
		"in the middle of a merge": {func(p *pair) {
			p.theirs("b.txt", "2")
			os.WriteFile(p.mine+"/.git/MERGE_HEAD", []byte(p.git(p.mine, "rev-parse", "HEAD")+"\n"), 0o644)
		}, "merging", nil},
		"large files": {func(p *pair) { p.theirs("sub/.gitattributes", "*.bin filter=lfs\n") }, "parts", nil},
		"a submodule": {func(p *pair) {
			p.git(p.else1, "update-index", "--add", "--cacheinfo", "160000,"+p.git(p.else1, "rev-parse", "HEAD")+",dep")
			p.git(p.else1, "commit", "-qm", "dep")
			p.git(p.else1, "push", "-q", "origin", "main")
		}, "parts", nil},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPair(t)
			hook := filepath.Join(p.mine, ".git", "hooks", "post-merge")
			os.MkdirAll(filepath.Dir(hook), 0o755)
			os.WriteFile(hook, []byte("#!/bin/sh\necho ran > ../hook\n"), 0o755)
			c.before(p)
			head := p.git(p.mine, "rev-parse", "main")
			err := Forward(p.mine, "main", p.fetch())
			if code(err) != c.want {
				t.Fatalf("%q, want %q: %v", code(err), c.want, err)
			}
			if c.want != "" && p.git(p.mine, "rev-parse", "main") != head {
				t.Error("moved all the same")
			}
			if c.check != nil && !c.check(p) {
				t.Error("the files are not as they should be")
			}
			if _, err := os.Stat(filepath.Join(p.mine, "..", "hook")); err == nil {
				t.Error("a hook has run")
			}
		})
	}
}

// An update that ends half way is taken back, but nothing else is touched.
func TestPutBack(t *testing.T) {
	p := newPair(t)
	p.commit(p.mine, "gone.txt", "g")
	p.commit(p.mine, "own.txt", "o")
	p.git(p.mine, "push", "-q", "origin", "main")
	p.git(p.else1, "pull", "-q", "origin", "main")
	p.git(p.else1, "rm", "-q", "gone.txt")
	p.commit(p.else1, "own.txt", "theirs")
	p.commit(p.else1, "new.txt", "n")
	p.theirs("a.txt", "2\n")
	r := p.fetch()
	old, new := p.git(p.mine, "rev-parse", "main"), p.git(p.mine, "rev-parse", r.Ref())
	os.WriteFile(p.mine+"/a.txt", []byte("2\n"), 0o644)
	os.WriteFile(p.mine+"/new.txt", []byte("n"), 0o644)
	os.Remove(p.mine + "/gone.txt")
	os.WriteFile(p.mine+"/own.txt", []byte("written meanwhile"), 0o644)
	putBack(p.mine, old, new)
	if p.file("a.txt") != "1\n" || p.file("new.txt") != "-" || p.file("gone.txt") != "g" || p.file("own.txt") != "written meanwhile" {
		t.Error(p.git(p.mine, "status", "--short"))
	}
	p.git(p.mine, "checkout", "-q", "own.txt")
	if err := Forward(p.mine, "main", r); err != nil || p.file("new.txt") != "n" {
		t.Error("not possible afterwards:", err)
	}
}

func TestCompareAndUpload(t *testing.T) {
	p, ctx := newPair(t), context.Background()
	compare := func(r Remote) Distance {
		t.Helper()
		d, err := Compare(p.mine, "main", r)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	r := p.fetch()
	if d := compare(r); d.Up != 0 || d.Down != 0 || !d.Known {
		t.Errorf("%+v", d)
	}
	p.commit(p.mine, "c.txt", "3")
	p.commit(p.mine, "conf/.env.local", "KEY=1")
	p.commit(p.mine, ".env.example", "KEY=")
	d := compare(r)
	if d.Up != 3 || d.Files != 3 || len(d.Ups) != 3 || d.Ups[0].Subject != "change .env.example" || time.Since(d.Ups[0].At) > time.Minute || strings.Join(d.LikeSecrets, " ") != "conf/.env.local" || d.OnABranch != "" {
		t.Errorf("%+v", d)
	}
	// To a branch of its own.
	if err := Upload(ctx, p.mine, d.Head, Remote{Name: "origin", Branch: "tengen/x"}); err != nil {
		t.Fatal(err)
	}
	if d = compare(r); d.OnABranch != "tengen/x" || d.Up != 3 || p.git(p.up, "rev-parse", "main") == d.Head {
		t.Errorf("%+v", d)
	}
	// Somebody was faster.
	p.theirs("b.txt", "2")
	if err := Upload(ctx, p.mine, d.Head, r); code(err) != "behind" {
		t.Error(err)
	}
	p.fetch()
	if d = compare(r); d.Up != 3 || d.Down != 1 || d.Downs[0].Subject != "change b.txt" {
		t.Errorf("%+v", d)
	}
	p.git(p.mine, "merge", "-q", "--no-edit", "origin/main")
	if err := Upload(ctx, p.mine, p.git(p.mine, "rev-parse", "main"), r); err != nil {
		t.Fatal(err)
	}
	if d = compare(r); d.Up != 0 || d.Down != 0 || p.git(p.up, "rev-parse", "main") != d.Head {
		t.Errorf("%+v", d)
	}
}

func TestNewRepository(t *testing.T) {
	p := newPair(t)
	empty := filepath.Join(t.TempDir(), "empty.git")
	p.git(p.mine, "init", "-q", "--bare", empty)
	p.git(p.mine, "remote", "set-url", "origin", empty)
	p.git(p.mine, "branch", "--unset-upstream")
	r := p.fetch()
	d, err := Compare(p.mine, "main", r)
	if err != nil || d.Known || d.Up != 2 || d.Files != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	if err := Upload(context.Background(), p.mine, d.Head, r); err != nil {
		t.Fatal(err)
	}
	if d, _ = Compare(p.mine, "main", r); d.Up != 0 || !d.Known {
		t.Errorf("%+v", d)
	}
	p.git(p.mine, "remote", "remove", "origin")
	if r = RemoteOf(p.mine, "main"); r.Name != "" {
		t.Errorf("%+v", r)
	}
	if d, err = Compare(p.mine, "main", r); err != nil || d.Up != 0 {
		t.Errorf("%+v %v", d, err)
	}
}

func TestPlaces(t *testing.T) {
	p := newPair(t)
	for in, want := range map[string][2]string{
		"https://github.com/o/r.git":             {"o/r", "https://github.com/o/r"},
		"https://me:ghp_secret@github.com/o/r":   {"o/r", "https://github.com/o/r"},
		"git@github.com:o/r.git":                 {"o/r", "https://github.com/o/r"},
		"ssh://git@ssh.github.com:443/o/r.git":   {"o/r", "https://github.com/o/r"},
		"https://ghp_secret@git.example.com/g/o": {"g/o", ""},
		"C:/work/up.git":                         {"up", ""}, `C:\work\up.git`: {"up", ""},
		p.up: {"up", ""},
	} {
		p.git(p.mine, "remote", "set-url", "origin", in)
		r := RemoteOf(p.mine, "main")
		if name, page := r.Place(); name != want[0] || page != want[1] || strings.Contains(r.URL, "secret") {
			t.Errorf("%s: %q %q %q", in, name, page, r.URL)
		}
	}
}

func TestWhatWentWrong(t *testing.T) {
	for said, want := range map[string]string{
		"fatal: unable to access 'https://x:tok@github.com/o/r/': Could not resolve host: github.com":                                           "offline",
		"fatal: unable to access 'https://github.com/o/r/': Failed to connect to 127.0.0.1 port 7897":                                           "offline",
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled":                                                    "login",
		"remote: Invalid username or password.\nfatal: Authentication failed for 'https://github.com/o/r/'":                                     "login",
		"git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.":                                         "login",
		"remote: Permission to o/r.git denied to me.\nfatal: unable to access 'https://github.com/o/r/': The requested URL returned error: 403": "denied",
		"remote: error: GH006: Protected branch update failed for refs/heads/main.":                                                             "denied",
		"remote: Repository not found.\nfatal: repository 'https://github.com/o/r/' not found":                                                  "missing",
		" ! [rejected]        main -> main (fetch first)":                                                                                       "behind",
		"something else": "other",
	} {
		if e := explain(said, nil); e.Code != want || strings.Contains(e.Detail, "tok@") {
			t.Errorf("%q: %+v, want %s", said, e, want)
		}
	}
	p := newPair(t)
	p.git(p.mine, "remote", "set-url", "origin", "http://127.0.0.1:9/x")
	if err := Fetch(context.Background(), p.mine, RemoteOf(p.mine, "main"), false); code(err) != "offline" {
		t.Error(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	p.git(p.mine, "remote", "set-url", "origin", "ext::sleep 20")
	p.git(p.mine, "config", "protocol.ext.allow", "always")
	begun := time.Now()
	if err := Fetch(ctx, p.mine, RemoteOf(p.mine, "main"), false); code(err) != "timeout" || time.Since(begun) > 5*time.Second {
		t.Error(err, time.Since(begun))
	}
}
