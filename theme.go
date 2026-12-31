//go:build windows

package main

// Light and dark mode for the tray icon and its menu. They follow Windows'
// own colour mode, the one the taskbar and notification area use (Settings,
// Personalization, Colors, "Choose your mode" or "Windows mode"), and change
// as soon as it does.
//
// Windows has no documented way for a program to give its pop-up menus the
// dark look. Windows' own apps, and most others with dark tray menus, use two
// functions in uxtheme.dll that are exported by number only:
// SetPreferredAppMode (135) and FlushMenuThemes (136), present since Windows
// 10 version 1903. If they are missing, menus stay light.

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	pLoadLibraryW   = kernel32.NewProc("LoadLibraryW")
	pGetProcAddress = kernel32.NewProc("GetProcAddress")
	pLstrcmpW       = kernel32.NewProc("lstrcmpW")

	setPreferredAppMode uintptr // uxtheme #135
	flushMenuThemes     uintptr // uxtheme #136
)

const (
	appModeForceDark  = 2
	appModeForceLight = 3

	personalizeKey = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
)

func init() {
	name := utf16("uxtheme.dll")
	h, _, _ := pLoadLibraryW.Call(uintptr(unsafe.Pointer(&name[0])))
	if h == 0 {
		return
	}
	setPreferredAppMode, _, _ = pGetProcAddress.Call(h, 135)
	flushMenuThemes, _, _ = pGetProcAddress.Call(h, 136)
}

// windowsUsesLightTheme reports Windows' own colour mode, as the taskbar shows
// it.
func windowsUsesLightTheme() bool { return usesLightTheme("SystemUsesLightTheme") }

// appsUseLightTheme reports the colour mode for apps, which can differ from
// Windows' own.
func appsUseLightTheme() bool { return usesLightTheme("AppsUseLightTheme") }

// usesLightTheme reads one of the two colour modes. EB_THEME=light or
// EB_THEME=dark overrides both, for testing.
func usesLightTheme(value string) bool {
	switch os.Getenv("EB_THEME") {
	case "light":
		return true
	case "dark":
		return false
	}
	var key syscall.Handle
	path := utf16(personalizeKey)
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, &path[0], 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return true
	}
	defer syscall.RegCloseKey(key)
	name := utf16(value)
	var v, typ uint32
	size := uint32(4)
	if syscall.RegQueryValueEx(key, &name[0], nil, &typ, (*byte)(unsafe.Pointer(&v)), &size) != nil || typ != syscall.REG_DWORD {
		return true // Windows' default is light
	}
	return v != 0
}

// applyMenuTheme gives this program's menus the current mode.
func applyMenuTheme() {
	if setPreferredAppMode == 0 || flushMenuThemes == 0 {
		return
	}
	mode := uintptr(appModeForceDark)
	if windowsUsesLightTheme() {
		mode = appModeForceLight
	}
	syscall.SyscallN(setPreferredAppMode, mode)
	syscall.SyscallN(flushMenuThemes)
}

// isColorSetChange reports whether a WM_SETTINGCHANGE is the one Windows sends
// when the colour mode changes.
func isColorSetChange(lParam uintptr) bool {
	if lParam == 0 {
		return false
	}
	want := utf16("ImmersiveColorSet")
	r, _, _ := pLstrcmpW.Call(lParam, uintptr(unsafe.Pointer(&want[0])))
	return r == 0
}
