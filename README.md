# edge-bleed

Prototype that makes the top screen edge reach the tabs of windows that PowerToys FancyZones has snapped into a zone at the top of a monitor, as it does for a maximized window.

A zoned window is an ordinary restored window, so its top few pixels are a resize border and browsers can add a drag strip above the tabs. edge-bleed leaves windows where FancyZones puts them and stops the pointer instead. It finds where each window's tabs start by asking the window what is under each point down from the top edge (`WM_NCHITTEST`, through child windows the way Windows does for the cursor). A low-level mouse hook then holds the pointer on that row when it heads above it, so pushing the mouse to the top lands on a tab. It finds zoned windows by the `FancyZones_zones` window property that FancyZones sets.

It acts on every zoned window, with one safeguard. It holds the pointer on the tabs only when the minimize, maximize, and close buttons reach well below them, as they do in File Explorer and Claude. In an app with a normal title bar that would keep the pointer off the title bar, so there it holds the pointer just below the resize border.

The stop applies only where the zoned window is the one showing under the pointer, and not where another monitor sits above, so the pointer can still cross to it.

## Build and run

```powershell
go build -ldflags "-H=windowsgui" -o edge-bleed.exe .
.\edge-bleed.exe
```

It runs in the background with a tray icon, a window outline with a blue tab strip at the top. Click the icon for its menu:

- **Pause** lets the pointer reach the top edge again, and **Resume** starts the stops again.
- **Start at sign-in** adds or removes `edge-bleed` under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, pointing at this copy of the exe.
- **Quit** exits.

Only one copy runs at a time. The log is `%TEMP%\edge-bleed.log`, and `-v` adds the reason each window is skipped.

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

`pointer_test.go` shows small topmost test windows at the top left of the main monitor for a moment and checks where the pointer is held: for tabs in the title bar, a normal title bar, stacked windows, and side-by-side windows. One test also sends real mouse moves, including a push that overshoots the screen, and puts the pointer back. The tests are skipped unless `EB_LIVE=1` is set.

```powershell
$env:EB_LIVE = "1"; go test -run TestStops .
```
