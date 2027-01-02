//go:build windows

package main

// Extends the clock to the corner. The clock, which opens the calendar and
// notifications, stops a few pixels short of the right end of the taskbar. The
// rest is the Show desktop button, or nothing when that is turned off, so a
// click thrown into the corner of the screen misses. With this on, the pointer
// stops on the clock when it is pushed into the corner, as it does on tabs at
// the top of the screen. The clock itself then lights up and takes the click.
//
// The mouse hook may not wait for other programs, so a thread of its own finds
// out beforehand where the clock ends, and whether the taskbar is what shows
// in the corner.

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	clockCornerValueName = "ClockCorner"

	wmClockNear = 0x8000 + 6 // WM_APP + 6, posted by the hook

	clockNearWidth = 300 // how close the pointer comes before looking often, at 100% scaling
	clockGap       = 8   // between the last button and the end, if it cannot be asked
	clockInset     = 2   // pixels inside the button where the pointer stops

	clockButtonAge = 500 * time.Millisecond // before asking again where the button ends

	vkLbutton = 0x01
	vkRbutton = 0x02
)

var (
	pGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

	clockCornerOn = loadSwitch(clockCornerValueName) // main thread only

	// Read by the hook thread. clockAreas is nil while the option is off.
	clockAreas  atomic.Pointer[clockArea]
	clockThread atomic.Uintptr
	clockWatch  atomic.Bool // looking often, so there is no need to report moves

	clockDone chan struct{}
)

// clockArea is the corner as last seen.
type clockArea struct {
	tray  rect
	nearX int32 // from here on the pointer is near
	stopX int32 // the furthest right it may go over the taskbar
	holds bool  // the taskbar shows there, and no monitor is to the right
	below bool  // a monitor is below, which the pointer may still cross to
}

// hold returns where to put the pointer instead of (x, y), if that is past the
// stop. The hook sees where a move would go before Windows keeps it on the
// screen, so a push into the corner is aimed past it.
func (a *clockArea) hold(x, y int32) (int32, int32, bool) {
	if !a.holds || x <= a.stopX || y < a.tray.Top || y >= a.tray.Bottom && a.below {
		return 0, 0, false
	}
	return a.stopX, min(y, a.tray.Bottom-1), true
}

func (r rect) contains(x, y int32) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

func setClockCorner(on bool) {
	clockCornerOn = on
	saveSwitch(clockCornerValueName, on)
	if on {
		logf("clock extended to the corner")
		startClockCorner()
	} else {
		logf("clock back to its own size")
		stopClockCorner()
	}
}

func startClockCorner() {
	if !clockCornerOn || clockDone != nil {
		return
	}
	clockDone = make(chan struct{})
	ready := make(chan struct{})
	go runClockCorner(ready, clockDone)
	<-ready
}

func stopClockCorner() {
	if clockDone == nil {
		return
	}
	pPostThreadMessageW.Call(clockThread.Load(), wmQuit, 0, 0)
	<-clockDone
	clockDone = nil
}

// clockCornerMove is the hook's part, for each mouse move. It reports whether
// it put the pointer somewhere else, and the move is to be dropped.
func clockCornerMove(x, y int32) bool {
	a := clockAreas.Load()
	if a == nil || x < a.nearX || y < a.tray.Top || hookPaused.Load() {
		return false
	}
	if clockWatch.CompareAndSwap(false, true) {
		pPostThreadMessageW.Call(clockThread.Load(), wmClockNear, 0, 0)
	}
	nx, ny, ok := a.hold(x, y)
	if !ok || dragging() {
		return false
	}
	pSetCursorPos.Call(uintptr(nx), uintptr(ny))
	return true
}

// dragging reports whether a mouse button is down, either one as they may be
// swapped. A window dragged to the corner has to get all the way there to snap.
func dragging() bool {
	l, _, _ := pGetAsyncKeyState.Call(vkLbutton)
	r, _, _ := pGetAsyncKeyState.Call(vkRbutton)
	return (l|r)&0x8000 != 0
}

// clockCorner is what the option's own thread keeps.
type clockCorner struct {
	ui    trayButtons
	pace  watchPace
	end   int32     // where the last button ends, from the end of the taskbar
	asked time.Time // when that was found
	said  clockArea // as last logged
}

func runClockCorner(ready, done chan struct{}) {
	runtime.LockOSThread()
	defer close(done)
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	id, _, _ := pGetCurrentThreadId.Call()
	clockThread.Store(id)
	var c clockCorner
	c.ui.open()
	c.look(true)
	var m msg
	pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0) // makes the message queue
	close(ready)
	for {
		if r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			break
		}
		if m.Hwnd != 0 {
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			continue
		}
		switch m.Message {
		case wmClockNear:
			c.pace.near()
			c.look(true)
		case wmTimerMsg:
			c.look(false)
		}
	}
	clockAreas.Store(nil)
	clockWatch.Store(false)
	c.pace.stop()
	c.ui.close()
}

