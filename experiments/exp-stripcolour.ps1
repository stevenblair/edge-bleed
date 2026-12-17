param([string[]]$Kinds = @('firefox', 'notepad'))
. "$PSScriptRoot\exp.ps1"
# Is the dark strip of a zone-maximized window drawn by Windows as the frame
# colour? Set the caption colour (DWMWA_CAPTION_COLOR) to red and look.
# Captures only; the pointer is not moved.
$Z = @{ L = 400; T = 0; R = 1400; B = 700 }
foreach ($kind in $Kinds) {
  "=== $kind"
  $bd = New-Backdrop 300 0 1200 900
  $h = New-TestWindow $kind
  Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
  Set-Front $h
  $style = [X]::GetWindowLongW($h, -16)
  [X]::SetWindowLongW($h, -16, $style -bor 0x01000000) | Out-Null
  [X]::SetWindowPos($h, [IntPtr]::Zero, $Z.L, $Z.T - 8, ($Z.R - $Z.L), ($Z.B - $Z.T) + 8, 0x34) | Out-Null
  Start-Sleep -Milliseconds 900
  "  [top-only overhang] left edge x 396..413 at y=350: $([X]::Pixels(396, 350, 18, $false))"
  foreach ($a in @(@{ n = 'caption colour (35)'; id = 35 }, @{ n = 'border colour (34)'; id = 34 })) {
    $hr = [X]::SetAttr($h, $a.id, 0x000000FF)   # red, as 0x00BBGGRR
    Start-Sleep -Milliseconds 700
    "  [$($a.n) red, hr 0x$($hr.ToString('x'))] left edge: $([X]::Pixels(396, 350, 18, $false))"
    "     bottom x=600 y 688..703: $([X]::Pixels(600, 688, 16, $true))"
    [X]::SetAttr($h, $a.id, -1) | Out-Null   # DWMWA_COLOR_DEFAULT
  }
  Clear-Front $h
  Close-TestWindow $h
  $bd.Close()
}
