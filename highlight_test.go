//go:build windows

package main

import "testing"

func TestHighlightPixels(t *testing.T) {
	const w, h, margin, radius = 45, 48, 4, 4
	const side, left = h - 2*margin, (w - (h - 2*margin)) / 2
	pix := highlightPixels(w, h, margin, radius, 0x20, 255)
	at := func(x, y int) uint32 { return pix[y*w+x] }
	if got := at(w/2, h/2); got != 0x20202020 {
		t.Errorf("middle %#x, want 0x20202020", got)
	}
	if at(w/2, margin-1) != 0 || at(w/2, h-margin) != 0 || at(left-1, h/2) != 0 {
		t.Error("the highlight reaches past its margin")
	}
	if at(left, h/2) != 0x20202020 || at(left+side-1, h/2) != 0x20202020 {
		t.Error("the highlight stops short of its sides")
	}
	if a := at(left, margin) >> 24; a >= 0x20 {
		t.Errorf("corner alpha %#x, want it rounded off", a)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < side; x++ {
			if at(left+x, y) != at(left+side-1-x, y) {
				t.Fatalf("not symmetrical at %d,%d", x, y)
			}
		}
	}
	if got := highlightPixels(w, h, margin, radius, 0x20, 0)[h/2*w+w/2]; got != 0x20000000 {
		t.Errorf("dark highlight %#x, want 0x20000000", got)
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
