# Shared helpers for the zone experiments: test windows, DWM attributes,
# hit tests, placement, and screen captures.
Add-Type -AssemblyName System.Drawing
Add-Type -AssemblyName System.Windows.Forms
Add-Type -ReferencedAssemblies System.Drawing, System.Windows.Forms @"
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Drawing.Imaging;
using System.Runtime.InteropServices;
using System.Text;
public static class X {
  public delegate bool EnumProc(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc p, IntPtr l);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsZoomed(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetClassNameW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetWindowTextW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint f);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int c);
  [DllImport("user32.dll")] public static extern int GetWindowLongW(IntPtr h, int i);
  [DllImport("user32.dll")] public static extern int SetWindowLongW(IntPtr h, int i, int v);
  [DllImport("user32.dll")] public static extern bool PostMessageW(IntPtr h, uint m, IntPtr w, IntPtr l);
  [DllImport("user32.dll")] public static extern IntPtr SendMessageTimeoutW(IntPtr h, uint m, IntPtr w, IntPtr l, uint f, uint t, out IntPtr r);
  [DllImport("user32.dll")] public static extern IntPtr SetThreadDpiAwarenessContext(IntPtr c);
  [DllImport("user32.dll")] public static extern bool GetWindowPlacement(IntPtr h, ref WINDOWPLACEMENT p);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("dwmapi.dll")] public static extern int DwmSetWindowAttribute(IntPtr h, int a, ref int v, int s);
  [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr h, int a, out int v, int s);
  [DllImport("dwmapi.dll")] public static extern int DwmGetWindowAttribute(IntPtr h, int a, out RECT v, int s);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; public override string ToString() { return L+","+T+","+R+","+B; } }
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct WINDOWPLACEMENT { public int length, flags, showCmd; public POINT ptMin, ptMax; public RECT rcNormal; }

  public static string Cls(IntPtr h) { var s = new StringBuilder(256); GetClassNameW(h, s, 256); return s.ToString(); }
  public static string Title(IntPtr h) { var s = new StringBuilder(256); GetWindowTextW(h, s, 256); return s.ToString(); }
  public static List<IntPtr> Visible() {
    var list = new List<IntPtr>();
    EnumWindows((h, l) => { if (IsWindowVisible(h)) list.Add(h); return true; }, IntPtr.Zero);
    return list;
  }
  public static RECT Rect(IntPtr h) { RECT r; GetWindowRect(h, out r); return r; }
  public static RECT Frame(IntPtr h) { RECT r; DwmGetWindowAttribute(h, 9, out r, 16); return r; }
  public static long Hit(IntPtr h, int x, int y) {
    IntPtr r; SendMessageTimeoutW(h, 0x84, IntPtr.Zero, (IntPtr)(((y & 0xffff) << 16) | (x & 0xffff)), 2, 300, out r); return (long)r;
  }
  public static int ShowCmd(IntPtr h) { var p = new WINDOWPLACEMENT(); p.length = Marshal.SizeOf(p); GetWindowPlacement(h, ref p); return p.showCmd; }
  public static string Normal(IntPtr h) { var p = new WINDOWPLACEMENT(); p.length = Marshal.SizeOf(p); GetWindowPlacement(h, ref p); return p.rcNormal.ToString(); }
  public static int SetAttr(IntPtr h, int a, int v) { return DwmSetWindowAttribute(h, a, ref v, 4); }
  public static string GetAttr(IntPtr h, int a) { int v; int hr = DwmGetWindowAttribute(h, a, out v, 4); return hr == 0 ? ("0x" + v.ToString("x")) : ("hr 0x" + hr.ToString("x")); }

  // Capture a screen rectangle and save it scaled up, so single pixels are visible.
  public static void Capture(int x, int y, int w, int h, int scale, string path) {
    using (var bmp = new Bitmap(w, h, PixelFormat.Format32bppArgb)) {
      using (var g = Graphics.FromImage(bmp)) g.CopyFromScreen(x, y, 0, 0, new Size(w, h));
      using (var big = new Bitmap(w * scale, h * scale)) {
        using (var g = Graphics.FromImage(big)) {
          g.InterpolationMode = InterpolationMode.NearestNeighbor;
          g.PixelOffsetMode = PixelOffsetMode.Half;
          g.DrawImage(bmp, 0, 0, w * scale, h * scale);
        }
        big.Save(path, ImageFormat.Png);
      }
    }
  }
  // A row or column of pixels as hex, to read colours exactly.
  public static string Pixels(int x, int y, int n, bool vertical) {
    var sb = new StringBuilder();
    using (var bmp = new Bitmap(vertical ? 1 : n, vertical ? n : 1, PixelFormat.Format32bppArgb)) {
      using (var g = Graphics.FromImage(bmp)) g.CopyFromScreen(x, y, 0, 0, bmp.Size);
      for (int i = 0; i < n; i++) { var c = vertical ? bmp.GetPixel(0, i) : bmp.GetPixel(i, 0); sb.Append(c.R.ToString("x2") + c.G.ToString("x2") + c.B.ToString("x2") + " "); }
    }
    return sb.ToString();
  }
}
"@
[X]::SetThreadDpiAwarenessContext([IntPtr](-4)) | Out-Null
$Scratch = $PSScriptRoot

