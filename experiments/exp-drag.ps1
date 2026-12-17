param([string]$Kind = 'firefox')
. "$PSScriptRoot\exp.ps1"
Add-Type @"
using System;
using System.Runtime.InteropServices;
public static class D {
  [DllImport("user32.dll")] public static extern bool GetCursorPos(out POINT p);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern uint SendInput(uint n, INPUT[] i, int size);
  [StructLayout(LayoutKind.Sequential)] public struct POINT { public int X, Y; }
  [StructLayout(LayoutKind.Sequential)] public struct MOUSEINPUT { public int dx, dy; public uint data, flags, time; public IntPtr extra; }
  [StructLayout(LayoutKind.Sequential)] public struct INPUT { public uint type; public MOUSEINPUT mi; }
  public static void Send(int dx, int dy, uint flags) {
    var i = new INPUT[1]; i[0].mi.dx = dx; i[0].mi.dy = dy; i[0].mi.flags = flags;
    SendInput(1, i, Marshal.SizeOf(typeof(INPUT)));
  }
}
"@
# Title-bar drag of a zone-maximized window, with real relative mouse moves.
$h = New-TestWindow $Kind
Set-ZoneRect $h 400 0 1000 700
Set-Front $h
$style = [X]::GetWindowLongW($h, -16)
[X]::SetWindowLongW($h, -16, $style -bor 0x01000000) | Out-Null
[X]::SetWindowPos($h, [IntPtr]::Zero, 392, -8, 1016, 716, 0x34) | Out-Null
Start-Sleep -Milliseconds 700
"before: rect $([X]::Rect($h)) zoomed $([X]::IsZoomed($h)); hit at (1250,12) $([X]::Hit($h, 1250, 12))"
$saved = New-Object D+POINT; [D]::GetCursorPos([ref]$saved) | Out-Null
[D]::SetCursorPos(1250, 12) | Out-Null; Start-Sleep -Milliseconds 300
[D]::Send(0, 0, 0x0002); Start-Sleep -Milliseconds 200          # left down
for ($i = 0; $i -lt 20; $i++) { [D]::Send(0, 6, 0x0001); Start-Sleep -Milliseconds 30 }   # relative moves down
Start-Sleep -Milliseconds 300
[D]::Send(0, 0, 0x0004); Start-Sleep -Milliseconds 800          # left up
[D]::SetCursorPos($saved.X, $saved.Y) | Out-Null
"after:  rect $([X]::Rect($h)) zoomed $([X]::IsZoomed($h)) showCmd $([X]::ShowCmd($h)) normal $([X]::Normal($h))"
Clear-Front $h
Close-TestWindow $h
