// Package tools installs agent CLIs into Narwhal's own folder, so nobody has
// to set up Node.js or npm first. Sign-ins stay where each CLI keeps them.
package tools

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"narwhal/internal/sys"
)

const minNode = 20 // Gemini CLI needs it, the others accept less

// NodeDist holds the newest release of the Node.js line that gets downloaded.
var NodeDist = "https://nodejs.org/dist/latest-v24.x/"

func root(home string) string { return filepath.Join(home, "tools") }

// NodeBin is where a downloaded Node.js lives. It may not exist.
func NodeBin(home string) string {
	if windows {
		return filepath.Join(root(home), "node")
	}
	return filepath.Join(root(home), "node", "bin")
}

func nodePath(home string) string {
	if windows {
		return filepath.Join(NodeBin(home), "node.exe")
	}
	return filepath.Join(NodeBin(home), "node")
}

// npmScript is part of every Node.js, next to the program in dir.
func npmScript(dir string) string {
	if windows {
		return filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	}
	return filepath.Join(dir, "..", "lib", "node_modules", "npm", "bin", "npm-cli.js")
}

func lock(home string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(root(home), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := sys.Lock(f, true); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// Find returns the start of the command line for a CLI installed here, or nil.
func Find(home, id, command string) []string {
	if path := binary(home, id, command); isFile(path) {
		return []string{path}
	}
	return find(home, filepath.Join(root(home), id), command)
}

// find does the same for a package installed in dir.
func find(home, dir, command string) []string {
	path := filepath.Join(dir, "node_modules", ".bin", command)
	if windows {
		return unwrap(home, path+".cmd")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	line, _, _ := bytes.Cut(head[:n], []byte("\n"))
	node := nodePath(home)
	// A script would pick the first node in PATH, which may be too old.
	if _, err := os.Stat(node); err == nil && bytes.HasPrefix(line, []byte("#!")) && bytes.Contains(line, []byte("node")) {
		return []string{node, path}
	}
	return []string{path}
}

// Install fetches the newest version of an npm package that provides command.
// Several callers may ask at once: the first one works, the rest wait for it.
func Install(ctx context.Context, home, id, pkg, command string, update bool, out io.Writer) error {
	if err := os.MkdirAll(root(home), 0o700); err != nil {
		return err
	}
	unlock, err := lock(home)
	if err != nil {
		return err
	}
	defer unlock()
	if !update && Find(home, id, command) != nil {
		return nil
	}
	node, npm, err := ensureNode(ctx, home, out)
	if err != nil {
		return err
	}
	// Build next to the final place, so a failed install leaves the old one alone.
	tmp, dst, old := filepath.Join(root(home), "."+id+".new"), filepath.Join(root(home), id), filepath.Join(root(home), "."+id+".old")
	for _, dir := range []string{tmp, old} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	defer os.RemoveAll(tmp)
	fmt.Fprintf(out, "Installing %s…\n", pkg)
	env := append(os.Environ(), "PATH="+filepath.Dir(node)+string(os.PathListSeparator)+os.Getenv("PATH"))
	args := append(npm[1:], "install", "--prefix", tmp, "--global=false", "--ignore-scripts=false", "--no-audit", "--no-fund", "--loglevel=error", pkg+"@latest")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, npm[0], args...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = tmp, env, out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("npm could not install %s: %w", pkg, err)
	}
	argv := find(home, tmp, command)
	if argv == nil {
		return fmt.Errorf("%s does not contain the command %s", pkg, command)
	}
	check := exec.CommandContext(ctx, argv[0], append(argv[1:], "--version")...)
	check.Dir, check.Env = tmp, env
	version, err := check.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s was installed but does not start: %w\n%s", command, err, version)
	}
	if err := swap(tmp, dst, old); err != nil {
		return err
	}
	fmt.Fprintf(out, "Installed %s %s\n", command, lastLine(version))
	return nil
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return lines[len(lines)-1]
}

// ensureNode prefers the user's own Node.js and downloads one when it is
// missing or too old. npm is a command line prefix.
func ensureNode(ctx context.Context, home string, out io.Writer) (node string, npm []string, err error) {
	if node, err := exec.LookPath("node"); err == nil {
		if windows { // npm is a batch file there
			script := npmScript(filepath.Dir(node))
			if _, err := os.Stat(script); err == nil && major(ctx, node) >= minNode {
				return node, []string{node, script}, nil
			}
		} else if npm, err := exec.LookPath("npm"); err == nil && major(ctx, node) >= minNode {
			return node, []string{npm}, nil
		}
	}
	node = nodePath(home)
	npm = []string{node, npmScript(NodeBin(home))}
	if major(ctx, node) >= minNode {
		return node, npm, nil
	}
	if err := downloadNode(ctx, home, out); err != nil {
		return "", nil, fmt.Errorf("download Node.js: %w", err)
	}
	if major(ctx, node) < minNode {
		return "", nil, errors.New("the downloaded Node.js does not run on this system, install Node.js 20 or newer yourself")
	}
	return node, npm, nil
}

func major(ctx context.Context, node string) int {
	raw, err := exec.CommandContext(ctx, node, "--version").Output()
	if err != nil {
		return 0
	}
	v, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(string(raw)), "v"), ".")
	n, _ := strconv.Atoi(v)
	return n
}

