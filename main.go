//go:build windows

// edge-bleed makes the top screen edge reach the tabs of windows that
// PowerToys FancyZones has snapped into a zone at the top of a monitor.
//
// A zoned window is an ordinary restored window, so its top few pixels are a
// resize border (HTTOP), and browsers add an empty drag strip above the tabs.
// A maximized window has neither at the screen edge. edge-bleed leaves zoned
// windows where they are and stops the pointer instead: it measures where each
// window's tabs start by asking what is under each point (WM_NCHITTEST), and a
// low-level mouse hook holds the pointer on that row when it heads above it.
//
// It runs in the background with a tray icon. The tray menu pauses it, turns
// starting at sign-in on and off, and quits.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	pSetWinEventHook               = user32.NewProc("SetWinEventHook")
	pUnhookWinEvent                = user32.NewProc("UnhookWinEvent")
	pGetMessageW                   = user32.NewProc("GetMessageW")
	pTranslateMessage              = user32.NewProc("TranslateMessage")
	pDispatchMessageW              = user32.NewProc("DispatchMessageW")
	pPostThreadMessageW            = user32.NewProc("PostThreadMessageW")
	pSetTimer                      = user32.NewProc("SetTimer")
	pKillTimer                     = user32.NewProc("KillTimer")
	pGetPropW                      = user32.NewProc("GetPropW")
	pIsWindow                      = user32.NewProc("IsWindow")
	pIsWindowVisible               = user32.NewProc("IsWindowVisible")
	pIsIconic                      = user32.NewProc("IsIconic")
	pIsZoomed                      = user32.NewProc("IsZoomed")
	pGetAncestor                   = user32.NewProc("GetAncestor")
	pGetWindowRect                 = user32.NewProc("GetWindowRect")
	pMonitorFromWindow             = user32.NewProc("MonitorFromWindow")
	pMonitorFromRect               = user32.NewProc("MonitorFromRect")
	pGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	pSendMessageTimeoutW           = user32.NewProc("SendMessageTimeoutW")
	pChildWindowFromPointEx        = user32.NewProc("ChildWindowFromPointEx")
	pScreenToClient                = user32.NewProc("ScreenToClient")
	pGetWindowThreadProcessId      = user32.NewProc("GetWindowThreadProcessId")
	pEnumWindows                   = user32.NewProc("EnumWindows")
	pGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")

	pOpenProcess                = kernel32.NewProc("OpenProcess")
	pCloseHandle                = kernel32.NewProc("CloseHandle")
	pQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	pGetCurrentThreadId         = kernel32.NewProc("GetCurrentThreadId")
	pSetConsoleCtrlHandler      = kernel32.NewProc("SetConsoleCtrlHandler")
	pGetConsoleWindow           = kernel32.NewProc("GetConsoleWindow")
	pCreateMutexW               = kernel32.NewProc("CreateMutexW")

	pDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	eventSystemMoveSizeStart  = 0x000A
	eventSystemMoveSizeEnd    = 0x000B
	eventObjectCreate         = 0x8000
	eventObjectShow           = 0x8002
	eventObjectHide           = 0x8003
	eventObjectLocationChange = 0x800B
	wineventOutOfContext      = 0x0000
	wineventSkipOwnProcess    = 0x0002
	objidWindow               = 0
	wmQuit                    = 0x0012
	wmNcHitTest               = 0x0084
	htTransparent             = -1
	htClient                  = 1
	htMinButton               = 8
	htMaxButton               = 9
	htClose                   = 20
	cwpSkipInvisible          = 0x0001
	cwpSkipTransparent        = 0x0004
	htTop                     = 12
	htTopLeft                 = 13
	htTopRight                = 14
	smtoBlock                 = 0x0001
	smtoAbortIfHung           = 0x0002
	monitorDefaultToNull      = 0
	monitorDefaultToNearest   = 2
	gaRoot                    = 2
	dwmwaExtendedFrameBounds  = 9
	processQueryLimitedInfo   = 0x1000
	dpiAwarenessPerMonitorV2  = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	fancyZonesProp            = "FancyZones_zones"
	fancyZonesProp128         = "FancyZones_zones_max128"
	timerInterval             = 50 // ms
)

type rect struct{ Left, Top, Right, Bottom int32 }

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type msg struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       struct{ X, Y int32 }
	LPrivate uint32
}

