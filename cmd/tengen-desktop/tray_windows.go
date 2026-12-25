package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The icon next to the clock shows notifications of Windows. It is there while
// the window is open, and as long as agents go on without one.

const (
	trayClass = "TengenTray"

	wmContextMenu = 0x007B
	wmCommand     = 0x0111
	wmTrayEvent   = wmApp + 1 // from Windows, about the icon
	wmTrayShow    = wmApp + 2 // a notification waits to be shown
	wmTrayOpen    = wmApp + 3 // another start of this program wants the window
	wmTrayEnd     = wmApp + 4

	ninSelect       = 0x0400
	ninBalloonShow  = 0x0402
	ninBalloonClick = 0x0405

	menuOpen, menuQuit = 1, 2
)

var (
	shell32            = windows.NewLazySystemDLL("shell32.dll")
	notifyIcon         = shell32.NewProc("Shell_NotifyIconW")
	unregisterClass    = user32.NewProc("UnregisterClassW")
	registerMessage    = user32.NewProc("RegisterWindowMessageW")
	createPopupMenu    = user32.NewProc("CreatePopupMenu")
	appendMenu         = user32.NewProc("AppendMenuW")
	trackPopupMenu     = user32.NewProc("TrackPopupMenu")
	destroyMenu        = user32.NewProc("DestroyMenu")
	getCursorPos       = user32.NewProc("GetCursorPos")
	allowSetForeground = user32.NewProc("AllowSetForegroundWindow")
	setDefaultMenuItem = user32.NewProc("SetMenuDefaultItem")
)

// iconData is NOTIFYICONDATAW.
type iconData struct {
	Size        uint32
	Window      windows.HWND
	ID          uint32
	Flags       uint32
	Callback    uint32
	Icon        windows.Handle
	Tip         [128]uint16
	State, Mask uint32
	Info        [256]uint16
	Version     uint32
	Title       [64]uint16
	InfoFlags   uint32
	GUID        windows.GUID
	BalloonIcon windows.Handle
}

// put writes text into a field of a fixed size, and shortens it if it has to.
func put(field []uint16, text string) {
	runes := []rune(strings.ReplaceAll(text, "\x00", ""))
	for {
		units, _ := windows.UTF16FromString(string(runes))
		if len(units) <= len(field) {
			clear(field)
			copy(field, units)
			return
		}
		runes = runes[:len(runes)-max(1, (len(units)-len(field))/2)-1]
		runes = append(runes, '…')
	}
}

type alert struct{ ID, Title, Body string }

type tray struct {
	window  windows.HWND
	icon    windows.Handle
	created uintptr // the message with which a new taskbar asks for its icons
	open    func(id string)
	quit    func()

	mu      sync.Mutex
	tip     string
	waiting []alert
	told    []string // shown, but Windows has not said that they are on the screen
	current string   // what a click on a notification is about
	reports bool     // Windows says when one is on the screen
}

func newTray(open func(id string), quit func()) (*tray, error) {
	var instance windows.Handle
	windows.GetModuleHandleEx(0, nil, &instance)
	class, _ := windows.UTF16PtrFromString(trayClass)
	name, _ := windows.UTF16PtrFromString("APP")
	taskbar, _ := windows.UTF16PtrFromString("TaskbarCreated")
	y := &tray{open: open, quit: quit, tip: "Tengen"}
	y.created, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(taskbar)))
	size, _, _ := systemMetrics.Call(49)
	icon, _, _ := loadImage.Call(uintptr(instance), uintptr(unsafe.Pointer(name)), 1, size, size, 0)
	y.icon = windows.Handle(icon)
	c := wndClass{WndProc: syscall.NewCallback(y.proc), Instance: instance, ClassName: class}
	c.Size = uint32(unsafe.Sizeof(c))
	if r, _, err := registerClass.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return nil, fmt.Errorf("register the tray: %w", err)
	}
	// Not one for messages only: those do not hear of a new taskbar.
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, uintptr(instance), 0)
	if h == 0 {
		return nil, fmt.Errorf("create the tray: %w", err)
	}
	y.window = windows.HWND(h)
	y.add()
	return y, nil
}

func (y *tray) data(flags uint32) *iconData {
	d := &iconData{Window: y.window, ID: 1, Flags: flags, Callback: wmTrayEvent, Icon: y.icon}
	d.Size = uint32(unsafe.Sizeof(*d))
	y.mu.Lock()
	put(d.Tip[:], y.tip)
	y.mu.Unlock()
	return d
}

func (y *tray) call(what uintptr, d *iconData) bool {
	ok, _, _ := notifyIcon.Call(what, uintptr(unsafe.Pointer(d)))
	return ok != 0
}

