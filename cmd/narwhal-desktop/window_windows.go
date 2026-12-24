package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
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
	wmShowWindow     = 0x0018
	wmCheck          = wmApp + 5 // see whether the page is visible
	wmClose          = 0x0010
	wmApp            = 0x8000
	wmDestroy        = 0x0002
	wmEraseBkgnd     = 0x0014
	wmGetMinMaxInfo  = 0x0024
	wmNCCalcSize     = 0x0083
	wmNCHitTest      = 0x0084
	wmNCActivate     = 0x0086
	wmNCLButtonDown  = 0x00A1
	wmDPIChanged     = 0x02E0
	wsOverlapped     = 0x00CF0000 // with a frame, so that Windows animates and snaps it
	wsClipChildren   = 0x02000000 // nothing is drawn over the page
	wsMaximize       = 0x01000000
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpFrameChanged  = 0x0020
	swpNoMoveNoSize  = 0x0003
	monitorNearest   = 2
	cwUseDefault     = 0x80000000
	webviewLimit     = 30 * time.Second
	pageLimit        = 25 * time.Second
	minWide, minHigh = 860, 560 // at a scale of 100 %, as are the next two
	bestWide         = 1760
	bestHigh         = 1100
	gripWide         = 6  // where the window can be resized
	barHigh          = 38 // the bar at the top of the page
)

var (
	dwmapi             = windows.NewLazySystemDLL("dwmapi.dll")
	extendFrame        = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	windowAttribute    = dwmapi.NewProc("DwmSetWindowAttribute")
	shcore             = windows.NewLazySystemDLL("shcore.dll")
	getMonitorDPI      = shcore.NewProc("GetDpiForMonitor")
	monitorFromPoint   = user32.NewProc("MonitorFromPoint")
	monitorFromRect    = user32.NewProc("MonitorFromRect")
	getClientRect      = user32.NewProc("GetClientRect")
	screenToClient     = user32.NewProc("ScreenToClient")
	isVisible          = user32.NewProc("IsWindowVisible")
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
	core   *edge.ICoreWebView2 // for calls that may fail without harm
	ready  bool
	spoke  atomic.Bool // the page has loaded and can talk to us
	file   string      // where its place on the screen is kept
	max    bool
	closed bool
	early  bool   // it was closed before WebView2 was there
	origin string // of our own page
	place  string // the WSL distribution it runs in
	list   atomic.Pointer[[]string]
	next   errand
	tray   *tray
	home   string
	again  func()      // called when the page has loaded
	off    atomic.Bool // the user has to be told that Windows shows no notifications
}

// pageBrush is the colour of the page, for the moments before it is there.
var (
	fillRect        = user32.NewProc("FillRect")
	pageBrush, _, _ = windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(0x0f0e0d) // blue, green, red
)

// edges maps where the page was grabbed to what Windows calls that part.
var edges = map[string]uintptr{"left": 10, "right": 11, "top": 12, "topleft": 13, "topright": 14, "bottom": 15, "bottomleft": 16, "bottomright": 17}

var errNoWebView = errors.New("WebView2 is not installed")

// ownWindow shows link in a window without a title bar and returns when it has
// been closed. If that is not possible it returns an error before anything is
// shown. failed is called instead of returning when it only turns out later.
func ownWindow(home, link, place string, again bool, failed func(error)) (errand, error) {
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
	start := failed
	failed = func(err error) {
		if w.early { // the user has closed it meanwhile
			w.report("start", err)
			os.Exit(0)
		}
		start(err)
	}
	go func() { // WSL can be slow to answer
		list := distros()
		w.list.Store(&list)
		postMessage.Call(uintptr(w.handle), wmApp, 0, 0)
	}()
	// WebView2 leaves its windows hidden when it starts in one that is not visible.
	w.show()
	late := time.AfterFunc(webviewLimit, func() { failed(errors.New("WebView2 does not start")) })
	w.web = edge.NewChromium()
	w.web.DataPath = dataFolder(home, again)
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
			if w.core != nil {
				w.core.Navigate(w.origin + "/")
			}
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
	w.core, _ = w.web.GetController().GetCoreWebView2()
	if c := w.web.GetController().GetICoreWebView2Controller2(); c != nil { // no white before the page is there
		c.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: 0x0d, G: 0x0e, B: 0x0f})
	}
	w.reveal(true)
	w.web.Navigate(link)
	late.Stop()
	w.again = func() { keepFolder(home, w.web.DataPath) }
	time.AfterFunc(pageLimit, func() {
		if !w.spoke.Load() {
			failed(errors.New("the page does not show in WebView2"))
		}
	})
	w.ready = true
	w.reveal(false)
	w.focus()
	w.tell()
	if w.early {
		postMessage.Call(uintptr(w.handle), wmClose, 0, 0)
	}
	go func() {
		for _, wait := range []time.Duration{200 * time.Millisecond, time.Second, 3 * time.Second} {
			time.Sleep(wait)
			postMessage.Call(uintptr(w.handle), wmCheck, 0, 0)
		}
	}()
	w.withTray()
	return w.next, nil
}

