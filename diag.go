//go:build windows

package main

// Diagnostic for resize-cursor flashes near the top of a screen. Every few
// milliseconds it checks which cursor is showing. When a resize cursor shows
// within diagTopRows of the top of a screen, it logs the position, the window
// under it by Windows' own reckoning and by windowShowingAt, that window's
// stop, and the mouse hook's last decision. Off unless -diag is given.

import (
	"flag"
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	pLoadCursorW      = user32.NewProc("LoadCursorW")
	pGetCursorInfo    = user32.NewProc("GetCursorInfo")
	pWindowFromPoint  = user32.NewProc("WindowFromPoint")
	pMonitorFromPoint = user32.NewProc("MonitorFromPoint")
	pGetClassNameW    = user32.NewProc("GetClassNameW")

	optDiag = flag.Bool("diag", false, "log resize cursors that show near the top of a screen, with what the hook decided")

	// The hook's last decision, for the diagnostic.
	lastHook atomic.Pointer[hookDecision]
)

type hookDecision struct {
	at                time.Time
	target, from, put struct{ X, Y int32 }
	resolved          bool
	reachedCheck      bool // got past the first comparison
}

const (
	diagTopRows  = 40
	diagMaxLines = 300
)

func diagRecord(d hookDecision) {
	if *optDiag {
		d.at = time.Now()
		lastHook.Store(&d)
	}
}

func startDiag() {
	if !*optDiag {
		return
	}
	go func() {
		runtime.LockOSThread()
		pSetProcessDpiAwarenessContext.Call(dpiAwarenessPerMonitorV2)
		names := map[uintptr]string{}
		for id, name := range map[uintptr]string{32642: "NWSE", 32643: "NESW", 32644: "WE", 32645: "NS"} {
			h, _, _ := pLoadCursorW.Call(0, id)
			names[h] = name
		}
		type cursorInfo struct {
			Size, Flags uint32
			Cursor      uintptr
			Pt          struct{ X, Y int32 }
		}
		logf("diagnostic on: logging resize cursors within %d rows of the top of a screen", diagTopRows)
		lines := 0
		episode := false
		for range time.Tick(5 * time.Millisecond) {
			ci := cursorInfo{Size: uint32(unsafe.Sizeof(cursorInfo{}))}
			if r, _, _ := pGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 {
				continue
			}
			kind, resize := names[ci.Cursor]
			mon, _, _ := pMonitorFromPoint.Call(uintptr(uint32(ci.Pt.X))|uintptr(uint32(ci.Pt.Y))<<32, monitorDefaultToNearest)
			mi := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
			pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
			row := ci.Pt.Y - mi.RcMonitor.Top
			if !resize || row >= diagTopRows {
				episode = false
				continue
			}
			if episode || lines >= diagMaxLines {
				continue
			}
			episode = true
			lines++
			logf("FLASH %s resize cursor at %d,%d (row %d). %s", kind, ci.Pt.X, ci.Pt.Y, row, diagDescribe(ci.Pt.X, ci.Pt.Y))
		}
	}()
}

func diagDescribe(x, y int32) string {
	sys, _, _ := pWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	sysRoot, _, _ := pGetAncestor.Call(sys, gaRoot)
	ours := windowShowingAt(x, y)
	s := fmt.Sprintf("Windows says %#x %s (root %#x %s), edge-bleed says %#x %s.",
		sys, className(sys), sysRoot, className(sysRoot), ours, className(ours))
	if hs := currentStops.Load(); hs != nil {
		found := false
		for _, st := range hs.stops {
			if st.window == sysRoot || st.window == ours {
				a := st.area
				s += fmt.Sprintf(" Stop of %#x: x %d..%d, rows %d..%d, frame x %d..%d.", st.window, a.Left, a.Right, a.Top, a.Bottom, st.frameLeft, st.frameRight)
				found = true
			}
		}
		if !found {
			s += fmt.Sprintf(" No stop for either (%d stops).", len(hs.stops))
		}
	}
	if d := lastHook.Load(); d != nil {
		s += fmt.Sprintf(" Hook %s ago: target %d,%d from %d,%d, past first check %v, resolved %v, put at %d,%d.",
			time.Since(d.at).Round(time.Millisecond), d.target.X, d.target.Y, d.from.X, d.from.Y, d.reachedCheck, d.resolved, d.put.X, d.put.Y)
	} else {
		s += " The hook has seen no move near the top."
	}
	return s
}

func className(h uintptr) string {
	if h == 0 {
		return "(none)"
	}
	buf := make([]uint16, 256)
	n, _, _ := pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}
