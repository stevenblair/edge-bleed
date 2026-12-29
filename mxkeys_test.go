//go:build windows

package main

import (
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"
)

// mxOrder is the order Options+ goes through its flags, as recorded.
var mxOrder = []uint16{0x0A, 0x6E, 0x6F, 0xBF, 0xC7, 0xC8, 0xE0, 0xE1, 0xE2, 0xE4, 0xE5, 0xE6, 0xE7, 0xE8, 0xE9, 0xEA}

// mxSim plays a wake as recorded from an MX Keys and Options+ 3.10: Options+
// clears every flag from 1.7s, sets them again from 3.6s, ignores the keys
// until it is done at about 4.9s, then replays the last few presses in one go.
type mxSim struct {
	t       *testing.T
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

func newMxSim(t *testing.T) *mxSim {
	s := &mxSim{t: t, now: time.Unix(1000, 0), flags: map[uint16]bool{}, windows: map[uint16]int{}}
	s.w = &mxWake{guard: &mxGuard{},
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
	vk, _ := mxKeyFor(cid)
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
			for i, cid := range mxOrder {
				if ms == 1700+i*120 {
					s.optionsSets(cid, false)
				}
				if ms == 3630+i*80 && !slices.Contains(s.unbound, cid) {
					s.optionsSets(cid, true)
				}
			}
			if ms == 4980 {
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
	for _, k := range mxKeys {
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

// TestMxWakeCoversKeysQuickly checks the flags are all set in under half a
// second, and are set again after Options+ clears them.
func TestMxWakeCoversKeysQuickly(t *testing.T) {
	s := newMxSim(t)
	s.run(6*time.Second, true, 5, func(ms int) {
		if ms != 450 && ms != 3600 {
			return
		}
		for _, k := range mxKeys {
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
		for _, k := range mxKeys {
			if s.flags[k.cid] == lost {
				t.Errorf("lost %v: flag of %#x is %v", lost, k.cid, s.flags[k.cid])
			}
		}
	}
}

// TestMxWakeUnboundKeys checks keys left at their default in Options+ go back
// to the keyboard soon after it finishes, and the others stay with Options+.
func TestMxWakeUnboundKeys(t *testing.T) {
	for n := 1; n <= len(mxKeys); n++ {
		for _, lost := range []bool{true, false} {
			s := newMxSim(t)
			for _, k := range mxKeys[:n] {
				s.unbound = append(s.unbound, k.cid)
			}
			s.run(12*time.Second, true, 5, func(ms int) {
				if ms == 0 {
					s.w.lost = lost
				}
				if ms == 6800 && n < len(mxKeys) && s.w.active {
					t.Errorf("%d unbound: window still open at %dms", n, ms)
				}
			})
			for i, k := range mxKeys {
				if s.flags[k.cid] != (i >= n) {
					t.Errorf("%d unbound, lost %v: flag of %#x is %v", n, lost, k.cid, s.flags[k.cid])
				}
			}
			s.press(mxKeys[0].cid, false)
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

// TestMxFindKeyboard asks a real receiver where the keyboard is. It changes
// nothing.
func TestMxFindKeyboard(t *testing.T) {
	if os.Getenv("EB_LIVE") == "" {
		t.Skip("needs an MX Keys on a Unifying receiver; set EB_LIVE=1 to run")
	}
	r, err := openMxReceiver()
	if err != nil {
		t.Skip(err)
	}
	defer r.close()
	if err := r.findKeyboard(); err != nil {
		t.Fatal(err)
	}
	t.Logf("slot %d, key feature at %d, status at %d, Options+ running %v", r.dev, r.reprog, r.status, optionsPlusRunning())
	if r.dev == 0 {
		t.Skip("the keyboard is asleep")
	}
	if slices.Contains([]byte{r.reprog, r.status}, 0) {
		t.Fatal("a feature was not found")
	}
	// Clear a flag that is on and set it again, to check the keyboard takes both.
	cid := mxKeys[0].cid
	req := make([]byte, 20)
	copy(req, []byte{0x11, r.dev, r.reprog, 0x20 | mxSoftwareID, byte(cid >> 8), byte(cid)})
	m, err := r.ask(r.long, req, func(m []byte) bool { return m[1] == r.dev && m[2] == r.reprog && m[3] == 0x20|mxSoftwareID })
	if err != nil || m == nil || m[6]&1 == 0 {
		t.Skipf("the flag is not on: % x, %v", m, err)
	}
	for _, on := range []bool{false, true} {
		r.divert(cid, on)
		m, err := r.ask(r.long, req, func(m []byte) bool { return m[1] == r.dev && m[2] == r.reprog && m[3] == 0x20|mxSoftwareID })
		if err != nil || m == nil || m[6]&1 != 0 != on {
			t.Errorf("flag to %v: % x, %v", on, m, err)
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
	mxCurrentGuard.reset()
	h := installMxHook()
	defer h.remove()
	pressed()
	mxCurrentGuard.sent(f24)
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