// look notes where the corner is and what shows there. It asks where the
// button ends only when the pointer comes near, as that takes Explorer a while.
func (c *clockCorner) look(near bool) {
	tray, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(&trayClass[0])), 0)
	if tray == 0 {
		clockAreas.Store(nil)
		clockWatch.Store(c.pace.looked(false))
		return
	}
	tr, dpi := windowRect(tray), dpiOf(tray)
	if near && time.Since(c.asked) > clockButtonAge {
		if b, ok := c.ui.last(tray); ok {
			c.end = tr.Right - b.Right
		} else {
			c.end = scale(clockGap, dpi)
		}
		c.asked = time.Now()
	}
	a := clockArea{
		tray:  tr,
		nearX: tr.Right - scale(clockNearWidth, dpi),
		stopX: tr.Right - c.end - clockInset,
		holds: windowAt(tr.Right-1, tr.Bottom-1) == tray && !monitorAt(tr.Right, tr.Bottom-1),
		below: monitorAt(tr.Right-1, tr.Bottom),
	}
	clockAreas.Store(&a)
	if said := (clockArea{tray: a.tray, stopX: a.stopX}); said != c.said {
		c.said = said
		logf("clock corner: pointer stops %dpx from the right edge", a.tray.Right-1-a.stopX)
	}
	// A pointer that got past before this was known goes back to the clock.
	var p struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	if nx, ny, ok := a.hold(p.X, p.Y); ok && !hookPaused.Load() && !dragging() {
		pSetCursorPos.Call(uintptr(nx), uintptr(ny))
	}
	clockWatch.Store(c.pace.looked(a.holds && p.X >= a.nearX && p.Y >= tr.Top))
}

func monitorAt(x, y int32) bool {
	r := rect{x, y, x + 1, y + 1}
	m, _, _ := pMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNull)
	return m != 0
}

// windowAt returns the top-level window that gets a click at a point. It can
// wait for other programs, so it is not for the hook.
func windowAt(x, y int32) uintptr {
	at, _, _ := pWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	root, _, _ := pGetAncestor.Call(at, gaRoot)
	return root
}

// trayButtons finds the buttons at the end of the taskbar. They have no
// windows of their own, so it asks through UI Automation, as screen readers
// do. Without it, clockGap says where the last one ends.
type trayButtons struct {
	client, condition unsafe.Pointer
}

var (
	oleaut32        = syscall.NewLazyDLL("oleaut32.dll")
	pCoUninitialize = ole32.NewProc("CoUninitialize")
	pSysAllocString = oleaut32.NewProc("SysAllocString")
	pSysFreeString  = oleaut32.NewProc("SysFreeString")

	clsidUIAutomation = guid{0xFF48DBA4, 0x60EF, 0x4201, [8]byte{0xAA, 0x87, 0x54, 0x10, 0x3E, 0xEF, 0x59, 0x4E}}
	iidUIAutomation   = guid{0x30CBE57D, 0xD9D0, 0x452A, [8]byte{0xAB, 0x13, 0x7A, 0xC5, 0xAC, 0x48, 0x25, 0xEE}}
)

// Places in the COM method tables, and values, from uiautomationclient.h.
const (
	uiaElementFromHandle    = 6
	uiaPropertyCondition    = 23
	uiaElementFindAll       = 6
	uiaElementRectangle     = 43
	uiaArrayLength          = 3
	uiaArrayGet             = 4
	uiaAutomationIDProperty = 30011
	uiaScopeDescendants     = 4
	variantBSTR             = 8
	clsctxInprocServer      = 1
)

func (b *trayButtons) open() {
	ssCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
	ssCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidUIAutomation)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidUIAutomation)), uintptr(unsafe.Pointer(&b.client)))
	if b.client == nil {
		logf("UI Automation is not available, assuming where the clock ends")
		return
	}
	id, _, _ := pSysAllocString.Call(uintptr(unsafe.Pointer(&utf16("SystemTrayIcon")[0])))
	defer pSysFreeString.Call(id)
	v := struct { // VARIANT, which goes by address when passed by value
		Type uint16
		_    [3]uint16
		Val  uintptr
		_    uintptr
	}{Type: variantBSTR, Val: id}
	comCall(b.client, uiaPropertyCondition, uiaAutomationIDProperty, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&b.condition)))
}

func (b *trayButtons) close() {
	if b.condition != nil {
		comRelease(b.condition)
	}
	if b.client != nil {
		comRelease(b.client)
	}
	*b = trayButtons{}
	pCoUninitialize.Call()
}

// last returns the button nearest the right end: the clock, or the bell beside
// it, which opens the same thing.
func (b *trayButtons) last(tray uintptr) (r rect, ok bool) {
	if b.condition == nil {
		return rect{}, false
	}
	var bar, found unsafe.Pointer
	if comCall(b.client, uiaElementFromHandle, tray, uintptr(unsafe.Pointer(&bar))); bar == nil {
		return rect{}, false
	}
	defer comRelease(bar)
	if comCall(bar, uiaElementFindAll, uiaScopeDescendants, uintptr(b.condition), uintptr(unsafe.Pointer(&found))); found == nil {
		return rect{}, false
	}
	defer comRelease(found)
	var n int32
	comCall(found, uiaArrayLength, uintptr(unsafe.Pointer(&n)))
	for i := int32(0); i < n; i++ {
		var e unsafe.Pointer
		if comCall(found, uiaArrayGet, uintptr(i), uintptr(unsafe.Pointer(&e))); e == nil {
			continue
		}
		var er rect
		if hr := comCall(e, uiaElementRectangle, uintptr(unsafe.Pointer(&er))); hr == 0 && er.Right > er.Left && (!ok || er.Right > r.Right) {
			r, ok = er, true
		}
		comRelease(e)
	}
	return r, ok
}
