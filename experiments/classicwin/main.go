//go:build windows

// A plain Win32 window with a standard title bar, drawn by Windows itself,
// for the zone experiments.
package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

func main() {
	runtime.LockOSThread()
	user32 := syscall.NewLazyDLL("user32.dll")
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3))
	def := user32.NewProc("DefWindowProcW")
	post := user32.NewProc("PostQuitMessage")
	proc := syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		if m == 2 { // WM_DESTROY
			post.Call(0)
			return 0
		}
		r, _, _ := def.Call(h, m, w, l)
		return r
	})
	inst, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	class, _ := syscall.UTF16PtrFromString("edge-bleed-classic")
	title, _ := syscall.UTF16PtrFromString("edge-bleed classic test")
	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512)
	wc := struct {
		Size, Style            uint32
		Proc                   uintptr
		ClsExtra, WndExtra     int32
		Inst, Icon, Cursor, Bg uintptr
		Menu, Class            *uint16
		IconSm                 uintptr
	}{Proc: proc, Inst: inst, Cursor: cursor, Bg: 6, Class: class}
	wc.Size = uint32(unsafe.Sizeof(wc))
	user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		0x10CF0000, 100, 100, 800, 600, 0, 0, inst, 0) // WS_OVERLAPPEDWINDOW | WS_VISIBLE
	var m [48]byte
	get, tr, disp := user32.NewProc("GetMessageW"), user32.NewProc("TranslateMessage"), user32.NewProc("DispatchMessageW")
	for {
		r, _, _ := get.Call(uintptr(unsafe.Pointer(&m[0])), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		tr.Call(uintptr(unsafe.Pointer(&m[0])))
		disp.Call(uintptr(unsafe.Pointer(&m[0])))
	}
}
