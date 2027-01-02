//go:build windows

package main

import "testing"

func TestHighlightPixels(t *testing.T) {
	const h, margin, radius = 48, 4, 4
	for _, c := range []struct{ w, width int }{
		{45, 40}, // Start: a square
		{70, 70}, // the clock: as wide as the button
	} {
		w, left := c.w, (c.w-c.width)/2
		pix := highlightPixels(w, h, c.width, margin, radius, 0x20, 255)
		at := func(x, y int) uint32 { return pix[y*w+x] }
		if got := at(w/2, h/2); got != 0x20202020 {
			t.Errorf("%d wide: middle %#x, want 0x20202020", w, got)
		}
		if at(w/2, margin-1) != 0 || at(w/2, h-margin) != 0 || left > 0 && at(left-1, h/2) != 0 {
			t.Errorf("%d wide: it reaches past its margin", w)
		}
		if at(left, h/2) != 0x20202020 || at(left+c.width-1, h/2) != 0x20202020 {
			t.Errorf("%d wide: it stops short of its sides", w)
		}
		if a := at(left, margin) >> 24; a >= 0x20 {
			t.Errorf("%d wide: corner alpha %#x, want it rounded off", w, a)
		}
		for y := 0; y < h; y++ {
			for x := 0; x < c.width; x++ {
				if at(left+x, y) != at(left+c.width-1-x, y) {
					t.Fatalf("%d wide: not symmetrical at %d,%d", w, x, y)
				}
			}
		}
		if got := highlightPixels(w, h, c.width, margin, radius, 0x20, 0)[h/2*w+w/2]; got != 0x20000000 {
			t.Errorf("%d wide: dark highlight %#x, want 0x20000000", w, got)
		}
	}
}

func TestWatchPace(t *testing.T) {
	var p watchPace
	defer p.stop()
	if p.looked(false) {
		t.Error("looks often with the pointer elsewhere")
	}
	p.near()
	for i := 0; i < startWatchLook; i++ {
		if !p.looked(false) {
			t.Fatalf("gave up after %d looks, want %d", i, startWatchLook)
		}
	}
	if p.looked(false) {
		t.Error("still looks often after the pointer went away")
	}
	for i := 0; i < 50; i++ {
		if !p.looked(true) {
			t.Fatal("slowed down with the pointer in the corner")
		}
	}
}
