//go:build windows

// MX Keys and MX Master wake fixes. When a Logitech MX Keys wakes, Logi Options+ takes about
// five seconds to give its keys back their custom bindings, and until then
// they do what is printed on them. The bindings hang on a temporary flag for
// each key ("diverted": report this key to software and do nothing else) that
// the keyboard forgets when it sleeps. Options+ clears every flag again part
// way through its setup, and ignores the keys until it has finished.
//
// For those few seconds only, this sets the flags at once, puts back any that
// Options+ clears, and sends the bound F-key itself. Options+ then replays the
// last few presses it missed, and those copies are blocked so that nothing is
// typed twice.
//
// The MX Master 3 mouse has the same gap, of about a second and a half.
//
// It covers F1 to F6, F11, and F12 bound to the plain F-keys on an MX Keys, and
// the gesture button bound to play/pause on an MX Master 3, connected through a
// Unifying receiver. Each is off until turned on from the tray menu, and the
// choices are kept in HKCU\Software\edge-bleed.
package main

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	cfgmgr32 = syscall.NewLazyDLL("cfgmgr32.dll")

	pCMGetDeviceInterfaceListSizeW = cfgmgr32.NewProc("CM_Get_Device_Interface_List_SizeW")
	pCMGetDeviceInterfaceListW     = cfgmgr32.NewProc("CM_Get_Device_Interface_ListW")
	pSendInput                     = user32.NewProc("SendInput")
	pPeekMessageW                  = user32.NewProc("PeekMessageW")
	pMapVirtualKeyW                = user32.NewProc("MapVirtualKeyW")

	mxStop = make(chan struct{})
	mxDone chan struct{}

	mxKeyboardCallback = syscall.NewCallback(onMxKeyboard)

	errMxStopped = errors.New("stopped")
	errMxGone    = errors.New("receiver gone")
)

const (
	mxReceiverID = "vid_046d&pid_c52b&mi_02" // Unifying receiver, its HID++ interface
	mxAgent      = "logioptionsplus_agent.exe"

	mxSoftwareID    = 0x0D // marks our requests, so replies can be told from Options+'s
	mxFeatReprog    = 0x1B04
	mxFeatStatus    = 0x1D4B
	mxWindow        = 10 * time.Second        // give up waiting for Options+ after this
	mxQuiet         = 500 * time.Millisecond  // Options+ has finished once it is quiet this long
	mxQuietPartial  = 1500 * time.Millisecond // the same, when it has left some keys alone
	mxHookTail      = 1500 * time.Millisecond
	mxReplyTimeout  = 120 * time.Millisecond
	mxTag           = 0x4D584B57 // marks the keys sent from here
	whKeyboardLL    = 13
	llkhfInjected   = 0x10
	llkhfUp         = 0x80
	inputKeyboard   = 1
	keyeventfExt    = 0x0001
	keyeventfKeyUp  = 0x0002
	mapvkVkToVscEx  = 4
	genericRW       = 0xC0000000
	fileShareRW     = 3
	openExisting    = 3
	flagOverlapped  = 0x40000000
	snapshotProcess = 0x2
)

// mxKey is a covered key or button: its control id on the device, and the key
// it is bound to.
type mxKey struct{ cid, vk uint16 }

// mxDevice is a model of keyboard or mouse with a wake fix. No two cover the
// same bound key, so a copy from Options+ can be told apart by its key.
type mxDevice struct {
	name  string
	model int    // as the receiver numbers it
	value string // where the choice is kept
	keys  []mxKey
	guard mxGuard
	on    atomic.Bool // set from the tray menu and read by the device loop
}

var (
	mxKeyboard = &mxDevice{name: "MX Keys", model: 0x408A, value: "MXKeysWakeFix", keys: []mxKey{
		{0xC7, 0x70}, {0xC8, 0x71}, {0xE0, 0x72}, {0xE1, 0x73}, {0x6E, 0x74}, {0xE2, 0x75}, // F1 to F6
		{0xE7, 0x7A}, {0xE8, 0x7B}, // F11, F12
	}}
	mxMouse = &mxDevice{name: "MX Master 3", model: 0x4082, value: "MXMasterWakeFix", keys: []mxKey{
		{0xC3, 0xB3}, // the gesture button, play/pause
	}}
	mxDevices = []*mxDevice{mxKeyboard, mxMouse}
)

