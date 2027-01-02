//go:build windows

package main

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shell32  = syscall.NewLazyDLL("shell32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	pShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	pRegisterClassExW       = user32.NewProc("RegisterClassExW")
	pCreateWindowExW        = user32.NewProc("CreateWindowExW")
	pDestroyWindow          = user32.NewProc("DestroyWindow")
	pDefWindowProcW         = user32.NewProc("DefWindowProcW")
	pRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	pCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	pAppendMenuW            = user32.NewProc("AppendMenuW")
	pTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	pDestroyMenu            = user32.NewProc("DestroyMenu")
	pGetCursorPos           = user32.NewProc("GetCursorPos")
	pSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	pPostMessageW           = user32.NewProc("PostMessageW")
	pPostQuitMessage        = user32.NewProc("PostQuitMessage")
	pGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	pGetDC                  = user32.NewProc("GetDC")
	pReleaseDC              = user32.NewProc("ReleaseDC")
	pCreateIconIndirect     = user32.NewProc("CreateIconIndirect")
	pDestroyIcon            = user32.NewProc("DestroyIcon")
	pGetModuleHandleW       = kernel32.NewProc("GetModuleHandleW")
	pCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	pCreateBitmap           = gdi32.NewProc("CreateBitmap")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pRegOpenKeyExW          = advapi32.NewProc("RegOpenKeyExW")
	pRegQueryValueExW       = advapi32.NewProc("RegQueryValueExW")
	pRegSetValueExW         = advapi32.NewProc("RegSetValueExW")
	pRegDeleteValueW        = advapi32.NewProc("RegDeleteValueW")
	pRegCloseKey            = advapi32.NewProc("RegCloseKey")
)

const (
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	nifMessage    = 0x1
	nifIcon       = 0x2
	nifTip        = 0x4
	nifShowTip    = 0x80
	iconVersion4  = 4 // NOTIFYICON_VERSION_4
	wmNull        = 0x0000
	wmSettingChg  = 0x001A
	wmContextMenu = 0x007B
	wmDpiChanged  = 0x02E0
	wmLButtonUp   = 0x0202
	ninSelect     = 0x0400     // a click on the icon
	ninKeySelect  = 0x0401     // Enter or Space on the icon
	wmTray        = 0x8000 + 1 // WM_APP + 1
	mfString      = 0x0000
	mfGrayed      = 0x0001
	mfChecked     = 0x0008
	mfSeparator   = 0x0800
	tpmRightAlign = 0x0008
	tpmRightBtn   = 0x0002
	tpmReturnCmd  = 0x0100
	smCxSmIcon    = 49
	smMenuDropAln = 40 // SM_MENUDROPALIGNMENT: menus open leftwards
	hkeyCurUser   = 0x80000001
	keyQueryValue = 0x0001
	keySetValue   = 0x0002
	regSz         = 1

	cmdPause       = 1
	cmdStartup     = 2
	cmdExit        = 3
	cmdZoneMax     = 4
	cmdScreensaver = 5
	cmdMxKeys      = 6
	cmdDarkTitle   = 7
	cmdMxMaster    = 8
	cmdPlexKeys    = 9
	cmdStartCorner = 10
	cmdClockCorner = 11

	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "edge-bleed"
)

type notifyIconData struct {
	CbSize          uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUIDItem        [16]byte
	BalloonIcon     uintptr
}

type wndClassEx struct {
	CbSize     uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

var (
	trayWnd           uintptr
	trayIcon          uintptr
	msgTaskbarCreated uintptr
	menuOpen          bool
	trayProcCallback  = syscall.NewCallback(trayProc)
)

// createTray makes a hidden window to receive the tray icon's messages, and
// adds the icon.
func createTray() error {
	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-tray")
	wc := wndClassEx{
		CbSize:    uint32(unsafe.Sizeof(wndClassEx{})),
		WndProc:   trayProcCallback,
		Instance:  inst,
		ClassName: &class[0],
	}
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	title := utf16("edge-bleed")
	// A hidden top-level window, not a message-only one, so it also hears
	// TaskbarCreated when Explorer restarts.
	trayWnd, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(&class[0])), uintptr(unsafe.Pointer(&title[0])),
		0, 0, 0, 0, 0, 0, 0, inst, 0)
	if trayWnd == 0 {
		return errors.New("CreateWindowEx failed")
	}
	tc := utf16("TaskbarCreated")
	msgTaskbarCreated, _, _ = pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(&tc[0])))
	applyMenuTheme()
	trayIcon = makeIcon()
	if !addIcon() {
		return errors.New("Shell_NotifyIcon failed")
	}
	return nil
}

// addIcon adds the icon and asks for the current way of reporting clicks and
// keys (version 4), which tells keyboard use apart and gives the point to
// open the menu at.
func addIcon() bool {
	if !notifyIcon(nimAdd) {
		return false
	}
	nid := notifyIconData{CbSize: uint32(unsafe.Sizeof(notifyIconData{})), Wnd: trayWnd, ID: 1, Version: iconVersion4}
	pShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&nid)))
	return true
}

