//go:build windows

package main

import (
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

type fakeBar struct {
	resizeBorder, captionBottom, buttonsBottom int32
	maxButton                                  bool // report a maximize button left of the close button
}

// fakeTitleBar shapes the test windows' answers to WM_NCHITTEST, and
// fakeBars overrides it for particular windows.
var (
	fakeTitleBar fakeBar
	fakeBars     = map[uintptr]fakeBar{}
)

func fakeWndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	if uint32(message) == wmNcHitTest {
		x, y := int32(int16(lParam&0xFFFF)), int32(int16(lParam>>16&0xFFFF))
		r := windowRect(hwnd)
		x, y = x-r.Left, y-r.Top
		f, ok := fakeBars[hwnd]
		if !ok {
			f = fakeTitleBar
		}
		w := r.Right - r.Left
		switch {
		case y < f.resizeBorder && !callBool(pIsZoomed, hwnd):
			return htTop
		case f.maxButton && x > w-100 && x <= w-50 && y < f.buttonsBottom:
			return htMaxButton
		case x > w-50 && y < f.buttonsBottom:
			return htClose
		case y < f.captionBottom:
			return 2 // HTCAPTION
		}
		return htClient
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// TestStops puts a topmost test window at the top left of the main monitor,
// shaped first like a window with tabs in its title bar and then like one
// with a normal title bar, and checks where the pointer would be held.
func TestStops(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("shows a test window at the top of the screen; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	*optAny = true

	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-test")
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(fakeWndProc), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	const (
		wsPopup     = 0x80000000
		wsVisible   = 0x10000000
		wsExTopmost = 0x00000008
		wsExTool    = 0x00000080
		wsExNoAct   = 0x08000000
	)
	h, _, _ := pCreateWindowExW.Call(wsExTopmost|wsExTool|wsExNoAct, uintptr(unsafe.Pointer(&class[0])), 0,
		wsPopup|wsVisible, 0, 0, 400, 200, 0, 0, inst, 0)
	if h == 0 {
		t.Fatal("CreateWindowEx failed")
	}
	defer pDestroyWindow.Call(h)
	mi := monitorOf(h)
	top := mi.RcMonitor.Top
	if mi.RcWork.Top != top {
		t.Skip("the taskbar is at the top of the main monitor")
	}

	cases := []struct {
		name                     string
		resize, caption, buttons int32
		wantStop                 bool
		wantY                    int32
	}{
		{"tabs in the title bar", 8, 8, 40, true, 8},
		{"normal title bar", 5, 31, 31, true, 5},
		{"no resize border", 0, 0, 40, false, 0},
	}
	for _, c := range cases {
		fakeTitleBar.resizeBorder, fakeTitleBar.captionBottom, fakeTitleBar.buttonsBottom = c.resize, c.caption, c.buttons
		process(h)
		s, ok := currentStops.Load().stopAt(mi.RcMonitor.Left+100, top)
		y := s.stopY
		if ok != c.wantStop || (ok && y != top+c.wantY) {
			t.Errorf("%s: stopAt the edge = %d, %v; want %d, %v", c.name, y-top, ok, c.wantY, c.wantStop)
		}
		if ok {
			// A quick push up arrives with y above the screen.
			if s, above := currentStops.Load().stopAt(mi.RcMonitor.Left+100, top-11); !above || s.stopY != y {
				t.Errorf("%s: a move to 11 rows above the screen is not held", c.name)
			}
			if _, below := currentStops.Load().stopAt(mi.RcMonitor.Left+100, y); below {
				t.Errorf("%s: pointer also held on the stop row itself", c.name)
			}
			if _, outside := currentStops.Load().stopAt(mi.RcMonitor.Left+500, top); outside {
				t.Errorf("%s: pointer held outside the window", c.name)
			}
		}
	}
}

// TestHookHoldsPointer sends real mouse moves to the top edge over a topmost
// test window and checks that the hook, on its own thread, holds the pointer
// on the stop row. It moves the pointer for a moment and puts it back.
func TestHookHoldsPointer(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("moves the pointer; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	*optAny = true

	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-hook-test")
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(fakeWndProc), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	h, _, _ := pCreateWindowExW.Call(0x00000008|0x00000080|0x08000000, uintptr(unsafe.Pointer(&class[0])), 0,
		0x80000000|0x10000000, 0, 0, 400, 200, 0, 0, inst, 0)
	if h == 0 {
		t.Fatal("CreateWindowEx failed")
	}
	defer pDestroyWindow.Call(h)
	fakeTitleBar.resizeBorder, fakeTitleBar.captionBottom, fakeTitleBar.buttonsBottom = 8, 8, 40
	process(h)
	defer clearStops()
	if err := installMouseHook(); err != nil {
		t.Fatal(err)
	}
	defer removeMouseHook()

	pGetCursorPos := user32.NewProc("GetCursorPos")
	pSendInput := user32.NewProc("SendInput")
	pGetSystemMetrics := user32.NewProc("GetSystemMetrics")
	var saved struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&saved)))
	defer pSetCursorPos.Call(uintptr(saved.X), uintptr(saved.Y))

	metric := func(i uintptr) int64 { v, _, _ := pGetSystemMetrics.Call(i); return int64(int32(v)) }
	vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79)
	moveTo := func(x, y int64) (int32, int32) {
		type mouseInput struct {
			Dx, Dy            int32
			Data, Flags, Time uint32
			Extra             uintptr
		}
		type input struct {
			Type uint32
			Mi   mouseInput
		}
		in := input{Mi: mouseInput{
			Dx:    int32((x - vx) * 65535 / (vw - 1)),
			Dy:    int32((y - vy) * 65535 / (vh - 1)),
			Flags: 0x0001 | 0x8000 | 0x4000, // MOVE, ABSOLUTE, VIRTUALDESK
		}}
		pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
		var p struct{ X, Y int32 }
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		return p.X, p.Y
	}

	top := int64(monitorOf(h).RcMonitor.Top)
	held := 0
	const tries = 5
	for i := 0; i < tries; i++ {
		moveTo(100, top+100)
		if _, y := moveTo(100, top); int64(y) == top+8 {
			held++
		}
	}
	if held < tries-1 {
		t.Errorf("pointer held on the stop row %d of %d times", held, tries)
	}
	// A quick push up: a relative move that would go well above the screen.
	moveTo(100, top+10)
	type mouseInput struct {
		Dx, Dy            int32
		Data, Flags, Time uint32
		Extra             uintptr
	}
	type input struct {
		Type uint32
		Mi   mouseInput
	}
	push := input{Mi: mouseInput{Dy: -60, Flags: 0x0001}} // MOVE, relative
	pSendInput.Call(1, uintptr(unsafe.Pointer(&push)), unsafe.Sizeof(push))
	var after struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&after)))
	if int64(after.Y) != top+8 {
		t.Errorf("after a quick push above the screen the pointer is on row %d, want the stop row 8", int64(after.Y)-top)
	}

	if _, y := moveTo(100, top+50); int64(y) != top+50 {
		t.Errorf("pointer below the stop moved to y=%d, want %d", y, top+50)
	}
}