func (d *mxDevice) keyFor(cid uint16) (uint16, bool) {
	for _, k := range d.keys {
		if k.cid == cid {
			return k.vk, true
		}
	}
	return 0, false
}

// mxGuard matches the keys sent from here with Options+'s late copies of them.
// The device loop and the keyboard hook's thread share it.
type mxGuard struct {
	mu      sync.Mutex
	pending map[uint16]int  // presses sent whose copy has not come
	eaten   map[uint16]bool // keys whose press was blocked, so the release must be too
	blocked int
}

func (g *mxGuard) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pending, g.eaten, g.blocked = map[uint16]int{}, map[uint16]bool{}, 0
}

func (g *mxGuard) sent(vk uint16) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pending[vk]++
}

// block reports whether a key another program sent is a copy to swallow.
func (g *mxGuard) block(vk uint16, up bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if up {
		was := g.eaten[vk]
		delete(g.eaten, vk)
		return was
	}
	if g.pending[vk] == 0 {
		return false
	}
	g.pending[vk]--
	g.eaten[vk] = true
	g.blocked++
	return true
}

// settle forgets the presses Options+ dropped. It replays only the last few,
// and the rest would otherwise block presses it handles from here on.
func (g *mxGuard) settle() (blocked, dropped int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, n := range g.pending {
		dropped += n
	}
	g.pending = map[uint16]int{}
	return g.blocked, dropped
}

// mxWake covers the keys from a wake until Options+ has taken over. It has no
// clock or device of its own, so it can be tested against recorded wakes.
type mxWake struct {
	*mxDevice
	divert func(cid uint16, on bool)
	key    func(vk uint16, up bool)

	active    bool
	lost      bool // the keyboard said it has lost its flags
	start     time.Time
	lastOther time.Time // Options+ last set or cleared a flag
	lastPress time.Time
	sentAt    time.Time
	busy      uint16   // the flag being set, 0 for none
	todo      []uint16 // flags still to set
	set       map[uint16]bool
	held      map[uint16]bool
	presses   int
}

func (w *mxWake) begin(now time.Time) {
	w.release()
	w.guard.reset()
	*w = mxWake{mxDevice: w.mxDevice, divert: w.divert, key: w.key, active: true,
		start: now, lastOther: now, set: map[uint16]bool{}, held: map[uint16]bool{}}
	for _, k := range w.keys {
		w.todo = append(w.todo, k.cid)
	}
}

// release lets go of any key still held down from here.
func (w *mxWake) release() {
	for cid := range w.held {
		w.letGo(cid)
	}
}

func (w *mxWake) letGo(cid uint16) {
	if w.held[cid] {
		vk, _ := w.keyFor(cid)
		delete(w.held, cid)
		w.key(vk, true)
	}
}

// report handles a message from the keyboard's key feature: keys pressed, or
// the answer to setting a flag, ours or Options+'s.
func (w *mxWake) report(m []byte, now time.Time) {
	cid := uint16(m[4])<<8 | uint16(m[5])
	switch {
	case m[3] == 0:
		w.pressed(m, now)
	case m[3] == 0x30|mxSoftwareID:
		if cid == w.busy {
			w.busy = 0
		}
	case m[3]>>4 == 3 && w.active:
		w.lastOther = now
		if _, ours := w.keyFor(cid); !ours {
			return
		}
		w.set[cid] = m[6]&1 != 0
		if w.set[cid] {
			return
		}
		if !slices.Contains(w.todo, cid) {
			w.todo = slices.Insert(w.todo, 0, cid)
		}
		// The keyboard may not report the release of a key that is down now.
		w.letGo(cid)
	}
}

// pressed gets every diverted key that is down, up to four of them.
func (w *mxWake) pressed(m []byte, now time.Time) {
	var down []uint16
	for i := 4; i < 12; i += 2 {
		down = append(down, uint16(m[i])<<8|uint16(m[i+1]))
	}
	for cid := range w.held {
		if !slices.Contains(down, cid) {
			w.letGo(cid)
		}
	}
	if !w.active {
		return
	}
	for _, cid := range down {
		if vk, ours := w.keyFor(cid); ours && !w.held[cid] {
			w.held[cid] = true
			w.lastPress = now
			w.presses++
			w.guard.sent(vk) // before the key, as the copy can come at any time
			w.key(vk, false)
		}
	}
}

