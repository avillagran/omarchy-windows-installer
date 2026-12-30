package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// frame is the native window: its colors follow the page's, title bar
// included, and it does not close while the disk is being changed.
type frame struct {
	window uintptr
	before uintptr // the window's own message handler
}

const title = "Omarchy Installer"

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

// hold keeps the window open while busy says so, and Windows from shutting
// down with reason on the screen. refused hears about each try to close.
func (f *frame) hold(busy func() bool, reason string, refused func()) {
	// Windows asks this program first, before it ends the page and the helpers
	// this program runs: those would be gone even if the user then cancels.
	windows.NewLazySystemDLL("kernel32.dll").NewProc("SetProcessShutdownParameters").Call(0x3ff, 0)
	call := user32.NewProc("CallWindowProcW")
	why, _ := windows.UTF16PtrFromString(reason)
	index := -4 // GWLP_WNDPROC
	f.before, _, _ = user32.NewProc("SetWindowLongPtrW").Call(f.window, uintptr(index), windows.NewCallback(func(window, message, a, b uintptr) uintptr {
		switch message {
		case 0x10: // WM_CLOSE
			if busy() {
				refused()
				return 0
			}
		case 0x11: // WM_QUERYENDSESSION
			if busy() {
				user32.NewProc("ShutdownBlockReasonCreate").Call(window, uintptr(unsafe.Pointer(why)))
				refused()
				return 0
			}
			user32.NewProc("ShutdownBlockReasonDestroy").Call(window)
		}
		result, _, _ := call.Call(f.before, window, message, a, b)
		return result
	}))
}

// alone makes this the only copy of the program that can change the disk. If
// another one is open it comes to the front, and this one has to end. Version
// 0.1.0 holds no lock, so its window counts too.
func alone() bool {
	class, _ := windows.UTF16PtrFromString("webview")
	text, _ := windows.UTF16PtrFromString(title)
	open, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(text)))
	name, _ := windows.UTF16PtrFromString(`Global\OmarchyInstaller`)
	if _, err := windows.CreateMutex(nil, false, name); err == nil && open == 0 {
		return true // held until the program ends
	}
	if open != 0 {
		if small, _, _ := user32.NewProc("IsIconic").Call(open); small != 0 {
			user32.NewProc("ShowWindow").Call(open, 9) // SW_RESTORE
		}
		user32.NewProc("SetForegroundWindow").Call(open)
	}
	return false
}
