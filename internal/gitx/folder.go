package gitx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A plain folder gets a hidden repository outside of it, whose work tree is the
// folder. Everything else then works as for a Git repository, and nothing is
// added to the folder itself. The functions of this package take the path of
// the hidden repository in place of a checkout.
const hiddenExt = ".shadow"

const (
	maxFolderFiles = 50_000
	maxFolderBytes = 1 << 30
	folderBranch   = "main"
)

// ErrNotRepo means that a directory is not inside a Git repository.
var ErrNotRepo = errors.New("not a Git repository")

// HiddenPath is where the hidden repository of the folder called name is kept
// in dir. It has the usual layout and name, because agents remember by that
// which repositories they may trust, and show it when they ask.
func HiddenPath(dir, id, name string) string { return filepath.Join(dir, id+hiddenExt, name, ".git") }

// IsHidden tells whether dir is a hidden repository.
func IsHidden(dir string) bool { return filepath.Base(dir) == ".git" && HiddenID(dir) != "" }

// HiddenID is the id that HiddenPath was given.
func HiddenID(dir string) string {
	id, ok := strings.CutSuffix(filepath.Base(filepath.Dir(filepath.Dir(dir))), hiddenExt)
	if !ok {
		return ""
	}
	return id
}

// RemoveHidden forgets a folder. The folder itself stays as it is.
func RemoveHidden(dir string) error {
	if !IsHidden(dir) {
		return fmt.Errorf("%s is not a hidden repository", dir)
	}
	return os.RemoveAll(filepath.Dir(filepath.Dir(dir)))
}

// InitFolder makes the hidden repository for folder and takes the first
// snapshot. It returns the branch that snapshots go to.
func InitFolder(hidden, folder string) (string, error) {
	if err := os.MkdirAll(hidden, 0o700); err != nil {
		return "", err
	}
	err := initFolder(hidden, folder)
	if err != nil {
		RemoveHidden(hidden)
	}
	return folderBranch, err
}

func initFolder(hidden, folder string) error {
	if _, err := git(hidden, "init", "-q", "--bare"); err != nil {
		return err
	}
	for _, kv := range [][2]string{
		{"core.bare", "false"}, {"core.worktree", filepath.ToSlash(folder)},
		// The user may have no Git identity, and hooks, signing and ignored
		// files are set up for repositories, not for this.
		{"user.name", "Narwhal"}, {"user.email", "narwhal@localhost"}, {"commit.gpgSign", "false"},
		{"core.hooksPath", "/dev/null"}, {"core.excludesFile", "/dev/null"}, {"core.compression", "1"},
		{"core.autocrlf", "false"}, {"core.safecrlf", "false"}, {"gc.auto", "0"},
	} {
		if _, err := git(hidden, "config", kv[0], kv[1]); err != nil {
			return err
		}
	}
	for name, text := range map[string]string{
		"exclude":    ".DS_Store\nThumbs.db\ndesktop.ini\n~$*\nnode_modules/\n.venv/\n__pycache__/\n",
		"attributes": "* -text -filter -ident -working-tree-encoding\n", // files come back byte for byte
	} {
		if err := os.MkdirAll(filepath.Join(hidden, "info"), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(hidden, "info", name), []byte(text), 0o600); err != nil {
			return err
		}
	}
	if _, err := git(hidden, "symbolic-ref", "HEAD", "refs/heads/"+folderBranch); err != nil {
		return err
	}
	return Snapshot(hidden)
}

// Snapshot records what the folder of a hidden repository contains now.
func Snapshot(hidden string) error {
	folder, err := git(hidden, "config", "core.worktree")
	if err != nil {
		return err
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return fmt.Errorf("the folder %s is not there", folder)
	}
	if err := checkNew(hidden, folder); err != nil {
		return err
	}
	if _, err := git(hidden, "add", "-A"); err != nil {
		return err
	}
	if HasCommits(hidden) {
		if dirty, err := Dirty(hidden); err != nil || !dirty {
			return err
		}
	}
	_, err = git(hidden, "commit", "-q", "--allow-empty", "-m", "Snapshot")
	return err
}

// checkNew looks at files that are not recorded yet, before they are copied.
func checkNew(hidden, folder string) error {
	out, err := run(hidden, nil, "git", "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	files, size := 0, int64(0)
	for _, name := range strings.Split(out, "\x00") {
		if name == "" {
			continue
		}
		if strings.HasSuffix(name, "/") { // how git lists a repository inside
			return fmt.Errorf("%s inside this folder is a Git repository of its own, add that one instead", strings.TrimSuffix(name, "/"))
		}
		files++
		if info, err := os.Lstat(filepath.Join(folder, name)); err == nil {
			size += info.Size()
		}
		if files > maxFolderFiles || size > maxFolderBytes {
			return fmt.Errorf("this folder is too large (the limit is %d files and %d GB), pick a smaller one inside it", maxFolderFiles, maxFolderBytes>>30)
		}
	}
	return nil
}

// Update merges base into the branch of a worktree. Conflicts show up here,
// before anything touches the folder of the user.
func Update(worktree, base string) error {
	if _, err := git(worktree, "merge", "--no-edit", "refs/heads/"+base); err != nil {
		if refExists(worktree, "MERGE_HEAD") {
			if _, abortErr := git(worktree, "merge", "--abort"); abortErr != nil {
				return errors.Join(err, abortErr)
			}
		}
		return fmt.Errorf("the folder has changed in the same places since this task began, so nothing was applied: %w", err)
	}
	return nil
}

func DeleteBranch(repo, branch string) error {
	_, err := git(repo, "branch", "-D", branch)
	return err
}
