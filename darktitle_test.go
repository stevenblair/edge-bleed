//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// TestDarkTitle opens a small test window and checks its title bar is set when
// it is created and when it shows, put back if the app changes it, follows the colour mode, and is
// left alone while the option is off or the app is not listed.
func TestDarkTitle(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("shows a test window; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self := strings.ToLower(filepath.Base(exe))
	// Only the test window, so an open Plex window is left alone.
	oldApps, oldOn := darkTitleApps, darkTitleOn
	defer func() { darkTitleApps, darkTitleOn = oldApps, oldOn }()
	const testClass = "edge-bleed-dark-title-test"
	darkTitleApps = map[string]string{self: testClass}
	t.Setenv("EB_THEME", "dark")

	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16(testClass)
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		r, _, _ := pDefWindowProcW.Call(h, m, w, l)
		return r
	}), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	h, _, _ := pCreateWindowExW.Call(0x00000080|0x08000000, uintptr(unsafe.Pointer(&class[0])), 0, // WS_EX_TOOLWINDOW, WS_EX_NOACTIVATE
		0x00C00000, 200, 200, 400, 200, 0, 0, inst, 0) // WS_CAPTION, not showing yet
	if h == 0 {
		t.Fatal("CreateWindowEx failed")
	}
	defer pDestroyWindow.Call(h)
	defer func() {
		delete(pending, h)
		if len(pending) == 0 && timerID != 0 {
			pKillTimer.Call(0, timerID)
			timerID = 0
		}
	}()

	check := func(when string, want bool) {
		t.Helper()
		if got, ok := titleIsDark(h); !ok || got != want {
			t.Errorf("%s: dark %v (read %v), want %v", when, got, ok, want)
		}
	}
	show := func() { onWinEvent(0, eventObjectShow, h, objidWindow, 0, 0, 0) }

	darkTitleOn = true
	onWinEvent(0, eventObjectCreate, h, objidWindow, 0, 0, 0)
	check("created, not showing yet", true)
	darkTitleOn = false
	applyDarkTitle(h)
	check("turned off", false)
	user32.NewProc("ShowWindow").Call(h, 4) // SW_SHOWNOACTIVATE
	show()
	check("option off", false)

	darkTitleOn = true
	darkTitleApps = map[string]string{"other.exe": testClass}
	show()
	check("app not listed", false)

	darkTitleApps = map[string]string{self: "another class"}
	show()
	check("not the main window", false)

	darkTitleApps = map[string]string{self: testClass}
	show()
	check("shown", true)

	light := int32(0)
	pDwmSetWindowAttribute.Call(h, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&light)), 4)
	check("changed back by the app", false)
	pending[h] = pending[h].Add(-*optDelay * 2)
	onTimer(0, 0, 0, 0)
	check("checked again", true)

	t.Setenv("EB_THEME", "light")
	applyDarkTitles()
	check("light mode", false)
	t.Setenv("EB_THEME", "dark")
	applyDarkTitles()
	check("dark mode again", true)
}
