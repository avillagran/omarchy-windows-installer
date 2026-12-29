package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// frame paints the window in the page's colors, title bar included.
type frame struct{ window uintptr }

const firstColor = 0x1a1b26 // the page's first background, as RRGGBB

var (
	user32    = windows.NewLazySystemDLL("user32.dll")
	attribute = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	brush     = windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush")
	setClass  = user32.NewProc("SetClassLongPtrW")
	callNext  = user32.NewProc("CallNextHookEx")
)

// bgr turns RRGGBB into the order Windows uses.
func bgr(rgb uint32) uint32 { return rgb&0xff<<16 | rgb&0xff00 | rgb>>16&0xff }

func (f *frame) set(name uintptr, value uint32) {
	attribute.Call(f.window, name, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
}

// paint follows the page's theme. Windows 10 ignores the exact colors and
// only gets the dark or light title bar.
func (f *frame) paint(back, text uint32, dark bool) {
	mode := uint32(0)
	if dark {
		mode = 1
	}
	f.set(20, mode)      // DWMWA_USE_IMMERSIVE_DARK_MODE
	f.set(34, bgr(back)) // DWMWA_BORDER_COLOR
	f.set(35, bgr(back)) // DWMWA_CAPTION_COLOR
	f.set(36, bgr(text)) // DWMWA_TEXT_COLOR
	fill, _, _ := brush.Call(uintptr(bgr(back)))
	index := -10 // GCLP_HBRBACKGROUND
	if old, _, _ := setClass.Call(f.window, uintptr(index), fill); old != 0 {
		windows.NewLazySystemDLL("gdi32.dll").NewProc("DeleteObject").Call(old)
	}
}

// opening runs create with the colors already in place. The library shows its
// window before the page exists, so the window is caught as it is created. The
// title bar only takes its color once the window is about to be shown.
func (f *frame) opening(create func()) {
	os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "0xFF1A1B26")
	hook, _, _ := user32.NewProc("SetWindowsHookExW").Call(5, windows.NewCallback(func(code, window, detail uintptr) uintptr { // WH_CBT
		if code == 5 && window == f.window { // HCBT_ACTIVATE
			f.paint(firstColor, 0xc0caf5, true)
		}
		if code == 3 && f.window == 0 { // HCBT_CREATEWND
			name := make([]uint16, 16)
			if n, err := windows.GetClassName(windows.HWND(window), &name[0], int32(len(name))); err == nil && windows.UTF16ToString(name[:n]) == "webview" {
				f.window = window
				f.paint(firstColor, 0xc0caf5, true)
			}
		}
		next, _, _ := callNext.Call(0, code, window, detail)
		return next
	}), 0, uintptr(windows.GetCurrentThreadId()))
	defer user32.NewProc("UnhookWindowsHookEx").Call(hook)
	create()
}