func (y *tray) add() {
	d := y.data(1 | 2 | 4 | 0x80) // message, icon, tip, and show the tip
	if !y.call(0, d) {
		y.call(1, d)
	}
	d.Version = 4
	y.call(4, d)
}

// close takes the icon away.
func (y *tray) close() {
	y.call(2, y.data(0))
	destroyWindow.Call(uintptr(y.window))
	var instance windows.Handle
	windows.GetModuleHandleEx(0, nil, &instance)
	class, _ := windows.UTF16PtrFromString(trayClass)
	unregisterClass.Call(uintptr(unsafe.Pointer(class)), uintptr(instance)) // the next one has its own
}

// say changes what is shown when the mouse is over the icon.
func (y *tray) say(tip string) {
	y.mu.Lock()
	same := y.tip == tip
	y.tip = tip
	y.mu.Unlock()
	if !same {
		y.call(1, y.data(4|0x80))
	}
}

// tell shows a notification. It can be called from anywhere.
func (y *tray) tell(a alert) {
	go func() { // Windows can take its time
		if w := toasts(); w != nil {
			err := w.show(a)
			if err == nil {
				return
			}
			toastFailed(err)
		}
		// At our icon then, as before Windows 10.
		y.mu.Lock()
		y.waiting = append(y.waiting, a)
		y.mu.Unlock()
		postMessage.Call(uintptr(y.window), wmTrayShow, 0, 0)
	}()
}

func (y *tray) show() {
	y.mu.Lock()
	list := y.waiting
	y.waiting = nil
	y.mu.Unlock()
	if len(list) > 4 { // after a long time, not all at once
		list = append([]alert{{Title: fmt.Sprintf(t("还有 %d 个对话有新消息", "%d more conversations have news"), len(list)-3), Body: t("在左侧的铃铛里可以看到。", "The bell on the left lists them.")}}, list[len(list)-3:]...)
	}
	for _, a := range list {
		d := y.data(0x10) // a notification
		put(d.Title[:], a.Title)
		if put(d.Info[:], a.Body); a.Body == "" {
			put(d.Info[:], " ") // without a text nothing is shown
		}
		d.InfoFlags = 4 | 0x80 // our icon, and only when the user may be disturbed
		if big, _, _ := systemMetrics.Call(11); big != 0 {
			d.InfoFlags |= 0x20
			d.BalloonIcon = y.load(big)
		}
		y.call(1, d)
		y.mu.Lock()
		if y.told = append(y.told, a.ID); !y.reports {
			y.current = a.ID
		}
		y.mu.Unlock()
	}
}

// forget takes back a notification that the user needs no more.
func (y *tray) forget(id string) {
	if w := toasts(); w != nil {
		go w.hide(id)
	}
}

func (y *tray) load(size uintptr) windows.Handle {
	var instance windows.Handle
	windows.GetModuleHandleEx(0, nil, &instance)
	name, _ := windows.UTF16PtrFromString("APP")
	h, _, _ := loadImage.Call(uintptr(instance), uintptr(unsafe.Pointer(name)), 1, size, size, 0x8000) // shared, so it is loaded once
	return windows.Handle(h)
}

func (y *tray) proc(h windows.HWND, msg uint32, wp, lp uintptr) uintptr {
	switch {
	case msg == wmTrayEvent:
		switch lp & 0xffff {
		case ninSelect, ninSelect + 1: // with the mouse or the keyboard
			y.open("")
		case wmContextMenu:
			y.menu()
		case ninBalloonShow:
			y.mu.Lock()
			y.reports = true
			if len(y.told) > 0 {
				y.current, y.told = y.told[0], y.told[1:]
			}
			y.mu.Unlock()
		case ninBalloonClick:
			y.mu.Lock()
			id := y.current
			y.mu.Unlock()
			y.open(id)
		}
		return 0
	case msg == wmTrayShow:
		y.show()
		return 0
	case msg == wmTrayOpen:
		id := ""
		if lp == 1 {
			id = fmt.Sprintf("%08x", uint32(wp))
		}
		y.open(id)
		return 0
	case msg == wmTrayEnd:
		postQuit.Call(0)
		return 0
	case y.created != 0 && uintptr(msg) == y.created:
		y.add()
		return 0
	}
	r, _, _ := defWindowProc.Call(uintptr(h), uintptr(msg), wp, lp)
	return r
}

