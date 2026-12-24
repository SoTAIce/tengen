package move

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"narwhal/internal/sys"
)

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func TestDir(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	from, away := filepath.Join(root, "home", ".narwhal"), filepath.Join(root, "elsewhere")
	write(t, filepath.Join(away, "kept.txt"), "kept", 0o644)
	write(t, filepath.Join(from, "state.json"), "{}", 0o600)
	write(t, filepath.Join(from, "a", "run"), "#!/bin/sh", 0o755)
	write(t, filepath.Join(from, "a", "read-only"), "x", 0o400)
	os.MkdirAll(filepath.Join(from, "empty"), 0o755)
	os.Symlink("run", filepath.Join(from, "a", "link"))
	os.Symlink("nowhere", filepath.Join(from, "a", "broken"))
	if err := sys.LinkDir(away, filepath.Join(from, "outside")); err != nil {
		t.Fatal(err)
	}
	if err := sys.LinkDir(filepath.Join(from, "a"), filepath.Join(from, "inside")); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	os.Chtimes(filepath.Join(from, "state.json"), long, long)
	check := func(place string) {
		t.Helper()
		if real, err := filepath.EvalSymlinks(from); err != nil || real != place {
			t.Fatalf("%s is %s, want %s: %v", from, real, place, err)
		}
		for name, want := range map[string]string{"state.json": "{}", "a/run": "#!/bin/sh", "a/link": "#!/bin/sh", "a/read-only": "x", "outside/kept.txt": "kept", "inside/run": "#!/bin/sh"} {
			if got, err := os.ReadFile(filepath.Join(from, name)); err != nil || string(got) != want {
				t.Errorf("%s: %q %v", name, got, err)
			}
		}
		if info, _ := os.Stat(filepath.Join(from, "a/run")); info.Mode().Perm()&0o100 == 0 {
			t.Error("cannot be run any more")
		}
		if info, _ := os.Stat(filepath.Join(from, "state.json")); !info.ModTime().Equal(long) || info.Mode().Perm() != 0o600 {
			t.Error(info.ModTime(), info.Mode())
		}
		if _, err := os.Stat(filepath.Join(from, "empty")); err != nil {
			t.Error(err)
		}
	}

	// Nothing changes when it cannot be done.
	write(t, filepath.Join(root, "full", "x"), "x", 0o644)
	for _, bad := range []string{"relative", filepath.Join(from, "sub"), filepath.Join(root, "home"), filepath.Join(root, "full"), filepath.Join(from, "inside", "x")} {
		if err := Dir(from, bad, nil); err == nil {
			t.Errorf("moved to %s", bad)
		}
		check(from)
	}

	var last, sum int64
	first, second := filepath.Join(root, "disk d", "Narwhal"), filepath.Join(root, "disk e", "N")
	if err := Dir(from, first, func(done, all int64) { last, sum = done, all }); err != nil {
		t.Fatal(err)
	}
	if last != sum || sum == 0 {
		t.Error(last, sum)
	}
	check(first)
	os.MkdirAll(second, 0o755) // an empty folder will do
	if err := Dir(from, second, nil); err != nil {
		t.Fatal(err)
	}
	check(second)
	for _, gone := range []string{first, first + ".part", from + ".old"} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s is still there", gone)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(away, "kept.txt")); string(raw) != "kept" {
		t.Error("files behind a link were deleted")
	}
}

func TestDirKeepsWhatIsNotItsOwn(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	from, to := filepath.Join(root, "data"), filepath.Join(root, "d", "data")
	write(t, filepath.Join(from, "log"), "one\n", 0o644)
	write(t, filepath.Join(from, "big"), string(make([]byte, 1<<20)), 0o644)
	write(t, filepath.Join(from, "sub", "x"), "x", 0o644)
	sys.LinkDir(filepath.Join(from, "sub"), filepath.Join(from, "to-sub"))
	write(t, from+".old/mine", "mine", 0o644)
	write(t, to+".part/mine", "mine", 0o644)
	// Another program goes on writing while the files are copied.
	once := false
	err := Dir(from, to, func(done, all int64) {
		if !once {
			once = true
			f, _ := os.OpenFile(filepath.Join(from, "log"), os.O_APPEND|os.O_WRONLY, 0)
			f.WriteString("two\n")
			f.Close()
			write(t, filepath.Join(from, "sub", "new"), "new", 0o644)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	has := func(path, want string) {
		t.Helper()
		if got, err := os.ReadFile(path); string(got) != want {
			t.Errorf("%s: %q %v", path, got, err)
		}
	}
	has(from+".old/mine", "mine")
	has(to+".part/mine", "mine")
	has(filepath.Join(from, "log"), "one\ntwo\n")
	has(filepath.Join(from, "sub", "new"), "new")
	// A link to its own files leads to them after the next move as well.
	if err := Dir(from, filepath.Join(root, "e"), nil); err != nil {
		t.Fatal(err)
	}
	has(filepath.Join(from, "to-sub", "x"), "x")
	has(filepath.Join(from, "log"), "one\ntwo\n")
	if left, _ := filepath.Glob(filepath.Join(root, "*", "*.part-*")); left != nil {
		t.Error(left)
	}
}

func TestDirBelowLink(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, filepath.Join(root, "dotfiles", "projects", "a"), "a", 0o644)
	if err := sys.LinkDir(filepath.Join(root, "dotfiles"), filepath.Join(root, "claude")); err != nil {
		t.Fatal(err)
	}
	from := filepath.Join(root, "claude", "projects")
	for _, to := range []string{"one", "two"} {
		if err := Dir(from, filepath.Join(root, to), nil); err != nil {
			t.Fatal(err)
		}
		if real, _ := filepath.EvalSymlinks(from); real != filepath.Join(root, to) {
			t.Error(real)
		}
		if got, _ := os.ReadFile(filepath.Join(from, "a")); string(got) != "a" {
			t.Errorf("%q", got)
		}
	}
}
