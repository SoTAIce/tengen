package main

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Where the window is put, and how large it is. All numbers are those of the
// screen; dpi is 96 at a scale of 100 %.

// keptPlace is what window.json holds.
type keptPlace struct {
	placement
	DPI uint32 // of the screen it was on
}

func dpiOf(h windows.HWND) int32 {
	if getDPI.Find() == nil {
		if d, _, _ := getDPI.Call(uintptr(h)); d != 0 {
			return int32(d)
		}
	}
	return 96
}

func areaOf(monitor uintptr) (work rect, dpi int32) {
	info := monitorInfo{}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return rect{0, 0, 1280, 800}, 96
	}
	dpi = 96
	if getMonitorDPI.Find() == nil {
		var x, y uint32
		if r, _, _ := getMonitorDPI.Call(monitor, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); r == 0 && x != 0 {
			dpi = int32(x)
		}
	}
	return info.Work, dpi
}

func screenOf(h windows.HWND) (work rect, dpi int32) {
	monitor, _, _ := monitorFromWindow.Call(uintptr(h), monitorNearest)
	return areaOf(monitor)
}

// screenAt finds the screen that shows most of r, or that with the mouse.
func screenAt(r *rect) (work rect, dpi int32) {
	if r != nil {
		monitor, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(r)), monitorNearest)
		return areaOf(monitor)
	}
	var at point
	getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	monitor, _, _ := monitorFromPoint.Call(uintptr(uint32(at.X))|uintptr(uint32(at.Y))<<32, monitorNearest)
	return areaOf(monitor)
}

// bestPlace is a wide window in the middle of the screen: 82 % of its width, at
// most 85 % of its height, and between 16:10 and 16:9.
func bestPlace(work rect, dpi int32) rect {
	w, h := work.Right-work.Left, work.Bottom-work.Top
	wide := min(w*82/100, bestWide*dpi/96)
	high := min(wide*10/16, h*85/100, bestHigh*dpi/96)
	wide = min(wide, high*16/9)
	wide, high = max(wide, min(minWide*dpi/96, w)), max(high, min(minHigh*dpi/96, h))
	left, top := work.Left+(w-wide)/2, work.Top+(h-high)/2
	return rect{left, top, left + wide, top + high}
}

// fitPlace corrects a place from the last time for the screen as it is now.
func fitPlace(r rect, before int32, work rect, dpi int32) rect {
	wide, high := r.Right-r.Left, r.Bottom-r.Top
	if before <= 0 { // from a version that did not know of scales
		return bestPlace(work, dpi)
	}
	if before != dpi { // the same size for the eye
		wide, high = wide*dpi/before, high*dpi/before
	}
	w, h := work.Right-work.Left, work.Bottom-work.Top
	if wide > w || high > h || wide < minWide*dpi/96/2 || high < minHigh*dpi/96/2 {
		return bestPlace(work, dpi)
	}
	wide, high = max(wide, min(minWide*dpi/96, w)), max(high, min(minHigh*dpi/96, h))
	left := max(work.Left, min(r.Left, work.Right-wide))
	top := max(work.Top, min(r.Top, work.Bottom-high))
	return rect{left, top, left + wide, top + high}
}

// hitTest tells what part of the window a point belongs to, as Windows calls it.
func hitTest(at point, area rect, dpi int32, maximized bool) uintptr {
	const client, caption = 1, 2
	grip := gripWide * dpi / 96
	if !maximized {
		name := ""
		switch {
		case at.Y < grip:
			name = "top"
		case at.Y >= area.Bottom-grip:
			name = "bottom"
		}
		switch {
		case at.X < grip:
			name += "left"
		case at.X >= area.Right-grip:
			name += "right"
		}
		if part, ok := edges[name]; ok {
			return part
		}
	}
	if at.Y < barHigh*dpi/96 {
		return caption
	}
	return client
}

// ---- the folder of WebView2 ----

// A folder that is damaged, or that another program holds, keeps WebView2 from
// starting. Then a second one is tried, and kept if it works.
const folderFile = "webview.txt"

func dataFolder(home string, again bool) string {
	name := "webview"
	if raw, err := os.ReadFile(filepath.Join(home, folderFile)); err == nil && strings.TrimSpace(string(raw)) == "webview2" {
		name = "webview2"
	}
	if again { // the other one
		name = map[string]string{"webview": "webview2", "webview2": "webview"}[name]
	}
	return filepath.Join(home, name)
}

func keepFolder(home, path string) {
	if dataFolder(home, false) != path {
		os.WriteFile(filepath.Join(home, folderFile), []byte(filepath.Base(path)), 0o600)
	}
}
