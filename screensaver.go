//go:build windows

// Screensaver watchdog. Windows 11 sometimes stops starting the screensaver
// until its timeout is changed and applied again. When you have been idle past
// the timeout and it has not started, this does the same: it sets the timeout
// one minute longer, then back. If the screensaver still has not started a
// minute later, it starts it directly. It leaves the screen alone while sound is
// playing or a full-screen window is in front, so videos are not interrupted.
//
// It is off until turned on from the tray menu, and the choice is kept in
// HKCU\Software\edge-bleed.
package main

import (
	"math"
	"os/exec"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32 = syscall.NewLazyDLL("ole32.dll")

	ssSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	ssGetLastInputInfo      = user32.NewProc("GetLastInputInfo")
	ssGetForegroundWindow   = user32.NewProc("GetForegroundWindow")
	ssGetTickCount          = kernel32.NewProc("GetTickCount")
	ssCoInitializeEx        = ole32.NewProc("CoInitializeEx")
	ssCoCreateInstance      = ole32.NewProc("CoCreateInstance")
	ssRegCreateKeyExW       = advapi32.NewProc("RegCreateKeyExW")
	ssRegSetValueExW        = advapi32.NewProc("RegSetValueExW")

	// screensaverFixOn is set from the tray menu and read by the watchdog.
	screensaverFixOn atomic.Bool
)

const (
	spiGetScreenSaveTimeout  = 0x000E
	spiSetScreenSaveTimeout  = 0x000F
	spiGetScreenSaveActive   = 0x0010
	spiGetScreenSaverRunning = 0x0072
	spifUpdateIniFile        = 0x01
	spifSendChange           = 0x02

	ssSettingsKey = `Software\edge-bleed`
	ssValueName   = "ScreensaverFix"

	ssCheckEvery = 30 * time.Second
	ssGrace      = 30 * time.Second // past the timeout before stepping in
	ssDirectWait = time.Minute      // after re-applying, before starting it directly
)

func init() {
	screensaverFixOn.Store(ssLoadSetting())
	go screensaverWatchdog()
}

func screensaverWatchdog() {
	runtime.LockOSThread()
	ssCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED, for the audio check
	time.Sleep(ssCheckEvery)    // flags are parsed by now
	if *optDry || *optFor > 0 {
		return
	}

	var reappliedAt time.Time
	var handledInput uint32 // last-input tick of the idle spell already handled
	for ; ; time.Sleep(ssCheckEvery) {
		if !screensaverFixOn.Load() {
			reappliedAt = time.Time{}
			continue
		}
		active, timeout := ssSettings()
		if !active || timeout <= 0 || ssRunning() {
			reappliedAt = time.Time{}
			continue
		}
		lastInput, idle := ssIdle()
		if lastInput == handledInput {
			continue
		}
		if idle < time.Duration(timeout)*time.Second+ssGrace {
			reappliedAt = time.Time{}
			continue
		}
		if ssFullScreenInFront() || ssSoundPlaying() {
			continue
		}
		if reappliedAt.IsZero() {
			// What fixes it by hand: change the timeout by a minute, apply,
			// and change it back.
			ssSetTimeout(timeout + 60)
			ssSetTimeout(timeout)
			reappliedAt = time.Now()
			logf("screensaver had not started after %s idle, timeout re-applied", idle.Round(time.Second))
			continue
		}
		if time.Since(reappliedAt) >= ssDirectWait {
			if ssStart() {
				logf("screensaver still had not started, started it directly")
			}
			handledInput = lastInput
			reappliedAt = time.Time{}
		}
	}
}

// setScreensaverFix turns the watchdog on or off and remembers the choice.
func setScreensaverFix(on bool) {
	screensaverFixOn.Store(on)
	var key syscall.Handle
	path := utf16(ssSettingsKey)
	var disposition uint32
	if r, _, _ := ssRegCreateKeyExW.Call(uintptr(syscall.HKEY_CURRENT_USER), uintptr(unsafe.Pointer(&path[0])), 0, 0, 0,
		syscall.KEY_SET_VALUE, 0, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&disposition))); r == 0 {
		name := utf16(ssValueName)
		v := uint32(0)
		if on {
			v = 1
		}
		ssRegSetValueExW.Call(uintptr(key), uintptr(unsafe.Pointer(&name[0])), 0, syscall.REG_DWORD, uintptr(unsafe.Pointer(&v)), 4)
		syscall.RegCloseKey(key)
	}
	if on {
		logf("screensaver fix on")
	} else {
		logf("screensaver fix off")
	}
}

func ssLoadSetting() bool {
	var key syscall.Handle
	path := utf16(ssSettingsKey)
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, &path[0], 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	name := utf16(ssValueName)
	var v, typ uint32
	size := uint32(4)
	if syscall.RegQueryValueEx(key, &name[0], nil, &typ, (*byte)(unsafe.Pointer(&v)), &size) != nil || typ != syscall.REG_DWORD {
		return false
	}
	return v != 0
}