func (y *tray) menu() {
	m, _, _ := createPopupMenu.Call()
	if m == 0 {
		return
	}
	defer destroyMenu.Call(m)
	for id, label := range []string{menuOpen: t("打开 Tengen", "Open Tengen"), menuQuit: t("退出", "Quit")} {
		if label != "" {
			text, _ := windows.UTF16PtrFromString(label)
			appendMenu.Call(m, 0, uintptr(id), uintptr(unsafe.Pointer(text)))
		}
	}
	setDefaultMenuItem.Call(m, menuOpen, 0)
	var at point
	getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	setForeground.Call(uintptr(y.window)) // or it stays when the user clicks elsewhere
	id, _, _ := trackPopupMenu.Call(m, 0x100|0x80|2, uintptr(at.X), uintptr(at.Y), 0, uintptr(y.window), 0)
	switch id {
	case menuOpen:
		y.open("")
	case menuQuit:
		y.quit()
	}
}

// wishes is what the user has chosen on the page about notifications.
type wishes struct {
	Mode string `json:"mode"` // all, wait or off
	Lang string `json:"lang"`
}

func wishesFile(home string) string { return filepath.Join(home, "notify.json") }

func readWishes(home string) (w wishes) {
	raw, _ := os.ReadFile(wishesFile(home))
	json.Unmarshal(raw, &w)
	if w.Lang != "" {
		chinese = w.Lang == "zh"
	}
	return
}

// news is what the engine has for the user.
type news struct{ ID, Name, State, Kind, Text string }

func (n news) alert() alert {
	what := t("做完了", "Done")
	switch {
	case n.Kind == "stuck":
		what = t("很久没有动静", "No progress")
	case n.Kind == "limit":
		what = t("额度用完了", "Its plan is used up")
	case n.State == "error":
		what = t("出错了", "Failed")
	case n.Kind == "permission":
		what = t("等你批准", "Needs your approval")
	case n.Kind == "plan":
		what = t("等你确认计划", "The plan waits for you")
	case n.Kind == "auth":
		what = t("需要登录", "Has to sign in")
	case n.State == "blocked":
		what = t("等你回答", "Waits for your answer")
	}
	return alert{n.ID, what + " · " + n.Name, n.Text}
}

func (w wishes) wants(state string) bool {
	return w.Mode != "off" && (w.Mode != "wait" || state != "done")
}

// background stays next to the clock while agents work without a window. It
// returns true when the window is to be opened again, with the terminal to show.
func background(home string, d daemon) (id string, open bool) {
	runtime.LockOSThread()
	wish := readWishes(home)
	leave := func() { postQuit.Call(0) }
	quit := func() {
		if p, err := d.presence(); err == nil && p.Busy > 0 && say(fmt.Sprintf(t("还有 %d 个 agent 在工作或等你回答。\n\n现在停止它们并退出吗？之后可以接着原来的对话。",
			"%d agent(s) are at work or wait for you.\n\nStop them and quit? Their conversations can be continued later."), p.Busy), windows.MB_YESNO|windows.MB_ICONQUESTION) != 6 { // IDYES
			return
		}
		d.quit()
		leave()
	}
	y, err := newTray(func(which string) { id, open = which, true; leave() }, quit)
	if err != nil {
		note(home, err)
		return "", false
	}
	defer y.close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		seen, first, gone := map[news]bool{}, true, 0
		for ; ; time.Sleep(2 * time.Second) {
			select {
			case <-done:
				return
			default:
			}
			var list []news
			p, err := d.presence()
			if err == nil {
				err = d.call("GET", "/api/news", &list)
			}
			if err != nil {
				if gone++; gone > 5 { // the engine has ended
					postMessage.Call(uintptr(y.window), wmTrayEnd, 0, 0)
					return
				}
				continue
			}
			gone = 0
			if p.Busy > 0 {
				y.say(fmt.Sprintf(t("Tengen · %d 个在工作或等你", "Tengen · %d at work or waiting"), p.Busy))
			} else {
				y.say(t("Tengen · 都做完了", "Tengen · all done"))
			}
			now := map[news]bool{}
			for _, n := range list {
				if now[n] = true; !seen[n] && !first && wish.wants(n.State) {
					y.tell(n.alert())
				}
			}
			for n := range seen { // answered or read in a browser, for example
				if !slices.ContainsFunc(list, func(m news) bool { return m.ID == n.ID }) {
					y.forget(n.ID)
				}
			}
			seen, first = now, false
		}
	}()
	loop()
	return
}

// loop deals with messages of Windows until postQuit is called.
func loop() {
	var m message
	for {
		r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// wake asks the program that runs already to show its window, and in it the
// conversation of a terminal if there is an id.
func wake(id string) bool {
	class, _ := windows.UTF16PtrFromString(trayClass)
	h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	if h == 0 {
		return false
	}
	allowSetForeground.Call(^uintptr(0)) // it may come to the front
	if n, err := strconv.ParseUint(id, 16, 32); err == nil {
		postMessage.Call(h, wmTrayOpen, uintptr(n), 1)
	} else {
		postMessage.Call(h, wmTrayOpen, 0, 0)
	}
	return true
}

var findWindow = user32.NewProc("FindWindowW")
