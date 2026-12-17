param([string]$Kind = 'classic')
. "$PSScriptRoot\exp.ps1"
Add-Type @"
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
public static class F {
  [DllImport("user32.dll")] public static extern IntPtr GetTopWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h, uint c);
  [DllImport("user32.dll")] public static extern bool GetCursorPos(out POINT p);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern int GetWindowLongW(IntPtr h, int i);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetClassNameW(IntPtr h, System.Text.StringBuilder s, int n);
  [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr h, int a, out int v, int s);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; public override string ToString() { return L+","+T+","+R+","+B; } }
  static string Cls(IntPtr h) { var s = new System.Text.StringBuilder(256); GetClassNameW(h, s, 256); return s.ToString(); }
  public static List<string> Stack(int x, int y) {
    var o = new List<string>();
    int n = 0;
    for (IntPtr h = GetTopWindow(IntPtr.Zero); h != IntPtr.Zero && n < 2000; h = GetWindow(h, 2), n++) {
      if (!IsWindowVisible(h) || IsIconic(h)) continue;
      RECT r; GetWindowRect(h, out r);
      if (x < r.L || x >= r.R || y < r.T || y >= r.B) continue;
      int cloaked; DwmGetWindowAttribute(h, 14, out cloaked, 4);
      int ex = GetWindowLongW(h, -20);
      o.Add(String.Format("  0x{0:x} {1} rect {2} cloaked {3} exstyle 0x{4:x} transparent {5}", (long)h, Cls(h), r, cloaked, ex, (ex & 0x20) != 0));
      if (o.Count >= 6) break;
    }
    return o;
  }
}
"@
# What is stacked at a maximize button while the pointer rests on it, when
# Windows 11 shows its Snap Layouts flyout.
$h = New-TestWindow $Kind
Set-ZoneRect $h 400 0 1000 700
Set-Front $h
$f = [X]::Frame($h)
$bx = 0; $by = 0
for ($y = $f.T + 4; $y -lt $f.T + 40 -and $bx -eq 0; $y += 2) { for ($x = $f.R - 200; $x -lt $f.R; $x++) { if ([X]::Hit($h, $x, $y) -eq 9) { $bx = $x + 15; $by = $y + 6; break } } }
"maximize button near ($bx,$by); test window 0x$('{0:x}' -f [long]$h)"
$saved = New-Object F+POINT; [F]::GetCursorPos([ref]$saved) | Out-Null
"pointer just arrived:"
[F]::SetCursorPos($bx, $by) | Out-Null; Start-Sleep -Milliseconds 50
[F]::Stack($bx, $by)
"after resting 2 seconds:"
Start-Sleep -Seconds 2
[F]::Stack($bx, $by)
[F]::SetCursorPos($saved.X, $saved.Y) | Out-Null
Clear-Front $h
Close-TestWindow $h
