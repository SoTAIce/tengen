package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// Windows comes without Git. This is the small edition (MinGit) that the Git
// for Windows project publishes for use by other programs. It runs on ARM too.
const (
	gitVersion = "2.56.1.2"
	gitSum     = "519e9e1401652d53cd4ddb08f2136115d3be522e091764bbf1eeb028950e2019"
)

// GitURL is where it is downloaded from.
var GitURL = "https://api.nuget.org/v3-flatcontainer/git-windows-minimal/" + gitVersion + "/git-windows-minimal." + gitVersion + ".nupkg"

func ownGit(home string) string { return filepath.Join(root(home), "git", "cmd", "git.exe") }

// Git returns the git program to use, or nothing. The user's own wins.
func Git(home string) string {
	if path, err := exec.LookPath("git"); err == nil {
		return path
	}
	if windows {
		if _, err := os.Stat(ownGit(home)); err == nil {
			return ownGit(home)
		}
	}
	return ""
}

// Shell returns a POSIX shell for setup scripts. On Windows it is part of Git.
func Shell(git string) (string, error) {
	if !windows {
		return "/bin/sh", nil
	}
	top := filepath.Dir(filepath.Dir(git))
	for _, sub := range []string{`usr\bin\sh.exe`, `bin\sh.exe`, `..\usr\bin\sh.exe`} {
		if path := filepath.Join(top, sub); git != "" {
			if _, err := os.Stat(path); err == nil {
				return path, nil
			}
		}
	}
	return "", errors.New("the setup script needs the shell of Git for Windows, which was not found")
}

// InstallGit downloads Git on Windows.
func InstallGit(ctx context.Context, home string, out io.Writer) error {
	if !windows {
		return errors.New("git is not installed")
	}
	if err := os.MkdirAll(root(home), 0o700); err != nil {
		return err
	}
	unlock, err := lock(home)
	if err != nil {
		return err
	}
	defer unlock()
	if Git(home) != "" {
		return nil
	}
	fmt.Fprintln(out, "Downloading Git…")
	return fetch(ctx, home, "git", GitURL, gitSum, func(f *os.File, dir string) error { return unzip(f, dir, "tools/") })
}
