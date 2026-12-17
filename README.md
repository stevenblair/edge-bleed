# edge-bleed

Prototype that makes the top screen edge reach the tabs of windows that PowerToys FancyZones has snapped into a zone at the top of a monitor, as it does for a maximized window.

A zoned window is an ordinary restored window, so its top few pixels are a resize border and browsers can add a drag strip above the tabs. edge-bleed leaves windows where FancyZones puts them and stops the pointer instead. It finds where each window's tabs start by asking the window what is under each point down from the top edge (`WM_NCHITTEST`, through child windows the way Windows does for the cursor). A low-level mouse hook then holds the pointer on that row when it heads above it, so pushing the mouse to the top lands on a tab. It finds zoned windows by the `FancyZones_zones` window property that FancyZones sets.

It acts on every zoned window, with one safeguard. It holds the pointer on the tabs only when the minimize, maximize, and close buttons reach well below them, as they do in File Explorer and Claude. In an app with a normal title bar that would keep the pointer off the title bar, so there it holds the pointer just below the resize border.

The stop applies only where the zoned window is the one showing under the pointer, and not where another monitor sits above, so the pointer can still cross to it.

## Maximize to zone (prototype)

Off unless turned on from the tray menu or with `-zonemax`. The maximize button of a zoned window then maximizes it within its zone, not over the whole monitor. The app switches to its maximized layout, so its tabs reach the top edge with no resize border, and Windows draws no border, shadow, or rounded corners. Restore returns it to the zone as an ordinary window. Double-clicking the title bar, Win+Up, and the window menu still maximize to the whole monitor.

How it works: the mouse hook catches the click on the maximize button, so the app never sees it, and edge-bleed sets the window's maximized style bit. A maximized app expects its frame to hang off the screen and insets its content by that much (8px at 100% scaling), so the window hangs past the sides of its zone that lie on a screen edge, as a real maximize does, and fits the zone exactly on the sides that meet other zones.

Known limits, from `experiments/FINDINGS.md`:

- On the sides that meet other zones, Firefox and Notepad show a dark strip inside their own zone (8px in Firefox, 6px in Notepad): the maximized frame they paint themselves, which nothing outside the app can remove or recolour. Neighbouring zones are left untouched.
- Windows sends a zone-maximized window back to the whole monitor after minimize and restore, and probably when the taskbar or display changes. edge-bleed puts it back in its zone, which shows as a jump.
- The button loses its pressed look, and Notepad and classic Win32 windows still show a resize cursor on their sides and bottom while zone-maximized.
- FancyZones sees these windows as maximized, and apps that remember being maximized reopen on the whole monitor.
- When edge-bleed quits, zone-maximized windows stay maximized in their zones.

## Build and run

```powershell
go build -ldflags "-H=windowsgui" -o edge-bleed.exe .
.\edge-bleed.exe
```

It runs in the background with a tray icon, a window outline with a blue tab strip at the top. Click the icon for its menu:

- **Pause** lets the pointer reach the top edge again and leaves maximize buttons alone, and **Resume** starts both again.
- **Maximize to zone** turns zone-maximizing on or off. It starts off, because Firefox and Notepad show a dark strip on the inner sides of their zone when zone-maximized (see below).
- **Start at sign-in** adds or removes `edge-bleed` under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, pointing at this copy of the exe.
- **Quit** exits.

Only one copy runs at a time. The log is `%TEMP%\edge-bleed.log`, and `-v` adds the reason each window is skipped and every maximize-button click the hook decides on.

To see the log in a console while testing, build without `-ldflags "-H=windowsgui"`, and stop it with Ctrl+C.

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `-apps` | every zoned window | Process names to act on, comma-separated |
| `-max` | 48 | Deepest stop below the edge, in pixels at 100% scaling |
| `-delay` | 150ms | Wait after a window moves before measuring it |
| `-dry` | off | Report where it would stop the pointer, and leave the pointer alone |
| `-v` | off | Report why each window is skipped |
| `-any` | off | Also act on windows FancyZones has not zoned (testing) |
| `-for` | 0 | Quit after this long (testing) |
| `-zonemax` | off | The maximize button of a zoned window maximizes it within its zone |
| `-diag` | off | Log any resize cursor that shows near the top of a screen, with the window under it, its stop, and what the hook last decided |

## Skipped cases

- Maximized and minimized windows
- Monitors with the taskbar or an app bar at the top
- Windows with another monitor directly above, so the pointer can still cross to it
- Windows being dragged

## How the hook decides

- The hook sees where a move would put the pointer before Windows keeps it on the screen, so a quick push up arrives with y above the screen. Stops reach up past the top, and the window in front is checked on the screen's top row.
- Windows in one zone are stacked with stops in the same place, so the hook finds the window in front first and uses its stop.
- A stop spans the window's invisible side borders too. Along the top, the pointer skips a border in the direction it is moving.
- The hook runs on a thread of its own. Windows skips a busy low-level hook, then removes it for good.

## Test

`pointer_test.go` shows small topmost test windows at the top left of the main monitor for a moment and checks where the pointer is held: for tabs in the title bar, a normal title bar, stacked windows, and side-by-side windows. One test also sends real mouse moves, including a push that overshoots the screen, and puts the pointer back. Two more click a test window's maximize button through the hook and check zone-maximize, restore, minimize and restore, and un-maximizing in place. The tests are skipped unless `EB_LIVE=1` is set. Do not use the mouse while they run.

`experiments/exp-zonemax-e2e.ps1` does the same with real Firefox, Notepad, and classic windows and a test copy of edge-bleed.

```powershell
$env:EB_LIVE = "1"; go test -run TestStops .
```
