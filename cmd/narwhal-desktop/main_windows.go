// Command narwhal-desktop is the program Windows users double-click. It runs
// the daemon without a console and shows its web page in a window of its own.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	address    = "127.0.0.1:7420" // the page keeps its settings per address
	startLimit = 20 * time.Second
	openLimit  = 90 * time.Second
	closedFor  = 4 // seconds without a page until the window counts as closed

	browserFlag = "--browser" // show the page with Edge or Chrome
	openFlag    = "--open"    // show the conversation of this terminal
	againFlag   = "--again"   // the window did not start, try once more
	whyFlag     = "--why"     // why the window of a browser is used
)

var chinese = func() bool {
	list, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	return err == nil && len(list) > 0 && strings.HasPrefix(strings.ToLower(list[0]), "zh")
}()

func t(zh, en string) string {
	if chinese {
		return zh
	}
	return en
}

func say(text string, kind uint32) int32 {
	body, _ := windows.UTF16PtrFromString(text)
	title, _ := windows.UTF16PtrFromString("Narwhal")
	answer, _ := windows.MessageBox(0, body, title, kind|windows.MB_SETFOREGROUND)
	return answer
}

func main() {
	if err := run(); err != nil {
		say(err.Error(), windows.MB_ICONERROR)
		os.Exit(1)
	}
}

type daemon struct {
	URL, Token, Exe string
}

type presence struct{ Screens, Busy int }

