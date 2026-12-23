package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type entry struct{ name, body, link string }

func pack(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: tar.TypeReg}
		if e.link != "" {
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tw, e.body)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// The fake Node.js prints its version; its npm creates the requested command.
const fakeNode = `#!/bin/sh
[ "$1" = --version ] && { echo v24.0.0; exit; }
exec /bin/sh "$@"`

const fakeNpm = `while [ "$1" != --prefix ]; do shift; done
/bin/mkdir -p "$2/node_modules/.bin"
printf '#!/usr/bin/env node\necho 1.2.3\n' > "$2/node_modules/.bin/thing"
/bin/chmod +x "$2/node_modules/.bin/thing"`

func TestInstallWithoutNode(t *testing.T) {
	suffix, err := platform()
	if err != nil {
		t.Skip(err)
	}
	name := "node-v24.0.0-" + suffix + ".tar.gz"
	archive := pack(t, entry{name: "node/bin/node", body: fakeNode}, entry{name: "node/lib/node_modules/npm/bin/npm-cli.js", body: fakeNpm},
		entry{name: "node/bin/npm", link: "../lib/node_modules/npm/bin/npm-cli.js"})
	sum := fmt.Sprintf("%x", sha256.Sum256(archive))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHASUMS256.txt") {
			fmt.Fprintf(w, "%s  %s\n", sum, name)
			return
		}
		w.Write(archive)
	}))
	defer srv.Close()
	defer func(old string) { NodeDist = old }(NodeDist)
	NodeDist = srv.URL + "/"
	empty := t.TempDir()
	if err := os.Symlink("/usr/bin/env", filepath.Join(empty, "env")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", empty)

	home, good := t.TempDir(), sum
	sum = strings.Repeat("0", 64)
	if err := Install(context.Background(), home, "x", "thing", "thing", false, io.Discard); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a damaged download was accepted: %v", err)
	}
	sum = good
	var log bytes.Buffer
	if err := Install(context.Background(), home, "x", "thing", "thing", false, &log); err != nil {
		t.Fatalf("%v\n%s", err, &log)
	}
	got := Find(home, "x", "thing")
	if len(got) != 2 || got[0] != filepath.Join(NodeBin(home), "node") {
		t.Errorf("script does not run with the downloaded Node.js: %q", got)
	}
	srv.Close() // nothing left to download
	if err := Install(context.Background(), home, "x", "thing", "thing", false, io.Discard); err != nil {
		t.Error(err)
	}
	if left, _ := filepath.Glob(filepath.Join(home, "tools", ".*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

func TestExtractStaysInside(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	os.Mkdir(in, 0o755)
	bad := pack(t, entry{name: "n/up", link: "../"}, entry{name: "n/up/evil", body: "x"})
	if err := extract(bytes.NewReader(bad), in); err == nil {
		t.Error("wrote through a link that leads outside")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil")); err == nil {
		t.Error("file escaped")
	}
}

func TestInstallBinary(t *testing.T) {
	good := pack(t, entry{name: "program", body: "#!/bin/sh\necho 1.6.3"})
	sum := fmt.Sprintf("%x", sha512.Sum512(good))
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m/"+runtime.GOOS+"_"+runtime.GOARCH+".json" {
			fmt.Fprintf(w, `{"version":"1.6.3","url":"%s/x.tar.gz","sha512":"%s"}`, srv.URL, sum)
			return
		}
		w.Write(good)
	}))
	defer srv.Close()
	home, right := t.TempDir(), sum
	sum = strings.Repeat("0", 128)
	if err := InstallBinary(context.Background(), home, "x", srv.URL+"/m/", "agy", false, io.Discard); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a damaged download was accepted: %v", err)
	}
	if Find(home, "x", "agy") != nil {
		t.Error("found what was not installed")
	}
	sum = right
	for range 2 { // the second replaces the first
		if err := InstallBinary(context.Background(), home, "x", srv.URL+"/m/", "agy", true, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	srv.Close() // nothing is downloaded again
	if err := InstallBinary(context.Background(), home, "x", srv.URL+"/m/", "agy", false, io.Discard); err != nil {
		t.Error(err)
	}
	if got := Find(home, "x", "agy"); len(got) != 1 || got[0] != filepath.Join(home, "tools", "x", "agy") {
		t.Errorf("%q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(home, "tools", ".*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}
