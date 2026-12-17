param([string]$EdgeBleed, [string[]]$Kinds = @('classic', 'notepad', 'firefox'))
. "$PSScriptRoot\exp.ps1"
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class E {
  [DllImport("user32.dll")] public static extern IntPtr WindowFromPoint(POINT p);
  [DllImport("user32.dll")] public static extern IntPtr GetAncestor(IntPtr h, uint f);
  [DllImport("user32.dll")] public static extern bool GetCursorPos(out POINT p);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern int GetSystemMetrics(int i);
  [DllImport("user32.dll")] public static extern uint SendInput(uint n, INPUT[] i, int size);
  [DllImport("user32.dll")] public static extern int GetWindowRgn(IntPtr h, IntPtr rgn);
  [DllImport("gdi32.dll")] public static extern IntPtr CreateRectRgn(int l, int t, int r, int b);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct MOUSEINPUT { public int dx, dy; public uint data, flags, time; public IntPtr extra; }
  [StructLayout(LayoutKind.Sequential)] public struct INPUT { public uint type; public MOUSEINPUT mi; }
  public static IntPtr At(int x, int y) { POINT p; p.X = x; p.Y = y; return GetAncestor(WindowFromPoint(p), 2); }
  public static void Click(int x, int y) {
    int vx = GetSystemMetrics(76), vy = GetSystemMetrics(77), vw = GetSystemMetrics(78), vh = GetSystemMetrics(79);
    var i = new INPUT[1];
    i[0].mi.dx = (int)((x - vx) * 65535L / (vw - 1)); i[0].mi.dy = (int)((y - vy) * 65535L / (vh - 1));
    foreach (uint f in new uint[] { 0x0001, 0x0002, 0x0004 }) {   // move, press, release
      i[0].mi.flags = f | 0x8000 | 0x4000;
      SendInput(1, i, Marshal.SizeOf(typeof(INPUT)));
      System.Threading.Thread.Sleep(60);
    }
  }
  public static bool HasRegion(IntPtr h) { var r = CreateRectRgn(0, 0, 0, 0); return GetWindowRgn(h, r) > 1; }
}
"@
# End to end: a test copy of edge-bleed runs with -any, and the real maximize
# and restore buttons of throwaway windows are clicked.
$Z = @{ L = 400; T = 0; R = 1400; B = 700 }
$log = "$Scratch\e2e-log.txt"
$eb = Start-Process $EdgeBleed -ArgumentList '-any', '-apps', 'firefox.exe,classicwin.exe,notepad.exe', '-for', '120s', '-v' -NoNewWindow -PassThru
$log = "$env:TEMP\edge-bleed.log"   # with no console of its own, edge-bleed logs here
$saved = New-Object E+POINT; [E]::GetCursorPos([ref]$saved) | Out-Null
function MaxButton($h) {
  $f = [X]::Frame($h)
  for ($y = $f.T + 4; $y -lt $f.T + 40; $y += 2) {
    $xs = @(); for ($x = $f.R - 200; $x -lt $f.R; $x++) { if ([X]::Hit($h, $x, $y) -eq 9) { $xs += $x } }
    if ($xs.Count -gt 0) { return @{ X = [int](($xs[0] + $xs[-1]) / 2); Y = $y + 6 } }
  }
  return $null
}
function Report($h, $bd, $label) {
  Start-Sleep -Milliseconds 900
  $who = [E]::At(396, 350); $w = if ($who -eq $h) { 'test window' } elseif ($who -eq $bd) { 'neighbour' } else { [X]::Cls($who) }
  "  [$label] zoomed $([X]::IsZoomed($h)) rect $([X]::Rect($h)) frame $([X]::Frame($h)) region $([E]::HasRegion($h)); click at (396,350) goes to: $w; top row hit at x=1000: $([X]::Hit($h, 1000, 0))"
}
try {
  foreach ($kind in $Kinds) {
    "=== $kind"
    $bdf = New-Backdrop 300 0 1200 900; $bd = $bdf.Handle
    $h = New-TestWindow $kind
    Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
    Set-Front $h
    Start-Sleep -Milliseconds 1500   # let edge-bleed measure it
    Report $h $bd 'in the zone'
    $b = MaxButton $h
    if (-not $b) { "  no maximize button found by probing"; Close-TestWindow $h; $bdf.Close(); continue }
    "  maximize button at ($($b.X),$($b.Y))"
    [E]::Click($b.X, $b.Y); Report $h $bd 'after clicking maximize'
    $r = MaxButton $h
    if ($r) { [E]::Click($r.X, $r.Y); Report $h $bd 'after clicking restore' } else { "  no restore button found by probing" }
    Start-Sleep -Milliseconds 1200   # let edge-bleed measure it again
    $b = MaxButton $h
    [E]::Click($b.X, $b.Y); Report $h $bd 'maximize again'
    [X]::ShowWindow($h, 6) | Out-Null; Start-Sleep -Milliseconds 600
    [X]::ShowWindow($h, 9) | Out-Null; Report $h $bd 'after minimize and restore'
    Clear-Front $h
    Close-TestWindow $h
    $bdf.Close()
    Start-Sleep -Milliseconds 800
  }
} finally {
  [E]::SetCursorPos($saved.X, $saved.Y) | Out-Null
  Stop-Process -Id $eb.Id -ErrorAction SilentlyContinue
  Start-Sleep -Milliseconds 500
  "--- edge-bleed log (zone and button lines)"
  Get-Content $log | Select-String 'zone|maximize button|restored|put back|started|hook:|dropped' | Select-Object -Last 60 | ForEach-Object { $_.Line }
}