// stop is the strip along the top of a zoned window that the pointer is kept
// out of. A pointer heading into it is held at stopY, the first row of tabs.
// The strip spans the window's invisible side borders too, and frameLeft and
// frameRight are where its visible frame starts and ends.
type stop struct {
	area                  rect
	stopY                 int32
	frameLeft, frameRight int32
	edge                  int32 // the top of the screen
}

var (
	optApps    = flag.String("apps", "", "comma-separated process names to act on, empty for every zoned window")
	optMax     = flag.Int("max", 48, "deepest stop below the edge, in pixels at 100% scaling")
	optDelay   = flag.Duration("delay", 150*time.Millisecond, "wait after a window moves before measuring it")
	optDry     = flag.Bool("dry", false, "measure and report, but leave the pointer alone")
	optAny     = flag.Bool("any", false, "act on windows FancyZones has not zoned too (testing)")
	optVerbose = flag.Bool("v", false, "report why each window is skipped")
	optFor     = flag.Duration("for", 0, "exit after this long (testing), 0 runs until Exit in the tray menu")
	optZoneMax = flag.Bool("zonemax", false, "the maximize button of a zoned window maximizes it within its zone")

	apps    = map[string]bool{}
	stops   = map[uintptr]stop{}
	moving  = map[uintptr]bool{}
	pending = map[uintptr]time.Time{}
	timerID uintptr

	propZones    = utf16(fancyZonesProp)
	propZones128 = utf16(fancyZonesProp128)

	timerCallback = syscall.NewCallback(onTimer)
	enumCallback  = syscall.NewCallback(func(h, _ uintptr) uintptr { queue(h, 0); return 1 })

	paused bool
	logOut io.Writer = os.Stdout
)

func main() {
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "edge-bleed: let the top screen edge reach the tabs of FancyZones-snapped windows\n\nUsage: edge-bleed [flags]\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	for _, a := range strings.Split(*optApps, ",") {
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" {
			apps[a] = true
		}
	}

	// Built as a windowless app there is no console, so log to a file.
	if c, _, _ := pGetConsoleWindow.Call(); c == 0 {
		if f, err := os.Create(filepath.Join(os.TempDir(), "edge-bleed.log")); err == nil {
			logOut = f
		}
	}

	// One copy at a time, so starting it by hand while the sign-in copy runs
	// does nothing. Dry and timed test runs may run beside it.
	if !*optDry && *optFor == 0 {
		mutexName := utf16(`Local\edge-bleed`)
		if m, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(&mutexName[0]))); m != 0 && err == syscall.Errno(183) {
			logf("edge-bleed is already running")
			return
		}
	}

	// Window messages and win-event callbacks all run on this one thread.
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	mainThread, _, _ = pGetCurrentThreadId.Call()
	zoneMaxOn.Store(*optZoneMax)

	done := make(chan struct{})
	ctrl := syscall.NewCallback(func(ctrlType uintptr) uintptr {
		pPostThreadMessageW.Call(mainThread, wmQuit, 0, 0)
		// Closing the console ends the process when this returns, so wait
		// for the hooks to be removed first.
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
		return 1
	})
	pSetConsoleCtrlHandler.Call(ctrl, 1)

	hookProc := syscall.NewCallback(onWinEvent)
	var hooks []uintptr
	for _, r := range [][2]uintptr{
		{eventSystemMoveSizeStart, eventSystemMoveSizeEnd},
		{eventObjectCreate, eventObjectCreate},
		{eventObjectShow, eventObjectHide},
		{eventObjectLocationChange, eventObjectLocationChange},
	} {
		h, _, err := pSetWinEventHook.Call(r[0], r[1], 0, hookProc, 0, 0, wineventOutOfContext|wineventSkipOwnProcess)
		if h == 0 {
			fmt.Fprintln(os.Stderr, "SetWinEventHook failed:", err)
			os.Exit(1)
		}
		hooks = append(hooks, h)
	}

	mode := "live"
	if *optDry {
		mode = "dry run"
	}
	if err := createTray(); err != nil {
		logf("no tray icon: %v", err)
	}
	which := "every zoned window"
	if len(apps) > 0 {
		which = *optApps
	}
	if !*optDry {
		if err := installMouseHook(); err != nil {
			logf("no mouse hook: %v", err)
		}
	}
	logf("edge-bleed started (%s), acting on %s.", mode, which)
	startDiag()
	if !*optDry && *optFor == 0 {
		startMxKeys()
		startStartCorner()
		startClockCorner()
	}

	if *optFor > 0 {
		time.AfterFunc(*optFor, func() { pPostThreadMessageW.Call(mainThread, wmQuit, 0, 0) })
	}

	queueAll()
	applyDarkTitles()

	var m msg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if m.Hwnd == 0 && m.Message == wmZoneMaximize {
			zoneMaximize(m.WParam)
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	for _, h := range hooks {
		pUnhookWinEvent.Call(h)
	}
	removeMouseHook()
	stopClockCorner()
	stopStartCorner()
	stopMxKeys()
	releaseZoneMaxed()
	removeTray()
	close(done)
}

