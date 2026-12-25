package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMark(t *testing.T) {
	repo, copied := t.TempDir(), filepath.Join(t.TempDir(), "copy")
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := quiet(dir, args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return out
	}
	put := func(name, text string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(filepath.Join(copied, name)), 0o755)
		if err := os.WriteFile(filepath.Join(copied, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files := func() string { // with what is in them
		var out []string
		filepath.WalkDir(copied, func(path string, d os.DirEntry, err error) error {
			if name, _ := filepath.Rel(copied, path); !d.IsDir() && name != ".git" {
				raw, _ := os.ReadFile(path)
				out = append(out, filepath.ToSlash(name)+"="+string(raw))
			}
			return nil
		})
		return strings.Join(out, " ")
	}
	run(repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(repo, "b"), []byte("b"), 0o644)
	os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("deps/"), 0o644)
	run(repo, "add", "-A")
	run(repo, "commit", "-qm", "one")
	if err := AddWorktree(repo, copied, "nw/x", "main"); err != nil {
		t.Fatal(err)
	}
	put("a", "changed")
	put("dir/中文 名.txt", "new")
	put("deps/x", "1")
	os.Remove(filepath.Join(copied, "b"))
	head, was := run(copied, "rev-parse", "HEAD"), files()
	status := run(copied, "status", "--porcelain")
	mark, err := Mark(copied, "w/1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if now := run(copied, "status", "--porcelain"); now != status || files() != was {
		t.Errorf("a mark has changed something: %s", now)
	}

	// An agent works on, commits, and a merge is in the middle of a conflict.
	os.WriteFile(filepath.Join(repo, "a"), []byte("theirs"), 0o644)
	run(repo, "commit", "-qam", "two")
	put("a", "mine")
	put("b", "back")
	put("more/new", "x")
	put("deps/x", "2")
	put("deps/y", "3")
	os.RemoveAll(filepath.Join(copied, "dir"))
	run(copied, "add", "-A")
	run(copied, "commit", "-qm", "work")
	if _, err := quiet(copied, "merge", "-q", "main"); err == nil {
		t.Fatal("no conflict")
	}
	put("untracked", "y")
	second := files()
	later, err := Mark(copied, "w/2", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Unlike(copied, mark); err != nil || strings.Join(n, " ") != "a b dir/中文 名.txt more/new untracked" {
		t.Errorf("%q %v", n, err)
	}
	run(repo, "gc", "-q", "--prune=now")
	if err := GoBack(copied, mark, "nw/x"); err != nil {
		t.Fatal(err)
	}
	if got, want := files(), strings.Replace(was, "deps/x=1", "deps/x=2 deps/y=3", 1); got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
	if run(copied, "rev-parse", "HEAD") != head || run(copied, "rev-parse", "nw/x") != head || refExists(copied, "MERGE_HEAD") || run(copied, "status", "--porcelain") != status {
		t.Error(run(copied, "status"))
	}
	if n, err := Unlike(copied, mark); err != nil || len(n) > 0 {
		t.Error(n, err)
	}
	if err := GoBack(copied, later, "nw/x"); err != nil || files() != second {
		t.Errorf("%v %s\nwant %s", err, files(), second)
	}

	// An agent that has gone to another branch, or to none, must not move that.
	for _, args := range [][]string{{"-b", "other"}, {"--detach"}} {
		run(copied, append([]string{"checkout", "-q", "-f"}, args...)...)
		run(copied, "commit", "-q", "--allow-empty", "-m", "elsewhere")
		there := run(copied, "rev-parse", "HEAD")
		if err := GoBack(copied, mark, "nw/x"); err != nil || CurrentBranch(copied) != "nw/x" || run(copied, "rev-parse", "HEAD") != head {
			t.Error(err, CurrentBranch(copied))
		}
		if args[0] == "-b" && run(copied, "rev-parse", "other") != there {
			t.Error("the other branch has moved")
		}
	}
	if err := GoBack(copied, later, ""); err != nil || CurrentBranch(copied) != "" || files() != second || run(copied, "rev-parse", "nw/x") != head {
		t.Error("detached", err, CurrentBranch(copied))
	}

	if _, err := Mark(copied, "w/3", time.Nanosecond); err == nil || refExists(copied, markRefs+"w/3") {
		t.Error("no limit")
	}
	if err := DropMarks(repo, "w/1"); err != nil || refExists(repo, markRefs+"w/1") || !refExists(repo, markRefs+"w/2") {
		t.Error("one mark", err)
	}
	if err := DropMarks(repo, "w/"); err != nil || refExists(repo, markRefs+"w/2") {
		t.Error("all marks", err)
	}
	if err := DropMarks(repo, "none/"); err != nil {
		t.Error(err)
	}
}
