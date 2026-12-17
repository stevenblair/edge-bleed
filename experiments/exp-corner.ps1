param([string[]]$Kinds = @('classic', 'notepad', 'firefox'))
. "$PSScriptRoot\exp.ps1"
# Border experiment, the part that needs no pixels: do the DWM settings stick
# through a resize, a restore and a maximize, set from another process?
foreach ($kind in $Kinds) {
  "=== $kind"
  try { $h = New-TestWindow $kind } catch { "  could not open: $_"; continue }
  Set-ZoneRect $h 400 0 1000 700
  "  visible border thickness(37) $([X]::GetAttr($h, 37)), corner(33) $([X]::GetAttr($h, 33))"
  "  set corner square -> 0x$(([X]::SetAttr($h, 33, 1)).ToString('x')), border none -> 0x$(([X]::SetAttr($h, 34, -2)).ToString('x'))"
  "  after setting: border thickness(37) $([X]::GetAttr($h, 37)), corner(33) $([X]::GetAttr($h, 33))"
  [X]::SetWindowPos($h, [IntPtr]::Zero, 500, 50, 900, 600, 0x14) | Out-Null; Start-Sleep -Milliseconds 500
  "  after a resize: corner(33) $([X]::GetAttr($h, 33))"
  [X]::ShowWindow($h, 3) | Out-Null; Start-Sleep -Milliseconds 500; [X]::ShowWindow($h, 9) | Out-Null; Start-Sleep -Milliseconds 500
  "  after maximize and restore: corner(33) $([X]::GetAttr($h, 33))"
  Close-TestWindow $h; Start-Sleep -Milliseconds 800
}
