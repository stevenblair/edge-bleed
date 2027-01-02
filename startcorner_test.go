//go:build windows

package main

import (
	"os"
	"testing"
	"time"
)

func TestStripOf(t *testing.T) {
	tray := rect{0, 1392, 5120, 1440}
	for _, c := range []struct {
		name  string
		tray  rect
		start rect
		want  rect
		ok    bool
	}{
		{"centred", tray, rect{1921, 1392, 1966, 1440}, rect{0, 1392, 1921, 1440}, true},
		{"monitor to the left", rect{-1920, 1032, 0, 1080}, rect{-1100, 1032, -1055, 1080}, rect{-1920, 1032, -1100, 1080}, true},
		{"icons on the left", tray, rect{0, 1392, 45, 1440}, rect{}, false},
		{"not placed", tray, rect{}, rect{}, false},
		{"no size", tray, rect{1921, 1392, 1921, 1440}, rect{}, false},
		{"past the end", tray, rect{5120, 1392, 5165, 1440}, rect{}, false},
	} {
		if got, ok := stripOf(c.tray, c.start); got != c.want || ok != c.ok {
			t.Errorf("%s: %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestNearStrip(t *testing.T) {
	strip := rect{0, 1392, 1921, 1440}
	for _, c := range []struct {
		x, y int32
		want bool
	}{
		{0, 1439, true}, {1920, 1392, true},
		{-40, 1500, true}, // pushed past the corner
		{1921, 1439, false}, {0, 1391, false}, {-40, 1391, false},
	} {
		if got := nearStrip(strip, c.x, c.y); got != c.want {
			t.Errorf("%d,%d: %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

func TestStartClick(t *testing.T) {
	for _, c := range []struct {
		name                     string
		press                    bool
		pressIn, open, releaseIn bool
		want                     bool
	}{
		{"click", true, true, false, true, true},
		{"release with no press", false, false, false, true, false},
		{"drag into the strip", true, false, false, true, false},
		{"drag out of the strip", true, true, false, false, false},
		{"Start was open, so the press closed it", true, true, true, true, false},
	} {
		var s startClick
		if c.press {
			s.press(c.pressIn, c.open)
		}
		if got := s.release(c.releaseIn); got != c.want {
			t.Errorf("%s: open %v, want %v", c.name, got, c.want)
		}
		if s.release(true) {
			t.Errorf("%s: a second release opened Start", c.name)
		}
	}
}

func TestHighlightPixels(t *testing.T) {
	const w, h, margin, radius = 45, 48, 4, 4
	pix := highlightPixels(w, h, margin, radius, 0x20, 255)
	at := func(x, y int) uint32 { return pix[y*w+x] }
	if got := at(w/2, h/2); got != 0x20202020 {
		t.Errorf("middle %#x, want 0x20202020", got)
	}
	if at(w/2, margin-1) != 0 || at(w/2, h-margin) != 0 || at(0, h/2) != 0 {
		t.Error("the highlight reaches past its margin")
	}
	left := (w - (h - 2*margin)) / 2
	if c := at(left, margin) >> 24; c >= 0x20 {
		t.Errorf("corner alpha %#x, want it rounded off", c)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w/2; x++ {
			if x+left < w && at(left+x, y) != at(left+(h-2*margin)-1-x, y) {
				t.Fatalf("not symmetrical at %d,%d", x, y)
			}
		}
	}
	if got := highlightPixels(w, h, margin, radius, 0x20, 0)[h/2*w+w/2]; got != 0x20000000 {
		t.Errorf("dark highlight %#x, want 0x20000000", got)
	}
}

// TestStartCornerThread starts and stops the real thread against the real
// taskbar, twice, without clicking or moving the pointer.
func TestStartCornerThread(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("set EB_LIVE=1 to run")
	}
	defer func(on bool) { startCornerOn = on }(startCornerOn)
	startCornerOn = true
	_, strip, button, ok := findStrip()
	t.Logf("strip %+v, button %+v, found %v, Widgets %v", strip, button, ok, widgetsOn())
	for i := 0; i < 2; i++ {
		startStartCorner()
		got := startStrip.Load()
		if (got != nil) != ok || ok && *got != strip {
			t.Errorf("strip %v, want %+v", got, strip)
		}
		time.Sleep(300 * time.Millisecond)
		stopped := make(chan struct{})
		go func() { stopStartCorner(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(3 * time.Second):
			t.Fatal("the thread did not stop")
		}
		if startStrip.Load() != nil {
			t.Error("strip left behind after stopping")
		}
	}
}
