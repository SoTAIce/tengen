package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// The window has no title bar of its own: the page draws one, and tells with
// short messages when it is dragged or one of its buttons is pressed. The page
// is shown by WebView2, a part of Windows 11 and of Edge.

const windowClass = "NarwhalWindow"

const (
	wmMove           = 0x0003
	wmSize           = 0x0005
	wmSetFocus       = 0x0007
	wmClose          = 0x0010
	wmApp            = 0x8000
	wmDestroy        = 0x0002
	wmEraseBkgnd     = 0x0014
	wmGetMinMaxInfo  = 0x0024
	wmNCCalcSize     = 0x0083
	wmNCLButtonDown  = 0x00A1
	wmDPIChanged     = 0x02E0
	wsOverlapped     = 0x00CF0000 // with a frame, so that Windows animates and snaps it
	wsMaximize       = 0x01000000
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpFrameChanged  = 0x0020
	swpNoMoveNoSize  = 0x0003
	monitorNearest   = 2
	cwUseDefault     = 0x80000000
	webviewLimit     = 30 * time.Second
	pageLimit        = 25 * time.Second
	minWide, minHigh = 760, 520
)

var (
	dwmapi             = windows.NewLazySystemDLL("dwmapi.dll")
	extendFrame        = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	registerClass      = user32.NewProc("RegisterClassExW")
	createWindow       = user32.NewProc("CreateWindowExW")
	defWindowProc      = user32.NewProc("DefWindowProcW")
	destroyWindow      = user32.NewProc("DestroyWindow")
	postQuit           = user32.NewProc("PostQuitMessage")
	getMessage         = user32.NewProc("GetMessageW")
	translateMessage   = user32.NewProc("TranslateMessage")
	dispatchMessage    = user32.NewProc("DispatchMessageW")
	postMessage        = user32.NewProc("PostMessageW")
	releaseCapture     = user32.NewProc("ReleaseCapture")
	setWindowPos       = user32.NewProc("SetWindowPos")
	getWindowLong      = user32.NewProc("GetWindowLongW")
	getWindowPlacement = user32.NewProc("GetWindowPlacement")
	setWindowPlacement = user32.NewProc("SetWindowPlacement")
	monitorFromWindow  = user32.NewProc("MonitorFromWindow")
	getMonitorInfo     = user32.NewProc("GetMonitorInfoW")
	getDPI             = user32.NewProc("GetDpiForWindow")
	getSystemDPI       = user32.NewProc("GetDpiForSystem")
	loadImage          = user32.NewProc("LoadImageW")
	loadCursor         = user32.NewProc("LoadCursorW")
	systemMetrics      = user32.NewProc("GetSystemMetrics")
)

type rect struct{ Left, Top, Right, Bottom int32 }

type point struct{ X, Y int32 }

type wndClass struct {
	Size, Style                        uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background windows.Handle
	MenuName, ClassName                *uint16
	IconSm                             windows.Handle
}

type message struct {
	Window  windows.HWND
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   point
	Private uint32
}

type placement struct {
	Length, Flags, Show uint32
	Min, Max            point
	Normal              rect
}

type monitorInfo struct {
	Size          uint32
	Monitor, Work rect
	Flags         uint32
}

type minMax struct{ Reserved, MaxSize, MaxPosition, MinTrack, MaxTrack point }

type window struct {
	handle windows.HWND
	web    *edge.Chromium
	ready  bool
	spoke  atomic.Bool // the page has loaded and can talk to us
	file   string      // where its place on the screen is kept
	max    bool
	closed bool
	origin string // of our own page
	place  string // the WSL distribution it runs in
	list   atomic.Pointer[[]string]
	next   errand
	tray   *tray
	home   string
	off    atomic.Bool // the user has to be told that Windows shows no notifications
}

// edges maps where the page was grabbed to what Windows calls that part.
var edges = map[string]uintptr{"left": 10, "right": 11, "top": 12, "topleft": 13, "topright": 14, "bottom": 15, "bottomleft": 16, "bottomright": 17}

