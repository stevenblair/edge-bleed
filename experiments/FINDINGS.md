# Zone experiments: maximized look and maximise to zone

Run on 17 December 2026, Windows 11, one 5120×1440 monitor at 96 dpi, from a separate process as edge-bleed would. The first runs were made with the screen locked and measured window state, placement, rectangles, and what each app answers to `WM_NCHITTEST`. The second runs, with the screen unlocked, added screen captures against a grey backdrop, click routing, and title-bar drags.

Three kinds of test window, each placed in a zone from x 400 to 1400 and from the top of the screen down to 700:

- **Firefox**, which draws its own frame and tabs in the title bar
- **Notepad**, with a WinUI title bar and tabs
- **Classic**, a plain Win32 window whose title bar Windows draws (`classicwin`)

## Summary

- **Square corners and no border** can be set on any zoned window from outside, and look right. **The shadow cannot be removed** that way: the only setting that removes it also brings back an old-style light frame.
- **Zone-maximizing works and solves the original problem natively**: set the maximized style bit on the window in its zone and size it to the zone plus the usual 8px overhang. All three apps switch to their maximized layout, the top resize border is gone, and a classic window looks exactly like a maximized one.
- **But Firefox and Notepad paint an 8px dark strip into the overhang**, over the neighbouring zone on the left, right, and bottom, and nothing from outside hides it. A window region stops the overhang taking clicks, but not the strip.
- **Windows sends a zone-maximized window back to the full monitor** after minimize and restore. A program outside the app can only correct this afterwards, with a jump.

## 1. Making a zoned window look maximized

A maximized window has square corners, no 1px border, and no shadow. Desktop Window Manager (DWM) attributes set from another process:

| Attribute | Accepted | Visible effect, in all three apps |
|---|---|---|
| Square corners (`DWMWA_WINDOW_CORNER_PREFERENCE` = do not round) | Yes, and stays set through resize, maximize, and restore | Corners go square |
| No border colour (`DWMWA_BORDER_COLOR` = none) | Yes | The 1px light border goes; the edge pixel takes the window's own colour |
| No frame rendering (`DWMWA_NCRENDERING_POLICY` = disabled) | Yes | The shadow goes, but an old-style light-blue frame appears inside the edge, so this is unusable |

There is no other DWM setting for another app's shadow. A zoned, restored window can lose its corners and border, but keeps its shadow over the neighbouring zones.

FancyZones already sets square corners this way when its "disable round corners" setting is on.

Captures: `border-firefox.png`, `border-notepad.png`, `border-classic.png`, each showing the top-left corner before and after each step (made by `exp-border.ps1` and `compose.ps1`).

## 2. Maximise to the present zone

### What was tried

- **A, maximize then resize.** Maximize normally, then size the still-maximized window to the zone.
- **B, style bit.** Leave the window in its zone and set the maximized style bit (`WS_MAXIMIZE`) directly, then resize it.

Each was tried sized exactly to the zone (A1, B1) and sized to the zone plus the overhang a real maximize uses (A2, B2). A real maximize hangs 8px past the work area on every side at 96 dpi.

### Results

| | Firefox | Notepad | Classic |
|---|---|---|---|
| Windows reports it maximized (`IsZoomed`, placement `showCmd` 3) | Yes in A and B | Yes | Yes |
| Exactly the zone (A1, B1) | Content inset 8px all round, an empty margin | Content inset about 6px | Content inset 8px |
| Zone plus overhang (A2, B2): visible frame | Exactly the zone | 2px wider and taller than the zone | Exactly the zone |
| A2, B2: top rows | Tabs, no resize border | Tabs, no resize border | Title bar, no resize border |
| A2, B2: sides and bottom | No resize borders anywhere | Resize borders, about 12px including the overhang | Resize borders in the 8px overhang |
| A2, B2: how it looks | Tabs to the top edge, no border or shadow; an 8px dark strip (#202020) in the overhang, left and bottom | Same dark strip | Exactly like a maximized window: no border, no shadow, the overhang shows the neighbour |
| Restore (`SC_RESTORE`, the restore button) | Back to the zone | Back to the zone | Back to the zone |
| Maximize button after that (`SC_MAXIMIZE`) | Full monitor | Full monitor | Full monitor |
| Minimize, then restore from the taskbar | Full monitor | Full monitor | Full monitor |
| Drag the title bar | Restores to its zone size and follows the pointer | Same | Same |

A and B end in the same state, but A shows the window at full-monitor size first, which is the kind of jump you have already rejected. B never leaves the zone.

The top of a zone-maximized window has no resize border in any of the three apps, so for windows in this state the top edge reaches the tabs with no pointer stop.

Captures: `vis-firefox.png`, `vis-notepad.png`, `vis-classic.png`, each showing the top-left, left, and bottom-left of the window restored, zone-maximized, and zone-maximized with a clipping region (made by `exp-visual.ps1`).

## 3. Complications

1. **The overhang over the neighbours.** The zone-maximized window covers 8px of the zones on its left, right, and below.
   - **Clicks.** Without a region, those 8px take the neighbour's clicks: Firefox treats them as its own content, and Notepad and classic windows as resize borders. A window region clipping the overhang, set from another process, sends those clicks back to the neighbour in all three apps.
   - **Looks.** Classic windows draw nothing there. Firefox and Notepad paint an 8px dark strip there, and the region does not hide it: a region set from another process changes where clicks go, but not what is drawn.
   - **Using the overhang only on screen edges.** A zone that touches a screen edge can overhang that edge. That works for the top, where the overhang is off the screen, but the inner sides would then show the 6 to 8px inset margin from row 2 inside the window instead.
2. **Windows re-maximizes to the full monitor.** Minimize then restore sends all three back to full-monitor size, because Windows recomputes the maximized rectangle from the app's answer to `WM_GETMINMAXINFO`, not from where the window was. The same is expected, though not tested, when the work area changes: the taskbar changing size, auto-hide toggled, display or DPI changes. From outside, the only answer is to catch the move and put the window back, which shows as a jump.
3. **Side and bottom resize borders remain in Notepad and classic windows,** so the resize cursor shows there. Dragging them most likely does nothing, as a maximized window cannot be resized by its border; not tested. Firefox has none.
4. **FancyZones sees a maximized window.** FancyZones decides "maximized" from the placement record, which zone-maximizing sets to maximized. It skips zoning for a dragged window that is maximized, and restores maximized windows before placing them on layout changes, so after a layout change the window would need zone-maximizing again.
5. **Apps remember being maximized.** Firefox, Chrome, and many others save "maximized" with their session and reopen maximized on the full monitor.
6. **The maximize button goes to the full monitor.** From the zone, `SC_MAXIMIZE` uses the app's own maximized size. All three apps report their maximize button to hit tests (`HTMAXBUTTON`), as a clear rectangle near the top right: about 33px wide in classic windows and 46px in Notepad and Firefox. So edge-bleed's mouse hook can swallow a click there and zone-maximize the window itself, with no jump. The button would lose its pressed look. Double-clicking the title bar, Win+Up, and the window menu (Alt+Space) do not go through the button, so those can only be corrected afterwards, with a jump. Windows 11's Snap Layouts flyout still opens when the pointer rests on the button.
7. **Dragging works.** Dragging a zone-maximized window's title bar restores it to its zone size and moves it with the pointer, in all three apps. With FancyZones running, it can then be dropped into a zone as usual (not tested with FancyZones' own drag).
8. **Elevated windows.** A medium-integrity process cannot change the style, position, or region of an elevated window, so those stay as they are.

