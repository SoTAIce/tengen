package gitx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Work passes between the copies of a lead and its helpers in commits that
// never reach the user's history, so hooks, signing and identity stay out of it.
func quiet(dir string, args ...string) (string, error) {
	return git(dir, append([]string{"-c", "user.name=Tengen", "-c", "user.email=tengen@localhost", "-c", "commit.gpgSign=false",
		"-c", "core.hooksPath=/dev/null"}, args...)...)
}

// Unresolved lists files of a merge that still contain conflict markers.
func Unresolved(dir string) ([]string, error) {
	files, err := list(dir, "diff", "--name-only", "--diff-filter=U", "-z")
	if err != nil {
		return nil, err
	}
	var out []string
	if refExists(dir, "MERGE_HEAD") { // "git add" makes Git forget the conflict, but not the markers
		ours, err := list(dir, "diff", "--name-only", "-z", "HEAD")
		if err != nil {
			return nil, err
		}
		theirs, err := list(dir, "diff", "--name-only", "-z", "MERGE_HEAD")
		if err != nil {
			return nil, err
		}
		for _, f := range ours { // what one side has as it is was in there before
			if slices.Contains(theirs, f) && !slices.Contains(files, f) {
				files = append(files, f)
			}
		}
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(dir, f))
		if err == nil && (bytes.HasPrefix(raw, []byte("<<<<<<< ")) || bytes.Contains(raw, []byte("\n<<<<<<< "))) {
			out = append(out, f)
		}
	}
	return out, nil
}

func list(dir string, args ...string) ([]string, error) {
	out, err := run(dir, nil, "git", args...)
	var names []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			names = append(names, f)
		}
	}
	return names, err
}

// Save commits everything in a worktree, also the outcome of a merge.
func Save(dir string) error {
	left, err := Unresolved(dir)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("resolve the conflict markers in %s first", strings.Join(left, ", "))
	}
	dirty, err := Dirty(dir)
	if err != nil || !dirty && !refExists(dir, "MERGE_HEAD") {
		return err
	}
	if _, err := git(dir, "add", "-A"); err != nil {
		return err
	}
	_, err = quiet(dir, "commit", "-q", "-m", "Work in progress")
	return err
}

// Head is the commit a worktree is on.
func Head(dir string) (string, error) { return git(dir, "rev-parse", "HEAD") }

// Changed names the files that differ between two commits.
func Changed(dir, from, to string) ([]string, error) {
	return list(dir, "diff", "--name-only", "-z", from, to)
}

// Pending names the commit after which a worktree holds something that branch
// does not have. taken is the last commit that was taken over from it, if any:
// the branch can lose its history when its work is delivered as one commit.
func Pending(dir, branch, taken string) (string, error) {
	base, err := git(dir, "merge-base", "HEAD", "refs/heads/"+branch)
	if err != nil || taken == "" || taken == base {
		return base, err
	}
	if _, err := git(dir, "merge-base", "--is-ancestor", base, taken); err == nil {
		return taken, nil
	}
	return base, nil
}

// Bring merges a branch into a worktree. With keep, conflicts stay in the files
// for the agent to resolve; without it, a merge that conflicts is undone.
func Bring(dir, branch string, keep bool) (conflicts []string, err error) {
	_, err = quiet(dir, "merge", "-q", "--no-edit", "refs/heads/"+branch)
	if err == nil || !refExists(dir, "MERGE_HEAD") {
		return nil, err
	}
	conflicts, listErr := list(dir, "diff", "--name-only", "--diff-filter=U", "-z")
	if listErr != nil {
		return nil, listErr
	}
	if !keep {
		if _, abortErr := git(dir, "merge", "--abort"); abortErr != nil {
			return nil, errors.Join(err, abortErr)
		}
	}
	return conflicts, nil
}

// Reset makes a worktree equal to a branch. Its own commits must be of no
// further use, and nothing in it uncommitted.
func Reset(dir, branch string) error {
	_, err := git(dir, "reset", "-q", "--hard", "refs/heads/"+branch)
	return err
}

// Deliver puts all work of a worktree into base as one commit and moves the
// worktree onto it. The main checkout only ever moves forward, in one step.
func Deliver(repo, worktree, base, message string) error {
	if err := mergeable(repo, base); err != nil {
		return err
	}
	if err := Save(worktree); err != nil {
		return err
	}
	conflicts, err := Bring(worktree, base, false)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("the original files have changed in the same places since this task began (%s), so nothing was applied", strings.Join(conflicts, ", "))
	}
	parent := "refs/heads/" + base
	if same, err := Changed(worktree, parent, "HEAD"); err != nil || len(same) == 0 {
		return err
	}
	commit, err := git(worktree, "commit-tree", "HEAD^{tree}", "-p", parent, "-m", message)
	if err != nil {
		return err
	}
	if err := advance(repo, commit); err != nil {
		return err
	}
	_, err = git(worktree, "reset", "-q", commit)
	return err
}

// covers fails if a commit brings files of which the user has some of their own
// in the main checkout that git ignores: it would write over them without a word.
func covers(repo, commit string) (head string, err error) {
	if head, err = Head(repo); err != nil {
		return "", err
	}
	from, err := git(repo, "merge-base", head, commit)
	if err != nil {
		return head, err
	}
	added, err := list(repo, "diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", from, commit)
	if err != nil {
		return head, err
	}
	var own []string
	for _, f := range added {
		if _, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(f))); err != nil || len(own) == mostChanges {
			continue
		}
		if _, err := git(repo, "check-ignore", "-q", "--", f); err == nil { // of others git takes care
			own = append(own, f)
		}
	}
	if len(own) > 0 {
		return head, &SyncError{"covers", strings.Join(own, ", ")}
	}
	return head, nil
}

// advance moves the main checkout forward to a commit, or leaves all as it was.
func advance(repo, commit string) error {
	old, err := covers(repo, commit)
	if err != nil {
		return err
	}
	if _, err = git(repo, "merge", "-q", "--ff-only", commit); err != nil {
		if now, _ := Head(repo); now == old {
			putBack(repo, old, commit)
		}
	}
	return err
}
