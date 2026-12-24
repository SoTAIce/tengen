// Package move puts folders on another disk. A link stays behind where they
// were, so everything that names their files goes on working.
package move

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"narwhal/internal/sys"
)

// Size adds up the files below dir. Links are not followed, but dir may be one.
func Size(dir string) (bytes int64, files int) {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				bytes += info.Size()
				files++
			}
		}
		return nil
	})
	return
}

func inside(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Dir moves the folder dir to the path to, which must not exist or be empty,
// and leaves a link. If anything goes wrong, dir stays as it was. progress is
// told how many bytes are done.
func Dir(dir, to string, progress func(done, all int64)) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(to) {
		return fmt.Errorf("%s is not a full path", to)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	to = filepath.Clean(to)
	parent := filepath.Dir(to)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	if parent, err = filepath.EvalSymlinks(parent); err != nil {
		return err
	}
	to = filepath.Join(parent, filepath.Base(to))
	if inside(to, real) || inside(real, to) {
		return errors.New("one of the folders is inside the other")
	}
	if list, err := os.ReadDir(to); err == nil && len(list) > 0 {
		return fmt.Errorf("%s is not empty", to)
	} else if err == nil {
		if err := os.Remove(to); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	all, files := Size(real)
	if free, err := sys.Free(parent); err == nil && int64(free) < all+all/20 {
		return fmt.Errorf("not enough room in %s: %d MB are needed, %d MB are free", parent, (all+all/20)>>20, free>>20)
	}
	part := to + ".part"
	if err := os.RemoveAll(part); err != nil {
		return err
	}
	var done int64
	err = copyTree(real, part, func(n int64) {
		done += n
		if progress != nil {
			progress(done, all)
		}
	})
	if err == nil {
		if bytes, n := Size(part); bytes != all || n != files {
			err = fmt.Errorf("the copy is not complete: %d of %d files", n, files)
		}
	}
	if err == nil {
		err = os.Rename(part, to)
	}
	if err != nil {
		os.RemoveAll(part)
		return err
	}

	// From here on the copy is what counts.
	undo := func(err error) error { return errors.Join(err, os.RemoveAll(to)) }
	if real != dir { // dir is the link of an earlier move
		if err := os.Remove(dir); err != nil {
			return undo(err)
		}
		if err := sys.LinkDir(to, dir); err != nil {
			return undo(errors.Join(err, sys.LinkDir(real, dir)))
		}
		return leftover(real)
	}
	old := dir + ".old"
	if err := os.RemoveAll(old); err != nil {
		return undo(err)
	}
	if err := retry(func() error { return os.Rename(dir, old) }); err != nil {
		return undo(fmt.Errorf("a program still uses %s: %w", dir, err))
	}
	if err := sys.LinkDir(to, dir); err != nil {
		return undo(errors.Join(err, os.Rename(old, dir)))
	}
	return leftover(old)
}

// ErrLeftover is returned when all is moved, but the old files are still there.
var ErrLeftover = errors.New("the old files could not be deleted")

func leftover(dir string) error {
	// What links lead to is not ours to delete.
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && path != dir && sys.IsLink(path) {
			os.Remove(path)
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	if err := retry(func() error { return os.RemoveAll(dir) }); err != nil {
		return fmt.Errorf("%w, please delete %s yourself: %v", ErrLeftover, dir, err)
	}
	return nil
}

// retry gives programs that have just been closed time to let go.
func retry(f func() error) (err error) {
	for range 40 {
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

func copyTree(from, to string, wrote func(int64)) error {
	type stamp struct {
		path string
		info fs.FileInfo
	}
	var dirs []stamp
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case sys.IsLink(path) && path != from:
			err := copyLink(path, target)
			if err == nil && d.IsDir() {
				return fs.SkipDir
			}
			return err
		case d.IsDir():
			dirs = append(dirs, stamp{target, info})
			return os.MkdirAll(target, 0o700)
		case info.Mode().IsRegular():
			return copyFile(path, target, info, wrote)
		}
		return nil // sockets and the like belong to programs that run
	})
	for i := len(dirs) - 1; err == nil && i >= 0; i-- { // writing into them changed their times
		os.Chmod(dirs[i].path, dirs[i].info.Mode().Perm()|0o700)
		os.Chtimes(dirs[i].path, time.Time{}, dirs[i].info.ModTime())
	}
	return err
}

func copyLink(from, to string) error {
	target, err := os.Readlink(from)
	if err != nil {
		return err
	}
	full := target
	if !filepath.IsAbs(full) {
		full = filepath.Join(filepath.Dir(from), full)
	}
	if info, err := os.Stat(full); err == nil && info.IsDir() && filepath.IsAbs(target) {
		return sys.LinkDir(target, to)
	}
	if err := os.Symlink(target, to); err == nil {
		return nil
	}
	info, err := os.Stat(full) // Windows allows links to files only to some
	if err != nil {
		return nil // it leads nowhere
	}
	if info.IsDir() {
		return sys.LinkDir(full, to)
	}
	return copyFile(full, to, info, func(int64) {})
}

func copyFile(from, to string, info fs.FileInfo, wrote func(int64)) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	wrote(n)
	os.Chtimes(to, time.Time{}, info.ModTime())
	return os.Chmod(to, info.Mode().Perm())
}