## 4. What would fix this properly

Complications 1, 2, and 6 all come from the app being told it is maximized while Windows and the app both assume a maximized window fills the monitor. The proper fix is inside each app: answer `WM_GETMINMAXINFO` with the zone rectangle. Then every route lands in the zone with no jump (the button, double-click, Win+Up, minimize and restore, and work-area changes), and the app sizes its own frame for that rectangle.

That needs code inside the app's process: a global hook DLL (`WH_CALLWNDPROCRET`), or a mod platform such as Windhawk. Each needs native 32-bit and 64-bit builds, injects into every app, cannot reach elevated apps, and may trip game anti-cheat. It is a much bigger step than edge-bleed's current design, which never enters another process. It would not by itself remove the dark strip in Firefox and Notepad, since that comes from how those apps paint a maximized frame.

## 5. Not yet tested

- Work-area changes (taskbar resize or auto-hide, display or DPI changes) on a zone-maximized window.
- Dragging the side or bottom resize borders that Notepad and classic windows keep when zone-maximized.
- A zone-maximized window dragged with FancyZones' own zone drag.
- Chromium-based browsers and Electron apps (Chrome, Edge, Claude).

## 6. Prototype in edge-bleed

edge-bleed zone-maximizes on a click of the maximize button of a zoned window, by approach B (see the README). The first version used the overhang on every side, clipped by a window region. Tried with a test copy of edge-bleed and real windows, clicking the real buttons:

- Firefox: maximize zone-maximized it, restore returned it to its zone, maximize again zone-maximized it, and after minimize and restore it was put back into its zone.
- Classic and Notepad: maximize zone-maximized them and restore returned them to their zones.
- Some later steps for classic and Notepad were disturbed by other mouse use during the run, so they were not confirmed this way. The same steps pass in `pointer_test.go` with a synthetic window.

In real use the dark strip showed as a grey bar over the neighbouring window. Two more checks, by capture only (`exp-overhang.ps1`, `exp-stripcolour.ps1`):

- Overhanging only the top (off the screen) and fitting the zone exactly on the other sides moves the strip inside the window's own zone: 8px in Firefox, 6px in Notepad. The neighbour shows untouched up to the zone edge, and the tabs stay at the top edge.
- Setting the caption or border colour does not change the strip, so the app paints it itself.

edge-bleed now overhangs only the sides on a screen edge with no other monitor beyond, and uses no region. In real use the bar still shows, inside Firefox's own zone, so maximize to zone starts off and is turned on from the tray menu or with `-zonemax`.

## Scripts

`exp.ps1` holds the shared helpers. `exp-border.ps1` and `compose.ps1` capture corners, `exp-corner.ps1` checks the DWM settings stick, `exp-max.ps1` and `exp-max2.ps1` measure zone-maximizing, `exp-visual.ps1` captures it and tests clicks and dragging, `exp-drag.ps1` drags with real mouse moves, `exp-buttons.ps1` finds the caption buttons, `exp-flyout.ps1` lists the windows stacked at a maximize button while the pointer rests on it, and `exp-zonemax-e2e.ps1` clicks real maximize and restore buttons with a test copy of edge-bleed running. Build the classic window first with `go build -ldflags "-H=windowsgui" -o classicwin.exe .` in `classicwin`.

Before running them:

- They open throwaway Firefox, Notepad, and classic windows, and close them when done. Firefox and Notepad must be installed.
- They place test windows in a zone from x 400 to 1400 and y 0 to 700 on the primary monitor, so it needs to be at least 1500 by 900 pixels with the taskbar not at the top.
- `exp-visual.ps1`, `exp-drag.ps1`, and `exp-zonemax-e2e.ps1` move and click the real pointer, and put it back. Do not use the mouse while they run.
- The capture scripts read the screen, which Windows refuses while the session is locked.
