package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Tengen can run inside of WSL: its Linux version works there on Linux files
// with Linux programs, and this window shows its page. Windows passes on
// connections to localhost.

const (
	wslAddress = "127.0.0.1:7421" // the page keeps its settings per address
	wslLimit   = 60 * time.Second // a distribution may have to start first
)

func placeFile(home string) string { return filepath.Join(home, "place.txt") }

// readPlace returns the distribution in which Tengen runs, or "" for Windows.
func readPlace(home string) string {
	raw, _ := os.ReadFile(placeFile(home))
	return strings.TrimSpace(string(raw))
}

func writePlace(home, name string) error {
	return os.WriteFile(placeFile(home), []byte(name+"\n"), 0o600)
}

func wsl(args ...string) *exec.Cmd {
	program := "wsl.exe"
	if root := os.Getenv("SystemRoot"); root != "" {
		if path := filepath.Join(root, "System32", "wsl.exe"); exists(path) {
			program = path
		}
	}
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	return cmd
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// within runs a line of shell in a distribution.
func within(distro, line string) *exec.Cmd { return wsl("-d", distro, "--", "sh", "-c", line) }

func finish(cmd *exec.Cmd, limit time.Duration) (string, error) {
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	stop := time.AfterFunc(limit, func() { cmd.Process.Kill() })
	err := cmd.Wait()
	stop.Stop()
	return strings.TrimSpace(plainText(out.Bytes())), err
}

// plainText reads what wsl.exe itself prints, which is UTF-16 in most versions.
func plainText(raw []byte) string {
	if bytes.IndexByte(raw, 0) < 0 {
		return string(raw)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xff, 0xfe})
	var units []uint16
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
	}
	return string(utf16.Decode(units))
}

// distros lists what is installed, without those that only serve Docker.
func distros() (out []string) {
	text, err := finish(wsl("--list", "--quiet"), 10*time.Second)
	if err != nil {
		return nil // no WSL, or nothing in it
	}
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "docker-desktop") {
			out = append(out, l)
		}
	}
	return
}

// wslHome sets H to the folder with the data, like sys.Home does.
const wslHome = `H="$HOME/.tengen"; if [ ! -d "$H" ] && [ -d "$HOME/.narwhal" ]; then H="$HOME/.narwhal"; fi; `

const readDaemon = wslHome + `cat "$H/daemon.json" 2>/dev/null`

func readWSL(distro string) (d daemon, ok bool) {
	text, err := finish(within(distro, readDaemon), wslLimit)
	if err != nil || json.Unmarshal([]byte(text), &d) != nil || d.URL == "" {
		return d, false
	}
	// Which of the names Windows passes on depends on the version of WSL.
	url := d.URL
	for _, host := range []string{"//localhost:", "//127.0.0.1:"} {
		d.URL = strings.Replace(url, "//127.0.0.1:", host, 1)
		if _, err = d.presence(); err == nil {
			return d, true
		}
	}
	return d, false
}

// connectWSL finds the engine that runs in a distribution, or puts it there and
// starts it.
func connectWSL(home, program, distro string) (daemon, error) {
	fail := func(why string) (daemon, error) {
		return daemon{}, fmt.Errorf(t("Tengen 没能在 WSL（%s）里启动。\n\n%s", "Tengen did not start in WSL (%s).\n\n%s"), distro, why)
	}
	raw, err := os.ReadFile(program)
	if err != nil {
		return fail(t("压缩包里的 bin\\tengen-linux 不见了，请重新解压。", `bin\tengen-linux is missing, unpack the archive again.`))
	}
	sum := sha256.Sum256(raw)
	have, err := finish(within(distro, wslHome+`uname -m; sha256sum "$H/app/tengen" 2>/dev/null | cut -c1-64`), wslLimit)
	if err != nil {
		return fail(have + "\n" + err.Error())
	}
	machine, now, _ := strings.Cut(have, "\n")
	if machine = strings.TrimSpace(machine); machine != "x86_64" {
		return fail(fmt.Sprintf(t("这个版本只支持 x86_64，它是 %s。", "This version is for x86_64, not for %s."), machine))
	}
	same := strings.TrimSpace(now) == hex.EncodeToString(sum[:])
	if d, ok := readWSL(distro); ok {
		if p, err := d.presence(); same || err != nil || p.Busy > 0 {
			return d, nil
		}
		d.quit()
		time.Sleep(1500 * time.Millisecond)
	}
	if !same {
		put := within(distro, wslHome+`set -e; mkdir -p "$H/app"; cd "$H/app"; cat > tengen.new; chmod 700 tengen.new; mv -f tengen.new tengen`)
		put.Stdin = bytes.NewReader(raw)
		if out, err := finish(put, wslLimit); err != nil {
			return fail(out + "\n" + err.Error())
		}
	}
	path := filepath.Join(home, "wsl.log")
	for _, listen := range []string{wslAddress, "127.0.0.1:0"} { // the second when the port is taken
		log, err := os.Create(path)
		if err != nil {
			return daemon{}, err
		}
		// The shell of the user knows where their programs are. The process stays,
		// because WSL ends a distribution in which nothing from Windows runs.
		cmd := within(distro, wslHome+`cd; export TENGEN_HOME="$H"; exec "${SHELL:-/bin/sh}" -lic 'exec "$TENGEN_HOME/app/tengen" serve --listen `+listen+`'`)
		cmd.Stdout, cmd.Stderr = log, log
		err = cmd.Start()
		log.Close()
		if err != nil {
			return fail(err.Error())
		}
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		for end := time.Now().Add(startLimit); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			if d, ok := readWSL(distro); ok {
				return d, nil
			}
			select {
			case <-ended:
				end = time.Time{}
			default:
			}
		}
		select {
		case <-ended:
		default: // it runs, but cannot be reached
			cmd.Process.Kill()
			return fail(t("它已经启动，但 Windows 连不上 localhost。请检查 .wslconfig 里有没有关掉 localhostForwarding。", "It has started, but Windows does not reach it at localhost. See whether .wslconfig switches localhostForwarding off."))
		}
	}
	out, _ := os.ReadFile(path)
	return fail(strings.TrimSpace(plainText(out)))
}

// errand is something to do once the window has been closed.
type errand struct{ kind, arg string }

// do carries it out and starts the program again. mutex keeps a second window
// from opening, so it has to go first.
func (e errand) do(home, self, engine string, d daemon, mutex windows.Handle) error {
	p, err := d.presence()
	busy := err == nil && p.Busy > 0
	again := func() error {
		windows.CloseHandle(mutex)
		return exec.Command(self).Start()
	}
	switch e.kind {
	case "place":
		if err := writePlace(home, e.arg); err != nil {
			return errors.Join(err, again())
		}
		if !busy { // or its agents go on in the background
			d.quit()
		}
		return again()
	case "move", "move+":
		if busy && say(fmt.Sprintf(t("还有 %d 个 agent 在工作。移动数据要先停止它们，之后可以接着原来的对话。\n\n现在停止并移动吗？", "%d agent(s) are at work. They have to stop before the data can be moved; their conversations can be continued later.\n\nStop them and move the data now?"), p.Busy),
			windows.MB_YESNO|windows.MB_ICONQUESTION) != 6 { // IDYES
			return again()
		}
		d.quit()
		args := []string{"move", "--then", self}
		if e.kind == "move+" {
			args = append(args, "--transcripts")
		}
		cmd := exec.Command(engine, append(args, e.arg)...)
		cmd.Dir = filepath.Dir(self) // not in the folder that moves
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
		windows.CloseHandle(mutex)
		return cmd.Start()
	}
	return nil
}