// tick sets the next flag, and ends the window once Options+ has taken over.
// It reports whether the window just ended.
func (w *mxWake) tick(now time.Time) bool {
	if !w.active {
		return false
	}
	if w.busy != 0 && now.Sub(w.sentAt) > mxReplyTimeout {
		w.todo = slices.Insert(w.todo, 0, w.busy)
		w.busy = 0
	}
	if w.busy == 0 && len(w.todo) > 0 {
		w.busy, w.todo = w.todo[0], w.todo[1:]
		w.sentAt = now
		w.divert(w.busy, true)
	}
	set := 0
	for _, on := range w.set {
		if on {
			set++
		}
	}
	quiet := mxQuiet
	if set < len(w.keys) {
		quiet = mxQuietPartial
	}
	// Not during a press, so that Options+'s copy of the last one is matched.
	settled := set > 0 && now.Sub(w.lastOther) > quiet &&
		len(w.held) == 0 && now.Sub(w.lastPress) > 100*time.Millisecond
	if !settled && now.Sub(w.start) <= mxWindow {
		return false
	}
	w.active = false
	blocked, dropped := w.guard.settle()
	if settled {
		logf("%s woke, Options+ took over after %.1fs: %d presses sent, %d repeats blocked, %d dropped by Options+",
			w.name, now.Sub(w.start).Seconds(), w.presses, blocked, dropped)
	} else {
		logf("%s woke, but Options+ did not take over within %s: %d presses sent", w.name, mxWindow, w.presses)
	}
	// Give back to the device any key Options+ has not taken, such as one
	// reset to its default there. Nothing would answer it otherwise. If
	// Options+ did nothing at all with a key and the device had not lost its
	// flags, the flag is still Options+'s own.
	for _, k := range w.keys {
		if on, seen := w.set[k.cid]; !on && (seen || w.lost) {
			w.letGo(k.cid)
			w.divert(k.cid, false)
			verbosef("%s: key %#x is not Options+'s, given back", w.name, k.cid)
		}
	}
	return true
}

func startMxKeys() {
	for _, d := range mxDevices {
		d.on.Store(loadSwitch(d.value))
	}
	mxDone = make(chan struct{})
	go func() {
		defer close(mxDone)
		for wait := time.Second; ; {
			if mxAnyOn() {
				wait = 3 * time.Second
				if err := mxRun(); err != nil && err != errMxStopped {
					verbosef("MX devices: %v", err)
				}
			}
			select {
			case <-mxStop:
				return
			case <-time.After(wait):
				wait = time.Second
			}
		}
	}()
}

// stopMxKeys lets go of any held key before the program exits.
func stopMxKeys() {
	if mxDone == nil {
		return
	}
	close(mxStop)
	select {
	case <-mxDone:
	case <-time.After(time.Second):
	}
}

func mxAnyOn() bool {
	return slices.ContainsFunc(mxDevices, func(d *mxDevice) bool { return d.on.Load() })
}

func (d *mxDevice) setFix(on bool) {
	d.on.Store(on)
	saveSwitch(d.value, on)
	if on {
		logf("%s fix on", d.name)
	} else {
		logf("%s fix off", d.name)
	}
}

// mxSlot is a covered device on the receiver: which slot it is in, 0 while
// unknown, and where its features are.
type mxSlot struct {
	mxWake
	slot, reprog, status byte
}

