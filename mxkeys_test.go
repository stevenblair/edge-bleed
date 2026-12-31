//go:build windows

package main

import (
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"
)

// mxPlan is what Options+ does after a wake, in ms, as recorded with version
// 3.10: it goes through its flags in order, clearing them all and then setting
// them again. On the keyboard it ignores the keys until it is done, and then
// replays the last few presses in one go.
type mxPlan struct {
	order               []uint16
	clearAt, clearEvery int
	setAt, setEvery     int
	doneAt              int
}

var (
	mxKeyboardPlan = &mxPlan{
		[]uint16{0x0A, 0x6E, 0x6F, 0xBF, 0xC7, 0xC8, 0xE0, 0xE1, 0xE2, 0xE4, 0xE5, 0xE6, 0xE7, 0xE8, 0xE9, 0xEA},
		1700, 120, 3630, 80, 4980}
	mxMousePlan = &mxPlan{[]uint16{0x53, 0x56, 0xC3, 0xC4}, 780, 50, 1315, 25, 1515}
)

// mxSim plays a wake.
type mxSim struct {
	t       *testing.T
	plan    *mxPlan
	w       *mxWake
	now     time.Time
	flags   map[uint16]bool
	acks    []mxAck
	missed  []uint16 // presses Options+ has not answered yet
	live    bool     // Options+ answers keys itself
	windows map[uint16]int
	unbound []uint16 // keys left at their default in Options+, so never set
	native  int      // presses that did what is printed on the key
	down    int      // keys down, as Windows sees them
}

type mxAck struct {
	at  time.Time
	cid uint16
	on  bool
}

func newMxSim(t *testing.T) *mxSim { return newMxSimOf(t, mxKeyboard, mxKeyboardPlan) }

func newMxSimOf(t *testing.T, d *mxDevice, plan *mxPlan) *mxSim {
	s := &mxSim{t: t, plan: plan, now: time.Unix(1000, 0), flags: map[uint16]bool{}, windows: map[uint16]int{}}
	s.w = &mxWake{mxDevice: &mxDevice{name: d.name, keys: d.keys},
		divert: func(cid uint16, on bool) { s.acks = append(s.acks, mxAck{s.now.Add(40 * time.Millisecond), cid, on}) },
		key:    s.toWindows,
	}
	return s
}

func (s *mxSim) toWindows(vk uint16, up bool) {
	if up {
		s.down--
		return
	}
	s.down++
	s.windows[vk]++
}

func (s *mxSim) fromOptions(vk uint16, up bool) {
	if !s.w.guard.block(vk, up) {
		s.toWindows(vk, up)
	}
}

func mxReply(software byte, cid uint16, on bool) []byte {
	m := make([]byte, 20)
	copy(m, []byte{0x11, 5, 8, 0x30 | software, byte(cid >> 8), byte(cid), 2})
	if on {
		m[6] = 3
	}
	return m
}

func (s *mxSim) optionsSets(cid uint16, on bool) {
	s.flags[cid] = on
	s.w.report(mxReply(0x0A, cid, on), s.now)
}

func (s *mxSim) press(cid uint16, up bool) {
	if !s.flags[cid] {
		if !up {
			s.native++
		}
		return
	}
	m := make([]byte, 20)
	copy(m, []byte{0x11, 5, 8, 0})
	if !up {
		m[4], m[5] = byte(cid>>8), byte(cid)
	}
	s.w.report(m, s.now)
	vk, _ := s.w.keyFor(cid)
	switch {
	case s.live:
		s.fromOptions(vk, up)
	case !up:
		s.missed = append(s.missed, vk)
	}
}

// run plays the wake for the given time, calling at every 5ms.
func (s *mxSim) run(length time.Duration, optionsPlus bool, replayed int, at func(ms int)) {
	s.w.begin(s.now)
	start := s.now
	for ms := 0; ms < int(length/time.Millisecond); ms += 5 {
		s.now = start.Add(time.Duration(ms) * time.Millisecond)
		for len(s.acks) > 0 && !s.now.Before(s.acks[0].at) {
			a := s.acks[0]
			s.acks = s.acks[1:]
			s.flags[a.cid] = a.on
			s.w.report(mxReply(mxSoftwareID, a.cid, a.on), s.now)
		}
		if optionsPlus {
			for i, cid := range s.plan.order {
				if ms == s.plan.clearAt+i*s.plan.clearEvery {
					s.optionsSets(cid, false)
				}
				if ms == s.plan.setAt+i*s.plan.setEvery && !slices.Contains(s.unbound, cid) {
					s.optionsSets(cid, true)
				}
			}
			if ms == s.plan.doneAt {
				s.live = true
				for _, vk := range s.missed[max(0, len(s.missed)-replayed):] {
					s.fromOptions(vk, false)
					s.fromOptions(vk, true)
				}
			}
		}
		at(ms)
		s.w.tick(s.now)
	}
}