// queueAll picks up windows that are already zoned.
func queueAll() {
	pEnumWindows.Call(enumCallback, 0)
}

func onWinEvent(_, event, hwnd, idObject, idChild, _, _ uintptr) uintptr {
	// event is a DWORD and idObject and idChild are LONGs. On 64-bit Windows
	// the upper half of each argument slot can hold junk, so compare only the
	// low 32 bits.
	if hwnd == 0 || int32(idObject) != objidWindow || int32(idChild) != 0 {
		return 0
	}
	switch uint32(event) {
	case eventSystemMoveSizeStart:
		moving[hwnd] = true
	case eventSystemMoveSizeEnd:
		delete(moving, hwnd)
		queue(hwnd, *optDelay)
	case eventObjectCreate:
		if darkTitleOn {
			applyDarkTitle(hwnd) // before its first frame, or Windows fades it from white
		}
	case eventObjectShow, eventObjectHide, eventObjectLocationChange:
		if darkTitleOn && uint32(event) == eventObjectShow {
			applyDarkTitle(hwnd) // in case it was missed when created
		}
		if _, zm := zoneMaxed[hwnd]; zm {
			// At once: a restored window must lose its region before it
			// shows clipped, and one sent back to the whole monitor
			// should return to its zone as soon as possible.
			process(hwnd)
		} else if isTopLevel(hwnd) {
			queue(hwnd, *optDelay)
		}
	}
	return 0
}

// queue measures a window once it has stopped moving for the given delay.
func queue(h uintptr, delay time.Duration) {
	pending[h] = time.Now().Add(delay)
	if timerID == 0 {
		timerID, _, _ = pSetTimer.Call(0, 0, timerInterval, timerCallback)
	}
}

func onTimer(_, _, _, _ uintptr) uintptr {
	now := time.Now()
	for h, due := range pending {
		if now.After(due) {
			delete(pending, h)
			if darkTitleOn {
				applyDarkTitle(h) // again, in case the app has changed it back
			}
			process(h)
		}
	}
	if len(pending) == 0 && timerID != 0 {
		pKillTimer.Call(0, timerID)
		timerID = 0
	}
	return 0
}

func process(h uintptr) {
	if checkZoneMaxed(h) {
		return
	}
	if !isWindow(h) {
		setStop(h, nil, "window closed")
		setButton(h, nil)
		delete(moving, h)
		return
	}
	if moving[h] || paused {
		setStop(h, nil, "being dragged or paused")
		if _, had := buttons[h]; had {
			verbosef("%#x: maximize button dropped, being dragged or paused", h)
		}
		setButton(h, nil)
		return
	}
	name, ok := eligible(h)
	if !ok {
		setStop(h, nil, "hidden, minimized, maximized, or not zoned")
		if _, had := buttons[h]; had {
			verbosef("%#x: maximize button dropped, %s", h, "hidden, minimized, maximized, or not zoned")
		}
		setButton(h, nil)
		return
	}
	wr := windowRect(h)
	frame := frameRect(h, wr)
	if *optZoneMax && !*optDry {
		if b, found := measureMaxButton(h, frame); found {
			setButton(h, &b)
		} else {
			if _, had := buttons[h]; had {
				verbosef("%#x: maximize button dropped, not found when measured", h)
			}
			setButton(h, nil)
		}
	}
	mi := monitorOf(h)
	if mi.RcWork.Top != mi.RcMonitor.Top {
		verbosef("%s %#x skipped, the taskbar or an app bar is at the top of its monitor", name, h)
		setStop(h, nil, "taskbar at the top")
		return
	}
	// FancyZones can leave the top a few pixels above the edge.
	dpi := dpiOf(h)
	maxOff := scale(int32(*optMax), dpi)
	if frame.Top > mi.RcMonitor.Top+1 || frame.Top <= mi.RcMonitor.Top-maxOff {
		verbosef("%s %#x skipped, top is at %d, not at the screen edge %d", name, h, frame.Top, mi.RcMonitor.Top)
		setStop(h, nil, fmt.Sprintf("top is at %d, not at the screen edge", frame.Top))
		return
	}
	// With a monitor above, the pointer has to be able to cross the edge.
	above := rect{frame.Left, mi.RcMonitor.Top - 1, frame.Right, mi.RcMonitor.Top}
	if m, _, _ := pMonitorFromRect.Call(uintptr(unsafe.Pointer(&above)), monitorDefaultToNull); m != 0 {
		verbosef("%s %#x skipped, another monitor is above it", name, h)
		setStop(h, nil, "monitor above")
		return
	}

	offset, band, how := measure(h, frame, mi.RcMonitor.Top, maxOff)
	if offset <= 0 {
		verbosef("%s %#x skipped, nothing to stop above (%s)", name, h, how)
		setStop(h, nil, how)
		return
	}
	desc := fmt.Sprintf("%s %#x: pointer stops %dpx below the edge, resize border %dpx (%s, %d dpi)", name, h, offset, band, how, dpi)
	if *optDry {
		logf("would stop: %s", desc)
		return
	}
	// The hook sees where a move would put the pointer before Windows keeps it
	// on the screen, so a quick push up arrives with y above the screen. With
	// no monitor above, the stop reaches up without limit.
	setStop(h, &stop{
		area:       rect{wr.Left, -1 << 30, wr.Right, mi.RcMonitor.Top + offset},
		stopY:      mi.RcMonitor.Top + offset,
		frameLeft:  frame.Left,
		frameRight: frame.Right,
		edge:       mi.RcMonitor.Top,
	}, desc)
}

