//go:build windows

package main

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestClockAreaOf(t *testing.T) {
	a := clockAreaOf(rect{0, 1392, 5120, 1440}, 96)
	for _, c := range []struct {
		x, y         int32
		corner, near bool
	}{
		{5119, 1439, true, true}, {5112, 1392, true, true}, {5108, 1400, true, true},
		{5107, 1439, false, true}, // on the clock
		{5119, 1391, false, false},
		{5200, 1500, false, true}, // pushed past the corner
		{4819, 1439, false, false},
	} {
		if got := a.corner.contains(c.x, c.y); got != c.corner {
			t.Errorf("%d,%d in the corner: %v, want %v", c.x, c.y, got, c.corner)
		}
		if got := a.near.contains(c.x, c.y); got != c.near {
			t.Errorf("%d,%d near: %v, want %v", c.x, c.y, got, c.near)
		}
	}
	if a := clockAreaOf(rect{0, 2064, 3840, 2160}, 192); a.corner.Left != 3840-24 {
		t.Errorf("at 200%% the corner starts at %d, want %d", a.corner.Left, 3840-24)
	}
}

// TestClockCornerMouse drives the hook's part with the corner placed around
// the pointer, which it does not move.
func TestClockCornerMouse(t *testing.T) {
	var p struct{ X, Y int32 }
	if r, _, _ := pGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); r == 0 {
		t.Skip("no pointer here")
	}
	here := rect{p.X - 50, p.Y - 50, p.X + 50, p.Y + 50}
	away := rect{p.X + 100, p.Y + 100, p.X + 110, p.Y + 110}
	near := rect{p.X - 200, p.Y - 200, p.X + 200, p.Y + 200}
	defer clockAreas.Store(nil)
	defer hookPaused.Store(false)
	click := func() (down, up bool) {
		down = clockCornerMouse(wmLButtonDown, p.X, p.Y)
		up = clockCornerMouse(wmLButtonUp, p.X, p.Y)
		return
	}
	for _, c := range []struct {
		name   string
		area   *clockArea
		paused bool
		want   bool
	}{
		{"in the corner", &clockArea{here, near, true}, false, true},
		{"option off", nil, false, false},
		{"taskbar covered", &clockArea{here, near, false}, false, false},
		{"beside the corner", &clockArea{away, near, true}, false, false},
		{"paused", &clockArea{here, near, true}, true, false},
	} {
		clockAreas.Store(c.area)
		hookPaused.Store(c.paused)
		if down, up := click(); down != c.want || up != c.want {
			t.Errorf("%s: kept press %v and release %v, want %v", c.name, down, up, c.want)
		}
	}
	// A kept press must have its release kept, whatever happens in between,
	// or the taskbar sees half a click.
	hookPaused.Store(false)
	clockAreas.Store(&clockArea{here, near, true})
	clockCornerMouse(wmLButtonDown, p.X, p.Y)
	clockAreas.Store(nil)
	if !clockCornerMouse(wmLButtonUp, 0, 0) {
		t.Error("the release of a kept press got through")
	}
	if clockCornerMouse(wmLButtonUp, 0, 0) {
		t.Error("a second release was kept")
	}
}

// TestClockCornerThread starts and stops the real thread against the real
// taskbar, twice, without clicking or moving the pointer.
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
		if a == nil || a.corner.Right != tr.Right || a.corner.Bottom != tr.Bottom {
			t.Errorf("corner %+v does not end where the taskbar does", a)
		} else {
			t.Logf("corner %+v, taskbar showing %v", a.corner, a.showing)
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
