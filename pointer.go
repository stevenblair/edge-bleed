//go:build windows

package main

import (
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	pSetWindowsHookExW  = user32.NewProc("SetWindowsHookExW")
	pUnhookWindowsHookE = user32.NewProc("UnhookWindowsHookEx")
	pCallNextHookEx     = user32.NewProc("CallNextHookEx")
	pSetCursorPos       = user32.NewProc("SetCursorPos")
	pGetTopWindow       = user32.NewProc("GetTopWindow")
	pGetWindow          = user32.NewProc("GetWindow")
	pGetWindowLongW     = user32.NewProc("GetWindowLongW")
)

const (
	whMouseLL          = 14
	wmMouseMove        = 0x0200
	wmLButtonDown      = 0x0201
	gwHwndNext         = 2
	gwlExStyle         = ^uintptr(19) // GWL_EXSTYLE (-20)
	wsExTransparent    = 0x00000020
	dwmwaCloaked       = 14
	maxWindowsToSearch = 1000
)

type mouseHookStruct struct {
	Pt          struct{ X, Y int32 }
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

// hookStops is what the mouse hook reads: a copy of the stops, replaced as a
// whole whenever one changes, so the hook thread never shares a map with the
// thread that measures windows.
type hookStops struct {
	stops   []hookStop
	bottom  int32 // the lowest stop row, so almost every move needs one comparison
	buttons []hookButton
}

// hookButton is the maximize button of a zoned, restored window.
type hookButton struct {
	window uintptr
	area   rect
}

type hookStop struct {
	window uintptr
	stop
}

var (
	currentStops      atomic.Pointer[hookStops]
	hookPaused        atomic.Bool
	hookThread        uintptr
	mainThread        uintptr
	pressedButton     uintptr // hook thread only: the window whose maximize button press was caught
	hookDone          chan struct{}
	mouseHookCallback = syscall.NewCallback(onMouse)
)

// installMouseHook runs the mouse hook on a thread of its own that does
// nothing else. Windows waits for a low-level hook on every mouse event, and
// skips it, then removes it for good, if the thread is busy. The main thread
// spends time waiting on other apps while it measures windows, so it cannot
// host the hook.
func installMouseHook() error {
	publishStops()
	go func() {
		for n := range hookNotes {
			logf("hook: %s", n)
		}
	}()
	ready := make(chan error, 1)
	hookDone = make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(hookDone)
		pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
		hookThread, _, _ = pGetCurrentThreadId.Call()
		inst, _, _ := pGetModuleHandleW.Call(0)
		hook, _, _ := pSetWindowsHookExW.Call(whMouseLL, mouseHookCallback, inst, 0)
		if hook == 0 {
			ready <- errors.New("SetWindowsHookEx failed")
			return
		}
		ready <- nil
		var m msg
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
		}
		pUnhookWindowsHookE.Call(hook)
	}()
	return <-ready
}

func removeMouseHook() {
	if hookThread == 0 {
		return
	}
	pPostThreadMessageW.Call(hookThread, wmQuit, 0, 0)
	<-hookDone
	hookThread = 0
}

// publishStops hands the hook a fresh copy of the stops.
func publishStops() {
	hs := &hookStops{bottom: -1 << 31}
	for h, s := range stops {
		hs.stops = append(hs.stops, hookStop{h, s})
		hs.bottom = max(hs.bottom, s.area.Bottom)
	}
	for h, r := range buttons {
		hs.buttons = append(hs.buttons, hookButton{h, r})
	}
	currentStops.Store(hs)
	hookPaused.Store(paused)
}

// onMouse runs for every mouse event in the session, so it must be quick.
// Only moves into the top few pixels of the screen get past the first
// comparison.
func onMouse(nCode, wParam uintptr, ms *mouseHookStruct) uintptr {
	if int32(nCode) >= 0 && !hookPaused.Load() && zoneMaxOn.Load() {
		switch uint32(wParam) {
		case wmLButtonDown:
			w := currentStops.Load().buttonAt(ms.Pt.X, ms.Pt.Y)
			hookNote("press at %d,%d: maximize button of %#x (%d buttons known)", ms.Pt.X, ms.Pt.Y, w, len(currentStops.Load().buttons))
			if w != 0 {
				pressedButton = w
				return 1 // the app never sees the press, so it does not maximize itself
			}
		case wmLButtonUp:
			if w := pressedButton; w != 0 {
				pressedButton = 0
				at := currentStops.Load().buttonAt(ms.Pt.X, ms.Pt.Y)
				hookNote("release at %d,%d: button of %#x, pressed on %#x", ms.Pt.X, ms.Pt.Y, at, w)
				if at == w {
					pPostThreadMessageW.Call(mainThread, wmZoneMaximize, w, 0)
				}
				return 1 // released away from the button: a cancelled click, as Windows treats it
			}
		}
	}
	if int32(nCode) >= 0 {
		startCornerMouse(uint32(wParam), ms.Pt.X, ms.Pt.Y)
		if uint32(wParam) == wmMouseMove && clockCornerMove(ms.Pt.X, ms.Pt.Y) {
			return 1
		}
	}
	if int32(nCode) >= 0 && uint32(wParam) == wmMouseMove && !hookPaused.Load() {
		hs := currentStops.Load()
		limit := hs.bottom
		if *optDiag {
			limit += diagTopRows // record near misses too
		}
		if ms.Pt.Y < limit {
			var from struct{ X, Y int32 }
			pGetCursorPos.Call(uintptr(unsafe.Pointer(&from)))
			d := hookDecision{target: ms.Pt, from: from}
			if ms.Pt.Y < hs.bottom {
				d.reachedCheck = true
				if x, y, ok := hs.resolve(ms.Pt.X, ms.Pt.Y, from.X); ok {
					d.resolved, d.put.X, d.put.Y = true, x, y
					diagRecord(d)
					pSetCursorPos.Call(uintptr(x), uintptr(y))
					return 1 // drop the move that went too far
				}
			}
			diagRecord(d)
		}
	}
	r, _, _ := pCallNextHookEx.Call(0, nCode, wParam, uintptr(unsafe.Pointer(ms)))
	return r
}