var errNoWebView = errors.New("WebView2 is not installed")

// ownWindow shows link in a window without a title bar and returns when it has
// been closed. If that is not possible it returns an error before anything is
// shown. failed is called instead of returning when it only turns out later.
func ownWindow(home, link, place string, failed func(error)) (errand, error) {
	version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || version == "" {
		return errand{}, errors.Join(errNoWebView, err)
	}
	runtime.LockOSThread()
	origin, _, _ := strings.Cut(link, "/#")
	w := &window{file: filepath.Join(home, "window.json"), origin: origin, place: place, home: home}
	if err := w.create(); err != nil {
		return errand{}, err
	}
	go func() { // WSL can be slow to answer
		list := distros()
		w.list.Store(&list)
		postMessage.Call(uintptr(w.handle), wmApp, 0, 0)
	}()
	late := time.AfterFunc(webviewLimit, func() { failed(errors.New("WebView2 does not start")) })
	w.web = edge.NewChromium()
	w.web.DataPath = filepath.Join(home, "webview")
	w.web.SetErrorCallback(func(err error) {
		if !w.closed { // the library ends the program after this
			failed(err)
		}
	})
	w.web.MessageCallback = func(text string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		if from, err := args.GetSource(); err == nil && (from == w.origin || strings.HasPrefix(from, w.origin+"/")) {
			w.heard(text)
		}
	}
	w.web.ProcessFailedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		switch kind, _ := args.GetProcessFailedKind(); kind {
		case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED:
			if !w.closed {
				failed(errors.New("WebView2 has ended"))
			}
		case edge.COREWEBVIEW2_PROCESS_FAILED_KIND_RENDER_PROCESS_EXITED:
			w.web.Navigate(w.origin + "/")
		} // it replaces the others by itself
	}
	w.web.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	w.web.Embed(uintptr(w.handle))
	if settings, err := w.web.GetSettings(); err == nil {
		settings.PutIsStatusBarEnabled(false)
		settings.PutIsZoomControlEnabled(true)
	}
	// The library switches this off, and has no working way to set the scale.
	if c := w.web.GetController().GetICoreWebView2Controller3(); c != nil {
		c.PutShouldDetectMonitorScaleChanges(true)
	}
	w.web.Navigate(link)
	w.web.Resize()
	late.Stop()
	time.AfterFunc(pageLimit, func() {
		if !w.spoke.Load() {
			failed(errors.New("the page does not show in WebView2"))
		}
	})
	w.ready = true
	w.show()
	w.withTray()
	return w.next, nil
}

// withTray runs until the window is closed, with an icon next to the clock.
func (w *window) withTray() {
	y, err := newTray(func(id string) {
		if raise(); id != "" && w.ready && w.web != nil {
			raw, _ := json.Marshal(id)
			w.web.Eval("window.narwhalOpen?.(" + string(raw) + ")")
		}
	}, func() { postMessage.Call(uintptr(w.handle), wmClose, 0, 0) })
	if err == nil {
		w.tray = y
		defer y.close()
	} else {
		note(w.home, err)
	}
	loop()
}

func (w *window) create() error {
	var instance windows.Handle
	windows.GetModuleHandleEx(0, nil, &instance)
	class, _ := windows.UTF16PtrFromString(windowClass)
	title, _ := windows.UTF16PtrFromString("Narwhal")
	name, _ := windows.UTF16PtrFromString("APP")
	icon := func(metric uintptr) windows.Handle {
		size, _, _ := systemMetrics.Call(metric)
		h, _, _ := loadImage.Call(uintptr(instance), uintptr(unsafe.Pointer(name)), 1, size, size, 0)
		return windows.Handle(h)
	}
	cursor, _, _ := loadCursor.Call(0, 32512)
	c := wndClass{Style: 3, WndProc: syscall.NewCallback(w.proc), Instance: instance, Icon: icon(11), IconSm: icon(49), Cursor: windows.Handle(cursor), ClassName: class}
	c.Size = uint32(unsafe.Sizeof(c))
	if r, _, err := registerClass.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return fmt.Errorf("register the window: %w", err)
	}
	wide, high := scaled(1280), scaled(860)
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), wsOverlapped, cwUseDefault, cwUseDefault, wide, high, 0, 0, uintptr(instance), 0)
	if h == 0 {
		return fmt.Errorf("create the window: %w", err)
	}
	w.handle = windows.HWND(h)
	// A sliver of the frame is left to Windows, for which it draws the shadow.
	extendFrame.Call(h, uintptr(unsafe.Pointer(&[4]int32{1, 1, 1, 1})))
	setWindowPos.Call(h, 0, 0, 0, 0, 0, swpFrameChanged|swpNoMoveNoSize|swpNoZOrder|swpNoActivate)
	return nil
}