// refreshIcon redraws the icon, for a new colour mode or display scaling.
func refreshIcon() {
	old := trayIcon
	trayIcon = makeIcon()
	notifyIcon(nimModify)
	pDestroyIcon.Call(old)
}

func removeTray() {
	if trayWnd == 0 {
		return
	}
	notifyIcon(nimDelete)
	pDestroyWindow.Call(trayWnd)
	pDestroyIcon.Call(trayIcon)
	trayWnd = 0
}

func notifyIcon(op uintptr) bool {
	nid := notifyIconData{
		CbSize:          uint32(unsafe.Sizeof(notifyIconData{})),
		Wnd:             trayWnd,
		ID:              1,
		Flags:           nifMessage | nifIcon | nifTip | nifShowTip,
		CallbackMessage: wmTray,
		Icon:            trayIcon,
	}
	tip := "edge-bleed"
	if paused {
		tip = "edge-bleed, paused"
	}
	copy(nid.Tip[:len(nid.Tip)-1], utf16(tip))
	r, _, _ := pShellNotifyIconW.Call(op, uintptr(unsafe.Pointer(&nid)))
	return r != 0
}

func trayProc(hwnd, message, wParam, lParam uintptr) uintptr {
	switch {
	case uint32(message) == wmTray:
		// Version 4: the event is in the low word of lParam, and wParam holds
		// the point to open the menu at, which for the keyboard is the icon.
		switch uint32(lParam) & 0xFFFF {
		case wmContextMenu, ninSelect, ninKeySelect:
			x, y := int32(int16(wParam&0xFFFF)), int32(int16(wParam>>16&0xFFFF))
			showMenu(x, y)
		}
		return 0
	case msgTaskbarCreated != 0 && uint32(message) == uint32(msgTaskbarCreated):
		addIcon() // Explorer restarted
		return 0
	case uint32(message) == wmSettingChg && isColorSetChange(lParam):
		applyMenuTheme()
		refreshIcon()
		applyDarkTitles()
	case uint32(message) == wmDpiChanged:
		refreshIcon()
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// showMenu opens the menu at (x, y), the point Windows gives for the icon.
// It follows the conventions for notification-area menus: the program's window
// comes to the front first, so a click elsewhere or Esc closes the menu, and
// the menu opens leftwards where the system says menus should.
func showMenu(x, y int32) {
	if menuOpen {
		return // Enter can report the same key twice
	}
	menuOpen = true
	defer func() { menuOpen = false }()

	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	pause := "&Pause"
	if paused {
		pause = "&Resume"
	}
	check := func(on bool) uintptr {
		if on {
			return mfString | mfChecked
		}
		return mfString
	}
	appendMenu(m, mfString, cmdPause, pause)
	appendMenu(m, mfSeparator, 0, "")
	appendMenu(m, check(zoneMaxOn.Load()), cmdZoneMax, "&Maximize to zone")
	startCornerFlags := check(startCornerOn)
	if widgetsOn() {
		startCornerFlags |= mfGrayed
	}
	appendMenu(m, startCornerFlags, cmdStartCorner, "Extend Start to the &corner")
	appendMenu(m, check(clockCornerOn), cmdClockCorner, "Extend the c&lock to the corner")
	appendMenu(m, check(screensaverFixOn.Load()), cmdScreensaver, "Fix &screensaver")
	appendMenu(m, check(mxKeyboard.on.Load()), cmdMxKeys, "Fix MX &Keys after sleep")
	appendMenu(m, check(mxMouse.on.Load()), cmdMxMaster, "Fix MX Mas&ter after sleep")
	appendMenu(m, check(darkTitleOn), cmdDarkTitle, "&Dark title bar for Plex")
	plexKeysFlags := uintptr(mfString)
	switch plexMediaKeys.state() {
	case plexKeysBlocked:
		plexKeysFlags |= mfChecked
	case plexKeysUnavailable:
		plexKeysFlags |= mfGrayed
	}
	appendMenu(m, plexKeysFlags, cmdPlexKeys, "&Block media keys in Plex")
	appendMenu(m, check(startupEnabled()), cmdStartup, "Start at sign-&in")
	appendMenu(m, mfSeparator, 0, "")
	appendMenu(m, mfString, cmdExit, "E&xit")

	flags := uintptr(tpmRightBtn | tpmReturnCmd)
	if r, _, _ := pGetSystemMetrics.Call(smMenuDropAln); r != 0 {
		flags |= tpmRightAlign
	}
	pSetForegroundWindow.Call(trayWnd)
	cmd, _, _ := pTrackPopupMenu.Call(m, flags, uintptr(x), uintptr(y), 0, trayWnd, 0)
	pPostMessageW.Call(trayWnd, wmNull, 0, 0)

	switch cmd {
	case cmdPause:
		setPaused(!paused)
	case cmdStartup:
		setStartup(!startupEnabled())
	case cmdZoneMax:
		setZoneMax(!zoneMaxOn.Load())
	case cmdScreensaver:
		setScreensaverFix(!screensaverFixOn.Load())
	case cmdMxKeys:
		mxKeyboard.setFix(!mxKeyboard.on.Load())
	case cmdMxMaster:
		mxMouse.setFix(!mxMouse.on.Load())
	case cmdDarkTitle:
		setDarkTitle(!darkTitleOn)
	case cmdPlexKeys:
		plexMediaKeys.toggle()
	case cmdStartCorner:
		setStartCorner(!startCornerOn)
	case cmdClockCorner:
		setClockCorner(!clockCornerOn)
	case cmdExit:
		pPostQuitMessage.Call(0)
	}
}

func appendMenu(m, flags, id uintptr, text string) {
	if flags&mfSeparator != 0 {
		pAppendMenuW.Call(m, flags, 0, 0)
		return
	}
	t := utf16(text)
	pAppendMenuW.Call(m, flags, id, uintptr(unsafe.Pointer(&t[0])))
}

func setPaused(p bool) {
	paused = p
	if p {
		clearStops()
		logf("paused")
	} else {
		logf("resumed")
		publishStops()
		queueAll()
	}
	notifyIcon(nimModify)
}

// startupEnabled reports whether the Run key starts this copy at sign-in.
func startupEnabled() bool {
	k, ok := openRunKey(keyQueryValue)
	if !ok {
		return false
	}
	defer pRegCloseKey.Call(k)
	name := utf16(runValue)
	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	var typ uint32
	r, _, _ := pRegQueryValueExW.Call(k, uintptr(unsafe.Pointer(&name[0])), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 || typ != regSz {
		return false
	}
	return strings.EqualFold(strings.Trim(syscall.UTF16ToString(buf), `"`), exePath())
}

func setStartup(on bool) {
	k, ok := openRunKey(keySetValue)
	if !ok {
		logf("could not open the Run key")
		return
	}
	defer pRegCloseKey.Call(k)
	name := utf16(runValue)
	if on {
		val := utf16(`"` + exePath() + `"`)
		pRegSetValueExW.Call(k, uintptr(unsafe.Pointer(&name[0])), 0, regSz,
			uintptr(unsafe.Pointer(&val[0])), uintptr(len(val)*2))
		logf("start at sign-in turned on")
	} else {
		pRegDeleteValueW.Call(k, uintptr(unsafe.Pointer(&name[0])))
		logf("start at sign-in turned off")
	}
}

func openRunKey(access uintptr) (uintptr, bool) {
	path := utf16(runKey)
	var k uintptr
	r, _, _ := pRegOpenKeyExW.Call(hkeyCurUser, uintptr(unsafe.Pointer(&path[0])), 0, access, uintptr(unsafe.Pointer(&k)))
	return k, r == 0
}

func exePath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return p
}

// makeIcon draws the tray icon: a window outline whose tab strip, in blue,
// runs right up to the top edge. The outline is dark on a light taskbar and
// light on a dark one, and the size suits the display's scaling.
func makeIcon() uintptr {
	n, _, _ := pGetSystemMetricsForDpi.Call(smCxSmIcon, uintptr(dpiOf(trayWnd)))
	size := int(n)
	if size <= 0 {
		size = 16
	}
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: int32(size), Height: -int32(size), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	dc, _, _ := pGetDC.Call(0)
	color, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	pReleaseDC.Call(0, dc)
	if color == 0 || bits == nil {
		return 0
	}
	copy(unsafe.Slice((*uint32)(bits), size*size), iconPixels(size, windowsUsesLightTheme()))
	rowBytes := (size + 15) / 16 * 2
	mask := make([]byte, rowBytes*size)
	hm, _, _ := pCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&mask[0])))
	ii := iconInfo{FIcon: 1, HbmMask: hm, HbmColor: color}
	icon, _, _ := pCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	pDeleteObject.Call(hm)
	pDeleteObject.Call(color)
	return icon
}

// iconPixels draws the icon as ARGB pixels: a window outline, dark for a light
// taskbar and light for a dark one, with a blue tab strip along its top.
func iconPixels(size int, light bool) []uint32 {
	accent, outline := uint32(0xFF4C9AFF), uint32(0xFFC8C8C8)
	if light {
		accent, outline = 0xFF1A73E8, 0xFF505050
	}
	px := make([]uint32, size*size)
	bar := max(size/4, 3)
	stroke := max(size/16, 1)
	left, right, bottom := stroke-1, size-stroke, size-stroke
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var c uint32
			switch {
			case x < left || x > right || y > bottom:
			case y < bar:
				c = accent
			case x < left+stroke || x > right-stroke || y > bottom-stroke:
				c = outline
			}
			px[y*size+x] = c
		}
	}
	return px
}

// setZoneMax turns maximize to zone on or off. Windows already zone-maximized
// stay so until they are restored.
func setZoneMax(on bool) {
	zoneMaxOn.Store(on)
	*optZoneMax = on
	if on {
		logf("maximize to zone on")
		queueAll()
	} else {
		logf("maximize to zone off")
		for h := range buttons {
			delete(buttons, h)
		}
		publishStops()
	}
}
