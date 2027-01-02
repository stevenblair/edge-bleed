//go:build windows

package main

// Extends the Start button to the corner. With the taskbar icons centred, the
// strip from the left end of the taskbar to the Start button is empty, and a
// click there does nothing. With this on, a left click anywhere in it opens
// Start, so the corner of the screen is a target again. Right-click still
// opens the taskbar's own menu.
//
// The mouse hook only reports what happens near the strip, and lets the click
// through: the taskbar ignores it, or closes an open Start menu with it. A
// thread of its own does the rest. It checks the taskbar is really what is
// under the pointer, lights up the Start button, and presses the Windows key
// once the click is over.
//
// The Start button is drawn inside the taskbar and has no window of its own,
// but the taskbar keeps a hidden one, left from older versions, in the same
// place.

import (
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	startCornerValueName = "StartCorner"
	vkLwin               = 0x5B

	wmStartNear = 0x8000 + 3 // WM_APP + 3 on, posted by the hook
	wmStartDown = 0x8000 + 4 // with the window that was in front
	wmStartUp   = 0x8000 + 5
	wmTimerMsg  = 0x0113

	startIdleTick  = 1000 // ms between looks at where the strip is
	startWatchTick = 30   // and while the pointer is in it or near it
	startWatchLook = 5    // looks before giving up on a pointer that is only near

	// startSettle is how long after the release the key is pressed. Windows
	// does not open Start if a mouse button changes while the key is down.
	startSettle = 40 * time.Millisecond
)

var (
	pFindWindowW   = user32.NewProc("FindWindowW")
	pFindWindowExW = user32.NewProc("FindWindowExW")

	trayClass  = utf16("Shell_TrayWnd")
	startClass = utf16("Start")

	startCornerOn = loadSwitch(startCornerValueName) // main thread only

	// Read by the hook thread. startStrip is nil while the option is off or
	// there is no strip.
	startStrip  atomic.Pointer[rect]
	startThread atomic.Uintptr
	startWatch  atomic.Bool // looking often, so there is no need to report moves

	startPressed bool // hook thread only
	startDone    chan struct{}
)

func setStartCorner(on bool) {
	startCornerOn = on
	saveSwitch(startCornerValueName, on)
	if on {
		logf("Start extended to the corner")
		startStartCorner()
	} else {
		logf("Start back to its own size")
		stopStartCorner()
	}
}

func startStartCorner() {
	if !startCornerOn || startDone != nil {
		return
	}
	startDone = make(chan struct{})
	ready := make(chan struct{})
	go runStartCorner(ready, startDone)
	<-ready
}

func stopStartCorner() {
	if startDone == nil {
		return
	}
	pPostThreadMessageW.Call(startThread.Load(), wmQuit, 0, 0)
	<-startDone
	startDone = nil
}

// startCornerMouse is the hook's part. It compares the point with the strip
// and posts, and nothing else, as it runs for every mouse move.
func startCornerMouse(message uint32, x, y int32) {
	strip := startStrip.Load()
	if strip == nil {
		startPressed = false
		return
	}
	switch message {
	case wmMouseMove:
		if nearStrip(*strip, x, y) && startWatch.CompareAndSwap(false, true) {
			pPostThreadMessageW.Call(startThread.Load(), wmStartNear, 0, 0)
		}
	case wmLButtonDown:
		if startPressed = nearStrip(*strip, x, y); startPressed {
			front, _, _ := ssGetForegroundWindow.Call() // before the click changes it
			pPostThreadMessageW.Call(startThread.Load(), wmStartDown, front, 0)
		}
	case wmLButtonUp:
		if startPressed {
			startPressed = false
			pPostThreadMessageW.Call(startThread.Load(), wmStartUp, 0, 0)
		}
	}
}

// nearStrip has no limit to the left or below: the hook sees where a move
// would go, and a push into the corner is aimed past it. Where the pointer
// really is gets checked later.
func nearStrip(strip rect, x, y int32) bool { return x < strip.Right && y >= strip.Top }

// stripOf returns the empty strip left of the Start button. There is none when
// the icons are on the left, as Start then begins where the taskbar does.
func stripOf(tray, start rect) (rect, bool) {
	if start.Left <= tray.Left || start.Left >= tray.Right || start.Right <= start.Left ||
		start.Top < tray.Top || start.Bottom > tray.Bottom {
		return rect{}, false
	}
	return rect{tray.Left, tray.Top, start.Left, tray.Bottom}, true
}