// TestMxWake checks that every press from just after a wake until well after
// Options+ takes over reaches Windows once, whatever it replays.
func TestMxWake(t *testing.T) {
	for _, k := range mxKeyboard.keys {
		for _, replayed := range []int{0, 1, 5, 7, 100} {
			for _, gap := range []int{200, 230, 330, 700} {
				s := newMxSim(t)
				want := 0
				s.run(9*time.Second, true, replayed, func(ms int) {
					if ms < 400 || ms > 8500 {
						return
					}
					switch (ms - 400) % gap {
					case 0:
						s.press(k.cid, false)
						want++
					case gap / 10 * 5:
						s.press(k.cid, true)
					}
				})
				// The keyboard gives a flag up for the 40ms it takes to put it
				// back, so a press can fall in that hole: at most one.
				if got := s.windows[k.vk]; got+s.native != want || s.native > 1 {
					t.Errorf("key %#x, %d replayed, every %dms: %d presses, %d reached Windows, %d did the printed thing",
						k.cid, replayed, gap, want, got, s.native)
				}
				if s.w.active {
					t.Errorf("key %#x, every %dms: window still open", k.cid, gap)
				}
			}
		}
	}
}

// TestMxWakeMouse is the same for the mouse's gesture button.
func TestMxWakeMouse(t *testing.T) {
	for _, replayed := range []int{0, 1, 2, 100} {
		for _, gap := range []int{200, 230, 330, 700} {
			for first := 100; first < 400; first += 35 {
				s := newMxSimOf(t, mxMouse, mxMousePlan)
				want := 0
				s.run(6*time.Second, true, replayed, func(ms int) {
					if ms < first || ms > 5500 {
						return
					}
					switch (ms - first) % gap {
					case 0:
						s.press(0xC3, false)
						want++
					case gap / 10 * 5:
						s.press(0xC3, true)
					}
				})
				if got := s.windows[0xB3]; got+s.native != want || s.native > 1 {
					t.Errorf("%d replayed, from %dms every %dms: %d presses, %d reached Windows, %d did the built-in thing",
						replayed, first, gap, want, got, s.native)
				}
				if s.w.active {
					t.Errorf("from %dms every %dms: window still open", first, gap)
				}
			}
		}
	}
}

// TestMxDevices checks no two devices share a bound key, which would mix up
// their copies, and that a device ignores messages for the other, or for
// itself while it is turned off, except to note its slot.
func TestMxDevices(t *testing.T) {
	seen := map[uint16]bool{}
	for _, d := range mxDevices {
		for _, k := range d.keys {
			if seen[k.vk] {
				t.Errorf("%s: key %#x is covered twice", d.name, k.vk)
			}
			seen[k.vk] = true
		}
	}
	mouse := &mxSlot{mxWake: mxWake{mxDevice: &mxDevice{model: mxMouse.model, keys: mxMouse.keys}}}
	keyboard := &mxSlot{mxWake: mxWake{mxDevice: &mxDevice{model: mxKeyboard.model, keys: mxKeyboard.keys}}}
	notice := []byte{0x10, 4, 0x41, 0x04, 0xB2, 0x82, 0x40} // as recorded from the mouse
	for _, s := range []*mxSlot{mouse, keyboard} {
		if woke, err := s.handle(nil, notice, time.Now()); woke || err != nil {
			t.Errorf("model %#x: woke %v, %v", s.model, woke, err)
		}
	}
	if mouse.slot != 4 || keyboard.slot != 0 {
		t.Errorf("mouse in slot %d and keyboard in %d, want 4 and 0", mouse.slot, keyboard.slot)
	}
}

// TestMxWakeCoversKeysQuickly checks the flags are all set in under half a
// second, and are set again after Options+ clears them.
func TestMxWakeCoversKeysQuickly(t *testing.T) {
	s := newMxSim(t)
	s.run(6*time.Second, true, 5, func(ms int) {
		if ms != 450 && ms != 3600 {
			return
		}
		for _, k := range mxKeyboard.keys {
			if !s.flags[k.cid] {
				t.Errorf("at %dms the flag of %#x is off", ms, k.cid)
			}
		}
	})
}

// TestMxWakeWithoutOptions checks the keys are given back to the keyboard if
// Options+ never takes over, but only when the keyboard had lost its flags.
func TestMxWakeWithoutOptions(t *testing.T) {
	for _, lost := range []bool{true, false} {
		s := newMxSim(t)
		s.run(12*time.Second, false, 0, func(ms int) {
			if ms == 0 {
				s.w.lost = lost
			}
		})
		for _, k := range mxKeyboard.keys {
			if s.flags[k.cid] == lost {
				t.Errorf("lost %v: flag of %#x is %v", lost, k.cid, s.flags[k.cid])
			}
		}
	}
}