func platform() (string, error) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64"}[runtime.GOARCH]
	if windows && arch != "" {
		return "win-" + arch, nil
	}
	if arch == "" || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		return "", fmt.Errorf("no build for %s/%s, install Node.js 20 or newer yourself", runtime.GOOS, runtime.GOARCH)
	}
	return runtime.GOOS + "-" + arch, nil
}

func get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp, nil
}

func downloadNode(ctx context.Context, home string, out io.Writer) error {
	suffix, err := platform()
	if err != nil {
		return err
	}
	ext := ".tar.gz"
	if windows {
		ext = ".zip"
	}
	sums, err := get(ctx, NodeDist+"SHASUMS256.txt")
	if err != nil {
		return err
	}
	defer sums.Body.Close()
	var want, name string
	for sc := bufio.NewScanner(sums.Body); sc.Scan(); {
		if f := strings.Fields(sc.Text()); len(f) == 2 && strings.HasSuffix(f[1], "-"+suffix+ext) {
			want, name = f[0], f[1]
		}
	}
	if name == "" {
		return errors.New("no release found for " + suffix)
	}
	fmt.Fprintf(out, "Downloading %s…\n", strings.TrimSuffix(name, ext))
	return fetch(ctx, home, "node", NodeDist+name, want, func(f *os.File, dir string) error {
		if windows {
			return unzip(f, dir, strings.TrimSuffix(name, ext)+"/")
		}
		return extract(f, dir)
	})
}

// fetch downloads an archive, checks it and unpacks it to the folder id.
func fetch(ctx context.Context, home, id, url, want string, unpack func(f *os.File, dir string) error) error {
	resp, err := get(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	file, err := os.CreateTemp(root(home), "."+id+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close() // before removing it
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, sum), resp.Body); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != want {
		return errors.New("the checksum does not match")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tmp, dst := filepath.Join(root(home), "."+id+".new"), filepath.Join(root(home), id)
	if err := errors.Join(os.RemoveAll(tmp), os.RemoveAll(dst), os.Mkdir(tmp, 0o700)); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := unpack(file, tmp); err != nil {
		return err
	}
	return sys.Retry(func() error { return os.Rename(tmp, dst) })
}

// unzip unpacks what a .zip file has below top.
func unzip(f *os.File, dir, top string) error {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil {
		return err
	}
	for _, e := range z.File {
		name, ok := strings.CutPrefix(e.Name, top)
		if !ok || name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		name = filepath.FromSlash(name)
		if err := r.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		in, err := e.Open()
		if err != nil {
			return err
		}
		out, err := r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err == nil {
			_, err = io.Copy(out, in)
			err = errors.Join(err, out.Close())
		}
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// extract unpacks a .tar.gz without its top folder. os.Root keeps entries
// from landing outside dir.
func extract(in io.Reader, dir string) error {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, name, _ := strings.Cut(filepath.Clean(h.Name), "/")
		if name == "" || strings.HasPrefix(name, "include/") || strings.HasPrefix(name, "share/") {
			continue
		}
		if h.Typeflag != tar.TypeDir {
			if err := r.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				return err
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = r.MkdirAll(name, 0o755)
		case tar.TypeSymlink:
			err = r.Symlink(h.Linkname, name)
		case tar.TypeReg:
			var f *os.File
			if f, err = r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, h.FileInfo().Mode().Perm()); err == nil {
				_, err = io.Copy(f, tr)
				err = errors.Join(err, f.Close())
			}
		}
		if err != nil {
			return err
		}
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// onlyFile unpacks the first file of a .tar.gz.
func onlyFile(in io.Reader, path string) error {
	gz, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err != nil {
			return fmt.Errorf("the archive has no program in it: %w", err)
		}
		if h.Typeflag == tar.TypeReg {
			return copyTo(path, tr)
		}
	}
}
