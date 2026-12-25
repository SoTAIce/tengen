package gitx

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]string{
		"octo/app":                                               "https://github.com/octo/app.git octo/app app",
		" https://github.com/octo/app ":                          "https://github.com/octo/app.git octo/app app",
		"https://github.com/octo/app.git":                        "https://github.com/octo/app.git octo/app app",
		"github.com/octo/app/tree/main/src?x=1#L3":               "https://github.com/octo/app.git octo/app app",
		"http://www.GitHub.com/octo/app/pull/3":                  "https://github.com/octo/app.git octo/app app",
		"https://me:s3cret@github.com/octo/app":                  "https://github.com/octo/app.git octo/app app",
		"git@github.com:octo/app.git":                            "git@github.com:octo/app.git octo/app app",
		"ssh://git:s3cret@github.com/octo/app.git":               "ssh://git@github.com/octo/app.git octo/app app",
		"https://me:s3cret@gitlab.com/g/sub/p/-/tree/main?ref=x": "https://gitlab.com/g/sub/p g/sub/p p",
		"https://git.example.com:8443/a/b.git":                   "https://git.example.com:8443/a/b.git a/b b",
		"":                                                       "",
		"app":                                                    "",
		"https://github.com/octo":                                "",
		"https://github.com/-x/app":                              "",
		"--upload-pack=x":                                        "",
		"ext::sh -c x":                                           "",
		"ext::sh":                                                "",
		"file:///etc":                                            "",
		"/etc/passwd":                                            "",
		`C:\work\app`:                                            "",
		"C:/work/app":                                            "",
		"https://github.com/octo/..":                             "",
		"ssh://-oProxyCommand=x/octo/app":                        "",
		"a b/c":                                                  "",
		"https://example.com/":                                   "",
		"javascript://github.com/octo/app":                       "",
	} {
		a, err := ParseAddress(in)
		got := strings.TrimSpace(a.URL + " " + a.Name + " " + a.Last)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, not %q (%v)", in, got, want, err)
		}
	}
	for _, at := range []string{"https://github.com/Octo/App.git", "git@github.com:octo/app", "ssh://git@ssh.github.com:443/octo/app.git", "https://x:y@github.com/octo/app/"} {
		if Key(at) != "github.com/octo/app" {
			t.Error(at, Key(at))
		}
	}
}

func TestClone(t *testing.T) {
	p := newPair(t)
	conf := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", conf)
	p.git(p.mine, "config", "--file", conf, "url."+p.up+".insteadOf", "https://github.com/octo/app.git")
	from, _ := ParseAddress("octo/app")
	dir := filepath.Join(t.TempDir(), "new", "我的 仓库")
	last := Progress{}
	get := func() (string, error) {
		return Clone(context.Background(), from, dir, false, func(p Progress) {
			if p.Percent < last.Percent {
				t.Error("went back", last, p)
			}
			last = p
		})
	}
	at, err := get()
	if err != nil || filepath.Base(at) != "app" || OriginOf(at) != "https://github.com/octo/app.git" || CurrentBranch(at) != "main" || !HasCommits(at) {
		t.Fatal(at, err, OriginOf(at))
	}
	if r := RemoteOf(at, "main"); r.Name != "origin" || r.Branch != "main" {
		t.Errorf("%+v", r)
	}
	// What is there stays, also if it is empty.
	os.Mkdir(filepath.Join(dir, "app-2"), 0o755)
	last = Progress{}
	if at, err = get(); err != nil || filepath.Base(at) != "app-3" {
		t.Error(at, err)
	}

	left := func() string {
		all, _ := os.ReadDir(dir)
		var names []string
		for _, e := range all {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	from.URL = "https://127.0.0.1:1/octo/none.git"
	if _, err := get(); code(err) != "offline" {
		t.Error(err)
	}
	p.git(p.mine, "config", "--file", conf, "url."+p.up+"x.insteadOf", "https://github.com/octo/gone.git")
	from.URL = "https://github.com/octo/gone.git"
	if _, err := get(); code(err) != "missing" {
		t.Error(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := Clone(ctx, from, dir, false, func(Progress) {}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if got := left(); got != "app app-2 app-3" {
		t.Error(got)
	}
}

func TestHowFar(t *testing.T) {
	var got []Progress
	f := follow(func(p Progress) { got = append(got, p) })
	var said strings.Builder
	l := &lines{to: new(bytes.Buffer), seen: f}
	for _, s := range []string{"Cloning into 'x'...\n", "remote: Enumerating objects: 9, done.\nremote: Counting objects: 100% (9/9), done.\rRecei", "ving objects:  50% (1/2), 12.30 MiB | 4.00 MiB/s\r",
		"Receiving objects: 100% (2/2), 24.00 MiB | 4.00 MiB/s, done.\n", "Resolving deltas:  40% (2/5)\r", "Updating files: 100% (1/1), done.\n", "fatal: no\n"} {
		l.Write([]byte(s))
	}
	said.WriteString(l.to.String())
	want := []Progress{{40, "12.30 MiB"}, {80, "24.00 MiB"}, {84, "24.00 MiB"}, {99, "24.00 MiB"}}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Error(got[i], want[i])
		}
	}
	if said.String() != "Cloning into 'x'...\nfatal: no\n" {
		t.Errorf("%q", said.String())
	}
}

func TestCredential(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the helper is a shell script")
	}
	dir := t.TempDir()
	conf, log := filepath.Join(dir, "gitconfig"), filepath.Join(dir, "log")
	t.Setenv("GIT_CONFIG_GLOBAL", conf)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ASKPASS", "")
	ctx := context.Background()
	os.WriteFile(conf, nil, 0o600)
	if _, err := SignIn(ctx, dir, false); code(err) != "nologin" {
		t.Error(err)
	}
	helper := filepath.Join(dir, "helper")
	os.WriteFile(helper, []byte(`#!/bin/sh
echo "$1 $GCM_INTERACTIVE" >> `+log+`
in=$(cat); echo "$in" >> `+log+`
[ "$1" = get ] || exit 0
[ -e `+dir+`/in ] && printf 'username=octo\npassword=s3cret\nextra=1\n'
exit 0
`), 0o755)
	os.WriteFile(conf, []byte("[credential]\n\thelper = "+helper+"\n"), 0o600)
	if _, err := SignIn(ctx, dir, false); code(err) != "login" {
		t.Error(err)
	}
	os.WriteFile(filepath.Join(dir, "in"), nil, 0o600)
	c, err := SignIn(ctx, dir, false)
	if err != nil || c.User != "octo" || c.Password != "s3cret" {
		t.Fatal(c, err)
	}
	os.Remove(log)
	if err := c.Keep(ctx, dir); err != nil {
		t.Error(err)
	}
	if err := c.Forget(ctx, dir); err != nil {
		t.Error(err)
	}
	raw, _ := os.ReadFile(log)
	if s := string(raw); !strings.HasPrefix(s, "store never\n") || !strings.Contains(s, "erase never\n") || strings.Count(s, "password=s3cret") != 2 || strings.Count(s, "host=github.com") != 2 {
		t.Error(s)
	}
}