// TestMxWakeUnboundKeys checks keys left at their default in Options+ go back
// to the keyboard soon after it finishes, and the others stay with Options+.
func TestMxWakeUnboundKeys(t *testing.T) {
	for n := 1; n <= len(mxKeyboard.keys); n++ {
		for _, lost := range []bool{true, false} {
			s := newMxSim(t)
			for _, k := range mxKeyboard.keys[:n] {
				s.unbound = append(s.unbound, k.cid)
			}
			s.run(12*time.Second, true, 5, func(ms int) {
				if ms == 0 {
					s.w.lost = lost
				}
				if ms == 6800 && n < len(mxKeyboard.keys) && s.w.active {
					t.Errorf("%d unbound: window still open at %dms", n, ms)
				}
			})
			for i, k := range mxKeyboard.keys {
				if s.flags[k.cid] != (i >= n) {
					t.Errorf("%d unbound, lost %v: flag of %#x is %v", n, lost, k.cid, s.flags[k.cid])
				}
			}
			s.press(mxKeyboard.keys[0].cid, false)
			if s.native != 1 {
				t.Errorf("%d unbound, lost %v: an unbound key does nothing", n, lost)
			}
		}
	}
}

// TestMxWakeAgain checks a key held through a second wake is let go of.
func TestMxWakeAgain(t *testing.T) {
	s := newMxSim(t)
	s.run(time.Second, false, 0, func(ms int) {
		if ms == 800 {
			s.press(0xE2, false)
		}
	})
	s.w.begin(s.now)
	if s.down != 0 || s.windows[0x75] != 1 {
		t.Errorf("%d keys left down after %d presses", s.down, s.windows[0x75])
	}
}

func TestMxInputSize(t *testing.T) {
	if n := unsafe.Sizeof(keyInput{}); n != 40 {
		t.Errorf("INPUT is %d bytes, want 40", n)
	}
}

// TestMxFind asks a real receiver where the devices are, and clears and sets
// again one flag on each that has it on.
func TestMxFind(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("needs an MX Keys or MX Master 3 on a Unifying receiver; set EB_LIVE=1 to run")
	}
	r, err := openMxReceiver()
	if err != nil {
		t.Skip(err)
	}
	defer r.close()
	var slots []*mxSlot
	for _, d := range mxDevices {
		slots = append(slots, &mxSlot{mxWake: mxWake{mxDevice: d}})
	}
	if err := r.find(slots); err != nil {
		t.Fatal(err)
	}
	for _, s := range slots {
		t.Logf("%s: slot %d, key feature at %d, status at %d", s.name, s.slot, s.reprog, s.status)
		if s.slot == 0 {
			continue // asleep or not there
		}
		cid := s.keys[0].cid
		flag := func() bool {
			req := make([]byte, 20)
			copy(req, []byte{0x11, s.slot, s.reprog, 0x20 | mxSoftwareID, byte(cid >> 8), byte(cid)})
			m, err := r.ask(r.long, req, func(m []byte) bool {
				return m[1] == s.slot && m[2] == s.reprog && m[3] == 0x20|mxSoftwareID
			})
			if err != nil || m == nil {
				t.Fatalf("%s: no answer, %v", s.name, err)
			}
			return m[6]&1 != 0
		}
		if !flag() {
			t.Logf("%s: the flag is not on, left alone", s.name)
			continue
		}
		for _, on := range []bool{false, true} {
			r.divert(s, cid, on)
			if flag() != on {
				t.Errorf("%s: the flag did not go to %v", s.name, on)
			}
		}
	}
}

// TestMxHook checks a key sent from here gets through, one copy of it from
// elsewhere is blocked, and the next is not. It uses F24, which does nothing.
func TestMxHook(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("sends F24; set EB_LIVE=1 to run")
	}
	const f24 = 0x87
	asyncKey := user32.NewProc("GetAsyncKeyState")
	pressed := func() bool {
		time.Sleep(50 * time.Millisecond)
		r, _, _ := asyncKey.Call(f24)
		return r&1 != 0
	}
	other := func(up bool) {
		in := keyInput{Type: inputKeyboard, Vk: f24}
		if up {
			in.Flags = keyeventfKeyUp
		}
		pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
	mxMouse.guard.reset()
	defer mxMouse.guard.reset()
	h := installMxHook()
	defer h.remove()
	pressed()
	mxMouse.guard.sent(f24)
	sendMxKey(f24, false)
	sendMxKey(f24, true)
	if !pressed() {
		t.Error("the key sent from here did not reach Windows")
	}
	for i, want := range []bool{false, true} {
		other(false)
		other(true)
		if got := pressed(); got != want {
			t.Errorf("copy %d reached Windows: %v, want %v", i+1, got, want)
		}
	}
}
