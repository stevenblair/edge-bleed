//go:build windows

package main

// Maximize to zone. A click on the maximize button of a zoned window
// maximizes it within its zone instead of over the whole monitor. The window
// gets the maximized style bit, so the app switches to its maximized layout
// (no resize border at the top, tabs at the edge) without ever filling the
// monitor.
//
// A maximized app expects its frame to hang off the screen, and insets its
// content by that much. So the window hangs past the sides of its zone that
// lie on a screen edge, as a real maximize does, and fits the zone exactly on
// the sides that meet other zones. There, apps that paint their maximized
// frame (Firefox, Notepad) show it as a dark strip inside their own zone,
// rather than over the neighbour's.
//
// The mouse hook catches the click, so the window never jumps. Double-click
// on the title bar, Win+Up, and the window menu still maximize to the whole
// monitor. When Windows sends a zone-maximized window back to the whole
// monitor, as it does after minimize and restore, it is put back in its zone.
// Restoring it, by its restore button or by dragging its title bar, returns
// it to the zone as an ordinary window.
//
// See experiments/FINDINGS.md for what was measured.

import (
	"sync/atomic"
	"unsafe"
)

var (
	pSetWindowLongW         = user32.NewProc("SetWindowLongW")
	pGetSystemMetricsForDpi = user32.NewProc("GetSystemMetricsForDpi")
	pSetWindowPos           = user32.NewProc("SetWindowPos")

	// zoneMaxOn is read by the hook thread.
	zoneMaxOn atomic.Bool

	// zoneMaxed holds windows this program zone-maximized, by handle.
	zoneMaxed = map[uintptr]zoneMax{}

	// buttons holds the maximize button of each zoned, restored window.
	buttons = map[uintptr]rect{}
)

type zoneMax struct {
	zone   rect // the visible frame when it was zoned
	normal rect // the window rectangle when it was zoned
	placed rect // the window rectangle, zone plus overhang on screen edges
	name   string
}

const (
	wsMaximize       = 0x01000000
	gwlStyle         = ^uintptr(15) // GWL_STYLE (-16)
	swpFrameChanged  = 0x0020
	swpNoZOrderFlag  = 0x0004
	swpNoActivateFlg = 0x0010
	smCxSizeFrame    = 32
	smCySizeFrame    = 33
	smCxPaddedBorder = 92
	wmZoneMaximize   = 0x8000 + 2 // WM_APP + 2, posted by the hook to the main thread
)

// overhang is how far a maximized window hangs past the work area on each
// side: the sizing frame plus the padded border, at the window's dpi.
func overhang(dpi int32) (x, y int32) {
	f := func(i uintptr) int32 { v, _, _ := pGetSystemMetricsForDpi.Call(i, uintptr(dpi)); return int32(v) }
	pad := f(smCxPaddedBorder)
	return f(smCxSizeFrame) + pad, f(smCySizeFrame) + pad
}

// measureMaxButton finds the maximize button of a restored window by asking
// what is under points near its top right corner. It returns false if the
// window reports none.
func measureMaxButton(h uintptr, frame rect) (rect, bool) {
	dpi := dpiOf(h)
	// Find a row through the buttons: the first row, from the top, where a
	// point near the right edge answers as a caption button.
	var row int32 = -1
	for y := frame.Top; y < frame.Top+scale(48, dpi); y += 2 {
		for _, dx := range []int32{scale(60, dpi), scale(80, dpi)} {
			if ht, ok := hitTestDeep(h, frame.Right-dx, y); ok && ht == htMaxButton {
				row = y
				break
			}
		}
		if row >= 0 {
			break
		}
	}
	if row < 0 {
		return rect{}, false
	}
	// Along that row, the run of maximize-button points.
	r := rect{Left: -1, Top: frame.Top, Bottom: frame.Top}
	for x := frame.Right - scale(200, dpi); x < frame.Right; x++ {
		if ht, ok := hitTestDeep(h, x, row+scale(6, dpi)); ok && ht == htMaxButton {
			if r.Left < 0 {
				r.Left = x
			}
			r.Right = x + 1
		}
	}
	if r.Left < 0 {
		return rect{}, false
	}
	// Down the middle of the button, its rows.
	mid := (r.Left + r.Right) / 2
	r.Top = -1
	for y := frame.Top - scale(10, dpi); y < frame.Top+scale(64, dpi); y++ {
		if ht, ok := hitTestDeep(h, mid, y); ok && ht == htMaxButton {
			if r.Top < 0 {
				r.Top = y
			}
			r.Bottom = y + 1
		}
	}
	return r, r.Top >= 0
}

func setButton(h uintptr, r *rect) {
	old, had := buttons[h]
	switch {
	case r == nil && had:
		delete(buttons, h)
	case r != nil && (!had || old != *r):
		buttons[h] = *r
		verbosef("%#x: maximize button at x %d..%d, y %d..%d", h, r.Left, r.Right, r.Top, r.Bottom)
	default:
		return
	}
	publishStops()
}

