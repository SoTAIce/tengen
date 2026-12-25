package gitx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"tengen/internal/sys"
)

// A mark is a commit that nobody sees: its files are those of a worktree at one
// moment, with everything that was not committed, and its parent is the commit
// that the worktree was on. A name under markRefs keeps it. These names belong
// to the repository, because "git gc" throws away what only a worktree names.
const markRefs = "refs/tengen/marks/"

// Mark keeps the state of a worktree under a name. It gives up after limit.
func Mark(dir, name string, limit time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	commit, err := present(ctx, dir)
	if err != nil {
		return "", err
	}
	return commit, Keep(dir, name, commit)
}

func present(ctx context.Context, dir string) (string, error) {
	tree, err := treeIn(ctx, dir)
	if err != nil {
		return "", err
	}
	return quiet(dir, "commit-tree", tree, "-p", "HEAD", "-m", "What was here before a message")
}

// Present is a mark without a name, which is only good for a moment.
func Present(dir string) (string, error) { return present(context.Background(), dir) }

// Keep gives a commit a name like that of a mark.
func Keep(dir, name, commit string) error {
	_, err := git(dir, "update-ref", markRefs+name, commit)
	return err
}

// DropMarks forgets a mark, or all of a folder of names if name ends with a slash.
func DropMarks(repo, name string) error {
	refs := []string{markRefs + name}
	if strings.HasSuffix(name, "/") {
		out, err := git(repo, "for-each-ref", "--format=%(refname)", strings.TrimSuffix(markRefs+name, "/"))
		if err != nil {
			return err
		}
		refs = strings.Fields(out)
	}
	var errs []error
	for _, ref := range refs {
		_, err := git(repo, "update-ref", "-d", ref)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Unlike names the files that are not as they were in a mark.
func Unlike(dir, mark string) ([]string, error) {
	tree, err := Tree(dir)
	if err != nil {
		return nil, err
	}
	return list(dir, "diff", "--name-only", "--no-renames", "-z", mark, tree)
}

// GoBack makes a worktree what it was in a mark: the files, new ones and those
// that are gone included, and the branch it was on with the commit that this
// had. What Git ignores stays. After an error some files can be back already.
func GoBack(dir, mark, branch string) error {
	before, err := git(dir, "rev-parse", "--verify", mark+"^1")
	if err != nil {
		return err
	}
	if CurrentBranch(dir) != branch { // which must not get the commits of the other one
		if branch == "" {
			_, err = git(dir, "update-ref", "--no-deref", "HEAD", before)
		} else {
			_, err = git(dir, "symbolic-ref", "HEAD", "refs/heads/"+branch)
		}
		if err != nil {
			return err
		}
	}
	return sys.Retry(func() error { // programs that are just ending may still hold files
		// So that Git knows the new files, and takes them away.
		if _, err := git(dir, "add", "-A", "."); err != nil {
			return held(err)
		}
		if _, err := git(dir, "read-tree", "-u", "--reset", mark); err != nil {
			return held(err)
		}
		_, err := git(dir, "reset", "-q", before) // also ends a merge that was going on
		if left, e := Unlike(dir, mark); err == nil && e == nil && len(left) > 0 {
			return fmt.Errorf("%w: %s", ErrHeld, left[0])
		}
		return err
	})
}

// ErrHeld is returned when other programs do not let go of files.
var ErrHeld = errors.New("another program is using files of this conversation")

func held(err error) error {
	for _, s := range []string{"unlink", "Permission denied", "unable to create file", "Invalid argument", "being used by another"} {
		if strings.Contains(err.Error(), s) {
			return fmt.Errorf("%w: %w", ErrHeld, err)
		}
	}
	return err
}
