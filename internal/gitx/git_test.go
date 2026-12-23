package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "T", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "T", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	must(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "a.txt", "one\ntwo\nthree\n")
	write(t, dir, "gone.txt", "bye\n")
	must(t, dir, "add", "-A")
	must(t, dir, "commit", "-qm", "init")
	return dir
}

func TestWorktreeLifecycle(t *testing.T) {
	repo := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	if err := AddWorktree(repo, wt, "nw/x", "main"); err != nil {
		t.Fatal(err)
	}
	if root, err := MainRoot(wt); err != nil || root != repo {
		t.Fatalf("%q %v", root, err)
	}
	// Main moves on; the workspace diff must not show that.
	write(t, repo, "later.txt", "x\n")
	must(t, repo, "add", "-A")
	must(t, repo, "commit", "-qm", "later")

	write(t, wt, "a.txt", "one\n2\nthree\n")
	write(t, wt, "新 文件.txt", "--- a/fake\n+++ b/fake\n")
	write(t, wt, "empty dir/e.txt", "")
	os.Remove(filepath.Join(wt, "gone.txt"))
	before := must(t, wt, "status", "--porcelain")
	d, err := Diff(wt, "main")
	if err != nil {
		t.Fatal(err)
	}
	if after := must(t, wt, "status", "--porcelain"); after != before {
		t.Fatalf("Diff changed the index:\n%s\n%s", before, after)
	}
	got := map[string]string{}
	for _, f := range d.Files {
		got[f.Path] = f.Status
	}
	want := map[string]string{"a.txt": "modified", "新 文件.txt": "added", "empty dir/e.txt": "added", "gone.txt": "deleted"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if !d.Dirty || d.Commits != 0 {
		t.Errorf("%+v", d)
	}

	if _, err := RemoveWorktree(repo, wt, "nw/x", "main", false); err == nil {
		t.Fatal("removed a dirty worktree without force")
	}
	if err := Commit(wt, "work"); err != nil {
		t.Fatal(err)
	}
	if err := Commit(wt, "again"); err == nil {
		t.Fatal("empty commit succeeded")
	}
	kept, err := RemoveWorktree(repo, wt, "nw/x", "main", false)
	if err != nil || !kept || !BranchExists(repo, "nw/x") {
		t.Fatalf("unmerged branch must survive: %v %v", kept, err)
	}
}

func TestMergeAndConflict(t *testing.T) {
	repo := newRepo(t)
	base := t.TempDir()
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	for path, branch := range map[string]string{a: "nw/a", b: "nw/b"} {
		if err := AddWorktree(repo, path, branch, "main"); err != nil {
			t.Fatal(err)
		}
		write(t, path, "a.txt", "one\n"+branch+"\nthree\n")
		if err := Commit(path, branch); err != nil {
			t.Fatal(err)
		}
	}
	if err := Merge(repo, "nw/a", "main"); err != nil {
		t.Fatal(err)
	}
	head := must(t, repo, "rev-parse", "HEAD")
	if err := Merge(repo, "nw/b", "main"); err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Fatalf("%v", err)
	}
	if must(t, repo, "rev-parse", "HEAD") != head || must(t, repo, "status", "--porcelain") != "" {
		t.Fatal("conflict left something behind")
	}
	if kept, err := RemoveWorktree(repo, a, "nw/a", "main", false); err != nil || kept {
		t.Fatalf("merged branch should go: %v %v", kept, err)
	}
}

func TestPush(t *testing.T) {
	repo := newRepo(t)
	if err := Push(repo); err == nil {
		t.Fatal("pushed without a remote")
	}
	bare := t.TempDir()
	must(t, bare, "init", "-q", "--bare")
	must(t, repo, "remote", "add", "origin", bare)
	if err := Push(repo); err != nil {
		t.Fatal(err)
	}
	if must(t, bare, "rev-parse", "main") != must(t, repo, "rev-parse", "main") {
		t.Fatal("not pushed")
	}
}

func TestParseDiffDetails(t *testing.T) {
	d := ParseDiff("diff --git a/x b/y\nsimilarity index 90%\nrename from x\nrename to y\n--- a/x\n+++ b/y\n@@ -1,2 +1,2 @@ fn\n a\n--- b\n+++ c\n\\ No newline at end of file\ndiff --git a/i.png b/i.png\nBinary files a/i.png and b/i.png differ\n")
	if len(d.Files) != 2 {
		t.Fatalf("%d files", len(d.Files))
	}
	f := d.Files[0]
	if f.Path != "y" || f.OldPath != "x" || f.Added != 1 || f.Removed != 1 {
		t.Fatalf("%+v", f)
	}
	if l := f.Hunks[0].Lines[2]; l.Text != "++ c" || l.New != 2 {
		t.Fatalf("%+v", l)
	}
	if g := d.Files[1]; g.Path != "i.png" || !g.Binary {
		t.Fatalf("%+v", g)
	}
}

func TestCreatePR(t *testing.T) {
	repo := newRepo(t)
	bare, bin := t.TempDir(), t.TempDir()
	must(t, bare, "init", "-q", "--bare")
	must(t, repo, "remote", "add", "origin", bare)
	must(t, repo, "switch", "-qc", "nw/x")
	gh := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + bin + "/args'\necho https://example.com/pr/1\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	url, err := CreatePR(repo, "main", "--title $(x)", "")
	if err != nil || url != "https://example.com/pr/1" {
		t.Fatalf("%q %v", url, err)
	}
	args, _ := os.ReadFile(filepath.Join(bin, "args"))
	if string(args) != "pr\ncreate\n--base=main\n--head=nw/x\n--title=--title $(x)\n--body=\n" {
		t.Fatalf("%q", args)
	}
	if must(t, bare, "rev-parse", "nw/x") != must(t, repo, "rev-parse", "HEAD") {
		t.Fatal("branch was not pushed")
	}
}
