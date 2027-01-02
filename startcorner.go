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
// place. The highlight is a small see-through window on top of the button, as
// nothing outside Explorer can make the button show its own.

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
	pFindWindowW         = user32.NewProc("FindWindowW")
	pFindWindowExW       = user32.NewProc("FindWindowExW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteDC            = gdi32.NewProc("DeleteDC")

	trayClass    = utf16("Shell_TrayWnd")
	startClass   = utf16("Start")
	overlayClass = utf16("edge-bleed-start")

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
	overlay uintptr
	timer   uintptr
	fast    bool // the timer is at startWatchTick
	looks   int  // left before it slows down again
	shown   bool
	area    rect // the button under the highlight, as last drawn
	click   startClick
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
	s.createOverlay()
	s.look()
	s.setTimer(startIdleTick)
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
				// The hook reports a move before the pointer gets there,
				// and there may be no other, so look a few times.
				s.looks = startWatchLook
				s.look()
				continue
			case wmTimerMsg:
				s.look()
				continue
			case wmStartDown:
				s.click.press(s.look(), isStartMenu(m.WParam))
				s.draw()
				continue
			case wmStartUp:
				if s.click.release(s.look()) {
					time.Sleep(startSettle)
					openStart()
				}
				s.draw()
				continue
			}
		}
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	startStrip.Store(nil)
	startWatch.Store(false)
	s.setTimer(0)
	if s.overlay != 0 {
		pDestroyWindow.Call(s.overlay)
	}
}

func (s *startCorner) setTimer(ms uintptr) {
	if s.timer != 0 {
		pKillTimer.Call(0, s.timer)
		s.timer = 0
	}
	if ms != 0 {
		s.timer, _, _ = pSetTimer.Call(0, 0, ms, 0)
	}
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
		if p.X >= strip.Left && p.X < strip.Right && p.Y >= strip.Top && p.Y < strip.Bottom {
			at, _, _ := pWindowFromPoint.Call(uintptr(uint32(p.X)) | uintptr(uint32(p.Y))<<32)
			root, _, _ := pGetAncestor.Call(at, gaRoot)
			in = root == tray
		}
	}
	if in {
		s.looks = startWatchLook
	} else if s.looks > 0 {
		s.looks--
	}
	if fast := s.looks > 0; fast != s.fast {
		s.fast = fast
		if fast {
			s.setTimer(startWatchTick)
		} else {
			s.setTimer(startIdleTick)
		}
	}
	startWatch.Store(s.fast)
	if in {
		if !s.shown || s.area != button {
			s.area = button
			s.show()
		}
	} else if s.shown {
		s.shown = false
		pShowWindow.Call(s.overlay, 0)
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

const (
	wsPopup          = 0x80000000
	overlayExStyle   = 0x00080000 | 0x00000020 | 0x08000000 | 0x00000080 | 0x00000008 // layered, click-through, never active, no taskbar button, topmost
	ulwAlpha         = 2
	acSrcAlpha       = 1
	overlayMargin    = 4 // around the highlight, at 100% scaling
	overlayRadius    = 4
	overlayHover     = 0x17 // how strong the highlight is, out of 255
	overlayPressed   = 0x0E
	swpNoMoveNoSizeF = 0x0001 | 0x0002
)

func (s *startCorner) createOverlay() {
	inst, _, _ := pGetModuleHandleW.Call(0)
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: pDefWindowProcW.Addr(), Instance: inst, ClassName: &overlayClass[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))) // fails the second time the option is turned on, as it is there already
	s.overlay, _, _ = pCreateWindowExW.Call(overlayExStyle, uintptr(unsafe.Pointer(&overlayClass[0])), 0, wsPopup, 0, 0, 1, 1, 0, 0, inst, 0)
	if s.overlay == 0 {
		logf("no highlight for the Start button, could not make its window")
	}
}

// show draws the highlight over the button and puts it in front.
func (s *startCorner) show() {
	if s.overlay == 0 {
		return
	}
	s.paint()
	pShowWindow.Call(s.overlay, 4) // SW_SHOWNOACTIVATE
	pSetWindowPos.Call(s.overlay, ^uintptr(0), 0, 0, 0, 0, swpNoMoveNoSizeF|swpNoActivateFlg)
	s.shown = true
}

// draw brings the highlight up to date with the button being held, and back
// in front of the taskbar, which comes forward when it is clicked.
func (s *startCorner) draw() {
	if s.shown {
		s.show()
	}
}

func (s *startCorner) paint() {
	w, h := s.area.Right-s.area.Left, s.area.Bottom-s.area.Top
	alpha := uint32(overlayHover)
	if s.click.pressed {
		alpha = overlayPressed
	}
	white := uint32(255)
	if windowsUsesLightTheme() {
		white = 0
	}
	pix := highlightPixels(int(w), int(h), int(scale(overlayMargin, dpiOf(s.overlay))), int(scale(overlayRadius, dpiOf(s.overlay))), alpha, white)

	dc, _, _ := pCreateCompatibleDC.Call(0)
	defer pDeleteDC.Call(dc)
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: w, Height: -h, Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return
	}
	defer pDeleteObject.Call(bmp)
	copy(unsafe.Slice((*uint32)(bits), len(pix)), pix)
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)
	at := struct{ X, Y int32 }{s.area.Left, s.area.Top}
	size := struct{ W, H int32 }{w, h}
	var from struct{ X, Y int32 }
	blend := [4]byte{0, 0, 255, acSrcAlpha}
	pUpdateLayeredWindow.Call(s.overlay, 0, uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&size)), dc,
		uintptr(unsafe.Pointer(&from)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
}

// highlightPixels draws a square with rounded corners in the middle of a
// button, in premultiplied BGRA. white is 255 for a light highlight, 0 for a
// dark one.
func highlightPixels(w, h, margin, radius int, alpha, white uint32) []uint32 {
	pix := make([]uint32, w*h)
	side := h - 2*margin
	left := (w - side) / 2
	const sub = 4 // samples each way per pixel, for smooth corners
	for y := margin; y < margin+side; y++ {
		for x := max(left, 0); x < min(left+side, w); x++ {
			n := uint32(0)
			for i := 0; i < sub*sub; i++ {
				// In units of 1/(2*sub) pixel from the nearest edges.
				px, py := (x-left)*2*sub+2*(i%sub)+1, (y-margin)*2*sub+2*(i/sub)+1
				px, py = min(px, side*2*sub-px), min(py, side*2*sub-py)
				r := radius * 2 * sub
				if px >= r || py >= r || (r-px)*(r-px)+(r-py)*(r-py) <= r*r {
					n++
				}
			}
			a := (alpha*n + sub*sub/2) / (sub * sub)
			c := a * white / 255
			pix[y*w+x] = a<<24 | c<<16 | c<<8 | c
		}
	}
	return pix
}
