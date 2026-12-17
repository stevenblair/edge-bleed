param([string[]]$Kinds = @('classic', 'notepad', 'firefox'))
. "$PSScriptRoot\exp.ps1"
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class R {
  [DllImport("gdi32.dll")] public static extern IntPtr CreateRectRgn(int l, int t, int r, int b);
  [DllImport("user32.dll", SetLastError=true)] public static extern int SetWindowRgn(IntPtr h, IntPtr rgn, bool redraw);
  [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(POINT p);
  [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr h, uint f);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  public static IntPtr At(int x, int y) { POINT p; p.X = x; p.Y = y; return GetAncestor(WindowFromPoint(p), 2); }
}
"@
# Follow-up maximise-to-zone experiments: zone-maximize by style bit plus
# overhang (B2), then minimize and restore, then clip the overhang with a
# window region set from this process.
$Z = @{ L = 400; T = 0; R = 1400; B = 700 }
$ov = 8   # measured overhang at 96 dpi
function Rows($h, $x, $y0, $y1) { $s = ""; for ($y = $y0; $y -le $y1; $y++) { $s += "$([X]::Hit($h, $x, $y)) " }; $s }
function Cols($h, $x0, $x1, $y) { $s = ""; for ($x = $x0; $x -le $x1; $x++) { $s += "$([X]::Hit($h, $x, $y)) " }; $s }
function Report($h, $label) {
  Start-Sleep -Milliseconds 700
  "  [$label] rect $([X]::Rect($h)) frame $([X]::Frame($h)) zoomed $([X]::IsZoomed($h)) showCmd $([X]::ShowCmd($h)) normal $([X]::Normal($h))"
  "     top, x=600, rows 0..12:          $(Rows $h 600 0 12)"
  "     left edge, y=350, x 392..404:     $(Cols $h 392 404 350)"
  "     bottom edge, x=600, y 692..704:   $(Rows $h 600 692 704)"
}
function ZoneMax($h) {
  $style = [X]::GetWindowLongW($h, -16)
  [X]::SetWindowLongW($h, -16, $style -bor 0x01000000) | Out-Null
  [X]::SetWindowPos($h, [IntPtr]::Zero, $Z.L - $ov, $Z.T - $ov, ($Z.R - $Z.L) + 2 * $ov, ($Z.B - $Z.T) + 2 * $ov, 0x34) | Out-Null  # FRAMECHANGED | NOZORDER | NOACTIVATE
}
function WhoAt($x, $y) { $w = [R]::At($x, $y); "$('0x{0:x}' -f [long]$w) $([X]::Cls($w))" }

foreach ($kind in $Kinds) {
  "=== $kind"
  try { $h = New-TestWindow $kind } catch { "  could not open: $_"; continue }
  "  handle 0x$('{0:x}' -f [long]$h)"
  Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
  Set-Front $h
  Report $h 'in the zone, restored'
  ZoneMax $h
  Report $h 'zone-maximized (style bit plus overhang)'

  [X]::ShowWindow($h, 6) | Out-Null   # SW_MINIMIZE
  Start-Sleep -Milliseconds 600
  [X]::ShowWindow($h, 9) | Out-Null   # SW_RESTORE, as clicking it on the taskbar does
  Report $h 'after minimize, then restore from the taskbar'

  Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
  ZoneMax $h
  Set-Front $h
  Start-Sleep -Milliseconds 500
  "  who gets clicks: overhang (395,350) -> $(WhoAt 395 350); inside (600,350) -> $(WhoAt 600 350); below the zone (600,704) -> $(WhoAt 600 704)"
  $r = [X]::Rect($h)
  $rgn = [R]::CreateRectRgn($ov, $ov, ($r.R - $r.L) - $ov, ($r.B - $r.T) - $ov)
  $ok = [R]::SetWindowRgn($h, $rgn, $true)
  $err = [Runtime.InteropServices.Marshal]::GetLastWin32Error()
  "  SetWindowRgn from this process -> $ok (error $err)"
  Start-Sleep -Milliseconds 500
  "  who gets clicks: overhang (395,350) -> $(WhoAt 395 350); inside (600,350) -> $(WhoAt 600 350); below the zone (600,704) -> $(WhoAt 600 704)"
  Report $h 'zone-maximized, clipped'
  Clear-Front $h
  Close-TestWindow $h
  Start-Sleep -Milliseconds 800
}
