package sys

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHome(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	t.Setenv("TENGEN_HOME", "")
	t.Setenv("NARWHAL_HOME", "")
	is := func(want string) {
		t.Helper()
		if got, err := Home(); err != nil || got != want {
			t.Errorf("%q %v, want %q", got, err, want)
		}
	}
	now, before := filepath.Join(user, ".tengen"), filepath.Join(user, ".narwhal")
	is(now)
	os.Mkdir(before, 0o700)
	is(before)
	os.Mkdir(now, 0o700)
	is(now)
	t.Setenv("NARWHAL_HOME", before)
	is(before)
	t.Setenv("TENGEN_HOME", now)
	is(now)
}