// withTray runs until the window is closed, with an icon next to the clock.
func (w *window) withTray() {
	y, err := newTray(func(id string) {
		if raise(); id != "" && w.ready {
			raw, _ := json.Marshal(id)
			w.eval("window.narwhalOpen?.(" + string(raw) + ")")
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
	work, dpi := screenAt(nil)
	at := bestPlace(work, dpi)
	h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), wsOverlapped|wsClipChildren, uintptr(at.Left), uintptr(at.Top), uintptr(at.Right-at.Left), uintptr(at.Bottom-at.Top), 0, 0, uintptr(instance), 0)
	if h == 0 {
		return fmt.Errorf("create the window: %w", err)
	}
	w.handle = windows.HWND(h)
	// A sliver of the frame is left to Windows, for which it draws the shadow.
	extendFrame.Call(h, uintptr(unsafe.Pointer(&[4]int32{1, 1, 1, 1})))
	w.dark(true)
	setWindowPos.Call(h, 0, 0, 0, 0, 0, swpFrameChanged|swpNoMoveNoSize|swpNoZOrder|swpNoActivate)
	return nil
}

// show opens the window where it was the last time.
func (w *window) show() {
	how := uintptr(windows.SW_SHOWNORMAL)
	var p keptPlace
	if raw, err := os.ReadFile(w.file); err == nil && json.Unmarshal(raw, &p) == nil {
		work, dpi := screenAt(&p.Normal)
		p.Normal = fitPlace(p.Normal, int32(p.DPI), work, dpi)
		if p.Show != windows.SW_SHOWMAXIMIZED {
			p.Show = windows.SW_SHOWNORMAL
		}
		p.Length, p.Flags = uint32(unsafe.Sizeof(p.placement)), 0
		if ok, _, _ := setWindowPlacement.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&p.placement))); ok != 0 {
			how = uintptr(p.Show)
		}
	}
	showWindow.Call(uintptr(w.handle), how)
	setForeground.Call(uintptr(w.handle))
	w.focus()
}

// The library ends the program when one of its calls fails. These may fail, for
// example while the window is not in front yet, and nothing is lost then.

func (w *window) focus() {
	if w.web == nil || w.web.GetController() == nil {
		return
	}
	if seen, _, _ := isVisible.Call(uintptr(w.handle)); seen == 0 {
		return
	}
	if small, _, _ := isIconic.Call(uintptr(w.handle)); small == 0 {
		w.web.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC)
	}
}

func (w *window) resize() {
	if w.web == nil || w.web.GetController() == nil {
		return
	}
	var r rect
	if ok, _, _ := getClientRect.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	b, err := w.web.GetController().GetBounds()
	if err == nil {
		b.Left, b.Top, b.Right, b.Bottom = r.Left, r.Top, r.Right, r.Bottom
		err = w.web.GetController().PutBounds(*b)
	}
	w.report("size of the page", err)
}

// reveal makes the page visible in the whole window. WebView2 does nothing when
// it believes that it is visible already; again makes it look anew.
func (w *window) reveal(again bool) {
	if w.web == nil || w.web.GetController() == nil {
		return
	}
	c := w.web.GetController()
	if again {
		w.report("hide the page", c.PutIsVisible(false))
	}
	w.resize()
	w.report("show the page", c.PutIsVisible(true))
	w.report("place of the page", c.NotifyParentWindowPositionChanged())
}

const wsVisible = 0x10000000

// hidden lists the windows of WebView2 that hold the page and are not visible,
// from the outside to the inside.
func (w *window) hidden() (out []windows.HWND) {
	hiddenNow = nil
	windows.EnumChildWindows(w.handle, childCallback, nil)
	return hiddenNow
}