// zoneMaximize maximizes a zoned, restored window within its zone. Called on
// the main thread when the hook catches a click on its maximize button.
func zoneMaximize(h uintptr) {
	if !isWindow(h) || callBool(pIsZoomed, h) || callBool(pIsIconic, h) {
		return
	}
	name := processName(h)
	wr := windowRect(h)
	zone := frameRect(h, wr)
	ox, oy := overhang(dpiOf(h))
	placed := zonePlacement(zone, monitorOf(h), ox, oy)
	zm := zoneMax{zone: zone, normal: wr, placed: placed, name: name}
	applyZoneMax(h, zm)
	zm.placed = windowRect(h) // as the app settled it, so later checks compare like with like
	zoneMaxed[h] = zm
	setButton(h, nil)
	setStop(h, nil, "zone-maximized")
	logf("zone-maximized %s %#x to x %d..%d, y %d..%d", name, h, zone.Left, zone.Right, zone.Top, zone.Bottom)
}

// zonePlacement is the window rectangle for a zone-maximized window: the
// zone, hanging past each side that lies on the edge of the work area with no
// other monitor beyond it, by the overhang a real maximize uses. FancyZones
// can leave a zone a few pixels past the edge, so a side within a few pixels
// of the edge counts.
func zonePlacement(zone rect, mi monitorInfo, ox, oy int32) rect {
	const slack = 3
	w := mi.RcWork
	own, _, _ := pMonitorFromRect.Call(uintptr(unsafe.Pointer(&mi.RcMonitor)), monitorDefaultToNearest)
	clear := func(r rect) bool {
		m, _, _ := pMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToNull)
		return m == 0 || m == own
	}
	p := zone
	if zone.Left <= w.Left+slack && clear(rect{zone.Left - ox, zone.Top, zone.Left, zone.Bottom}) {
		p.Left -= ox
	}
	if zone.Top <= w.Top+slack && clear(rect{zone.Left, zone.Top - oy, zone.Right, zone.Top}) {
		p.Top -= oy
	}
	if zone.Right >= w.Right-slack && clear(rect{zone.Right, zone.Top, zone.Right + ox, zone.Bottom}) {
		p.Right += ox
	}
	if zone.Bottom >= w.Bottom-slack && clear(rect{zone.Left, zone.Bottom, zone.Right, zone.Bottom + oy}) {
		p.Bottom += oy
	}
	return p
}

// applyZoneMax sets the maximized style bit and sizes the window to its
// placement.
func applyZoneMax(h uintptr, zm zoneMax) {
	style, _, _ := pGetWindowLongW.Call(h, gwlStyle)
	pSetWindowLongW.Call(h, gwlStyle, style|wsMaximize)
	p := zm.placed
	pSetWindowPos.Call(h, 0, uintptr(p.Left), uintptr(p.Top), uintptr(p.Right-p.Left), uintptr(p.Bottom-p.Top),
		swpFrameChanged|swpNoZOrderFlag|swpNoActivateFlg)
}

// checkZoneMaxed keeps a zone-maximized window in its zone. It returns true
// while the window is still zone-maximized, so the caller can skip it.
func checkZoneMaxed(h uintptr) bool {
	zm, ok := zoneMaxed[h]
	if !ok {
		return false
	}
	switch {
	case !isWindow(h):
		delete(zoneMaxed, h)
		return true
	case callBool(pIsIconic, h):
		return true // minimized: wait for it to come back
	case !callBool(pIsZoomed, h):
		// Restored, by its restore button or a title-bar drag.
		delete(zoneMaxed, h)
		if windowRect(h) == zm.placed {
			// Un-maximized without moving, which the restore button never
			// does but other programs can: put it back to its zone size.
			n := zm.normal
			pSetWindowPos.Call(h, 0, uintptr(n.Left), uintptr(n.Top), uintptr(n.Right-n.Left), uintptr(n.Bottom-n.Top),
				swpNoZOrderFlag|swpNoActivateFlg)
		}
		logf("%s %#x restored from zone-maximized", zm.name, h)
		return false
	case windowRect(h) != zm.placed:
		// Windows maximized it to the whole monitor again, after minimize
		// and restore or a work-area change. Put it back.
		applyZoneMax(h, zm)
		zm.placed = windowRect(h)
		zoneMaxed[h] = zm
		logf("%s %#x put back into its zone", zm.name, h)
		return true
	}
	return true
}

// releaseZoneMaxed forgets zone-maximized windows when edge-bleed quits. They
// stay maximized in their zones.
func releaseZoneMaxed() {
	for h := range zoneMaxed {
		delete(zoneMaxed, h)
	}
}
