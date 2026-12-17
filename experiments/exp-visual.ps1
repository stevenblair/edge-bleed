param([string[]]$Kinds = @('classic', 'notepad', 'firefox'), [switch]$NoDrag)
. "$PSScriptRoot\exp.ps1"
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class V {
  [DllImport("gdi32.dll")] public static extern IntPtr CreateRectRgn(int l, int t, int r, int b);
  [DllImport("user32.dll")] public static extern int SetWindowRgn(IntPtr h, IntPtr rgn, bool redraw);
  [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(POINT p);
  [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr h, uint f);
  [DllImport("user32.dll")] public static extern bool GetCursorPos(out POINT p);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern uint SendInput(uint n, INPUT[] i, int size);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct MOUSEINPUT { public int dx, dy; public uint data, flags, time; public IntPtr extra; }
  [StructLayout(LayoutKind.Sequential)] public struct INPUT { public uint type; public MOUSEINPUT mi; }
  public static IntPtr At(int x, int y) { POINT p; p.X = x; p.Y = y; return GetAncestor(WindowFromPoint(p), 2); }
  public static void Button(bool down) {
    var i = new INPUT[1]; i[0].mi.flags = down ? 0x0002u : 0x0004u;
    SendInput(1, i, Marshal.SizeOf(typeof(INPUT)));
  }
}
"@
# Visual checks of a zone-maximized window: its top, left and bottom edges
# when restored in the zone, zone-maximized with the 8px overhang, and with
# the overhang clipped off by a window region. A grey backdrop stands in for
# the neighbouring zones. Then where clicks in the overhang land, and what a
# title-bar drag does.
$Z = @{ L = 400; T = 0; R = 1400; B = 700 }
$ov = 8
function ZoneMax($h) {
  $style = [X]::GetWindowLongW($h, -16)
  [X]::SetWindowLongW($h, -16, $style -bor 0x01000000) | Out-Null
  [X]::SetWindowPos($h, [IntPtr]::Zero, $Z.L - $ov, $Z.T - $ov, ($Z.R - $Z.L) + 2 * $ov, ($Z.B - $Z.T) + 2 * $ov, 0x34) | Out-Null
  Start-Sleep -Milliseconds 700
}
function Clip($h) {
  $r = [X]::Rect($h)
  [V]::SetWindowRgn($h, [V]::CreateRectRgn($ov, $ov, ($r.R - $r.L) - $ov, ($r.B - $r.T) - $ov), $true) | Out-Null
  Start-Sleep -Milliseconds 700
}
function WhoAt($x, $y, $h, $bd) {
  $w = [V]::At($x, $y)
  if ($w -eq $h) { 'test window' } elseif ($w -eq $bd) { 'neighbour' } else { "other ($([X]::Cls($w)))" }
}
function Shoot($kind, $state) {
  $regions = @(
    @{ n = 'top-left'; x = 384; y = 0 },
    @{ n = 'left'; x = 384; y = 334 },
    @{ n = 'bottom-left'; x = 384; y = 684 }
  )
  foreach ($r in $regions) { [X]::Capture($r.x, $r.y, 32, 32, 8, "$Scratch\vis-$kind-$state-$($r.n).png") }
  "     pixels across the left edge at y=350, x 390..409: $([X]::Pixels(390, 350, 20, $false))"
  "     pixels across the bottom at x=600, y 690..709:    $([X]::Pixels(600, 690, 20, $true))"
}
function Compose($kind, $states) {
  $tiles = @()
  foreach ($s in $states) { foreach ($n in 'top-left', 'left', 'bottom-left') { $tiles += @{ s = $s; n = $n; p = "$Scratch\vis-$kind-$s-$n.png" } } }
  [int]$cols = 3; [int]$tw = 256; [int]$th = 256
  [int]$w = $cols * ($tw + 10); [int]$hgt = $states.Count * ($th + 30)
  $out = New-Object System.Drawing.Bitmap -ArgumentList $w, $hgt
  $g = [System.Drawing.Graphics]::FromImage($out); $g.Clear([System.Drawing.Color]::Black)
  $font = New-Object System.Drawing.Font('Segoe UI', 11)
  for ($i = 0; $i -lt $tiles.Count; $i++) {
    $c = $i % $cols; $row = [math]::Floor($i / $cols)
    $img = [System.Drawing.Image]::FromFile($tiles[$i].p)
    $x = $c * ($tw + 10); $y = $row * ($th + 30)
    $g.DrawImage($img, $x, $y + 26, $tw, $th)
    $g.DrawString("$($tiles[$i].s) $($tiles[$i].n)", $font, [System.Drawing.Brushes]::White, $x + 2, $y + 4)
    $img.Dispose()
  }
  $out.Save("$Scratch\vis-$kind.png"); $g.Dispose(); $out.Dispose()
}

foreach ($kind in $Kinds) {
  "=== $kind"
  $bd = New-Backdrop 300 0 1200 900
  $bdh = $bd.Handle
  try { $h = New-TestWindow $kind } catch { "  could not open: $_"; $bd.Close(); continue }
  Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
  Set-Front $h
  "  [restored] rect $([X]::Rect($h)) frame $([X]::Frame($h))"
  "     clicks: overhang (396,350) -> $(WhoAt 396 350 $h $bdh), below (600,704) -> $(WhoAt 600 704 $h $bdh), inside (600,350) -> $(WhoAt 600 350 $h $bdh)"
  Shoot $kind '1-restored'
  ZoneMax $h
  "  [zone-maximized] rect $([X]::Rect($h)) frame $([X]::Frame($h)) zoomed $([X]::IsZoomed($h))"
  "     clicks: overhang (396,350) -> $(WhoAt 396 350 $h $bdh), below (600,704) -> $(WhoAt 600 704 $h $bdh), inside (600,350) -> $(WhoAt 600 350 $h $bdh)"
  Shoot $kind '2-zonemax'
  Clip $h
  "  [zone-maximized, clipped] rect $([X]::Rect($h)) frame $([X]::Frame($h)) zoomed $([X]::IsZoomed($h))"
  "     clicks: overhang (396,350) -> $(WhoAt 396 350 $h $bdh), below (600,704) -> $(WhoAt 600 704 $h $bdh), inside (600,350) -> $(WhoAt 600 350 $h $bdh)"
  Shoot $kind '3-clipped'
  Compose $kind @('1-restored', '2-zonemax', '3-clipped')

  if (-not $NoDrag) {
    # Drag by an empty part of the title bar, right of any tabs.
    $saved = New-Object V+POINT; [V]::GetCursorPos([ref]$saved) | Out-Null
    [V]::SetCursorPos(1250, 12) | Out-Null; Start-Sleep -Milliseconds 200
    "  hit test where the drag starts (1250,12): $([X]::Hit($h, 1250, 12)) (2 = title bar)"
    [V]::Button($true); Start-Sleep -Milliseconds 150
    for ($y = 14; $y -le 120; $y += 6) { [V]::SetCursorPos(1250, $y) | Out-Null; Start-Sleep -Milliseconds 25 }
    Start-Sleep -Milliseconds 200
    [V]::Button($false); Start-Sleep -Milliseconds 800
    [V]::SetCursorPos($saved.X, $saved.Y) | Out-Null
    "  [after a title-bar drag of 108px] rect $([X]::Rect($h)) frame $([X]::Frame($h)) zoomed $([X]::IsZoomed($h)) showCmd $([X]::ShowCmd($h)) normal $([X]::Normal($h))"
  }
  Clear-Front $h
  Close-TestWindow $h
  $bd.Close()
  Start-Sleep -Milliseconds 800
}
