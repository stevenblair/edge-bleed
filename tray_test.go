//go:build windows

package main

import (
	"testing"
	"unsafe"
)

// TestIconFollowsMode checks the icon's outline is dark on a light taskbar and
// light on a dark one, with the blue tab strip along the top in both.
func TestIconFollowsMode(t *testing.T) {
	for _, size := range []int{16, 20, 24, 32} {
		for _, light := range []bool{true, false} {
			px := iconPixels(size, light)
			strip := px[1*size+size/2]
			side := px[(size/2)*size+max(size/16, 1)-1] // the outline's left side, half way down
			if strip>>24 != 0xFF || strip&0xFF < 0xC0 {
				t.Errorf("size %d light %v: tab strip %#08x is not blue", size, light, strip)
			}
			lum := (side >> 16 & 0xFF)
			if light && lum > 0x80 || !light && lum < 0x80 {
				t.Errorf("size %d light %v: outline %#08x does not contrast with the taskbar", size, light, side)
			}
			if inside := px[(size/2)*size+size/2]; inside != 0 {
				t.Errorf("size %d light %v: inside of the outline is %#08x, want transparent", size, light, inside)
			}
		}
	}
}

// TestColorSetChange checks the colour-mode change is told apart from other
// setting changes.
func TestColorSetChange(t *testing.T) {
	for _, c := range []struct {
		s    string
		want bool
	}{{"ImmersiveColorSet", true}, {"Environment", false}, {"ImmersiveColorSetX", false}, {"immersivecolorset", false}} {
		u := utf16(c.s)
		if got := isColorSetChange(uintptr(unsafe.Pointer(&u[0]))); got != c.want {
			t.Errorf("%q: %v, want %v", c.s, got, c.want)
		}
	}
	if isColorSetChange(0) {
		t.Error("no string: true, want false")
	}
}