// mxRun watches one receiver until it goes away or both fixes are turned off.
func mxRun() error {
	r, err := openMxReceiver()
	if err != nil {
		return err
	}
	defer r.close()
	var slots []*mxSlot
	for _, d := range mxDevices {
		s := &mxSlot{}
		s.mxWake = mxWake{mxDevice: d, key: sendMxKey, divert: func(cid uint16, on bool) { r.divert(s, cid, on) }}
		defer s.release()
		slots = append(slots, s)
	}
	if err := r.find(slots); err != nil {
		return err
	}
	for _, s := range slots {
		if s.slot != 0 {
			logf("%s found on its receiver", s.name)
		} else {
			logf("%s not found on the receiver, it may be asleep", s.name)
		}
	}

	var hook *mxHook
	var hookEnd time.Time
	defer func() { hook.remove() }()
	for mxAnyOn() {
		wait := time.Second
		if hook != nil {
			wait = 5 * time.Millisecond
		}
		m, err := r.next(wait)
		if err != nil {
			return err
		}
		now := time.Now()
		for _, s := range slots {
			if m != nil {
				woke, err := s.handle(r, m, now)
				if err != nil {
					return err
				}
				if woke && hook == nil {
					hook = installMxHook()
				}
			}
			s.tick(now)
			if s.active {
				hookEnd = now.Add(mxHookTail)
			}
		}
		if r.err != nil {
			return r.err
		}
		if hook != nil && now.After(hookEnd) {
			hook.remove()
			hook = nil
		}
	}
	return nil
}

// handle takes a message from the receiver, and reports whether the device has
// just woken.
func (s *mxSlot) handle(r *mxReceiver, m []byte, now time.Time) (woke bool, err error) {
	link := m[2] == 0x41 && int(m[5])|int(m[6])<<8 == s.model
	if link && m[1] != s.slot {
		s.slot, s.reprog, s.status = m[1], 0, 0
	}
	if s.slot == 0 || m[1] != s.slot {
		return false, nil
	}
	if !s.on.Load() {
		if s.active {
			s.release()
			s.active = false
		}
		return false, nil
	}
	linkUp := link && m[4]&0x40 == 0
	status := s.status != 0 && m[2] == s.status && m[3] == 0
	if (linkUp || status) && !(s.active && now.Sub(s.start) < time.Second) && optionsPlusRunning() {
		if woke, err = r.features(s); err != nil {
			return false, err
		}
		if woke {
			s.begin(now)
		}
	}
	if status && m[5] == 1 {
		s.lost = true
	}
	if len(m) == 20 && s.reprog != 0 && m[2] == s.reprog {
		s.report(m, now)
	}
	return woke, nil
}

// mxReceiver talks HID++ to the receiver. Options+ has it open too, and each
// sees the answers to the other.
type mxReceiver struct {
	files        []*os.File
	short, long  *os.File // for writing
	frames       chan []byte
	gone, closed chan struct{}
	once         sync.Once
	err          error
}

func openMxReceiver() (*mxReceiver, error) {
	r := &mxReceiver{frames: make(chan []byte, 64), gone: make(chan struct{}), closed: make(chan struct{})}
	for _, p := range hidPaths() {
		l := strings.ToLower(p)
		if !strings.Contains(l, mxReceiverID) {
			continue
		}
		switch {
		case strings.Contains(l, "&col01") && r.short == nil:
			r.short = r.open(p, 7)
		case strings.Contains(l, "&col02") && r.long == nil:
			r.long = r.open(p, 20)
		}
	}
	if r.short == nil || r.long == nil {
		r.close()
		return nil, errors.New("no Unifying receiver")
	}
	return r, nil
}

func (r *mxReceiver) open(path string, size int) *os.File {
	// An os.File holds writes back while a read waits, so each gets its own.
	var fs [2]*os.File
	for i := range fs {
		h, err := syscall.CreateFile(&utf16(path)[0], genericRW, fileShareRW, nil, openExisting, flagOverlapped, 0)
		if err != nil {
			return nil
		}
		fs[i] = os.NewFile(uintptr(h), path)
		r.files = append(r.files, fs[i])
	}
	in, out := fs[0], fs[1]
	go func() {
		for {
			b := make([]byte, size)
			n, err := in.Read(b)
			if err != nil {
				r.once.Do(func() { close(r.gone) })
				return
			}
			if n < 7 {
				continue
			}
			select {
			case r.frames <- b[:n]:
			case <-r.closed:
				return
			}
		}
	}()
	return out
}

func (r *mxReceiver) close() {
	close(r.closed)
	for _, f := range r.files {
		f.Close()
	}
}

// next returns the next message, or nil if none comes in time.
func (r *mxReceiver) next(wait time.Duration) ([]byte, error) {
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case m := <-r.frames:
		return m, nil
	case <-r.gone:
		return nil, errMxGone
	case <-mxStop:
		return nil, errMxStopped
	case <-t.C:
		return nil, nil
	}
}

