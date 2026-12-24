package look

import (
	"errors"
	"image/jpeg"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAt(t *testing.T) {
	if _, err := Browser(); errors.Is(err, ErrNoBrowser) {
		t.Skip(err)
	}
	dir := t.TempDir()
	page := filepath.Join(dir, "旅行 page.html")
	os.WriteFile(page, []byte(`<!doctype html><meta name=viewport content="width=device-width"><title>Trip</title><link rel=stylesheet href=none.css>
<div style="width:700px;height:4000px;background:#08f">x</div><script>console.error('oh', 1); setTimeout(() => missing())</script>`), 0o600)
	r, err := At(t.Context(), "file://"+strings.ReplaceAll(page, " ", "%20"), "", filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Trip" || len(r.Shots) != 2 || len(r.Problems) != 3 || !strings.Contains(strings.Join(r.Problems, "\n"), "none.css") || !strings.Contains(strings.Join(r.Problems, "\n"), "missing is not defined") {
		t.Fatalf("%+v", r)
	}
	for i, want := range []struct{ width, height, wide int }{{1280, 3 * 860, 0}, {390, 3 * 844, 300}} {
		f, err := os.Open(r.Shots[i].Path)
		if err != nil {
			t.Fatal(err)
		}
		c, err := jpeg.DecodeConfig(f)
		f.Close()
		if err != nil || c.Width != want.width || c.Height != want.height || r.Shots[i].Wide < want.wide {
			t.Errorf("%+v %+v %v", r.Shots[i], c, err)
		}
	}
	if _, err := At(t.Context(), "http://127.0.0.1:1/", "", dir); err == nil {
		t.Error("a page that is not there was shown")
	}
	t.Setenv("NARWHAL_BROWSER", "/nowhere/browser")
	if _, err := Browser(); err == nil {
		t.Error("found a browser that is not there")
	}
}

func TestScript(t *testing.T) {
	if _, err := Browser(); errors.Is(err, ErrNoBrowser) {
		t.Skip(err)
	}
	// A server that is not on localhost stands for the internet.
	reached := make(chan string, 9)
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		reached <- r.Host + r.URL.Path
	}))
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	other := ""
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() {
			other = ip.IP.String() + ":" + port
		}
	}
	dir := t.TempDir()
	page := filepath.Join(dir, "a.html")
	os.WriteFile(page, []byte(`<title>A</title><button onclick="document.title='pressed'">x</button>`), 0o600)
	see := func(script string) *Report {
		t.Helper()
		r, err := At(t.Context(), "file://"+page, script, dir)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := see("document.querySelector('button').click(); await null; return [innerWidth, document.title]"); strings.Join(r.Said, " ") != `[1280,"pressed"] [390,"pressed"]` && !strings.Contains(strings.Join(r.Said, " "), `[1280,"pressed"]`) || r.Title != "pressed" || len(r.Problems) > 0 {
		t.Errorf("%+v", r)
	}
	if r := see("document.title + 1"); r.Said[0] != "A1" {
		t.Errorf("%+v", r)
	}
	if r := see("nothing.here"); len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "nothing is not defined") {
		t.Errorf("%+v", r)
	}
	if other == "" {
		t.Skip("no other address")
	}
	r := see("const ok = await fetch('http://127.0.0.1:" + port + "/near').then(() => 1, () => 0); const far = await fetch('http://" + other + "/far').then(() => 1, () => 0); const name = await fetch('http://example.com/').then(() => 1, () => 0); return [ok, far, name]")
	if r.Said[0] != "[1,0,0]" {
		t.Errorf("reached: %+v", r)
	}
	close(reached)
	for x := range reached {
		if strings.HasSuffix(x, "/far") {
			t.Error("the page got out: ", x)
		}
	}
}
