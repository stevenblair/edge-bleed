//go:build windows

// MX Keys wake fix. When a Logitech MX Keys wakes, Logi Options+ takes about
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
// It covers F1 to F6, F11, and F12 bound to the plain F-keys, on an MX Keys
// connected through a Unifying receiver. It is off until turned on from the
// tray menu, and the choice is kept in HKCU\Software\edge-bleed.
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

	// mxKeysFixOn is set from the tray menu and read by the device loop.
	mxKeysFixOn atomic.Bool
	mxStop      = make(chan struct{})
	mxDone      chan struct{}

	mxKeyboardCallback = syscall.NewCallback(onMxKeyboard)

	errMxStopped = errors.New("stopped")
	errMxGone    = errors.New("receiver gone")
)

const (
	mxValueName  = "MXKeysWakeFix"
	mxReceiverID = "vid_046d&pid_c52b&mi_02" // Unifying receiver, its HID++ interface
	mxModel      = 0x408A                    // MX Keys, as the receiver numbers it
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
	keyeventfKeyUp  = 0x0002
	genericRW       = 0xC0000000
	fileShareRW     = 3
	openExisting    = 3
	flagOverlapped  = 0x40000000
	snapshotProcess = 0x2
)

// mxKeys are the covered keys: the keyboard's control id and the F-key each
// one is bound to.
var mxKeys = []struct{ cid, vk uint16 }{
	{0xC7, 0x70}, {0xC8, 0x71}, {0xE0, 0x72}, {0xE1, 0x73}, {0x6E, 0x74}, {0xE2, 0x75}, // F1 to F6
	{0xE7, 0x7A}, {0xE8, 0x7B}, // F11, F12
}