func ssSettings() (active bool, timeoutSeconds int32) {
	var a, t int32
	ssSystemParametersInfoW.Call(spiGetScreenSaveActive, 0, uintptr(unsafe.Pointer(&a)), 0)
	ssSystemParametersInfoW.Call(spiGetScreenSaveTimeout, 0, uintptr(unsafe.Pointer(&t)), 0)
	return a != 0, t
}

func ssRunning() bool {
	var r int32
	ssSystemParametersInfoW.Call(spiGetScreenSaverRunning, 0, uintptr(unsafe.Pointer(&r)), 0)
	return r != 0
}

func ssSetTimeout(seconds int32) {
	ssSystemParametersInfoW.Call(spiSetScreenSaveTimeout, uintptr(seconds), 0, spifUpdateIniFile|spifSendChange)
}

// ssIdle returns the tick of the last mouse or keyboard input, and how long ago it was.
func ssIdle() (uint32, time.Duration) {
	lii := struct{ Size, Time uint32 }{Size: 8}
	ssGetLastInputInfo.Call(uintptr(unsafe.Pointer(&lii)))
	now, _, _ := ssGetTickCount.Call()
	return lii.Time, time.Duration(uint32(now)-lii.Time) * time.Millisecond
}

func ssFullScreenInFront() bool {
	h, _, _ := ssGetForegroundWindow.Call()
	if h == 0 || h == shellWindow() {
		return false
	}
	r := windowRect(h)
	m := monitorOf(h).RcMonitor
	return r.Left <= m.Left && r.Top <= m.Top && r.Right >= m.Right && r.Bottom >= m.Bottom
}

func shellWindow() uintptr {
	h, _, _ := user32.NewProc("GetShellWindow").Call()
	return h
}

// ssStart runs the chosen screensaver the way Windows does.
func ssStart() bool {
	var key syscall.Handle
	path := utf16(`Control Panel\Desktop`)
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, &path[0], 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return false
	}
	defer syscall.RegCloseKey(key)
	name := utf16("SCRNSAVE.EXE")
	buf := make([]uint16, 1024)
	size := uint32(len(buf) * 2)
	var typ uint32
	if syscall.RegQueryValueEx(key, &name[0], nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil {
		return false
	}
	scr := syscall.UTF16ToString(buf)
	if scr == "" {
		return false
	}
	if err := exec.Command(scr, "/s").Start(); err != nil {
		logf("could not start screensaver %s: %v", scr, err)
		return false
	}
	return true
}

// ssSoundPlaying reports whether the default playback device is making any
// sound over about a second, from its peak meter.
func ssSoundPlaying() bool {
	clsidEnumerator := guid{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidEnumerator := guid{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidMeter := guid{0xC02216F6, 0x8C67, 0x4B5B, [8]byte{0x9D, 0x00, 0xD0, 0x08, 0xE7, 0x3E, 0x00, 0x64}}
	const clsctxAll = 0x17

	var enumerator unsafe.Pointer
	if hr, _, _ := ssCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidEnumerator)), 0, clsctxAll,
		uintptr(unsafe.Pointer(&iidEnumerator)), uintptr(unsafe.Pointer(&enumerator))); hr != 0 {
		return false
	}
	defer comRelease(enumerator)
	var device unsafe.Pointer
	if hr := comCall(enumerator, 4, 0, 0, uintptr(unsafe.Pointer(&device))); hr != 0 { // GetDefaultAudioEndpoint(eRender, eConsole)
		return false // no playback device
	}
	defer comRelease(device)
	var meter unsafe.Pointer
	if hr := comCall(device, 3, uintptr(unsafe.Pointer(&iidMeter)), clsctxAll, 0, uintptr(unsafe.Pointer(&meter))); hr != 0 { // Activate
		return false
	}
	defer comRelease(meter)
	for i := 0; i < 10; i++ {
		var peak float32
		comCall(meter, 3, uintptr(unsafe.Pointer(&peak))) // GetPeakValue
		if peak > 0.0001 && !math.IsNaN(float64(peak)) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// comCall calls a method of a COM object by its place in the method table. The
// directive keeps variables whose addresses are passed from moving.
//
//go:uintptrescapes
func comCall(obj unsafe.Pointer, method int, args ...uintptr) uintptr {
	vtbl := *(**[64]uintptr)(obj)
	hr, _, _ := syscall.SyscallN(vtbl[method], append([]uintptr{uintptr(obj)}, args...)...)
	return uintptr(uint32(hr))
}

func comRelease(obj unsafe.Pointer) { comCall(obj, 2) }