# Opens a throwaway test window and returns its handle. Kinds: firefox, notepad, classic.
function New-TestWindow([string]$kind) {
  $before = [X]::Visible()
  switch ($kind) {
    'firefox' { Start-Process firefox -ArgumentList '-new-window','about:blank' }
    'notepad' { Start-Process notepad }
    'classic' {
      $script = "Add-Type -AssemblyName System.Windows.Forms; `$f = New-Object System.Windows.Forms.Form; `$f.Text = 'edge-bleed classic test'; [System.Windows.Forms.Application]::Run(`$f)"
      Start-Process "$Scratch\classicwin\classicwin.exe"
    }
  }
  for ($i = 0; $i -lt 100; $i++) {
    Start-Sleep -Milliseconds 250
    $new = [X]::Visible() | Where-Object { $before -notcontains $_ } | Where-Object {
      $c = [X]::Cls($_)
      ($kind -eq 'firefox' -and $c -eq 'MozillaWindowClass') -or
      ($kind -eq 'notepad' -and $c -eq 'Notepad') -or
      ($kind -eq 'classic' -and [X]::Title($_) -eq 'edge-bleed classic test')
    } | Select-Object -First 1
    if ($new) { Start-Sleep -Milliseconds 800; return $new }
  }
  throw "no new $kind window"
}

function Close-TestWindow($h) { [X]::PostMessageW($h, 0x10, [IntPtr]::Zero, [IntPtr]::Zero) | Out-Null }

# A plain grey backdrop, so corners, borders and shadows show against a known colour.
function New-Backdrop([int]$x, [int]$y, [int]$w, [int]$h) {
  $f = New-Object System.Windows.Forms.Form
  $f.FormBorderStyle = 'None'; $f.StartPosition = 'Manual'; $f.ShowInTaskbar = $false
  $f.BackColor = [System.Drawing.Color]::FromArgb(128, 128, 128)
  $f.Bounds = New-Object System.Drawing.Rectangle($x, $y, $w, $h)
  $f.Show(); [System.Windows.Forms.Application]::DoEvents()
  return $f
}

# Places a window so its visible frame fills the given rectangle, like a zone.
function Set-ZoneRect($h, [int]$x, [int]$y, [int]$w, [int]$hgt) {
  [X]::ShowWindow($h, 9) | Out-Null; Start-Sleep -Milliseconds 300
  [X]::SetWindowPos($h, [IntPtr]::Zero, $x, $y, $w, $hgt, 0x14) | Out-Null; Start-Sleep -Milliseconds 300
  $r = [X]::Rect($h); $f = [X]::Frame($h)
  $l = $x - ($f.L - $r.L); $t = $y - ($f.T - $r.T)
  $wid = $w + ($r.R - $f.R) + ($f.L - $r.L); $hi = $hgt + ($r.B - $f.B) + ($f.T - $r.T)
  [X]::SetWindowPos($h, [IntPtr]::Zero, $l, $t, $wid, $hi, 0x14) | Out-Null; Start-Sleep -Milliseconds 400
}

function Set-Front($h) {
  [X]::SetWindowPos($h, [IntPtr](-1), 0, 0, 0, 0, 0x13) | Out-Null   # HWND_TOPMOST, no move, no size, no activate
  Start-Sleep -Milliseconds 300
}
function Clear-Front($h) { [X]::SetWindowPos($h, [IntPtr](-2), 0, 0, 0, 0, 0x13) | Out-Null }