func mxKeyFor(cid uint16) (uint16, bool) {
	for _, k := range mxKeys {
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
	divert func(cid uint16, on bool)
	key    func(vk uint16, up bool)
	guard  *mxGuard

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
	*w = mxWake{divert: w.divert, key: w.key, guard: w.guard, active: true,
		start: now, lastOther: now, set: map[uint16]bool{}, held: map[uint16]bool{}}
	for _, k := range mxKeys {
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
		vk, _ := mxKeyFor(cid)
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
		w.keys(m, now)
	case m[3] == 0x30|mxSoftwareID:
		if cid == w.busy {
			w.busy = 0
		}
	case m[3]>>4 == 3 && w.active:
		w.lastOther = now
		if _, ours := mxKeyFor(cid); !ours {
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

// keys gets every diverted key that is down, up to four of them.
func (w *mxWake) keys(m []byte, now time.Time) {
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
		if vk, ours := mxKeyFor(cid); ours && !w.held[cid] {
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
	if set < len(mxKeys) {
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
		logf("MX Keys woke, Options+ took over after %.1fs: %d presses sent, %d repeats blocked, %d dropped by Options+",
			now.Sub(w.start).Seconds(), w.presses, blocked, dropped)
	} else {
		logf("MX Keys woke, but Options+ did not take over within %s: %d presses sent", mxWindow, w.presses)
	}
	// Give back to the keyboard any key Options+ has not taken, such as one
	// reset to its default there. Nothing would answer it otherwise. If
	// Options+ did nothing at all with a key and the keyboard had not lost its
	// flags, the flag is still Options+'s own.
	for _, k := range mxKeys {
		if on, seen := w.set[k.cid]; !on && (seen || w.lost) {
			w.letGo(k.cid)
			w.divert(k.cid, false)
			verbosef("MX Keys: key %#x is not Options+'s, given back", k.cid)
		}
	}
	return true
}

func startMxKeys() {
	mxKeysFixOn.Store(loadSwitch(mxValueName))
	mxDone = make(chan struct{})
	go func() {
		defer close(mxDone)
		for wait := time.Second; ; {
			if mxKeysFixOn.Load() {
				wait = 3 * time.Second
				if err := mxRun(); err != nil && err != errMxStopped {
					verbosef("MX Keys: %v", err)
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

func setMxKeysFix(on bool) {
	mxKeysFixOn.Store(on)
	saveSwitch(mxValueName, on)
	if on {
		logf("MX Keys fix on")
	} else {
		logf("MX Keys fix off")
	}
}

// mxRun watches one receiver until it goes away or the fix is turned off.
func mxRun() error {
	r, err := openMxReceiver()
	if err != nil {
		return err
	}
	defer r.close()
	if err := r.findKeyboard(); err != nil {
		return err
	}
	if r.dev != 0 {
		logf("MX Keys found on its receiver")
	} else {
		logf("MX Keys receiver found, the keyboard is asleep or away")
	}

	w := &mxWake{divert: r.divert, key: sendMxKey, guard: &mxCurrentGuard}
	defer w.release()
	var hook *mxHook
	var hookEnd time.Time
	defer func() { hook.remove() }()
	for mxKeysFixOn.Load() {
		wait := time.Second
		if w.active || hook != nil {
			wait = 5 * time.Millisecond
		}
		m, err := r.next(wait)
		if err != nil {
			return err
		}
		now := time.Now()
		if m != nil {
			link := m[2] == 0x41 && int(m[5])|int(m[6])<<8 == mxModel
			if link && m[1] != r.dev {
				r.dev, r.reprog, r.status = m[1], 0, 0
			}
			linkUp := link && m[4]&0x40 == 0
			status := r.dev != 0 && m[1] == r.dev && r.status != 0 && m[2] == r.status && m[3] == 0
			if (linkUp || status) && !(w.active && now.Sub(w.start) < time.Second) && optionsPlusRunning() {
				ok, err := r.features()
				if err != nil {
					return err
				}
				if ok {
					hook.remove()
					w.begin(now)
					hook = installMxHook()
				}
			}
			if status && m[5] == 1 {
				w.lost = true
			}
			if len(m) == 20 && m[1] == r.dev && r.reprog != 0 && m[2] == r.reprog {
				w.report(m, now)
			}
		}
		if w.tick(now) {
			hookEnd = now.Add(mxHookTail)
		}
		if r.err != nil {
			return r.err
		}
		if hook != nil && !w.active && now.After(hookEnd) {
			hook.remove()
			hook = nil
		}
	}
	return nil
}

// mxReceiver talks HID++ to the receiver. Options+ has it open too, and each
// sees the answers to the other.
type mxReceiver struct {
	files               []*os.File
	short, long         *os.File // for writing
	frames              chan []byte
	gone, closed        chan struct{}
	once                sync.Once
	dev, reprog, status byte // the keyboard's slot, and where its features are
	err                 error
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

// findKeyboard asks the receiver what is paired in each slot. Old pairings of
// the same model can linger in other slots, so it takes the one that answers.
// None does while the keyboard sleeps, and then the receiver's notice at the
// next wake says which slot it is.
func (r *mxReceiver) findKeyboard() error {
	for slot := byte(1); slot <= 6; slot++ {
		sub := 0x20 + slot - 1
		m, err := r.ask(r.short, []byte{0x10, 0xFF, 0x83, 0xB5, sub, 0, 0}, func(m []byte) bool {
			return m[1] == 0xFF && (m[2] == 0x83 && m[3] == 0xB5 && m[4] == sub || m[2] == 0x8F && m[3] == 0x83)
		})
		if err != nil {
			return err
		}
		if len(m) < 9 || int(m[7])<<8|int(m[8]) != mxModel {
			continue
		}
		r.dev, r.reprog, r.status = slot, 0, 0
		if ok, err := r.features(); ok || err != nil {
			return err
		}
	}
	r.dev, r.reprog, r.status = 0, 0, 0
	return nil
}

// features looks up where the keyboard keeps the two features used here. The
// places can change with its firmware.
func (r *mxReceiver) features() (bool, error) {
	for _, f := range []struct {
		id uint16
		at *byte
	}{{mxFeatReprog, &r.reprog}, {mxFeatStatus, &r.status}} {
		if *f.at != 0 {
			continue
		}
		req := make([]byte, 20)
		copy(req, []byte{0x11, r.dev, 0, mxSoftwareID, byte(f.id >> 8), byte(f.id)})
		m, err := r.ask(r.long, req, func(m []byte) bool {
			return len(m) == 20 && m[1] == r.dev && m[2] == 0 && m[3] == mxSoftwareID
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
func (r *mxReceiver) divert(cid uint16, on bool) {
	flags := byte(2) // change the flag, to off
	if on {
		flags = 3
	}
	req := make([]byte, 20)
	copy(req, []byte{0x11, r.dev, r.reprog, 0x30 | mxSoftwareID, byte(cid >> 8), byte(cid), flags})
	if _, err := r.long.Write(req); err != nil {
		r.err = err
	}
	if !on {
		time.Sleep(50 * time.Millisecond) // nothing waits for these answers
	}
}

// mxCurrentGuard is what the keyboard hook reads.
var mxCurrentGuard mxGuard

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

// onMxKeyboard passes on every key except Options+'s copies of the F-keys
// already sent. Keys pressed on a keyboard are never looked at.
func onMxKeyboard(nCode, wParam uintptr, k *keyboardHookStruct) uintptr {
	if int32(nCode) == 0 && k.Flags&llkhfInjected != 0 && k.Extra != mxTag &&
		mxCurrentGuard.block(uint16(k.Vk), k.Flags&llkhfUp != 0) {
		return 1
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

func sendMxKey(vk uint16, up bool) {
	scan, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0)
	in := keyInput{Type: inputKeyboard, Vk: vk, Scan: uint16(scan), Extra: mxTag}
	if up {
		in.Flags = keyeventfKeyUp
	}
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