// ask sends a request and waits for the message that match accepts.
func (r *mxReceiver) ask(f *os.File, req []byte, match func([]byte) bool) ([]byte, error) {
	if _, err := f.Write(req); err != nil {
		return nil, err
	}
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); {
		m, err := r.next(20 * time.Millisecond)
		if err != nil {
			return nil, err
		}
		if m != nil && match(m) {
			return m, nil
		}
	}
	return nil, nil
}

// find asks the receiver what is paired in each slot. Old pairings of the same
// model can linger in other slots, so it takes the one that answers. None does
// while the device sleeps, and then the receiver's notice at the next wake says
// which slot it is.
func (r *mxReceiver) find(slots []*mxSlot) error {
	for n := byte(1); n <= 6; n++ {
		sub := 0x20 + n - 1
		m, err := r.ask(r.short, []byte{0x10, 0xFF, 0x83, 0xB5, sub, 0, 0}, func(m []byte) bool {
			return m[1] == 0xFF && (m[2] == 0x83 && m[3] == 0xB5 && m[4] == sub || m[2] == 0x8F && m[3] == 0x83)
		})
		if err != nil {
			return err
		}
		if len(m) < 9 {
			continue
		}
		for _, s := range slots {
			if s.slot != 0 || int(m[7])<<8|int(m[8]) != s.model {
				continue
			}
			s.slot, s.reprog, s.status = n, 0, 0
			ok, err := r.features(s)
			if err != nil {
				return err
			}
			if !ok {
				s.slot = 0
			}
		}
	}
	return nil
}

// features looks up where the device keeps the two features used here. The
// places can change with its firmware.
func (r *mxReceiver) features(s *mxSlot) (bool, error) {
	for _, f := range []struct {
		id uint16
		at *byte
	}{{mxFeatReprog, &s.reprog}, {mxFeatStatus, &s.status}} {
		if *f.at != 0 {
			continue
		}
		req := make([]byte, 20)
		copy(req, []byte{0x11, s.slot, 0, mxSoftwareID, byte(f.id >> 8), byte(f.id)})
		m, err := r.ask(r.long, req, func(m []byte) bool {
			return len(m) == 20 && m[1] == s.slot && m[2] == 0 && m[3] == mxSoftwareID
		})
		if err != nil {
			return false, err
		}
		if m == nil || m[4] == 0 {
			return false, nil
		}
		*f.at = m[4]
	}
	return true, nil
}

// divert sets or clears a key's temporary flag, as Options+ does.
func (r *mxReceiver) divert(s *mxSlot, cid uint16, on bool) {
	flags := byte(2) // change the flag, to off
	if on {
		flags = 3
	}
	req := make([]byte, 20)
	copy(req, []byte{0x11, s.slot, s.reprog, 0x30 | mxSoftwareID, byte(cid >> 8), byte(cid), flags})
	if _, err := r.long.Write(req); err != nil {
		r.err = err
	}
	if !on {
		time.Sleep(50 * time.Millisecond) // nothing waits for these answers
	}
}

type mxHook struct {
	thread uintptr
	done   chan struct{}
}

type keyboardHookStruct struct {
	Vk, Scan, Flags, Time uint32
	Extra                 uintptr
}

// installMxHook watches for Options+'s copies, on a thread of its own as the
// mouse hook does. It is only in place for a few seconds after a wake.
func installMxHook() *mxHook {
	h := &mxHook{done: make(chan struct{})}
	ready := make(chan bool)
	go func() {
		runtime.LockOSThread()
		defer close(h.done)
		h.thread, _, _ = pGetCurrentThreadId.Call()
		inst, _, _ := pGetModuleHandleW.Call(0)
		hook, _, err := pSetWindowsHookExW.Call(whKeyboardLL, mxKeyboardCallback, inst, 0)
		if hook == 0 {
			logf("no keyboard hook: %v", err)
		}
		// PostThreadMessage fails until the thread has a message queue.
		var m msg
		pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0)
		ready <- true
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
		}
		if hook != 0 {
			pUnhookWindowsHookE.Call(hook)
		}
	}()
	<-ready
	return h
}

