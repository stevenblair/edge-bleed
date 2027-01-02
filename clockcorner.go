//go:build windows

package main

// Extends the clock to the corner. The clock, which opens the calendar and
// notifications, stops a few pixels short of the right end of the taskbar. The
// rest is the Show desktop button, or nothing when that is turned off, so a
// click thrown into the corner of the screen misses. With this on, a left
// click there opens the calendar and notifications.
//
// The mouse hook keeps these clicks from the taskbar, so that Show desktop, or
// a clock that does reach that far, cannot act on them as well. The hook may
// not wait for other programs, so a thread of its own finds out beforehand
// whether the taskbar is what shows in the corner. That thread also lights up
// the button next to the corner, and presses Win+N once the click is over.

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	clockCornerValueName = "ClockCorner"
	vkN                  = 0x4E

	wmClockNear = 0x8000 + 6 // WM_APP + 6 on, posted by the hook
	wmClockDown = 0x8000 + 7
	wmClockUp   = 0x8000 + 8

	clockCornerWidth = 12  // of the part that takes clicks, at 100% scaling
	clockNearWidth   = 300 // how close the pointer comes before looking often

	clockButtonAge = 500 * time.Millisecond // before asking again where the button is
)

var (
	clockCornerOn = loadSwitch(clockCornerValueName) // main thread only

	// Read by the hook thread. clockAreas is nil while the option is off.
	clockAreas  atomic.Pointer[clockArea]
	clockThread atomic.Uintptr
	clockWatch  atomic.Bool // looking often, so there is no need to report moves

	clockPressed bool // hook thread only: this press was kept from the taskbar
	clockDone    chan struct{}
)

// clockArea is the corner as last seen.
type clockArea struct {
	corner  rect
	near    rect // no limit to the right or below, see nearStrip
	showing bool // the taskbar is there, not under a full-screen window
}

func clockAreaOf(tray rect, dpi int32) clockArea {
	return clockArea{
		corner: rect{max(tray.Left, tray.Right-scale(clockCornerWidth, dpi)), tray.Top, tray.Right, tray.Bottom},
		near:   rect{tray.Right - scale(clockNearWidth, dpi), tray.Top, 1 << 30, 1 << 30},
	}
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

// clockCornerMouse is the hook's part. It reports whether to keep the event
// from the taskbar. A release is kept only if its press was.
func clockCornerMouse(message uint32, x, y int32) (eat bool) {
	if message == wmLButtonUp && clockPressed {
		clockPressed = false
		pPostThreadMessageW.Call(clockThread.Load(), wmClockUp, 0, 0)
		return true
	}
	a := clockAreas.Load()
	if a == nil || hookPaused.Load() || !a.near.contains(x, y) {
		return false
	}
	switch message {
	case wmMouseMove:
		if clockWatch.CompareAndSwap(false, true) {
			pPostThreadMessageW.Call(clockThread.Load(), wmClockNear, 0, 0)
		}
	case wmLButtonDown:
		var p struct{ X, Y int32 }
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		if a.showing && a.corner.contains(p.X, p.Y) {
			clockPressed = true
			pPostThreadMessageW.Call(clockThread.Load(), wmClockDown, 0, 0)
			return true
		}
	}
	return false
}

// clockCorner is what the option's own thread keeps.
type clockCorner struct {
	light   highlight
	ui      trayButtons
	pace    watchPace
	pressed bool
	button  rect
	asked   time.Time // when button was found
}

func runClockCorner(ready, done chan struct{}) {
	runtime.LockOSThread()
	defer close(done)
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	id, _, _ := pGetCurrentThreadId.Call()
	clockThread.Store(id)
	var c clockCorner
	c.light.create("clock")
	c.ui.open()
	c.look()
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
			c.look()
		case wmTimerMsg:
			c.look()
		case wmClockDown:
			c.pressed = true
			c.look()
		case wmClockUp:
			c.pressed = false
			if c.look() { // released outside, it is a cancelled click
				time.Sleep(startSettle)
				openNotifications()
			}
		}
	}
	clockAreas.Store(nil)
	clockWatch.Store(false)
	c.pace.stop()
	c.light.destroy()
	c.ui.close()
}

// look notes where the corner is and whether the taskbar shows there, and
// reports whether the pointer is in it. It shows or hides the highlight to
// match.
func (c *clockCorner) look() bool {
	in := false
	tray, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(&trayClass[0])), 0)
	if tray == 0 {
		clockAreas.Store(nil)
	} else {
		a := clockAreaOf(windowRect(tray), dpiOf(tray))
		a.showing = windowAt(a.corner.Right-1, a.corner.Bottom-1) == tray
		clockAreas.Store(&a)
		var p struct{ X, Y int32 }
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		in = a.showing && !hookPaused.Load() && a.corner.contains(p.X, p.Y)
	}
	clockWatch.Store(c.pace.looked(in))
	if !in {
		c.light.hide()
		return false
	}
	if time.Since(c.asked) > clockButtonAge {
		c.button, _ = c.ui.last(tray)
		c.asked = time.Now()
	}
	if c.button.Right > c.button.Left {
		c.light.show(c.button, c.pressed, false)
	} else {
		c.light.hide()
	}
	return true
}

// windowAt returns the top-level window that gets a click at a point. It can
// wait for other programs, so it is not for the hook.
func windowAt(x, y int32) uintptr {
	at, _, _ := pWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	root, _, _ := pGetAncestor.Call(at, gaRoot)
	return root
}

// openNotifications presses Win+N, which also closes them if they are open.
// It then logs what came to the front.
func openNotifications() {
	before, _, _ := ssGetForegroundWindow.Call()
	in := [4]keyInput{mxKeyInput(vkLwin, false), mxKeyInput(vkN, false), mxKeyInput(vkN, true), mxKeyInput(vkLwin, true)}
	if n, _, err := pSendInput.Call(4, uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0])); n != 4 {
		logf("clock corner click: could not press Win+N: %v", err)
		return
	}
	go func() {
		sent := time.Now()
		for time.Since(sent) < time.Second {
			if now, _, _ := ssGetForegroundWindow.Call(); now != 0 && now != before {
				logf("clock corner click: %s came to the front after %d ms, from %s", processName(now), time.Since(sent).Milliseconds(), processName(before))
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		logf("clock corner click: nothing opened, %s is still in front", processName(before))
	}()
}

// trayButtons finds the buttons at the end of the taskbar. They have no
// windows of their own, so it asks through UI Automation, as screen readers
// do. Without it there is no highlight, and the clicks still work.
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
		logf("no highlight for the clock, UI Automation is not available")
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
