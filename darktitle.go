//go:build windows

package main

// Dark title bars for apps with a dark look that never ask Windows for one.
// Plex is dark all through, but leaves its title bar white when apps are in
// dark mode. Windows lets another program ask for it, with the same window
// attribute the app would set itself (DWMWA_USE_IMMERSIVE_DARK_MODE).
//
// The title bar follows the mode for apps (Settings, Personalization, Colors,
// "Choose your mode" or "App mode"), and changes as soon as it does. It is off
// until turned on from the tray menu, and the choice is kept in
// HKCU\Software\edge-bleed. Everything here runs on the main thread.

import (
	"syscall"
	"unsafe"
)

const (
	dwmwaUseImmersiveDarkMode = 20
	darkTitleValueName        = "PlexDarkTitle"
)

var (
	pDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")

	// darkTitleApps are the process names whose title bars it sets, with the
	// class of their main window. Only that window is touched. Plex also has
	// hidden browser windows and a video window, and it once froze while
	// closing after a test build had set those too.
	darkTitleApps = map[string]string{"plex.exe": "Plex"}

	darkTitleOn = loadSwitch(darkTitleValueName)

	darkTitleCallback = syscall.NewCallback(func(h, _ uintptr) uintptr { applyDarkTitle(h); return 1 })
)

// setDarkTitle turns dark title bars on or off and remembers the choice.
// Turning it off gives open windows their light title bar back.
func setDarkTitle(on bool) {
	darkTitleOn = on
	saveSwitch(darkTitleValueName, on)
	if on {
		logf("dark title bar for Plex on")
		applyDarkTitles()
		return
	}
	logf("dark title bar for Plex off")
	pEnumWindows.Call(darkTitleCallback, 0)
}

// applyDarkTitles sets the title bars of windows that are already open.
func applyDarkTitles() {
	if darkTitleOn {
		pEnumWindows.Call(darkTitleCallback, 0)
	}
}

// applyDarkTitle sets the title bar of one window, if it belongs to one of
// darkTitleApps and is not right already. The window need not be showing yet:
// if it is set after the first frame, Windows fades the title bar from white
// over a quarter of a second, which shows as a flash. So this checks the class
// first, which is quicker than finding the process.
func applyDarkTitle(h uintptr) {
	if *optDry || !isTopLevel(h) {
		return
	}
	class := className(h)
	known := false
	for _, c := range darkTitleApps {
		known = known || c == class
	}
	if !known {
		return
	}
	name := processName(h)
	if darkTitleApps[name] != class {
		return
	}
	dark := darkTitleOn && !appsUseLightTheme()
	if now, ok := titleIsDark(h); !ok || now == dark {
		return
	}
	v := int32(0)
	if dark {
		v = 1
	}
	if hr, _, _ := pDwmSetWindowAttribute.Call(h, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v)); int32(hr) < 0 {
		logf("%s %#x: could not set the title bar, error %#x", name, h, uint32(hr))
		return
	}
	logf("%s %#x: title bar set, dark %v", name, h, dark)
}

// titleIsDark reports whether a window has asked for a dark title bar.
func titleIsDark(h uintptr) (dark, ok bool) {
	var v int32
	hr, _, _ := pDwmGetWindowAttribute.Call(h, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v))
	return v != 0, int32(hr) >= 0
}
