param([string]$Cmd, [string]$Arg1, [string]$Arg2, [string]$Arg3)
. "$PSScriptRoot\exp.ps1"

# One step of an experiment, so screenshots can be taken in between.
#   open <kind>                 opens a test window in a zone-like rectangle, prints its handle
#   attr <hwnd> <attr> <value>  sets a DWM attribute
#   state <hwnd>                prints rect, frame, placement, style, and hit tests along the top
#   close <hwnd>
$zx = 400; $zy = 250; $zw = 1000; $zh = 700
function State($h) {
  $style = [X]::GetWindowLongW($h, -16)
  $f = [X]::Frame($h)
  $row = ""; for ($y = $f.T - 2; $y -lt $f.T + 10; $y++) { $row += "$([X]::Hit($h, $f.L + 200, $y)) " }
  "rect $([X]::Rect($h)) frame $f zoomed $([X]::IsZoomed($h)) showCmd $([X]::ShowCmd($h)) normal $([X]::Normal($h)) style 0x$($style.ToString('x')) maximize-bit $([bool]($style -band 0x01000000))"
  "hit tests down the top at x+200 from 2 above the frame: $row"
  "corner(33) $([X]::GetAttr($h, 33))"
}
switch ($Cmd) {
  'open'  { $h = New-TestWindow $Arg1; Set-ZoneRect $h $zx $zy $zw $zh; "hwnd $h"; State $h }
  'attr'  { $h = [IntPtr][long]$Arg1; $hr = [X]::SetAttr($h, [int]$Arg2, [int]$Arg3); "set $Arg2 = $Arg3 -> hr 0x$($hr.ToString('x'))"; Start-Sleep -Milliseconds 300; State $h }
  'state' { State ([IntPtr][long]$Arg1) }
  'close' { Close-TestWindow ([IntPtr][long]$Arg1); "closed" }
}
