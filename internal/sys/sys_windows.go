// Package sys holds what differs between operating systems.
package sys

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrLocked means that another process holds the lock.
var ErrLocked = errors.New("locked by another process")

// Lock takes an exclusive lock on f until it is closed. Without wait it fails
// with ErrLocked when somebody else has it.
func Lock(f *os.File, wait bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return ErrLocked
	}
	return err
}

// Become runs another program in place of this one. Windows cannot replace a
// process, so this one stays until the other ends, and ends the same way.
func Become(argv, env []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, os.Stdin, os.Stdout, os.Stderr
	signal.Ignore(os.Interrupt) // Ctrl+C is for the other program
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return err
	}
	os.Exit(cmd.ProcessState.ExitCode())
	return nil
}

// EnableEscapes makes the console understand escape sequences.
func EnableEscapes() {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil {
		windows.SetConsoleMode(h, mode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	}
}

// Retry repeats f for a while when it fails: virus scanners and programs that
// are just ending hold files for a moment.
func Retry(f func() error) error {
	err := f()
	for wait := 50 * time.Millisecond; err != nil && wait < 2*time.Second; wait *= 2 {
		time.Sleep(wait)
		err = f()
	}
	return err
}

// Hidden tells whether the system hides this file besides by a dot.
func Hidden(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	a, err := windows.GetFileAttributes(p)
	return err == nil && a&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0
}

// Drives lists the tops of the file system when there are several.
func Drives() (out []string) {
	mask, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if mask&(1<<i) != 0 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return
}

// LinkDir makes link another name for the folder dir. Symbolic links need a
// privilege that users normally do not have, a junction does not.
func LinkDir(dir, link string) error {
	works := func() bool { info, err := os.Stat(link); return err == nil && info.IsDir() }
	if os.Symlink(dir, link) == nil && works() {
		return nil
	}
	os.Remove(link) // a link that does not work
	why := junction(dir, link)
	if why == nil && works() {
		return nil
	}
	os.Remove(link)
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /c mklink /J "` + link + `" "` + dir + `"`}
	if out, err := cmd.CombinedOutput(); err != nil || !works() {
		return errors.Join(fmt.Errorf("cannot link %s: %s", link, strings.TrimSpace(string(out))), err, why)
	}
	return nil
}

// junction makes link lead to dir. Unlike other links it needs no rights.
func junction(dir, link string) error {
	if err := os.Mkdir(link, 0o700); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	full, err := windows.UTF16FromString(`\??\` + strings.TrimSuffix(dir, `\`) + `\`)
	if err != nil {
		return err
	}
	shown, err := windows.UTF16FromString(dir)
	if err != nil {
		return err
	}
	// A REPARSE_DATA_BUFFER with a mount point: where the two names begin and how
	// long they are, in bytes, and then the names, each with a zero behind it.
	size := func(s []uint16) uint16 { return uint16(2 * len(s)) }
	data := []uint16{0, size(full) - 2, size(full), size(shown) - 2}
	data = append(append(data, full...), shown...)
	buf := append([]uint16{uint16(windows.IO_REPARSE_TAG_MOUNT_POINT & 0xffff), uint16(windows.IO_REPARSE_TAG_MOUNT_POINT >> 16), size(data), 0}, data...)
	var n uint32
	return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, (*byte)(unsafe.Pointer(&buf[0])), uint32(size(buf)), nil, 0, &n, nil)
}

// IsLink tells whether path is a link or junction and not a folder of its own.
func IsLink(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := syscall.GetFileAttributes(p)
	return err == nil && attrs&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// Free tells how many bytes fit on the disk of dir.
func Free(dir string) (bytes uint64, err error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	err = windows.GetDiskFreeSpaceEx(p, &bytes, nil, nil)
	return
}

var helpers = sync.OnceValue(func() windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return job
})

// Bind ends a program, and what it has started, together with this one. It is
// for programs that run in the background without a terminal.
func Bind(p *os.Process) {
	if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid)); err == nil {
		windows.AssignProcessToJobObject(helpers(), h)
		windows.CloseHandle(h)
	}
}

// Group lets EndGroup end a program together with all that it has started.
func Group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

func EndGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(cmd.Process.Pid))
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		kill.Run()
	}
}

// Documents is the folder in which the user keeps files. If all in it goes to
// OneDrive, it is the one above: a repository there would be uploaded with
// every change, and its files are often locked.
func Documents() (string, error) {
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		return user, nil
	}
	for _, name := range []string{"OneDrive", "OneDriveCommercial", "OneDriveConsumer"} {
		if cloud := os.Getenv(name); cloud != "" && strings.HasPrefix(strings.ToLower(dir)+`\`, strings.ToLower(filepath.Clean(cloud))+`\`) {
			return user, nil
		}
	}
	return dir, nil
}
