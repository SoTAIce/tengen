package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Tree names the state of all files in a worktree, untracked ones included.
func Tree(dir string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return treeIn(ctx, dir)
}

func treeIn(ctx context.Context, dir string) (string, error) {
	index, err := git(dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	tmpDir, err := os.MkdirTemp("", "tengen-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	tmp := filepath.Join(tmpDir, "index")
	if err := copyFile(index, tmp); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if i, err := os.Stat(index); err == nil { // see DiffFrom
		os.Chtimes(tmp, i.ModTime(), i.ModTime())
	}
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if _, err := runIn(ctx, dir, env, "git", "add", "-A", "."); err != nil {
		return "", err
	}
	out, err := runIn(ctx, dir, env, "git", "write-tree")
	return strings.TrimSpace(out), err
}

// Behind tells whether base has got commits that a worktree does not have.
func Behind(dir, base string) (bool, error) {
	out, err := git(dir, "rev-list", "--count", "HEAD..refs/heads/"+base)
	return out != "0", err
}

func isAncestor(dir, a, b string) bool {
	_, err := git(dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// Undo takes what came into base between two commits out of it again, as a new
// commit. What was changed since then stays; if that is in the same places,
// nothing happens. again is a commit on top, called name, with which it would be back.
func Undo(repo, base, before, after, message, name string) (again string, err error) {
	if err := mergeable(repo, base); err != nil {
		return "", err
	}
	if !isAncestor(repo, after, "HEAD") {
		return "", errors.New("the history has changed since then, so this cannot be taken back here")
	}
	inverse, err := quiet(repo, "commit-tree", before+"^{tree}", "-p", after, "-m", message)
	if err != nil {
		return "", err
	}
	// Not in the main checkout, which would be left half done if it failed.
	tmp, err := os.MkdirTemp("", "tengen-undo-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	place := filepath.Join(tmp, "copy")
	if _, err := git(repo, "worktree", "add", "-q", "--detach", place, "HEAD"); err != nil {
		return "", err
	}
	defer git(repo, "worktree", "remove", "--force", place)
	if _, err := quiet(place, "cherry-pick", "-n", inverse); err != nil {
		conflicts, _ := list(place, "diff", "--name-only", "--diff-filter=U", "-z")
		if len(conflicts) == 0 {
			return "", err
		}
		return "", fmt.Errorf("the same places were changed since then: %s", strings.Join(conflicts, ", "))
	}
	tree, err := git(place, "write-tree")
	if err != nil {
		return "", err
	}
	if now, err := git(repo, "rev-parse", "HEAD^{tree}"); err != nil || now == tree {
		return "", errors.Join(err, errors.New("none of it is there any more"))
	}
	undone, err := git(repo, "commit-tree", tree, "-p", "HEAD", "-m", message)
	if err != nil {
		return "", err
	}
	if again, err = git(repo, "commit-tree", "HEAD^{tree}", "-p", undone, "-m", name); err != nil {
		return "", err
	}
	return again, advance(repo, undone)
}

// Follow brings a commit into a worktree. If that does not work out, the
// worktree stays as it was.
func Follow(dir, commit string) error {
	_, err := quiet(dir, "merge", "-q", "--no-edit", commit)
	if err != nil && refExists(dir, "MERGE_HEAD") {
		_, abortErr := git(dir, "merge", "--abort")
		return errors.Join(err, abortErr)
	}
	return err
}

func remoteOf(dir string) string {
	remotes, _ := git(dir, "remote")
	if list := strings.Fields(remotes); len(list) > 0 && !contains(list, "origin") {
		return list[0]
	}
	return "origin"
}
