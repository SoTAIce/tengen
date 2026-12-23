//go:build !windows

package term

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
)

// process is a program in its own pseudo-terminal.
type process struct {
	cmd *exec.Cmd
	pty *os.File
}

func startProcess(o Options, cols, rows uint16) (*process, error) {
	cmd := exec.Command(o.Argv[0], o.Argv[1:]...)
	cmd.Dir, cmd.Env = o.Dir, o.Env
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	return &process{cmd, f}, err
}

func (p *process) Read(b []byte) (int, error)  { return p.pty.Read(b) }
func (p *process) Write(b []byte) (int, error) { return p.pty.Write(b) }

func (p *process) resize(cols, rows uint16) {
	pty.Setsize(p.pty, &pty.Winsize{Cols: cols, Rows: rows})
}

// wait returns the exit code once the program has ended.
func (p *process) wait() int {
	err := p.cmd.Wait()
	code := p.cmd.ProcessState.ExitCode()
	if err != nil && code == 0 {
		code = -1
	}
	return code
}

// ended is called after wait, while the rest of the output is still read.
func (p *process) ended() {}

func (p *process) close() { p.pty.Close() }

// hangup asks the program and all it started to end, kill makes them.
// pty.Start made it a session leader, so its group has its pid.
func (p *process) hangup() { syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP) }
func (p *process) kill()   { syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }
