package term

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// process is a program in its own pseudo console (ConPTY, Windows 10 1809 and
// later). A job holds it with everything it starts, and ends all of that when
// Narwhal ends for any reason.
type process struct {
	in, out   *os.File
	con       windows.Handle
	proc, job windows.Handle

	mu   sync.Mutex // guards con, which must not be used after closing
	gone bool
}

func startProcess(o Options, cols, rows uint16) (p *process, err error) {
	path, err := lookPath(o.Argv[0], o.Env)
	if err != nil {
		return nil, err
	}
	var undo []func()
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
		}
	}()
	var conIn, conOut, in, out windows.Handle
	if err := windows.CreatePipe(&conIn, &in, nil, 0); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(conIn)
	undo = append(undo, func() { windows.CloseHandle(in) })
	if err := windows.CreatePipe(&out, &conOut, nil, 0); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(conOut)
	undo = append(undo, func() { windows.CloseHandle(out) })
	var con windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, conIn, conOut, 0, &con); err != nil {
		return nil, fmt.Errorf("this Windows version has no pseudo console, 10 (1809) or later is needed: %w", err)
	}
	undo = append(undo, func() { windows.ClosePseudoConsole(con) })

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&con)), unsafe.Sizeof(con)); err != nil {
		return nil, err
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrs.List()
	// Empty handles, or the program would write to where Narwhal itself does.
	si.Flags = windows.STARTF_USESTDHANDLES

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	undo = append(undo, func() { windows.CloseHandle(job) })
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, err
	}

	app, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(o.Argv))
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(o.Dir)
	if err != nil {
		return nil, err
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if err := windows.CreateProcess(app, line, nil, nil, false, flags, envBlock(o.Env), dir, &si.StartupInfo, &pi); err != nil {
		return nil, fmt.Errorf("start %s: %w", path, err)
	}
	defer windows.CloseHandle(pi.Thread)
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		return nil, err
	}
	windows.ResumeThread(pi.Thread)
	return &process{in: os.NewFile(uintptr(in), "conin"), out: os.NewFile(uintptr(out), "conout"), con: con, proc: pi.Process, job: job}, nil
}

// lookPath finds a program like exec.LookPath, in the PATH it will run with.
// Batch files are refused: cmd.exe would interpret the text of a task.
func lookPath(name string, env []string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil && !strings.ContainsAny(name, `\/:`) {
		for _, kv := range env {
			if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PATH") {
				for _, dir := range filepath.SplitList(v) {
					if p, e := exec.LookPath(filepath.Join(dir, name)); e == nil {
						path, err = p, nil
					}
				}
			}
		}
	}
	if err != nil {
		return "", err
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".cmd" || ext == ".bat" {
		return "", fmt.Errorf("%s is a batch file, name the program it starts instead", path)
	}
	return path, nil
}

// envBlock builds the environment in the form CreateProcess takes. The last of
// several entries counts, and names do not depend on case.
func envBlock(env []string) *uint16 {
	last := map[string]string{}
	for _, kv := range env {
		i := strings.IndexByte(kv, '=')
		if i == 0 { // "=C:=C:\dir" keeps the current folder of a drive
			i = 1 + strings.IndexByte(kv[1:], '=')
		}
		if i > 0 && !strings.ContainsRune(kv, 0) {
			last[strings.ToUpper(kv[:i])] = kv
		}
	}
	names := make([]string, 0, len(last))
	for k := range last {
		names = append(names, k)
	}
	sort.Strings(names)
	var block []uint16
	for _, k := range names {
		block = append(append(block, utf16.Encode([]rune(last[k]))...), 0)
	}
	block = append(block, 0, 0)
	return &block[0]
}

func (p *process) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *process) Write(b []byte) (int, error) { return p.in.Write(b) }

func (p *process) resize(cols, rows uint16) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.gone {
		windows.ResizePseudoConsole(p.con, windows.Coord{X: int16(cols), Y: int16(rows)})
	}
}

// wait returns the exit code once the program has ended.
func (p *process) wait() int {
	windows.WaitForSingleObject(p.proc, windows.INFINITE)
	var code uint32
	if windows.GetExitCodeProcess(p.proc, &code) != nil {
		return -1
	}
	return int(int32(code))
}

// ended closes the console. Only then does reading its output come to an end.
func (p *process) ended() { p.closeConsole() }

// closeConsole tells every program in the console to end. It can block until
// the output has been read.
func (p *process) closeConsole() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.gone {
		p.gone = true
		windows.ClosePseudoConsole(p.con)
	}
}

func (p *process) close() {
	p.in.Close()
	p.out.Close()
	windows.CloseHandle(p.job)
	windows.CloseHandle(p.proc)
}

func (p *process) hangup() { go p.closeConsole() }
func (p *process) kill()   { windows.TerminateJobObject(p.job, 1) }