// setStop records or removes a window's stop, logging only changes. desc
// describes the stop, or why there is none.
func setStop(h uintptr, s *stop, desc string) {
	old, had := stops[h]
	switch {
	case s == nil && had:
		delete(stops, h)
		logf("%#x: no stop, %s", h, desc)
	case s != nil && (!had || old != *s):
		stops[h] = *s
		logf("stop set. %s", desc)
	default:
		return
	}
	publishStops()
}

func clearStops() {
	for h := range stops {
		delete(stops, h)
	}
	publishStops()
}

// measure finds how far below the monitor's top edge the first tab starts,
// by asking the window what is under each point (WM_NCHITTEST). Tabs report
// HTCLIENT, the drag strip HTCAPTION and the resize band HTTOP. If no tab is
// found it falls back to hiding just the resize band.
func measure(h uintptr, frame rect, monTop, maxOff int32) (offset, band int32, how string) {
	width := frame.Right - frame.Left
	dpi := dpiOf(h)
	xs := []int32{scale(60, dpi), scale(100, dpi), scale(160, dpi), scale(240, dpi), width / 4}
	limit := monTop + maxOff
	firstTab := int32(-1)
	band = -1
	for _, dx := range xs {
		if dx <= 0 || dx >= width/2 {
			continue // stay clear of the caption buttons on the right
		}
		x := frame.Left + dx
		for y := monTop; y < limit && (firstTab < 0 || y < firstTab); y++ {
			ht, ok := hitTestDeep(h, x, y)
			if !ok {
				return 0, 0, "window did not answer"
			}
			if band < 0 && ht != htTop && ht != htTopLeft && ht != htTopRight {
				band = y - monTop
			}
			if ht == htClient {
				firstTab = y
				break
			}
		}
	}
	if band < 0 {
		band = 0
	}
	if firstTab < 0 {
		return band, band, "no tab found, resize border only"
	}
	// Moving up as far as the tabs is only safe when the caption buttons
	// reach well below them, as they do for tabs in the title bar. A normal
	// title bar has its buttons in the strip that would be hidden, so for
	// those just hide the resize border.
	buttons := captionButtonsBottom(h, frame, monTop, limit+maxOff, dpi)
	switch {
	case buttons < 0:
		return band, band, "no caption buttons found, resize border only"
	case buttons-firstTab < scale(16, dpi):
		return band, band, "caption buttons end above the tabs, resize border only"
	}
	return firstTab - monTop, band, "measured to first tab"
}

