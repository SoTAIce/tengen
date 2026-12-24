package look

import (
	"errors"
	"image/jpeg"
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
	r, err := At(t.Context(), "file://"+strings.ReplaceAll(page, " ", "%20"), filepath.Join(dir, "out"))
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
	if _, err := At(t.Context(), "http://127.0.0.1:1/", dir); err == nil {
		t.Error("a page that is not there was shown")
	}
	t.Setenv("NARWHAL_BROWSER", "/nowhere/browser")
	if _, err := Browser(); err == nil {
		t.Error("found a browser that is not there")
	}
}