func findStrip() (tray uintptr, strip, button rect, ok bool) {
	tray, _, _ = pFindWindowW.Call(uintptr(unsafe.Pointer(&trayClass[0])), 0)
	if tray == 0 {
		return 0, rect{}, rect{}, false
	}
	start, _, _ := pFindWindowExW.Call(tray, 0, uintptr(unsafe.Pointer(&startClass[0])), 0)
	if start == 0 {
		return 0, rect{}, rect{}, false
	}
	button = windowRect(start)
	strip, ok = stripOf(windowRect(tray), button)
	return tray, strip, button, ok && !widgetsOn()
}

// startCorner is what the option's own thread keeps.
type startCorner struct {
	light highlight
	pace  watchPace
	click startClick
}

// startClick follows one click. Start opens on release, like the real button,
// unless it was open before: then the press has just closed it.
type startClick struct{ pressed, wasOpen bool }

func (c *startClick) press(inStrip, startOpen bool) {
	c.pressed, c.wasOpen = inStrip, startOpen
}

func (c *startClick) release(inStrip bool) (open bool) {
	open = c.pressed && inStrip && !c.wasOpen
	c.pressed = false
	return open
}

func runStartCorner(ready, done chan struct{}) {
	runtime.LockOSThread()
	defer close(done)
	pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
	id, _, _ := pGetCurrentThreadId.Call()
	startThread.Store(id)
	var s startCorner
	s.light.create("Start button")
	s.look()
	// Make the message queue before the hook or a stop posts to it.
	var m msg
	pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0)
	close(ready)
	for {
		if r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			break
		}
		if m.Hwnd == 0 {
			switch m.Message {
			case wmStartNear:
				s.pace.near()
				s.look()
				continue
			case wmTimerMsg:
				s.look()
				continue
			case wmStartDown:
				s.click.press(s.look(), isStartMenu(m.WParam))
				s.look() // draws it pressed
				continue
			case wmStartUp:
				if s.click.release(s.look()) {
					time.Sleep(startSettle)
					openStart()
				}
				s.look()
				continue
			}
		}
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	startStrip.Store(nil)
	startWatch.Store(false)
	s.pace.stop()
	s.light.destroy()
}

// look finds the strip, and reports whether the pointer is in it with the
// taskbar there to be clicked, not under a full-screen window. It shows or
// hides the highlight to match.
func (s *startCorner) look() bool {
	tray, strip, button, ok := findStrip()
	if ok {
		startStrip.Store(&strip)
	} else {
		startStrip.Store(nil)
	}
	in := false
	if ok && !hookPaused.Load() {
		var p struct{ X, Y int32 }
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		if strip.contains(p.X, p.Y) {
			in = windowAt(p.X, p.Y) == tray
		}
	}
	startWatch.Store(s.pace.looked(in))
	if in {
		s.light.show(button, s.click.pressed, true)
	} else {
		s.light.hide()
	}
	return in
}

// widgetsOn reports whether the Widgets button may be showing. Windows puts it
// in that corner when the icons are centred, so the strip is not free then.
func widgetsOn() bool {
	if v, ok := regDword(syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Policies\Microsoft\Dsh`, "AllowNewsAndInterests"); ok && v == 0 {
		return false
	}
	v, ok := regDword(syscall.HKEY_CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`, "TaskbarDa")
	return !ok || v != 0
}

func regDword(root syscall.Handle, path, name string) (uint32, bool) {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(root, &utf16(path)[0], 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return 0, false
	}
	defer syscall.RegCloseKey(key)
	var v, typ uint32
	size := uint32(4)
	err := syscall.RegQueryValueEx(key, &utf16(name)[0], nil, &typ, (*byte)(unsafe.Pointer(&v)), &size)
	return v, err == nil && typ == syscall.REG_DWORD
}

// isStartMenu reports whether a window is the open Start menu, or the search
// page it turns into.
func isStartMenu(h uintptr) bool {
	switch processName(h) {
	case "startmenuexperiencehost.exe", "searchhost.exe":
		return true
	}
	return false
}

// openStart presses the Windows key. Press and release go in one call, so no
// other input can come between them. It then logs whether Start opened.
func openStart() {
	in := [2]keyInput{mxKeyInput(vkLwin, false), mxKeyInput(vkLwin, true)}
	if n, _, err := pSendInput.Call(2, uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0])); n != 2 {
		logf("corner click: could not press the Windows key: %v", err)
		return
	}
	go func() {
		sent := time.Now()
		var front uintptr
		for time.Since(sent) < time.Second {
			if front, _, _ = ssGetForegroundWindow.Call(); isStartMenu(front) {
				logf("corner click: Start opened after %d ms", time.Since(sent).Milliseconds())
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		logf("corner click: Start did not open, %s (%s) is in front", processName(front), className(front))
	}()
}