// captionButtonsBottom finds the lowest point of the minimize, maximize, or
// close button, or -1 if the window reports none.
func captionButtonsBottom(h uintptr, frame rect, from, to, dpi int32) int32 {
	bottom := int32(-1)
	for _, dx := range []int32{scale(20, dpi), scale(70, dpi), scale(120, dpi)} {
		x := frame.Right - dx
		inside := false
		for y := from; y < to; y++ {
			ht, ok := hitTestDeep(h, x, y)
			if !ok {
				break
			}
			if ht == htClose || ht == htMaxButton || ht == htMinButton {
				inside = true
				bottom = max(bottom, y)
			} else if inside {
				break
			}
		}
	}
	return bottom
}

// hitTestDeep asks what is under a point the way Windows does for the
// cursor: the deepest visible child window under it answers first, and a
// child that answers HTTRANSPARENT hands the question to its parent. File
// Explorer, for one, draws its tabs and title bar in a child window.
func hitTestDeep(top uintptr, x, y int32) (int32, bool) {
	chain := []uintptr{top}
	for cur := top; len(chain) < 16; {
		pt := struct{ X, Y int32 }{x, y}
		pScreenToClient.Call(cur, uintptr(unsafe.Pointer(&pt)))
		packed := uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32
		child, _, _ := pChildWindowFromPointEx.Call(cur, packed, cwpSkipInvisible|cwpSkipTransparent)
		if child == 0 || child == cur {
			break
		}
		chain = append(chain, child)
		cur = child
	}
	for i := len(chain) - 1; i >= 0; i-- {
		ht, ok := hitTest(chain[i], x, y)
		if !ok {
			return 0, false
		}
		if ht != htTransparent {
			return ht, true
		}
	}
	return htTransparent, true
}

func hitTest(h uintptr, x, y int32) (int32, bool) {
	lp := uintptr(uint32(uint16(int16(x))) | uint32(uint16(int16(y)))<<16)
	var res uintptr
	r, _, _ := pSendMessageTimeoutW.Call(h, wmNcHitTest, 0, lp, smtoBlock|smtoAbortIfHung, 200, uintptr(unsafe.Pointer(&res)))
	return int32(res), r != 0
}

func eligible(h uintptr) (string, bool) {
	if !isTopLevel(h) || !callBool(pIsWindowVisible, h) {
		return "", false
	}
	name := processName(h)
	if len(apps) > 0 && !apps[name] {
		return name, false
	}
	if callBool(pIsIconic, h) || callBool(pIsZoomed, h) {
		verbosef("%s %#x skipped, minimized or maximized", name, h)
		return name, false
	}
	if !*optAny && !zoned(h) {
		verbosef("%s %#x skipped, not in a FancyZones zone", name, h)
		return name, false
	}
	return name, true
}

func zoned(h uintptr) bool {
	a, _, _ := pGetPropW.Call(h, uintptr(unsafe.Pointer(&propZones[0])))
	b, _, _ := pGetPropW.Call(h, uintptr(unsafe.Pointer(&propZones128[0])))
	return a != 0 || b != 0
}

func isWindow(h uintptr) bool { return callBool(pIsWindow, h) }

func isTopLevel(h uintptr) bool {
	r, _, _ := pGetAncestor.Call(h, gaRoot)
	return r == h
}

func windowRect(h uintptr) rect {
	var r rect
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

// frameRect is the visible frame, without the invisible resize borders.
func frameRect(h uintptr, fallback rect) rect {
	var r rect
	hr, _, _ := pDwmGetWindowAttribute.Call(h, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r))
	if hr != 0 {
		return fallback
	}
	return r
}

func monitorOf(h uintptr) monitorInfo {
	m, _, _ := pMonitorFromWindow.Call(h, monitorDefaultToNearest)
	mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	pGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi)))
	return mi
}

func dpiOf(h uintptr) int32 {
	d, _, _ := pGetDpiForWindow.Call(h)
	if d == 0 {
		return 96
	}
	return int32(d)
}

func scale(v, dpi int32) int32 { return v * dpi / 96 }

func processName(h uintptr) string {
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	ph, _, _ := pOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if ph == 0 {
		return ""
	}
	defer pCloseHandle.Call(ph)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := pQueryFullProcessImageNameW.Call(ph, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return strings.ToLower(filepath.Base(syscall.UTF16ToString(buf[:n])))
}

func callBool(p *syscall.LazyProc, h uintptr) bool {
	r, _, _ := p.Call(h)
	return r != 0
}

func utf16(s string) []uint16 {
	u, _ := syscall.UTF16FromString(s)
	return u
}

func logf(format string, a ...any) {
	fmt.Fprintf(logOut, "%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func verbosef(format string, a ...any) {
	if *optVerbose {
		logf(format, a...)
	}
}