func scaled(n uintptr) uintptr {
	dpi := uintptr(96)
	if getSystemDPI.Find() == nil {
		dpi, _, _ = getSystemDPI.Call()
	}
	return n * dpi / 96
}

// show opens the window where it was the last time.
func (w *window) show() {
	how := uintptr(windows.SW_SHOWNORMAL)
	var p placement
	if raw, err := os.ReadFile(w.file); err == nil && json.Unmarshal(raw, &p) == nil && p.Normal.Right-p.Normal.Left >= minWide/2 {
		if p.Show != windows.SW_SHOWMAXIMIZED {
			p.Show = windows.SW_SHOWNORMAL
		}
		p.Length, p.Flags = uint32(unsafe.Sizeof(p)), 0
		// Windows moves it to a screen that is still there.
		if ok, _, _ := setWindowPlacement.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&p))); ok != 0 {
			how = uintptr(p.Show)
		}
	}
	showWindow.Call(uintptr(w.handle), how)
	setForeground.Call(uintptr(w.handle))
	w.web.Focus()
}

func (w *window) remember() {
	p := placement{}
	p.Length = uint32(unsafe.Sizeof(p))
	if ok, _, _ := getWindowPlacement.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&p))); ok != 0 {
		if raw, err := json.Marshal(p); err == nil {
			os.WriteFile(w.file, raw, 0o600)
		}
	}
}

// heard acts on what the page says.
func (w *window) heard(text string) {
	what, more, _ := strings.Cut(text, ":")
	switch what {
	case "drag":
		w.grab(2) // the caption
	case "edge":
		if at, ok := edges[more]; ok && !w.maximized() {
			w.grab(at)
		}
	case "min":
		showWindow.Call(uintptr(w.handle), windows.SW_MINIMIZE)
	case "max":
		if w.maximized() {
			showWindow.Call(uintptr(w.handle), windows.SW_RESTORE)
		} else {
			showWindow.Call(uintptr(w.handle), windows.SW_MAXIMIZE)
		}
	case "close":
		postMessage.Call(uintptr(w.handle), wmClose, 0, 0)
	case "ready":
		w.spoke.Store(true)
		w.tell()
	case "place", "move", "move+":
		if what != "place" && !filepath.IsAbs(more) {
			return
		}
		w.next = errand{what, more}
		postMessage.Call(uintptr(w.handle), wmClose, 0, 0)
	case "notify": // what the user has chosen, also for when there is no page
		var wish wishes
		if json.Unmarshal([]byte(more), &wish) == nil {
			raw, _ := json.Marshal(wish)
			os.WriteFile(wishesFile(w.home), raw, 0o600)
			chinese = wish.Lang == "zh"
		}
	case "note":
		var a alert
		if json.Unmarshal([]byte(more), &a) == nil && w.tray != nil {
			if a.ID != "" {
				w.tray.tell(a)
			} else {
				go w.try(a)
			}
		}
	case "seen":
		if w.tray != nil {
			w.tray.forget(more)
		}
	case "settings":
		openInBrowser("ms-settings:notifications")
	case "open": // links belong into the user's browser
		if strings.HasPrefix(more, "https://") || strings.HasPrefix(more, "http://") {
			openInBrowser(more)
		}
	}
}