// Windows gives out only so many callbacks, so there is one for all calls. They
// all come from the thread of the window.
var (
	hiddenNow     []windows.HWND
	childCallback = syscall.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		var class [64]uint16
		windows.GetClassName(h, &class[0], int32(len(class)))
		if strings.HasPrefix(windows.UTF16ToString(class[:]), "Chrome_WidgetWin_") {
			if style, _, _ := getWindowLong.Call(uintptr(h), ^uintptr(15)); style&wsVisible == 0 {
				hiddenNow = append(hiddenNow, h)
			}
		}
		return 1
	})
	showWindowAsync = user32.NewProc("ShowWindowAsync")
)

// check looks after the page some time after it was shown. If WebView2 still
// hides it, its windows are shown without asking.
func (w *window) check() {
	if len(w.hidden()) == 0 {
		return
	}
	w.reveal(true)
	left := w.hidden()
	w.report("the page was hidden", fmt.Errorf("%d windows of WebView2 stay hidden after another try", len(left)))
	for _, h := range left {
		showWindowAsync.Call(uintptr(h), windows.SW_SHOWNA) // they belong to another process
	}
}

// report writes down what went wrong without stopping the program.
func (w *window) report(what string, err error) {
	if err == nil {
		return
	}
	f, openErr := os.OpenFile(filepath.Join(w.home, "window.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if openErr != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s: %v\n", time.Now().Format(time.RFC3339), what, err)
}

func (w *window) eval(script string) {
	if w.core != nil && !w.closed {
		w.core.ExecuteScript(script, nil)
	}
}

// dark tells Windows how to colour what it still draws: a thin border.
func (w *window) dark(on bool) {
	value := int32(0)
	if on {
		value = 1
	}
	const immersiveDarkMode, before2004 = 20, 19
	if r, _, _ := windowAttribute.Call(uintptr(w.handle), immersiveDarkMode, uintptr(unsafe.Pointer(&value)), 4); int32(r) < 0 {
		windowAttribute.Call(uintptr(w.handle), before2004, uintptr(unsafe.Pointer(&value)), 4)
	}
}

func (w *window) remember() {
	p := keptPlace{DPI: uint32(dpiOf(w.handle))}
	p.Length = uint32(unsafe.Sizeof(p.placement))
	if ok, _, _ := getWindowPlacement.Call(uintptr(w.handle), uintptr(unsafe.Pointer(&p.placement))); ok != 0 {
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
		if w.again != nil {
			w.again()
		}
		w.tell()
	case "theme":
		w.dark(more != "light")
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
	w.eval(fmt.Sprintf("window.narwhalWindow?.(%t)", w.maximized()))
	if w.off.Swap(false) {
		w.eval("window.narwhalMuted?.()")
	}
	if list := w.list.Load(); list != nil {
		raw, _ := json.Marshal(map[string]any{"now": w.place, "list": append([]string{}, *list...)})
		w.eval("window.narwhalPlaces?.(" + string(raw) + ")")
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
		var area rect
		getClientRect.Call(uintptr(h), uintptr(unsafe.Pointer(&area)))
		if pageBrush != 0 {
			fillRect.Call(wp, uintptr(unsafe.Pointer(&area)), pageBrush)
		}
		return 1
	case wmShowWindow:
		if w.ready && wp != 0 {
			w.reveal(false)
		}
	case wmCheck:
		if w.ready {
			w.check()
		}
		return 0
	case wmNCActivate:
		// Without this Windows would draw a title bar when the window loses the focus.
		r, _, _ := defWindowProc.Call(uintptr(h), uintptr(msg), wp, ^uintptr(0))
		return r
	case wmNCHitTest:
		// The page covers the window and tells by itself where it is grabbed. This is
		// for the time before it is there.
		at := point{int32(int16(lp)), int32(int16(lp >> 16))}
		var area rect
		screenToClient.Call(uintptr(h), uintptr(unsafe.Pointer(&at)))
		getClientRect.Call(uintptr(h), uintptr(unsafe.Pointer(&area)))
		return hitTest(at, area, dpiOf(h), w.maximized())
	case wmGetMinMaxInfo:
		dpi, info := dpiOf(h), *(**minMax)(unsafe.Pointer(&lp))
		work, _ := screenOf(h)
		info.MinTrack = point{min(minWide*dpi/96, work.Right-work.Left), min(minHigh*dpi/96, work.Bottom-work.Top)}
		return 0
	case wmSize:
		if w.ready {
			if wp != 1 { // minimised; the page goes on, because it tells of news
				w.reveal(false)
			}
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
			w.focus()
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
		if !w.ready && w.web != nil { // WebView2 cannot be stopped while it starts
			w.early = true
			showWindow.Call(uintptr(h), windows.SW_HIDE)
			return 0
		}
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