func (d daemon) call(method, path string, out any) error {
	req, err := http.NewRequest(method, d.URL+path, strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.Token)
	client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (d daemon) presence() (p presence, err error) {
	err = d.call("GET", "/api/presence", &p)
	return
}

func (d daemon) quit() { d.call("POST", "/api/quit", &struct{}{}) }

func run() error {
	home := os.Getenv("NARWHAL_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(user, ".narwhal")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	toastFailed = func(err error) { note(home, fmt.Errorf("notifications: %w", err)) }
	if err := register(home, self); err != nil {
		note(home, err) // notifications have no name then
	}
	engine := filepath.Join(filepath.Dir(self), "bin", "narwhal.exe")
	if _, err := os.Stat(engine); err != nil {
		return errors.New(t("找不到 bin 文件夹里的程序。请先把压缩包完整解压到一个文件夹，再从那里打开 Narwhal。",
			"The program in the bin folder is missing. Unpack the whole archive into a folder first, then open Narwhal from there."))
	}

	name, _ := windows.UTF16PtrFromString("Narwhal desktop")
	mutex, mutexErr := windows.CreateMutex(nil, false, name)
	inBrowser, again, wanted, why := false, false, "", ""
	for i, a := range os.Args[1:] {
		if id, ok := linked(a); ok { // from a notification
			wanted = id
			break
		} else if a == browserFlag {
			inBrowser = true
		} else if a == againFlag {
			again = true
		} else if a == whyFlag && i+2 < len(os.Args) {
			why = os.Args[i+2]
		} else if a == openFlag && i+2 < len(os.Args) {
			wanted = os.Args[i+2]
		}
	}
	first := inBrowser || again || !errors.Is(mutexErr, windows.ERROR_ALREADY_EXISTS)
	if !first {
		// The other one shows its window only when the engine is up.
		for end := time.Now().Add(startLimit); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			// Only its icon can be told which conversation is wanted.
			if wanted != "" && wake(wanted) || (wanted == "" || time.Until(end) < startLimit-2*time.Second) && (raise() || wake("")) {
				return nil
			}
		}
	}

	var d daemon
	place := readPlace(home)
	if place != "" {
		if d, err = connectWSL(home, filepath.Join(filepath.Dir(engine), "narwhal-linux"), place); err != nil {
			say(err.Error()+t("\n\n这次改为在 Windows 上运行。", "\n\nIt runs on Windows this time."), windows.MB_ICONWARNING)
			place = ""
		}
	}
	if place == "" {
		if d, err = connect(home, engine); err != nil {
			return err
		}
	}
	link := d.URL + "/#token=" + d.Token
	if wanted != "" {
		link += "&open=" + url.QueryEscape(wanted)
	}
	own, next := errNoWebView, errand{}
	if !inBrowser {
		next, own = ownWindow(home, link, place, again, func(err error) {
			note(home, err)
			args := []string{againFlag}
			if again { // twice is enough
				args = []string{browserFlag, whyFlag, err.Error()}
			}
			if wanted != "" {
				args = append(args, openFlag, wanted)
			}
			exec.Command(self, args...).Start()
			os.Exit(0)
		})
		if own != nil {
			why = own.Error()
		}
	}
	if why != "" { // the page tells the user
		link += "&why=" + url.QueryEscape(why)
	}
	if own != nil {
		if !inBrowser {
			note(home, own)
		}
		if err := show(home, link); err != nil {
			return err
		}
	}
	if next.kind != "" {
		return next.do(home, self, engine, d, mutex)
	}
	if !first {
		return nil // the other one watches over the windows
	}
	if own != nil && !watch(d) {
		return nil
	}
	// The page may be open in a browser as well.
	for closed := 0; own == nil && closed < closedFor; time.Sleep(time.Second) {
		p, err := d.presence()
		if err != nil {
			return nil
		}
		if closed++; p.Screens > 0 {
			closed = 0
		}
	}
	p, err := d.presence()
	if err != nil {
		return nil
	}
	readWishes(home)
	if p.Busy > 0 && say(fmt.Sprintf(t("还有 %d 个 agent 在工作或等你回答。\n\n要让它们在后台继续吗？Narwhal 会留在右下角的托盘里，有消息就通知你。选“否”会停止它们，之后可以接着原来的对话。",
		"%d agent(s) are at work or wait for you.\n\nShould they go on in the background? Narwhal stays next to the clock and tells you when there is news. “No” stops them; their conversations can be continued later."), p.Busy),
		windows.MB_YESNO|windows.MB_ICONQUESTION) == 6 { // IDYES
		id, open := background(home, d)
		if !open {
			return nil
		}
		args := []string{}
		if inBrowser {
			args = append(args, browserFlag)
		}
		if id != "" {
			args = append(args, openFlag, id)
		}
		windows.CloseHandle(mutex) // the next one takes over
		allowSetForeground.Call(^uintptr(0))
		return exec.Command(self, args...).Start()
	}
	d.quit()
	return nil
}

func read(home string) (d daemon, ok bool) {
	raw, err := os.ReadFile(filepath.Join(home, "daemon.json"))
	if err != nil || json.Unmarshal(raw, &d) != nil {
		return d, false
	}
	_, err = d.presence()
	return d, err == nil
}

// connect finds the running daemon or starts one. A daemon of another version
// makes room if it has nothing to do.
func connect(home, engine string) (daemon, error) {
	if d, ok := read(home); ok {
		if p, err := d.presence(); strings.EqualFold(d.Exe, engine) || err != nil || p.Busy > 0 {
			return d, nil
		}
		d.quit()
		for end := time.Now().Add(startLimit); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if _, ok := read(home); !ok {
				break
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	path := filepath.Join(home, "desktop.log")
	for _, listen := range []string{address, "127.0.0.1:0"} { // the second when the port is taken
		log, err := os.Create(path)
		if err != nil {
			return daemon{}, err
		}
		cmd := exec.Command(engine, "serve", "--listen", listen)
		cmd.Dir, cmd.Stdout, cmd.Stderr = home, log, log
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
		err = cmd.Start()
		log.Close()
		if err != nil {
			return daemon{}, err
		}
		ended := make(chan struct{})
		go func() { cmd.Wait(); close(ended) }()
		for end := time.Now().Add(startLimit); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
			if d, ok := read(home); ok {
				return d, nil
			}
			select {
			case <-ended:
				end = time.Time{}
			default:
			}
		}
	}
	raw, _ := os.ReadFile(path)
	return daemon{}, fmt.Errorf(t("Narwhal 没能启动。\n\n%s", "Narwhal did not start.\n\n%s"), strings.TrimSpace(string(raw)))
}

// browser finds one that can show a page without its own controls. Edge is
// part of Windows.
func browser() string {
	for _, name := range []string{"msedge.exe", "chrome.exe"} {
		for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
			k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+name, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			path, _, err := k.GetStringValue("")
			k.Close()
			path = strings.Trim(path, `"`)
			if _, statErr := os.Stat(path); err == nil && statErr == nil {
				return path
			}
		}
	}
	return ""
}

// note writes down why the window of a browser is used.
func note(home string, err error) {
	os.WriteFile(filepath.Join(home, "window.log"), []byte(time.Now().Format(time.RFC3339)+" "+err.Error()+"\n"), 0o600)
}

func openInBrowser(link string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(link)
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

func show(home, link string) error {
	if path := browser(); path != "" {
		profile := filepath.Join(home, "window")
		args := []string{"--app=" + link, "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check", "--disable-background-mode"}
		// Edge remembers the size after that.
		sized := filepath.Join(home, "window-size")
		if _, err := os.Stat(sized); err != nil {
			work, dpi := screenAt(nil)
			r := bestPlace(work, dpi)
			args = append(args, fmt.Sprintf("--window-size=%d,%d", (r.Right-r.Left)*96/dpi, (r.Bottom-r.Top)*96/dpi), fmt.Sprintf("--window-position=%d,%d", r.Left*96/dpi, r.Top*96/dpi))
			os.WriteFile(sized, nil, 0o600)
		}
		if exec.Command(path, args...).Start() == nil {
			return nil
		}
	}
	if err := openInBrowser(link); err != nil {
		return fmt.Errorf(t("没能打开浏览器：%w", "No browser could be opened: %w"), err)
	}
	return nil
}

// watch returns true once the window has been opened and closed again.
func watch(d daemon) bool {
	opened, empty, start := false, 0, time.Now()
	for {
		time.Sleep(time.Second)
		p, err := d.presence()
		switch {
		case err != nil && empty > 10:
			return false // the daemon is gone
		case err == nil && p.Screens > 0:
			opened, empty = true, 0
		default:
			empty++
		}
		if opened && err == nil && empty >= closedFor || !opened && time.Since(start) > openLimit {
			return true
		}
	}
}

var (
	user32        = windows.NewLazySystemDLL("user32.dll")
	getWindowText = user32.NewProc("GetWindowTextW")
	showWindow    = user32.NewProc("ShowWindow")
	isIconic      = user32.NewProc("IsIconic")
	setForeground = user32.NewProc("SetForegroundWindow")
)

// raise brings the window that is open already to the front.
func raise() bool {
	var found windows.HWND
	windows.EnumWindows(syscall.NewCallback(func(w windows.HWND, _ uintptr) uintptr {
		var class, title [128]uint16
		windows.GetClassName(w, &class[0], int32(len(class)))
		getWindowText.Call(uintptr(w), uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		if windows.IsWindowVisible(w) && (windows.UTF16ToString(class[:]) == windowClass ||
			strings.HasPrefix(windows.UTF16ToString(class[:]), "Chrome_WidgetWin") && strings.HasSuffix(windows.UTF16ToString(title[:]), "Narwhal")) {
			found = w
			return 0
		}
		return 1
	}), nil)
	if found == 0 {
		return false
	}
	if iconic, _, _ := isIconic.Call(uintptr(found)); iconic != 0 {
		showWindow.Call(uintptr(found), windows.SW_RESTORE)
	}
	setForeground.Call(uintptr(found))
	return true
}
