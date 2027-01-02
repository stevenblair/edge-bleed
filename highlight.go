//go:build windows

package main

// The highlight that the corner options show on a taskbar button. Nothing
// outside Explorer can make the button show its own, so this is a small
// see-through window on top of it, which lets clicks through. Each one belongs
// to the thread that made it.

import "unsafe"

var (
	pShowWindow          = user32.NewProc("ShowWindow")
	pUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteDC            = gdi32.NewProc("DeleteDC")

	highlightClass = utf16("edge-bleed-highlight")
)

const (
	wsPopup          = 0x80000000
	highlightExStyle = 0x00080000 | 0x00000020 | 0x08000000 | 0x00000080 | 0x00000008 // layered, click-through, never active, no taskbar button, topmost
	ulwAlpha         = 2
	acSrcAlpha       = 1
	highlightMargin  = 4 // above and below, at 100% scaling
	highlightRadius  = 4
	highlightHover   = 0x17 // how strong it is, out of 255
	highlightPressed = 0x0E
	swpNoMoveNoSize  = 0x0001 | 0x0002
)

type highlight struct {
	wnd     uintptr
	shown   bool
	area    rect // as last drawn
	pressed bool
}

func (l *highlight) create(what string) {
	inst, _, _ := pGetModuleHandleW.Call(0)
	wc := wndClassEx{CbSize: uint32(unsafe.Sizeof(wndClassEx{})), WndProc: pDefWindowProcW.Addr(), Instance: inst, ClassName: &highlightClass[0]}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))) // fails after the first time, as it is there already
	l.wnd, _, _ = pCreateWindowExW.Call(highlightExStyle, uintptr(unsafe.Pointer(&highlightClass[0])), 0, wsPopup, 0, 0, 1, 1, 0, 0, inst, 0)
	if l.wnd == 0 {
		logf("no highlight for the %s, could not make its window", what)
	}
}

func (l *highlight) destroy() {
	if l.wnd != 0 {
		pDestroyWindow.Call(l.wnd)
	}
	*l = highlight{}
}

// show draws the highlight over a button, if it is not there already, and puts
// it in front: the taskbar comes forward when it is clicked. A square one is
// as wide as it is high, like the one on the Start button.
func (l *highlight) show(area rect, pressed, square bool) {
	if l.wnd == 0 || l.shown && l.area == area && l.pressed == pressed {
		return
	}
	l.area, l.pressed = area, pressed
	l.paint(square)
	pShowWindow.Call(l.wnd, 4) // SW_SHOWNOACTIVATE
	pSetWindowPos.Call(l.wnd, ^uintptr(0), 0, 0, 0, 0, swpNoMoveNoSize|swpNoActivateFlg)
	l.shown = true
}

func (l *highlight) hide() {
	if l.shown {
		l.shown = false
		pShowWindow.Call(l.wnd, 0)
	}
}

func (l *highlight) paint(square bool) {
	w, h := l.area.Right-l.area.Left, l.area.Bottom-l.area.Top
	alpha := uint32(highlightHover)
	if l.pressed {
		alpha = highlightPressed
	}
	white := uint32(255)
	if windowsUsesLightTheme() {
		white = 0
	}
	dpi := dpiOf(l.wnd)
	margin := scale(highlightMargin, dpi)
	width := w
	if square {
		width = min(w, h-2*margin)
	}
	pix := highlightPixels(int(w), int(h), int(width), int(margin), int(scale(highlightRadius, dpi)), alpha, white)

	dc, _, _ := pCreateCompatibleDC.Call(0)
	defer pDeleteDC.Call(dc)
	bi := bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: w, Height: -h, Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return
	}
	defer pDeleteObject.Call(bmp)
	copy(unsafe.Slice((*uint32)(bits), len(pix)), pix)
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)
	at := struct{ X, Y int32 }{l.area.Left, l.area.Top}
	size := struct{ W, H int32 }{w, h}
	var from struct{ X, Y int32 }
	blend := [4]byte{0, 0, 255, acSrcAlpha}
	pUpdateLayeredWindow.Call(l.wnd, 0, uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&size)), dc,
		uintptr(unsafe.Pointer(&from)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
}

// highlightPixels draws a box with rounded corners, width wide, in the middle
// of a button, in premultiplied BGRA. white is 255 for a light highlight, 0
// for a dark one.
func highlightPixels(w, h, width, margin, radius int, alpha, white uint32) []uint32 {
	pix := make([]uint32, w*h)
	height := h - 2*margin
	left := (w - width) / 2
	const sub = 4 // samples each way per pixel, for smooth corners
	for y := margin; y < margin+height; y++ {
		for x := max(left, 0); x < min(left+width, w); x++ {
			n := uint32(0)
			for i := 0; i < sub*sub; i++ {
				// In units of 1/(2*sub) pixel from the nearest edges.
				px, py := (x-left)*2*sub+2*(i%sub)+1, (y-margin)*2*sub+2*(i/sub)+1
				px, py = min(px, width*2*sub-px), min(py, height*2*sub-py)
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

// watchPace is the timer of a corner option: often while the pointer is in its
// corner or was just near it, and once a second otherwise. The zero value
// starts its timer at the first look.
type watchPace struct {
	timer uintptr
	every uintptr // ms
	looks int     // left before it slows down again
}

// near makes it look a few times. The hook reports a move before the pointer
// gets there, and there may be no other.
func (p *watchPace) near() { p.looks = startWatchLook + 1 }

// looked sets the pace after a look, and reports whether it is looking often.
func (p *watchPace) looked(in bool) (often bool) {
	if in {
		p.looks = startWatchLook
	} else if p.looks > 0 {
		p.looks--
	}
	every := uintptr(startIdleTick)
	if p.looks > 0 {
		every = startWatchTick
	}
	if every != p.every {
		p.stop()
		p.every = every
		p.timer, _, _ = pSetTimer.Call(0, 0, every, 0)
	}
	return p.looks > 0
}

func (p *watchPace) stop() {
	if p.timer != 0 {
		pKillTimer.Call(0, p.timer)
	}
	p.timer, p.every = 0, 0
}
