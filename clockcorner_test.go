//go:build windows

package main

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestClockHold(t *testing.T) {
	tray := rect{0, 1392, 5120, 1440}
	alone := clockArea{tray: tray, nearX: 4820, stopX: 5110, holds: true}
	above := alone
	above.below = true
	covered := alone
	covered.holds = false
	for _, c := range []struct {
		name   string
		area   clockArea
		x, y   int32
		nx, ny int32
		ok     bool
	}{
		{"corner", alone, 5119, 1439, 5110, 1439, true},
		{"pushed past the corner", alone, 5300, 1600, 5110, 1439, true},
		{"just past the clock", alone, 5111, 1400, 5110, 1400, true},
		{"top row of the taskbar", alone, 5119, 1392, 5110, 1392, true},
		{"on the clock", alone, 5110, 1439, 0, 0, false},
		{"bottom edge, left of the stop", alone, 5000, 1500, 0, 0, false},
		{"right edge above the taskbar", alone, 5119, 1391, 0, 0, false},
		{"taskbar covered", covered, 5119, 1439, 0, 0, false},
		{"over a monitor below", above, 5119, 1439, 5110, 1439, true},
		{"on to a monitor below", above, 5119, 1440, 0, 0, false},
	} {
		if nx, ny, ok := c.area.hold(c.x, c.y); nx != c.nx || ny != c.ny || ok != c.ok {
			t.Errorf("%s: %d,%d %v; want %d,%d %v", c.name, nx, ny, ok, c.nx, c.ny, c.ok)
		}
	}
}

// TestClockCornerMoveLeaves checks the moves the hook must let through. None
// of these move the pointer.
func TestClockCornerMoveLeaves(t *testing.T) {
	defer clockAreas.Store(nil)
	defer hookPaused.Store(false)
	defer clockWatch.Store(false)
	clockWatch.Store(true) // so that nothing is posted
	a := &clockArea{tray: rect{0, 1392, 5120, 1440}, nearX: 4820, stopX: 5110, holds: true}
	for _, c := range []struct {
		name   string
		area   *clockArea
		paused bool
		x, y   int32
	}{
		{"option off", nil, false, 5119, 1439},
		{"paused", a, true, 5119, 1439},
		{"elsewhere", a, false, 2000, 700},
		{"on the clock", a, false, 5100, 1439},
	} {
		clockAreas.Store(c.area)
		hookPaused.Store(c.paused)
		if clockCornerMove(c.x, c.y) {
			t.Errorf("%s: the move was dropped", c.name)
		}
	}
}

// TestClockCornerThread starts and stops the real thread against the real
// taskbar, twice. It does not click, and moves the pointer only if that is
// already in the corner.
func TestClockCornerThread(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("set EB_LIVE=1 to run")
	}
	defer func(on bool) { clockCornerOn = on }(clockCornerOn)
	clockCornerOn = true
	tray, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(&trayClass[0])), 0)
	var b trayButtons
	b.open()
	begin := time.Now()
	r, ok := b.last(tray)
	took := time.Since(begin)
	b.close()
	tr := windowRect(tray)
	t.Logf("taskbar %+v, button nearest the corner %+v, found in %v", tr, r, took)
	if !ok || r.Right > tr.Right || r.Right < tr.Right-100 || r.Top < tr.Top || r.Bottom > tr.Bottom {
		t.Errorf("button %+v, %v, is not at the end of the taskbar", r, ok)
	}
	for i := 0; i < 2; i++ {
		startClockCorner()
		a := clockAreas.Load()
		if a == nil || a.tray != tr || a.stopX < r.Left || a.stopX >= r.Right {
			t.Errorf("area %+v does not stop the pointer on the button %+v", a, r)
		} else {
			t.Logf("pointer stops at %d, holds %v, monitor below %v", a.stopX, a.holds, a.below)
		}
		time.Sleep(300 * time.Millisecond)
		stopped := make(chan struct{})
		go func() { stopClockCorner(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(3 * time.Second):
			t.Fatal("the thread did not stop")
		}
		if clockAreas.Load() != nil {
			t.Error("corner left behind after stopping")
		}
	}
}
