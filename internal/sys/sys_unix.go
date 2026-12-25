//go:build !windows

// Package sys holds what differs between operating systems.
package sys

import (
	"golang.org/x/sys/unix"

	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// ErrLocked means that another process holds the lock.
var ErrLocked = errors.New("locked by another process")

// Lock takes an exclusive lock on f until it is closed. Without wait it fails
// with ErrLocked when somebody else has it.
func Lock(f *os.File, wait bool) error {
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	err := syscall.Flock(int(f.Fd()), how)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}

// Become replaces this process by another program.
func Become(argv, env []string) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, argv, env)
}

// EnableEscapes makes the console understand escape sequences.
func EnableEscapes() {}

// Retry repeats f where files can be held for a moment by other programs.
func Retry(f func() error) error { return f() }

// Hidden tells whether the system hides this file besides by a dot.
func Hidden(string) bool { return false }

// Drives lists the tops of the file system when there are several.
func Drives() []string { return nil }

// LinkDir makes link another name for the folder dir.
func LinkDir(dir, link string) error { return os.Symlink(dir, link) }

// IsLink tells whether path is a link and not a folder of its own.
func IsLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// Free tells how many bytes fit on the disk of dir.
func Free(dir string) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(dir, &s); err != nil {
		return 0, err
	}
	return uint64(s.Bavail) * uint64(s.Bsize), nil
}

// Bind ends a program together with this one, where the system does not do so
// when their connection breaks.
func Bind(*os.Process) {}

// Group lets EndGroup end a program together with all that it has started.
func Group(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func EndGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// Documents is the folder in which the user keeps files.
func Documents() (string, error) {
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(user, "Documents")
	if _, err := os.Stat(dir); err != nil {
		return user, nil
	}
	return dir, nil
}
