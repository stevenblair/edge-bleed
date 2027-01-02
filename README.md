# edge-bleed

Makes the top edge of the screen reach the tabs of windows snapped with [PowerToys FancyZones](https://learn.microsoft.com/windows/powertoys/fancyzones), the way it does for a maximized window.

![A Firefox window at the top of the screen. Without edge-bleed, pushing the pointer to the top edge lands on the resize border. With edge-bleed, the same push stops on the tab row, and clicking there switches tabs.](docs/demo.gif)

## Why

On a maximized window you can throw the pointer at the top of the screen and land on a tab: the screen edge stops the pointer for you, so the tabs are an easy target ([Fitts's law](https://en.wikipedia.org/wiki/Fitts%27s_law)). On an ultrawide monitor you rarely maximize. You split the screen into zones with FancyZones instead, and a window in a zone is an ordinary restored window. Its top few pixels are a resize border, and browsers add an empty strip above their tabs, so the same throw lands on a resize cursor.

edge-bleed fixes that without moving any window. It measures where each zoned window's tabs start and stops the pointer on that row when it heads higher, so pushing the mouse to the top lands on a tab again.

## Requirements

- Windows 11, with PowerToys FancyZones. Tested on one monitor at 100% scaling; more monitors and other scaling are handled but less tested.
- To build it yourself: Go 1.27 or later.

## Install

Download `edge-bleed.exe` from [Releases](https://github.com/stevenblair/edge-bleed/releases) and run it. Or build it:

```powershell
go install -ldflags "-H=windowsgui" github.com/stevenblair/edge-bleed@latest
```

The release builds are not code-signed. Because edge-bleed watches the mouse with a low-level hook and can add itself to sign-in, Windows SmartScreen or antivirus software may warn about it. Build it from source if you would rather check the code first.

## Using it

edge-bleed runs in the background with a tray icon, a window outline with a blue tab strip at the top. Click or right-click the icon for its menu, or reach it from the keyboard: Win+B moves to the notification area, then Enter or Shift+F10 opens the menu. The icon and menu follow Windows' light or dark mode, the one the taskbar uses, and change as soon as you switch it.

- **Pause** lets the pointer reach the top edge again and leaves maximize buttons alone. **Resume** starts both again.
- **Maximize to zone** (off when edge-bleed starts) makes the maximize button of a zoned window maximize it within its zone. See [Maximize to zone](#maximize-to-zone).
- **Extend Start to the corner** (off until you turn it on, then remembered) makes the empty strip left of a centred Start button open Start. See [Extend Start to the corner](#extend-start-to-the-corner).
- **Extend the clock to the corner** (off until you turn it on, then remembered) stops the pointer on the clock in the bottom right corner, so a click there opens the calendar and notifications. See [Extend the clock to the corner](#extend-the-clock-to-the-corner).
- **Fix screensaver** (off until you turn it on, then remembered) works around Windows 11 sometimes not starting the screensaver. See [Fix screensaver](#fix-screensaver).
- **Fix MX Keys after sleep** (off until you turn it on, then remembered) keeps F-key bindings from Logi Options+ working in the first seconds after a Logitech MX Keys wakes. See [Fix MX Keys after sleep](#fix-mx-keys-after-sleep).
- **Fix MX Master after sleep** (off until you turn it on, then remembered) does the same for the gesture button of an MX Master 3 bound to play/pause. See [Fix MX Master after sleep](#fix-mx-master-after-sleep).
- **Dark title bar for Plex** (off until you turn it on, then remembered) gives the Plex app the dark title bar it does not ask Windows for. See [Dark title bar for Plex](#dark-title-bar-for-plex).
- **Block media keys in Plex** (off until you turn it on, and stays on until you turn it off) stops the Plex app from acting on media keys meant for another player. See [Block media keys in Plex](#block-media-keys-in-plex).
- **Start at sign-in** starts this copy of edge-bleed when you sign in to Windows.
- **Exit** stops edge-bleed.

Only one copy runs at a time.

## How the pointer stop works

edge-bleed finds zoned windows by the `FancyZones_zones` window property that FancyZones sets. For each one at the top of a screen, it asks the window what is under each point going down from the top edge (`WM_NCHITTEST`, through child windows the way Windows does when it picks the cursor). Tabs answer as client area, the empty strip as title bar, and the resize border as a sizing edge, so the first tab row is the first client row.

A low-level mouse hook then holds the pointer on that row when a move would take it higher. It acts on every zoned window, with one safeguard. It holds the pointer on the tabs only when the minimize, maximize, and close buttons reach well below them, as they do when tabs share the title bar, as in Firefox, File Explorer, and Claude. In an app with a normal title bar that would keep the pointer off the title bar, so there it holds the pointer just below the resize border.

Details of how the hook decides:

- The hook sees where a move would put the pointer before Windows keeps it on the screen, so a quick push up arrives aimed above the screen. Stops reach up past the top, and the window in front is checked on the screen's top row.
- Windows in one zone are stacked, with stops in the same place, so the hook finds the window in front first and uses its stop.
- A stop spans the window's invisible side borders too. Along the top, the pointer skips a border in the direction it is moving, so it never lands on one.
- The hook runs on a thread of its own. Windows skips a low-level hook whose thread is busy, then removes it for good.

It leaves these alone:

- Maximized and minimized windows
- Monitors with the taskbar or an app bar at the top
- Windows with another monitor directly above, so the pointer can still cross to it
- Windows being dragged

## Maximize to zone

Off when edge-bleed starts; turn it on from the tray menu or with `-zonemax`. A prototype.

The maximize button of a zoned window then maximizes it within its zone, not over the whole monitor. The app switches to its maximized layout, so its tabs reach the top edge with no resize border, and Windows draws no border, shadow, or rounded corners. Restore returns it to the zone as an ordinary window. Double-clicking the title bar, Win+Up, and the window menu still maximize over the whole monitor.

How it works: the mouse hook catches the click on the maximize button, so the app never sees it, and edge-bleed sets the window's maximized style bit. A maximized app expects its frame to hang off the screen and insets its content by that much (8px at 100% scaling), so the window hangs past the sides of its zone that lie on a screen edge, as a real maximize does, and fits the zone exactly on the sides that meet other zones.

Known limits, from [experiments/FINDINGS.md](experiments/FINDINGS.md):

- On the sides that meet other zones, Firefox and Notepad show a dark strip inside their own zone (8px in Firefox, 6px in Notepad). It is the maximized frame they paint themselves, which nothing outside the app can remove or recolour. Neighbouring zones are left untouched. This is why it starts off.
- Windows sends a zone-maximized window back over the whole monitor after minimize and restore, and probably when the taskbar or display changes. edge-bleed puts it back in its zone, which shows as a jump.
- The button loses its pressed look, and Notepad and classic Win32 windows still show a resize cursor on their sides and bottom while zone-maximized.
- FancyZones sees these windows as maximized, and apps that remember being maximized reopen over the whole monitor.
- When edge-bleed exits, zone-maximized windows stay maximized in their zones.

## Extend Start to the corner

Off until you turn it on from the tray menu. The choice is remembered in `HKCU\Software\edge-bleed`.

With the taskbar icons centred, the bottom left corner of the screen does nothing. With this on, a left click anywhere from the corner to the Start button opens Start, or closes it if it is open. Right-click there still opens the taskbar's menu. The strip follows the Start button as it moves, and there is none when the icons are on the left.

- edge-bleed opens Start by pressing the Windows key just after the click. The Start button lights up while the pointer is in the strip. That is a small see-through window on top of the button, made to look like the button's own highlight.
- It is greyed out while Widgets is on, as Windows puts the Widgets button in that corner. Turn Widgets off in Settings, Personalization, Taskbar.
- It covers the taskbar on the main monitor only, and clicks with a mouse or touchpad, not touch.
- It relies on a hidden window that Windows 11 keeps behind the Start button. If an update removes it, the option does nothing.

## Extend the clock to the corner

Off until you turn it on from the tray menu. The choice is remembered in `HKCU\Software\edge-bleed`.

The clock, which opens the calendar and notifications, stops 8 pixels short of the right end of the taskbar. The rest is the Show desktop button, or nothing if you have turned that off, so a click thrown into the corner misses. With this on, the pointer stops on the clock when you push it into the corner, as it does on tabs at the top of the screen. The clock lights up and takes the click itself. If the notification bell is showing, it stops on that, which opens the same thing.

- The mouse cannot reach the Show desktop button. Win+D still shows the desktop.
- You can still drag a window into the corner to snap it, as the pointer does not stop while a button is down.
- It covers the taskbar on the main monitor only, and not if another monitor is to the right of it, so the pointer can still cross.

## Fix screensaver

Off until you turn it on from the tray menu. The choice is remembered in `HKCU\Software\edge-bleed`.

Windows 11 sometimes stops starting the screensaver until its timeout is changed and applied again. With this on, edge-bleed checks every 30 seconds. When the screensaver is enabled, you have been idle 30 seconds past its timeout, and it has not started, edge-bleed does what fixes it by hand: it sets the screensaver timeout one minute longer and then back. If the screensaver still has not started a minute later, edge-bleed starts it directly. It does nothing while sound is playing or a full-screen window is in front, so videos are not interrupted.

## Fix MX Keys after sleep

Off until you turn it on from the tray menu. The choice is remembered in `HKCU\Software\edge-bleed`.

When a Logitech MX Keys wakes, Logi Options+ takes about five seconds to give its keys back their custom bindings. Until then they do what is printed on them, so F6 dims the backlight even if you have bound it to F6. The bindings depend on a temporary flag for each key that the keyboard forgets when it sleeps, and Options+ clears them all once more part way through setting them again.

With this on, edge-bleed sets those flags as soon as the keyboard is back, puts back any that Options+ clears, and sends the F-key itself until Options+ takes over. Options+ then replays the last few presses it missed, and edge-bleed blocks those copies. Outside those seconds it only listens for the next wake. It changes no Options+ settings and stores nothing in the keyboard.

Limits:

- It covers F1 to F6, F11, and F12, and expects each to be bound to its own F-key in Options+. If yours are bound to something else, leave it off or edit `mxKeyboard` in `mxkeys.go`. One left at its default in Options+ acts as an F-key for the first six or seven seconds after a wake, then does its default again.
- It needs an MX Keys (the first model) on a Unifying receiver, and Logi Options+ running. Tested with Options+ 3.10. It does nothing over Bluetooth or a Logi Bolt receiver.
- A press in the first few tenths of a second, before the keyboard has its flags back, can still do what is printed on the key.
- Windows does not let it send keys to a program running as administrator.

## Fix MX Master after sleep

Off until you turn it on from the tray menu. The choice is remembered in `HKCU\Software\edge-bleed`.

The MX Master 3 mouse has the same gap, of about a second and a half, and the fix works the same way. It covers only the gesture button, and expects it to be bound to play/pause in Options+. If yours does something else, leave this off or edit `mxMouse` in `mxkeys.go`. The other limits above apply too.

## Dark title bar for Plex

Off until you turn it on from the tray menu. The choice is remembered in `HKCU\Software\edge-bleed`.

The Plex app for Windows is dark, but keeps a white title bar when Windows is in dark mode, because it never asks for a dark one. With this on, edge-bleed asks for it, with the window attribute an app would set itself (`DWMWA_USE_IMMERSIVE_DARK_MODE`). It does so as soon as Plex creates its main window, and checks again whenever the window moves or changes size. The title bar follows the colour mode for apps, so it is light in light mode, and changes when you switch.

If edge-bleed is a few milliseconds late, Windows fades the title bar from white, which shows as a short flash. When edge-bleed exits, open Plex windows keep the title bar they have. Turning the option off gives them the light one back. To cover another app with the same problem, add its process name and the class of its main window to `darkTitleApps` in `darktitle.go`.

## Block media keys in Plex

Off until you turn it on from the tray menu.

The Plex app for Windows acts on play/pause and the other media keys even when you mean them for another player, and has no setting to stop it. It does read its list of media keys from a file you can override. With this on, edge-bleed puts an empty list in `%LOCALAPPDATA%\Plex\inputmaps\media-keys.json`, and Plex takes it up at once. Turning the option off deletes the file.

- The file does the work, so Plex ignores the keys even when edge-bleed is not running. Turn the option off before you remove edge-bleed, or delete the file yourself.
- Play/pause in Windows' own media controls stops working for Plex too. The controls inside Plex are not affected.
- Plex still shows up in Windows as a media player. Tested with Plex 1.115 and Spotify, which gets the keys; another player might not.
- The option is greyed out if Plex has never run, or if you already have a `media-keys.json` of your own there, which edge-bleed leaves alone.

## Privacy and what it changes

- **Input.** The mouse hook sees every mouse event, as any low-level mouse hook does. It acts only on moves into the top few pixels over zoned windows, and, with Maximize to zone on, on left clicks on a zoned window's maximize button, and, with Extend Start to the corner on, on moves and left clicks in the empty part of the taskbar left of Start, and, with Extend the clock to the corner on, on moves past the clock into the bottom right corner. Nothing leaves the computer: edge-bleed makes no network connections.
- **Keyboard.** Never seen, unless **Fix MX Keys after sleep** or **Fix MX Master after sleep** is on. Then edge-bleed reads the Unifying receiver's control messages, which report only the keys Options+ has taken over, and for a few seconds after each wake a keyboard hook looks for F-keys and play/pause sent by other software. The log gets a count of presses, not which keys.
- **Log.** `%TEMP%\edge-bleed.log`, rewritten each time edge-bleed starts. It records process names, window handles, and measurements, and whether Start opened after each click in its corner. With `-v` it also records where maximize-button clicks landed, and with `-diag` where resize cursors showed.
- **Settings.** **Start at sign-in** adds or removes `edge-bleed` under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`. **Extend Start to the corner**, **Extend the clock to the corner**, **Fix screensaver**, the two MX fixes, and **Dark title bar for Plex** save their choices under `HKCU\Software\edge-bleed`. When Fix screensaver acts, it rewrites the screensaver timeout to its current value. **Block media keys in Plex** adds or deletes one file in Plex's settings folder.
- **Other windows.** edge-bleed asks windows what is under points (`WM_NCHITTEST`) and reads their positions and the FancyZones property. Only two options change other windows: Maximize to zone, their maximized style and size, and Dark title bar for Plex, the colour of Plex's title bar.

## Flags

| Flag | Default | Meaning |
|---|---|---|
| `-apps` | every zoned window | Process names to act on, comma-separated |
| `-max` | 48 | Deepest stop below the edge, in pixels at 100% scaling |
| `-delay` | 150ms | Wait after a window moves before measuring it |
| `-zonemax` | off | Start with Maximize to zone on |
| `-dry` | off | Report where it would stop the pointer, and leave the pointer alone |
| `-v` | off | Log why each window is skipped and every maximize-button click the hook decides on |
| `-diag` | off | Log any resize cursor that shows near the top of a screen, with the window under it, its stop, and what the hook last decided |
| `-any` | off | Also act on windows FancyZones has not zoned (testing) |
| `-for` | 0 | Exit after this long (testing) |

## Build from source

```powershell
go build -ldflags "-H=windowsgui" -o edge-bleed.exe .
```

Without `-ldflags "-H=windowsgui"` it runs with a console window and logs there; stop it with Ctrl+C.

The app icon comes from `rsrc_windows_amd64.syso`, a compiled Windows resource that Go links into every Windows amd64 build by itself. If you change the icon, run `winres/make.sh` to rebuild it (it needs ImageMagick, Python 3, and GNU `windres` from MinGW or TDM-GCC), and commit the result.

## Tests

`go test ./...` runs the tests that need no windows. The rest are live tests, skipped unless `EB_LIVE=1` is set: they show small topmost test windows at the top left of the main monitor and check where the pointer is held, for tabs in the title bar, a normal title bar, stacked windows, and side-by-side windows. Two more need an MX Keys or MX Master 3, or send F24, and leave everything as it was. Two of the window tests move the real pointer, one with a push that overshoots the screen and one with a click on a test window's maximize button, and then put it back. Do not use the mouse while they run.

```powershell
$env:EB_LIVE = "1"; go test ./...
```

## Repository layout

- `main.go`: window events, measuring, and stops.
- `pointer.go`: the mouse hook.
- `zonemax.go`: Maximize to zone.
- `startcorner.go`: Extend Start to the corner.
- `clockcorner.go`: Extend the clock to the corner.
- `highlight.go`: the highlight on the Start button, and the timer both of those use.
- `screensaver.go`: Fix screensaver.
- `mxkeys.go`: Fix MX Keys after sleep and Fix MX Master after sleep.
- `darktitle.go`: Dark title bar for Plex.
- `plexkeys.go`: Block media keys in Plex.
- `tray.go`: the tray icon, menu, and Start at sign-in.
- `theme.go`: light and dark mode for the tray icon and menu. Windows has no documented way to give a program's menus the dark look, so it uses the two undocumented `uxtheme.dll` functions that Windows' own apps use, and leaves menus light where they are missing.
- `diag.go`: the `-diag` log.
- `winres/`: the app icon: its two SVG sources (with the pointer for large sizes, without for 32 px and smaller), the packed `.ico`, and `make.sh` to rebuild it and `rsrc_windows_amd64.syso`.
- `docs/`: the demo GIF, recorded with a fresh Firefox profile and a test copy of edge-bleed.
- `experiments/`: PowerShell scripts and [FINDINGS.md](experiments/FINDINGS.md) from the experiments behind Maximize to zone. The scripts open throwaway windows and some move the pointer.
- `upstream/`: a draft patch that builds the pointer stop into FancyZones itself, against PowerToys commit 10a727d. It has never been compiled.

## Licence

[MIT](LICENSE).

edge-bleed is not affiliated with or endorsed by Microsoft. PowerToys and FancyZones are Microsoft products.
