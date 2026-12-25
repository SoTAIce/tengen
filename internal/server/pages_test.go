package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPages(t *testing.T) {
	e := setup(t)
	if _, err := e.hub.AddRepo(e.repo, false); err != nil {
		t.Fatal(err)
	}
	ws := e.hub.Snapshot().Workspaces[0]
	for name, text := range map[string]string{"index.html": "<p>root", "sub/index.html": "<p>sub", "sub/a b.js": "x", ".env": "secret", ".git/x": "secret", "n.unknown": "?"} {
		os.MkdirAll(filepath.Dir(filepath.Join(ws.Path, name)), 0o755)
		os.WriteFile(filepath.Join(ws.Path, name), []byte(text), 0o644)
	}
	os.WriteFile(filepath.Join(filepath.Dir(ws.Path), "outside.txt"), []byte("secret"), 0o644)
	os.Symlink(filepath.Join(filepath.Dir(ws.Path), "outside.txt"), filepath.Join(ws.Path, "link.txt"))
	var out struct{ URL string }
	e.must("POST", "/api/workspaces/"+ws.ID+"/site", struct{}{}, &out)
	host := strings.TrimPrefix(out.URL, "http://")
	_, port, _ := strings.Cut(host, ":")
	get := func(host, method, path string) (int, string, http.Header) {
		r, err := http.NewRequest(method, "http://127.0.0.1:"+port+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw), res.Header
	}
	for path, want := range map[string]string{"/": "<p>root", "/index.html": "<p>root", "/sub/": "<p>sub", "/sub/a%20b.js": "x"} {
		if code, text, _ := get(host, "GET", path); code != 200 || text != want {
			t.Errorf("%s: %d %q", path, code, text)
		}
	}
	if code, _, hd := get(host, "GET", "/sub"); code != 302 || hd.Get("Location") != "/sub/" {
		t.Errorf("%d %v", code, hd)
	}
	if _, _, hd := get(host, "GET", "/sub/a%20b.js"); hd.Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Error(hd)
	}
	for _, path := range []string{"/.env", "/.git/x", "/.GIT/x", "/link.txt", "/../outside.txt", "/%2e%2e/outside.txt", "/none", "/sub/none/"} {
		if code, text, _ := get(host, "GET", path); code != 404 || strings.Contains(text, "secret") {
			t.Errorf("%s: %d %q", path, code, text)
		}
	}
	for _, other := range []string{"127.0.0.1:" + port, "localhost:" + port, "x.localhost:" + port, "evil.example"} {
		if code, _, _ := get(other, "GET", "/index.html"); code != 404 {
			t.Errorf("%s may read the files", other)
		}
	}
	if code, _, _ := get(host, "POST", "/index.html"); code != 404 {
		t.Error("takes more than GET")
	}
	if e.call("POST", "/api/workspaces/none/site", struct{}{}, nil) == nil {
		t.Error("an address for nothing")
	}
}