// try shows a notification that the user has asked for to see whether it works.
func (w *window) try(a alert) {
	if y := toasts(); y != nil && y.off() {
		w.off.Store(true)
		postMessage.Call(uintptr(w.handle), wmApp, 0, 0)
		return
	}
	w.tray.tell(a)
}

// grab lets Windows move or resize the window as if its frame had been grabbed.
func (w *window) grab(part uintptr) {
	releaseCapture.Call()
	postMessage.Call(uintptr(w.handle), wmNCLButtonDown, part, 0) // once this message from the page is dealt with
}

func (w *window) maximized() bool {
	style, _, _ := getWindowLong.Call(uintptr(w.handle), ^uintptr(15)) // GWL_STYLE, -16
	return style&wsMaximize != 0
}

// tell lets the page draw the right button.
func (w *window) tell() {
	w.web.Eval(fmt.Sprintf("window.narwhalWindow?.(%t)", w.maximized()))
	if w.off.Swap(false) {
		w.web.Eval("window.narwhalMuted?.()")
	}
	if list := w.list.Load(); list != nil {
		raw, _ := json.Marshal(map[string]any{"now": w.place, "list": append([]string{}, *list...)})
		w.web.Eval("window.narwhalPlaces?.(" + string(raw) + ")")
	}
}

func (w *window) proc(h windows.HWND, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case wmNCCalcSize:
		if wp == 0 {
			break
		}
		// The whole window belongs to the page.
		area := *(**rect)(unsafe.Pointer(&lp))
		if style, _, _ := getWindowLong.Call(uintptr(h), ^uintptr(15)); style&wsMaximize != 0 {
			// Maximized windows reach over the edges of the screen by their frame.
			monitor, _, _ := monitorFromWindow.Call(uintptr(h), monitorNearest)
			info := monitorInfo{}
			info.Size = uint32(unsafe.Sizeof(info))
			if ok, _, _ := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info))); ok != 0 {
				*area = info.Work
				if info.Work == info.Monitor { // room for a hidden taskbar to come up
					area.Bottom--
				}
			}
		}
		return 0
	case wmEraseBkgnd:
		return 1
	case wmGetMinMaxInfo:
		dpi := uintptr(96)
		if getDPI.Find() == nil {
			if d, _, _ := getDPI.Call(uintptr(h)); d != 0 {
				dpi = d
			}
		}
		info := *(**minMax)(unsafe.Pointer(&lp))
		info.MinTrack = point{int32(minWide * dpi / 96), int32(minHigh * dpi / 96)}
		return 0
	case wmSize:
		if w.ready {
			w.web.Resize()
			if now := wp == 2; now != w.max && wp != 1 {
				w.max = now
				w.tell()
			}
		}
		return 0
	case wmMove:
		if w.ready {
			w.web.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if w.ready {
			w.web.Focus()
		}
		return 0
	case wmDPIChanged:
		to := *(**rect)(unsafe.Pointer(&lp))
		setWindowPos.Call(uintptr(h), 0, uintptr(to.Left), uintptr(to.Top), uintptr(to.Right-to.Left), uintptr(to.Bottom-to.Top), swpNoZOrder|swpNoActivate)
		return 0
	case wmApp:
		if w.ready {
			w.tell()
		}
		return 0
	case wmClose:
		w.closed = true
		if w.ready {
			w.spoke.Store(true)
			w.remember()
			w.ready = false
			w.web.ShuttingDown()
		}
		destroyWindow.Call(uintptr(h))
		return 0
	case wmDestroy:
		postQuit.Call(0)
		return 0
	}
	r, _, _ := defWindowProc.Call(uintptr(h), uintptr(msg), wp, lp)
	return r
}

// again starts this program once more with the window of a browser.
func again() {
	if self, err := os.Executable(); err == nil {
		exec.Command(self, browserFlag).Start()
	}
	os.Exit(0)
}
