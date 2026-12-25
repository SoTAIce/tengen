// Package gitx wraps the git command line for worktrees, diffs and commits.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"tengen/internal/sys"
)

const timeout = 2 * time.Minute

var program atomic.Pointer[string]

// Use sets the git to run.
func Use(path string) { program.Store(&path) }

// Program is the git that runs.
func Program() string {
	if p := program.Load(); p != nil {
		return *p
	}
	return "git"
}

func run(dir string, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return runIn(ctx, dir, env, name, args...)
}

func runIn(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	verb := args[0]
	exe := name
	if name == "git" {
		exe = Program()
		args = append([]string{"-c", "core.longpaths=true"}, args...) // Windows stops at 260 characters otherwise
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	// Never stop to ask for a password: nobody is watching this process.
	cmd.Env = append(os.Environ(), append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C.UTF-8"}, env...)...)
	if IsHidden(dir) {
		cmd.Env = append(cmd.Env, "GIT_DIR="+dir)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s %s: timed out", name, verb)
		}
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		if noName.MatchString(msg) {
			return "", &SyncError{Code: "who", Detail: msg}
		}
		return "", fmt.Errorf("%s %s: %s", name, verb, msg)
	}
	return out.String(), nil
}

// noName is what git says if it does not know who the user is.
var noName = regexp.MustCompile(`(?i)please tell me who you are|empty ident name|unable to auto-detect email address|no (name|email) was given`)

// SetName tells git who the user is, for all their repositories.
func SetName(name, email string) error {
	name, email = strings.TrimSpace(name), strings.TrimSpace(email)
	if name == "" || !strings.Contains(email, "@") || strings.ContainsAny(name+email, "\r\n<>") {
		return errors.New("give a name and an email address")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if _, err := git(home, "config", "--global", "user.name", name); err != nil {
		return err
	}
	_, err = git(home, "config", "--global", "user.email", email)
	return err
}

// Begin gives a repository without any commit an empty first one. Files that
// are there stay as they are.
func Begin(repo, message string) error {
	tree, err := git(repo, "mktree") // of nothing
	if err != nil {
		return err
	}
	commit, err := git(repo, "commit-tree", tree, "-m", message)
	if err != nil {
		return err
	}
	_, err = git(repo, "update-ref", "HEAD", commit, "")
	return err
}

func git(dir string, args ...string) (string, error) {
	out, err := run(dir, nil, "git", args...)
	return strings.TrimSpace(out), err
}

// MainRoot returns the main checkout of the repository that contains dir, also
// when dir is inside a linked worktree.
func MainRoot(dir string) (string, error) {
	out, err := git(dir, "worktree", "list", "--porcelain")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") {
			err = ErrNotRepo
		}
		return "", err
	}
	first, _, _ := strings.Cut(out, "\n")
	root := strings.TrimPrefix(first, "worktree ")
	if hidden := filepath.Join(root, ".git"); IsHidden(hidden) {
		return hidden, nil
	}
	if strings.Contains(strings.SplitN(out, "\n\n", 2)[0], "\nbare") {
		return "", errors.New("bare repositories are not supported")
	}
	return filepath.EvalSymlinks(root)
}

func HasCommits(dir string) bool {
	_, err := git(dir, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	return err == nil
}

// CurrentBranch is empty on a detached HEAD.
func CurrentBranch(dir string) string {
	out, _ := git(dir, "symbolic-ref", "-q", "HEAD")
	return strings.TrimPrefix(out, "refs/heads/")
}

func refExists(dir, ref string) bool {
	_, err := git(dir, "rev-parse", "--verify", "-q", ref+"^{commit}")
	return err == nil
}

// CheckBranch fails unless name is an existing local branch.
func CheckBranch(dir, name string) error {
	if name == "" || !refExists(dir, "refs/heads/"+name) {
		return fmt.Errorf("no local branch named %q", name)
	}
	return nil
}

// AddWorktree creates a new branch from base in a new worktree at path.
func AddWorktree(repo, path, branch, base string) error {
	if _, err := git(repo, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, err := git(repo, "worktree", "add", "--no-track", "-b", branch, path, "refs/heads/"+base)
	return err
}

func BranchExists(repo, branch string) bool { return refExists(repo, "refs/heads/"+branch) }

// RemoveWorktree deletes a worktree. Without force git refuses when it holds
// uncommitted work. The branch goes too, but only if base contains all of it;
// kept reports that it stayed.
func RemoveWorktree(repo, path, branch, base string, force bool) (kept bool, err error) {
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		_, err = git(repo, "worktree", "prune")
	} else {
		var refused error
		started := false
		args := []string{"worktree", "remove"}
		if force {
			args = append(args, "--force")
		}
		err = sys.Retry(func() error { // programs that are just ending may still hold files
			_, err := git(repo, append(args, path)...)
			if err != nil && started && strings.Contains(err.Error(), "is not a working tree") {
				return os.RemoveAll(path) // git had forgotten it before it could delete all files
			}
			started = true
			if err != nil && !force {
				if dirty, dirtyErr := Dirty(path); dirtyErr == nil && dirty {
					refused, err = err, nil // for good
				}
			}
			return err
		})
		err = errors.Join(refused, err)
	}
	if err != nil {
		return false, err
	}
	if !BranchExists(repo, branch) {
		return false, nil
	}
	if _, err := git(repo, "merge-base", "--is-ancestor", "refs/heads/"+branch, "refs/heads/"+base); err != nil {
		return true, nil
	}
	_, err = git(repo, "branch", "-D", branch)
	return err != nil, nil
}

// RepairWorktrees tells a repository and its worktrees where they are after any
// of them has been moved.
func RepairWorktrees(repo string, paths []string) error {
	_, err := git(repo, append([]string{"worktree", "repair"}, paths...)...)
	return err
}

// Dirty reports uncommitted or untracked files.
func Dirty(dir string) (bool, error) {
	out, err := git(dir, "status", "--porcelain")
	return out != "", err
}

// Commit stages everything and commits it.
func Commit(dir, message string) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("commit message is empty")
	}
	dirty, err := Dirty(dir)
	if err != nil {
		return err
	}
	if !dirty {
		return errors.New("nothing to commit")
	}
	if _, err := git(dir, "add", "-A"); err != nil {
		return err
	}
	_, err = git(dir, "commit", "-m", message)
	return err
}

