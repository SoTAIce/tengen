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
	all, _ := Size(real)
	if free, err := sys.Free(parent); err == nil && int64(free) < all+all/20 {
		return fmt.Errorf("not enough room in %s: %d MB are needed, %d MB are free", parent, (all+all/20)>>20, free>>20)
	}
	part, err := os.MkdirTemp(parent, filepath.Base(to)+".part-*")
	if err != nil {
		return err
	}
	var done int64
	c := &copier{from: real, link: dir, seen: map[string]stamp{}, wrote: func(n int64) {
		if done += n; progress != nil {
			progress(min(done, all), all)
		}
	}}
	if err = c.tree(real, part); err == nil {
		err = os.Rename(part, to)
	}
	if err != nil {
		os.RemoveAll(part)
		return err
	}

	undo := func(errs ...error) error { return errors.Join(append(errs, os.RemoveAll(to))...) }
	moved := sys.IsLink(dir) // by an earlier move; real is not dir also when a folder above it is a link
	source := dir
	if moved {
		source = real
	}
	old, err := unused(source + ".old")
	if err != nil {
		return undo(err)
	}
	if err := retry(func() error { return os.Rename(source, old) }); err != nil {
		return undo(fmt.Errorf("a program still uses %s: %w", source, err))
	}
	// Nobody finds the old files any more. What was written since they were
	// copied is copied now.
	c.wrote = func(int64) {}
	if err := c.tree(old, to); err != nil {
		return undo(err, os.Rename(old, source))
	}
	if moved {
		if err := os.Remove(dir); err != nil {
			return undo(err, os.Rename(old, source))
		}
	}
	if err := sys.LinkDir(to, dir); err != nil {
		err = undo(err, os.Rename(old, source))
		if moved {
			err = errors.Join(err, sys.LinkDir(real, dir))
		}
		return err
	}
	if err := c.tree(old, to); err != nil { // by a program that had a file open
		return fmt.Errorf("%w, they are in %s: %v", ErrLeftover, old, err)
	}
	return leftover(old)
}

// unused finds a name that does not exist yet.
func unused(name string) (string, error) {
	for i := 1; i < 1000; i++ {
		if _, err := os.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, nil
		} else if err != nil {
			return "", err
		}
		name = fmt.Sprintf("%s%d", strings.TrimRight(name, "0123456789"), i)
	}
	return "", errors.New("no name is free for the old files")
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

type stamp struct {
	size int64
	time time.Time
}

// copier copies a folder, and when asked again what has changed since.
type copier struct {
	from  string // where the files really are at first
	link  string // the path that will always lead to them
	seen  map[string]stamp
	wrote func(int64)
}

func (c *copier) tree(from, to string) error {
	type folder struct {
		path string
		info fs.FileInfo
	}
	var dirs []folder
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path != from {
				return nil // deleted meanwhile
			}
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) && path != from {
			return nil
		} else if err != nil {
			return err
		}
		switch {
		case sys.IsLink(path) && path != from:
			if _, there := c.seen[rel]; !there {
				os.Remove(target)
				if err := c.copyLink(path, target); err != nil {
					return err
				}
				c.seen[rel] = stamp{}
			}
			if d.IsDir() {
				return fs.SkipDir
			}
		case d.IsDir():
			dirs = append(dirs, folder{target, info})
			return os.MkdirAll(target, 0o700)
		case info.Mode().IsRegular():
			now := stamp{info.Size(), info.ModTime()}
			before, there := c.seen[rel]
			if there && before.size == now.size && before.time.Equal(now.time) {
				return nil
			}
			if there {
				os.Chmod(target, 0o600) // Windows deletes nothing that is read-only
			}
			if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := copyFile(path, target, info, c.wrote); err != nil {
				return err
			}
			c.seen[rel] = now
		}
		return nil // sockets and the like belong to programs that run
	})
	for i := len(dirs) - 1; err == nil && i >= 0; i-- { // writing into them changed their times
		os.Chmod(dirs[i].path, dirs[i].info.Mode().Perm()|0o700)
		os.Chtimes(dirs[i].path, time.Time{}, dirs[i].info.ModTime())
	}
	return err
}

func (c *copier) copyLink(from, to string) error {
	target, err := os.Readlink(from)
	if err != nil {
		return err
	}
	full := target
	if !filepath.IsAbs(full) {
		full = filepath.Join(filepath.Dir(from), full)
	} else if inside(target, c.from) { // these files will be gone from there
		rel, err := filepath.Rel(c.from, target)
		if err != nil {
			return err
		}
		target = filepath.Join(c.link, rel)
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