// TestStackedWindows puts two topmost test windows in the same place, as
// FancyZones does for windows in one zone, with different resize borders, and
// checks that the stop follows whichever is in front.
func TestStackedWindows(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("shows test windows at the top of the screen; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	*optAny = true
	defer clearStops()

	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-stack-test")
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(fakeWndProc), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	newWindow := func(bar fakeBar) uintptr {
		h, _, _ := pCreateWindowExW.Call(0x00000008|0x00000080|0x08000000, uintptr(unsafe.Pointer(&class[0])), 0,
			0x80000000|0x10000000, 0, 0, 400, 200, 0, 0, inst, 0)
		if h == 0 {
			t.Fatal("CreateWindowEx failed")
		}
		fakeBars[h] = bar
		process(h)
		return h
	}
	back := newWindow(fakeBar{resizeBorder: 8, captionBottom: 8, buttonsBottom: 40})
	defer pDestroyWindow.Call(back)
	front := newWindow(fakeBar{resizeBorder: 5, captionBottom: 5, buttonsBottom: 40}) // created later, so in front
	defer pDestroyWindow.Call(front)

	top := monitorOf(front).RcMonitor.Top
	x := monitorOf(front).RcMonitor.Left + 100
	for i := 0; i < 20; i++ {
		publishStops() // a new order each time, as the stops change
		if s, ok := currentStops.Load().stopAt(x, top); !ok || s.stopY != top+5 {
			t.Fatalf("try %d: stopAt the edge = %d, %v; want the front window's 5", i, s.stopY-top, ok)
		}
		if s, ok := currentStops.Load().stopAt(x, top+6); ok {
			t.Fatalf("try %d: held at row 6, inside the back window's stop but below the front one's, at %d", i, s.stopY-top)
		}
	}
}

// TestBorderSkip puts two topmost test windows side by side, overlapping by
// 14 pixels the way zoned windows' invisible 7-pixel borders do, and checks
// that along the top the pointer skips the borders instead of landing on them.
func TestBorderSkip(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("shows test windows at the top of the screen; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)

	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-border-test")
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(fakeWndProc), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	newWindow := func(left, width int32) uintptr {
		h, _, _ := pCreateWindowExW.Call(0x00000008|0x00000080|0x08000000, uintptr(unsafe.Pointer(&class[0])), 0,
			0x80000000|0x10000000, uintptr(left), 0, uintptr(width), 200, 0, 0, inst, 0)
		if h == 0 {
			t.Fatal("CreateWindowEx failed")
		}
		return h
	}
	// Window rects A 0..407 and B 393..800; visible frames A 7..400 and B 400..793.
	a := newWindow(0, 407)
	defer pDestroyWindow.Call(a)
	b := newWindow(393, 407) // in front where they overlap
	defer pDestroyWindow.Call(b)
	top := monitorOf(a).RcMonitor.Top
	hs := &hookStops{bottom: top + 5, stops: []hookStop{
		{a, stop{area: rect{0, -1 << 30, 407, top + 5}, stopY: top + 5, frameLeft: 7, frameRight: 400, edge: top}},
		{b, stop{area: rect{393, -1 << 30, 800, top + 5}, stopY: top + 5, frameLeft: 400, frameRight: 793, edge: top}},
	}}

	cases := []struct {
		name         string
		x, fromX     int32
		wantX        int32
		wantResolved bool
	}{
		{"straight up inside A", 200, 200, 200, true},
		{"moving right into B's left border", 395, 380, 400, true},
		{"moving left out of B, across its border, into A", 398, 420, 392, true},
		{"straight up in B's left border", 395, 395, 400, true},
		{"straight up inside B", 404, 404, 404, true},
		{"moving right out of B's right border, past every stop", 795, 780, 800, true},
		{"beyond both windows", 900, 900, 0, false},
	}
	for _, c := range append(cases, struct {
		name         string
		x, fromX     int32
		wantX        int32
		wantResolved bool
	}{"straight up inside A, from a quick push above the screen", 200, 200, 200, true}) {
		targetY := top
		if c.name == "straight up inside A, from a quick push above the screen" {
			targetY = top - 11
		}
		x, y, ok := hs.resolve(c.x, targetY, c.fromX)
		if ok != c.wantResolved || (ok && x != c.wantX) {
			t.Errorf("%s: resolve = (%d, %d), %v; want x %d, %v", c.name, x, y-top, ok, c.wantX, c.wantResolved)
		}
		if ok && c.wantX < 800 && y != top+5 {
			t.Errorf("%s: y = %d, want the stop row 5", c.name, y-top)
		}
	}
}

// TestZoneMaximize clicks the maximize button of a zoned test window through
// the hook, and checks it is maximized within its zone with the overhang
// clipped, that restoring it takes the region off, and that after minimize
// and restore it goes back into its zone. It moves the pointer and clicks.
func TestZoneMaximize(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("clicks a test window; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	*optAny = true
	*optZoneMax = true
	zoneMaxOn.Store(true)
	mainThread, _, _ = pGetCurrentThreadId.Call()
	defer clearStops()

	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-zonemax-test")
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(fakeWndProc), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	const zl, zt, zw, zh = 300, 0, 600, 400
	h, _, _ := pCreateWindowExW.Call(0x00000008|0x00000080|0x08000000, uintptr(unsafe.Pointer(&class[0])), 0,
		0x80000000|0x10000000, zl, zt, zw, zh, 0, 0, inst, 0)
	if h == 0 {
		t.Fatal("CreateWindowEx failed")
	}
	defer pDestroyWindow.Call(h)
	defer releaseZoneMaxed()
	fakeBars[h] = fakeBar{resizeBorder: 8, captionBottom: 8, buttonsBottom: 32, maxButton: true}
	process(h)
	b, ok := buttons[h]
	if !ok {
		t.Fatal("no maximize button found")
	}
	// The test window reports its button at x w-99..w-50 inclusive, below
	// its 8px resize border.
	if b.Left != zl+zw-99 || b.Right != zl+zw-49 || b.Top != zt+8 || b.Bottom != zt+32 {
		t.Errorf("maximize button at x %d..%d, y %d..%d; want x %d..%d, y %d..%d", b.Left, b.Right, b.Top, b.Bottom, zl+zw-99, zl+zw-49, zt+8, zt+32)
	}
	if err := installMouseHook(); err != nil {
		t.Fatal(err)
	}
	defer removeMouseHook()

	pGetCursorPos := user32.NewProc("GetCursorPos")
	pSendInput := user32.NewProc("SendInput")
	pGetSystemMetrics := user32.NewProc("GetSystemMetrics")
	pPeekMessageW := user32.NewProc("PeekMessageW")
	var saved struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&saved)))
	defer pSetCursorPos.Call(uintptr(saved.X), uintptr(saved.Y))
	metric := func(i uintptr) int64 { v, _, _ := pGetSystemMetrics.Call(i); return int64(int32(v)) }
	vx, vy, vw, vh := metric(76), metric(77), metric(78), metric(79)
	type mouseInput struct {
		Dx, Dy            int32
		Data, Flags, Time uint32
		Extra             uintptr
	}
	type input struct {
		Type uint32
		Mi   mouseInput
	}
	send := func(x, y int64, flags uint32) {
		in := input{Mi: mouseInput{Dx: int32((x - vx) * 65535 / (vw - 1)), Dy: int32((y - vy) * 65535 / (vh - 1)), Flags: flags | 0x0001 | 0x8000 | 0x4000}}
		pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
	// Pump this thread's messages, so the hook's request reaches zoneMaximize.
	pump := func() {
		var m msg
		for i := 0; i < 50; i++ {
			for {
				r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1) // PM_REMOVE
				if r == 0 {
					break
				}
				if m.Hwnd == 0 && m.Message == wmZoneMaximize {
					zoneMaximize(m.WParam)
					continue
				}
				pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
				pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	cx, cy := int64(b.Left+b.Right)/2, int64(b.Top+b.Bottom)/2
	send(cx, cy, 0x0002) // move and press
	send(cx, cy, 0x0004) // release
	pump()
	// The zone's top is on the screen edge, so it hangs past the top only.
	_, oy := overhang(dpiOf(h))
	want := rect{zl, zt - oy, zl + zw, zt + zh}
	if !callBool(pIsZoomed, h) || windowRect(h) != want {
		t.Fatalf("after the click: zoomed %v, rect %+v; want zoomed, %+v", callBool(pIsZoomed, h), windowRect(h), want)
	}

	// Restore, as the restore button does: back to the zone, region off.
	pShowWindow := user32.NewProc("ShowWindow")
	pSendMessageW := user32.NewProc("SendMessageW")
	pSendMessageW.Call(h, 0x0112, 0xF120, 0) // WM_SYSCOMMAND, SC_RESTORE
	process(h)
	if callBool(pIsZoomed, h) || windowRect(h) != (rect{zl, zt, zl + zw, zt + zh}) {
		t.Errorf("after restore: zoomed %v, rect %+v; want restored to the zone", callBool(pIsZoomed, h), windowRect(h))
	}

	// Zone-maximize again, then minimize and restore.
	process(h)
	zoneMaximize(h)
	pShowWindow.Call(h, 7) // SW_SHOWMINNOACTIVE
	process(h)
	pShowWindow.Call(h, 4) // SW_SHOWNOACTIVATE
	process(h)
	if !callBool(pIsZoomed, h) || windowRect(h) != want {
		t.Errorf("after minimize and restore: zoomed %v, rect %+v; want zoomed, back in the zone at %+v", callBool(pIsZoomed, h), windowRect(h), want)
	}
}

// TestUnmaximizeInPlace checks that a zone-maximized window un-maximized
// without being moved goes back to its zone size.
func TestUnmaximizeInPlace(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("shows a test window; set EB_LIVE=1 to run")
	}
	runtime.LockOSThread()
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	*optAny = true
	inst, _, _ := pGetModuleHandleW.Call(0)
	class := utf16("edge-bleed-unmax-test")
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: syscall.NewCallback(fakeWndProc), Instance: inst, ClassName: &class[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	h, _, _ := pCreateWindowExW.Call(0x00000008|0x00000080|0x08000000, uintptr(unsafe.Pointer(&class[0])), 0,
		0x80000000|0x10000000, 300, 0, 600, 400, 0, 0, inst, 0)
	if h == 0 {
		t.Fatal("CreateWindowEx failed")
	}
	defer pDestroyWindow.Call(h)
	defer releaseZoneMaxed()
	zoneMaximize(h)
	// Clear the maximized style bit without moving it.
	style, _, _ := pGetWindowLongW.Call(h, gwlStyle)
	pSetWindowLongW.Call(h, gwlStyle, style&^wsMaximize)
	process(h)
	if got := windowRect(h); got != (rect{300, 0, 900, 400}) {
		t.Errorf("after un-maximizing in place: rect %+v, want back to the zone at 300,0,900,400", got)
	}
}

// TestZonePlacement checks which sides of a zone a zone-maximized window
// hangs past: only those on the edge of the work area, with FancyZones' few
// pixels of slack. Needs no windows.
func TestZonePlacement(t *testing.T) {
	mi := monitorInfo{RcMonitor: rect{0, 0, 5120, 1440}, RcWork: rect{0, 0, 5120, 1392}}
	const o = 8
	cases := []struct {
		name string
		zone rect
		want rect
	}{
		{"inner zone at the top", rect{1095, 0, 3835, 1392}, rect{1095, -o, 3835, 1392 + o}},
		{"left zone", rect{0, 0, 1095, 1392}, rect{-o, -o, 1095, 1392 + o}},
		{"right zone", rect{3835, 0, 5120, 1392}, rect{3835, -o, 5120 + o, 1392 + o}},
		{"top half of a column", rect{1095, 0, 3835, 700}, rect{1095, -o, 3835, 700}},
		{"bottom half of a column", rect{1095, 700, 3835, 1392}, rect{1095, 700, 3835, 1392 + o}},
		{"zone 3px past the edges", rect{-3, -3, 1098, 1395}, rect{-3 - o, -3 - o, 1098, 1395 + o}},
		{"zone 5px in from the edges", rect{5, 5, 1095, 1387}, rect{5, 5, 1095, 1387}},
	}
	for _, c := range cases {
		if got := zonePlacement(c.zone, mi, o, o); got != c.want {
			t.Errorf("%s: placement %+v, want %+v", c.name, got, c.want)
		}
	}
}