func (h *mxHook) remove() {
	if h == nil {
		return
	}
	pPostThreadMessageW.Call(h.thread, wmQuit, 0, 0)
	<-h.done
}

// onMxKeyboard passes on every key except Options+'s copies of the keys
// already sent. Keys pressed on a keyboard are never looked at.
func onMxKeyboard(nCode, wParam uintptr, k *keyboardHookStruct) uintptr {
	if int32(nCode) == 0 && k.Flags&llkhfInjected != 0 && k.Extra != mxTag {
		for _, d := range mxDevices {
			if d.guard.block(uint16(k.Vk), k.Flags&llkhfUp != 0) {
				return 1
			}
		}
	}
	r, _, _ := pCallNextHookEx.Call(0, nCode, wParam, uintptr(unsafe.Pointer(k)))
	return r
}

// keyInput is INPUT with its KEYBDINPUT member.
type keyInput struct {
	Type     uint32
	_        uint32
	Vk, Scan uint16
	Flags    uint32
	Time     uint32
	_        uint32
	Extra    uintptr
	_        [8]byte
}

// mxKeyInput is a key press or release, marked as sent from here.
func mxKeyInput(vk uint16, up bool) keyInput {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), mapvkVkToVscEx)
	in := keyInput{Type: inputKeyboard, Vk: vk, Scan: uint16(scan & 0xFF), Extra: mxTag}
	if scan>>8 != 0 {
		in.Flags = keyeventfExt // media keys have a prefixed scan code
	}
	if up {
		in.Flags |= keyeventfKeyUp
	}
	return in
}

func sendMxKey(vk uint16, up bool) {
	in := mxKeyInput(vk, up)
	if n, _, err := pSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n != 1 {
		logf("could not send a key: %v", err)
	}
}

func optionsPlusRunning() bool {
	snap, err := syscall.CreateToolhelp32Snapshot(snapshotProcess, 0)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(snap)
	e := syscall.ProcessEntry32{Size: uint32(unsafe.Sizeof(syscall.ProcessEntry32{}))}
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		if strings.EqualFold(syscall.UTF16ToString(e.ExeFile[:]), mxAgent) {
			return true
		}
	}
	return false
}

// hidPaths lists the HID devices that are plugged in.
func hidPaths() []string {
	hid := guid{0x4D1E55B2, 0xF16F, 0x11CF, [8]byte{0x88, 0xCB, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30}}
	var n uint32
	if r, _, _ := pCMGetDeviceInterfaceListSizeW.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&hid)), 0, 0); r != 0 || n == 0 {
		return nil
	}
	buf := make([]uint16, n)
	if r, _, _ := pCMGetDeviceInterfaceListW.Call(uintptr(unsafe.Pointer(&hid)), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(n), 0); r != 0 {
		return nil
	}
	var paths []string
	for len(buf) > 0 && buf[0] != 0 {
		end := slices.Index(buf, 0)
		if end < 0 {
			break
		}
		paths = append(paths, syscall.UTF16ToString(buf[:end]))
		buf = buf[end+1:]
	}
	return paths
}

// loadSwitch and saveSwitch keep an on or off choice in HKCU\Software\edge-bleed.
func loadSwitch(name string) bool {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, &utf16(ssSettingsKey)[0], 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	var v, typ uint32
	size := uint32(4)
	err := syscall.RegQueryValueEx(key, &utf16(name)[0], nil, &typ, (*byte)(unsafe.Pointer(&v)), &size)
	return err == nil && typ == syscall.REG_DWORD && v != 0
}

func saveSwitch(name string, on bool) {
	var key syscall.Handle
	var disposition uint32
	if r, _, _ := ssRegCreateKeyExW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(&utf16(ssSettingsKey)[0])), 0, 0, 0,
		syscall.KEY_SET_VALUE, 0, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&disposition))); r != 0 {
		logf("could not save the choice")
		return
	}
	defer syscall.RegCloseKey(key)
	v := uint32(0)
	if on {
		v = 1
	}
	pRegSetValueExW.Call(uintptr(key), uintptr(unsafe.Pointer(&utf16(name)[0])), 0, syscall.REG_DWORD, uintptr(unsafe.Pointer(&v)), 4)
}