// Mergeable fails if nothing can be put into base now.
func Mergeable(repo, base string) error { return mergeable(repo, base) }

// mergeable fails unless the main checkout is on base and clean.
func mergeable(repo, base string) error {
	if cur := CurrentBranch(repo); cur != base {
		return fmt.Errorf("the main checkout is on %q, switch it to %q first", cur, base)
	}
	out, err := git(repo, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return err
	}
	if out != "" {
		return errors.New("the main checkout has uncommitted changes")
	}
	return nil
}

// Merge merges branch into base in the main checkout. It never leaves a
// half-finished merge behind.
func Merge(repo, branch, base string) error {
	if err := mergeable(repo, base); err != nil {
		return err
	}
	old, err := covers(repo, "refs/heads/"+branch)
	if err != nil {
		return err
	}
	if _, err := git(repo, "merge", "--no-edit", "refs/heads/"+branch); err != nil {
		if new, _ := git(repo, "rev-parse", "refs/heads/"+branch); isAncestor(repo, old, new) {
			putBack(repo, old, new)
		}
		if refExists(repo, "MERGE_HEAD") {
			if _, abortErr := git(repo, "merge", "--abort"); abortErr != nil {
				return errors.Join(err, abortErr)
			}
		}
		return fmt.Errorf("merge aborted, nothing changed: %w", err)
	}
	return nil
}

// Files lists what is in a working tree, without what git ignores and without
// what is deleted. more is true if there are too many to show.
func Files(dir string) (files []string, more bool, err error) {
	all, err := list(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, false, err
	}
	gone, err := list(dir, "ls-files", "-z", "--deleted")
	if err != nil {
		return nil, false, err
	}
	slices.Sort(all)
	slices.Sort(gone)
	for _, f := range slices.Compact(all) {
		if _, no := slices.BinarySearch(gone, f); no {
			continue
		}
		if len(files) == mostFiles {
			return files, true, nil
		}
		files = append(files, f)
	}
	return files, false, nil
}

const mostFiles = 20000

// Diff compares the working tree, untracked files included, with the point
// where it left base. An empty base means HEAD.
func Diff(dir, base string) (*DiffResult, error) {
	from := "HEAD"
	if base != "" {
		mb, err := git(dir, "merge-base", "HEAD", "refs/heads/"+base)
		if err != nil {
			return nil, err
		}
		from = mb
	}
	return DiffFrom(dir, from)
}

// DiffFrom compares the working tree, untracked files included, with a commit.
func DiffFrom(dir, from string) (*DiffResult, error) {
	// A copy of the index lets untracked files show up without touching the real one.
	index, err := git(dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return nil, err
	}
	tmpDir, err := os.MkdirTemp("", "tengen-index-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	tmp := filepath.Join(tmpDir, "index")
	if err := copyFile(index, tmp); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	// Git looks closer at files that are as new as the index. A newer copy of it
	// would hide what was changed right after it was written.
	if i, err := os.Stat(index); err == nil {
		os.Chtimes(tmp, i.ModTime(), i.ModTime())
	}
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if _, err := run(dir, env, "git", "add", "--intent-to-add", "--all", "."); err != nil {
		return nil, err
	}
	out, err := run(dir, env, "git", "-c", "core.quotepath=false", "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false",
		"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--find-renames", "--src-prefix=a/", "--dst-prefix=b/", from, "--")
	if err != nil {
		return nil, err
	}
	res := ParseDiff(out)
	res.Base = from
	if n, err := git(dir, "rev-list", "--count", from+"..HEAD"); err == nil {
		fmt.Sscan(n, &res.Commits)
	}
	res.Dirty, err = Dirty(dir)
	return res, err
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