// resolve returns where to put the pointer instead of (x, y), if (x, y) is in
// the stop of the window showing there. fromX is where the pointer is now.
//
// A stop spans the whole window, including the invisible resize borders on
// its sides, because Windows treats those as part of the window. Above the
// stop row there, the pointer skips the border in the direction it is moving:
// into the window's frame when entering, or past the border when leaving,
// where the next window's stop applies.
func (hs *hookStops) resolve(x, y, fromX int32) (int32, int32, bool) {
	s, ok := hs.stopAt(x, y)
	if !ok {
		return 0, 0, false
	}
	for i := 0; i < 4; i++ {
		switch {
		case x >= s.frameLeft && x < s.frameRight:
			return x, s.stopY, true
		case x < s.frameLeft && x < fromX: // leaving to the left
			x = s.area.Left - 1
		case x < s.frameLeft:
			return s.frameLeft, s.stopY, true
		case x > fromX: // leaving to the right
			x = s.area.Right
		default:
			return s.frameRight - 1, s.stopY, true
		}
		next, ok := hs.stopAt(x, y)
		if !ok {
			return x, y, true // past the border, into a window without a stop
		}
		s = next
	}
	return x, s.stopY, true
}

// stopAt returns the stop of the window showing at (x, y), if the point is in
// it. Windows in the same zone are stacked, with stops in the same place, so
// it finds the window in front first. A point above the screen is checked on
// the screen's top row, where Windows will put the pointer.
func (hs *hookStops) stopAt(x, y int32) (stop, bool) {
	var front uintptr
	frontY := int32(-1 << 31)
	for _, s := range hs.stops {
		a := s.area
		if x < a.Left || x >= a.Right || y < a.Top || y >= a.Bottom {
			continue
		}
		if probeY := max(y, s.edge); front == 0 || probeY != frontY {
			front, frontY = windowShowingAt(x, probeY), probeY
		}
		if s.window == front {
			return s.stop, true
		}
	}
	return stop{}, false
}

// hookNotes carries click decisions from the hook thread to the log, with -v.
// The hook never waits: a full channel drops the note.
var hookNotes = make(chan string, 64)

func hookNote(format string, a ...any) {
	if *optVerbose {
		select {
		case hookNotes <- fmt.Sprintf(format, a...):
		default:
		}
	}
}

// buttonAt returns the window whose maximize button is at (x, y), if that
// window is the one showing there.
func (hs *hookStops) buttonAt(x, y int32) uintptr {
	if hs == nil {
		return 0
	}
	for _, b := range hs.buttons {
		a := b.area
		if x >= a.Left && x < a.Right && y >= a.Top && y < a.Bottom {
			if windowShowingAt(x, y) == b.window {
				return b.window
			}
			return 0
		}
	}
	return 0
}

// windowShowingAt finds the top-level window under a point by walking the
// window stack from the top. It skips hidden, minimized, cloaked, and
// click-through windows. Unlike WindowFromPoint it sends no message to other
// programs, so a hung app cannot stall the mouse hook.
func windowShowingAt(x, y int32) uintptr {
	h, _, _ := pGetTopWindow.Call(0)
	for i := 0; h != 0 && i < maxWindowsToSearch; i++ {
		if callBool(pIsWindowVisible, h) && !callBool(pIsIconic, h) {
			r := windowRect(h)
			if x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom {
				ex, _, _ := pGetWindowLongW.Call(h, gwlExStyle)
				var cloaked uint32
				pDwmGetWindowAttribute.Call(h, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
				if ex&wsExTransparent == 0 && cloaked == 0 {
					return h
				}
			}
		}
		h, _, _ = pGetWindow.Call(h, gwHwndNext)
	}
	return 0
}
