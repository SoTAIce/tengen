package tools

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"narwhal/internal/sys"
)

// Antigravity is where Google publishes which build of its CLI is the newest,
// one file for each system. Its own install scripts read the same files.
var Antigravity = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/"

func binary(home, id, command string) string {
	if windows {
		command += ".exe"
	}
	return filepath.Join(root(home), id, command)
}

// installedElsewhere looks where the vendors' installers and package managers
// put commands. Those folders are often missing from PATH, or are in it only
// after the next sign-in.
func installedElsewhere(command string) string {
	if filepath.Base(command) != command {
		return ""
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	dirs := []string{filepath.Join(user, ".local", "bin")}
	switch runtime.GOOS {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		dirs = append(dirs, filepath.Join(local, "Programs", "OpenAI", "Codex", "bin"), filepath.Join(local, "agy", "bin"),
			filepath.Join(os.Getenv("APPDATA"), "npm"), filepath.Join(local, "pnpm"))
	case "darwin":
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	for _, dir := range append(dirs, filepath.Join(user, ".volta", "bin"), filepath.Join(user, ".bun", "bin")) {
		if !filepath.IsAbs(dir) {
			continue // the variable is not set
		}
		if path, err := exec.LookPath(filepath.Join(dir, command)); err == nil {
			return path
		}
	}
	return ""
}

// InstallBinary fetches the newest build that manifests names, a single program.
func InstallBinary(ctx context.Context, home, id, manifests, command string, update bool, out io.Writer) error {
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
	resp, err := get(ctx, manifests+runtime.GOOS+"_"+runtime.GOARCH+".json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var m struct{ Version, URL, SHA512 string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil || m.URL == "" || m.SHA512 == "" {
		return errors.Join(err, errors.New("the list of releases cannot be read"))
	}
	fmt.Fprintf(out, "Downloading %s %s…\n", command, m.Version)
	body, err := get(ctx, m.URL)
	if err != nil {
		return err
	}
	defer body.Body.Close()
	file, err := os.CreateTemp(root(home), "."+id+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	sum := sha512.New()
	if _, err := io.Copy(io.MultiWriter(file, sum), body.Body); err != nil {
		return err
	}
	if !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), m.SHA512) {
		return errors.New("the checksum does not match")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tmp, dst, old := filepath.Join(root(home), "."+id+".new"), filepath.Join(root(home), id), filepath.Join(root(home), "."+id+".old")
	if err := errors.Join(os.RemoveAll(tmp), os.RemoveAll(old), os.Mkdir(tmp, 0o700)); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	program := filepath.Join(tmp, filepath.Base(binary(home, id, command)))
	if strings.HasSuffix(m.URL, ".tar.gz") {
		err = onlyFile(file, program)
	} else {
		err = copyTo(program, file)
	}
	if err != nil {
		return err
	}
	version, err := exec.CommandContext(ctx, program, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s was downloaded but does not start: %w\n%s", command, err, version)
	}
	if err := swap(tmp, dst, old); err != nil {
		return err
	}
	fmt.Fprintf(out, "Installed %s %s\n", command, lastLine(version))
	return nil
}

// swap puts a finished folder in the place of an older one.
func swap(tmp, dst, old string) error {
	if _, err := os.Stat(dst); err == nil {
		if err := sys.Retry(func() error { return os.Rename(dst, old) }); err != nil {
			return fmt.Errorf("the old version is in use, end its conversations first: %w", err)
		}
	}
	if err := sys.Retry(func() error { return os.Rename(tmp, dst) }); err != nil {
		return errors.Join(err, os.Rename(old, dst))
	}
	os.RemoveAll(old)
	return nil
}

func copyTo(path string, in io.Reader) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, in)
	return errors.Join(err, f.Close())
}
