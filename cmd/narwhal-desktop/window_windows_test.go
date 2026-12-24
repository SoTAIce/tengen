package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// controller puts a stand-in for that of WebView2 into web, with its methods at
// the places where WebView2 has them, and returns what is called.
func controller(web *edge.Chromium, fails *bool) *[]string {
	did := &[]string{}
	table := new([32]uintptr)
	object := &struct{ methods *[32]uintptr }{table}
	result := func() uintptr {
		if *fails {
			return 0x80070057
		}
		return 0
	}
	for i := range table {
		table[i] = syscall.NewCallback(func(this uintptr) uintptr { *did = append(*did, "wrong method"); return 0x80004001 })
	}
	table[4] = syscall.NewCallback(func(this, on uintptr) uintptr {
		*did = append(*did, map[uintptr]string{0: "hide", 1: "show"}[on])
		return result()
	})
	table[5] = syscall.NewCallback(func(this uintptr, out *rect) uintptr { *out = rect{}; return result() })
	table[6] = syscall.NewCallback(func(this uintptr, in *rect) uintptr {
		if in.Right > 100 && in.Bottom > 100 {
			*did = append(*did, "size")
		}
		return result()
	})
	table[12] = syscall.NewCallback(func(this, why uintptr) uintptr { *did = append(*did, "focus"); return result() })
	table[23] = syscall.NewCallback(func(this uintptr) uintptr { *did = append(*did, "moved"); return result() })
	field := reflect.ValueOf(web).Elem().FieldByName("controller")
	*(*unsafe.Pointer)(field.Addr().UnsafePointer()) = unsafe.Pointer(object)
	return did
}

func TestPageIsVisible(t *testing.T) {
	runtime.LockOSThread()
	home, fails := t.TempDir(), false
	w := &window{home: home, file: filepath.Join(home, "window.json")}
	if err := w.create(); err != nil {
		t.Skip(err) // no desktop
	}
	defer destroyWindow.Call(uintptr(w.handle))
	style := func(h windows.HWND) uintptr { s, _, _ := getWindowLong.Call(uintptr(h), ^uintptr(15)); return s }
	if style(w.handle)&wsClipChildren == 0 {
		t.Error("the window draws over the page")
	}

	// WebView2 has two windows, one in the other, and leaves them hidden.
	child := func(name string, in windows.HWND) windows.HWND {
		class, _ := windows.UTF16PtrFromString(name)
		c := wndClass{WndProc: defWindowProc.Addr(), ClassName: class}
		c.Size = uint32(unsafe.Sizeof(c))
		registerClass.Call(uintptr(unsafe.Pointer(&c)))
		h, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0x40000000, 0, 0, 500, 400, uintptr(in), 0, 0, 0)
		if h == 0 {
			t.Fatal(err)
		}
		return windows.HWND(h)
	}
	outer := child("Chrome_WidgetWin_0", w.handle)
	inner := child("Chrome_WidgetWin_1", outer)
	w.web = edge.NewChromium()
	did := controller(w.web, &fails)

	w.show()
	*did = nil
	w.reveal(true)
	if got := strings.Join(*did, " "); got != "hide size show moved" {
		t.Error(got)
	}
	if n := len(w.hidden()); n != 2 {
		t.Fatalf("%d are hidden", n)
	}
	w.check()
	for range 50 { // the request comes as a message
		var m message
		if r, _, _ := user32.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r != 0 {
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	for _, h := range []windows.HWND{outer, inner} {
		if !windows.IsWindowVisible(h) {
			t.Errorf("%#x is not visible", style(h))
		}
	}
	*did = nil
	if w.check(); len(*did) != 0 {
		t.Error("nothing was left to do", *did)
	}

	// Back from being minimised.
	w.ready = true
	showWindow.Call(uintptr(w.handle), windows.SW_MINIMIZE)
	*did = nil
	showWindow.Call(uintptr(w.handle), windows.SW_RESTORE)
	if got := strings.Join(*did, " "); !strings.Contains(got, "size show moved") {
		t.Error(got)
	}
	// What fails is written down, and nothing else happens.
	fails = true
	w.reveal(false)
	w.focus()
	raw, _ := os.ReadFile(filepath.Join(home, "window.log"))
	if !strings.Contains(string(raw), "show the page") || !strings.Contains(string(raw), "stay hidden") {
		t.Errorf("%s", raw)
	}
	w.ready = false
}
