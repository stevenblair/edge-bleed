param([string[]]$Kinds = @('firefox'))
. "$PSScriptRoot\exp.ps1"
# Where the dark strip goes when a zone-maximized window overhangs only the top
# edge (off the screen) and fits the zone exactly on its other sides.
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
  foreach ($v in @(
      @{ n = 'all sides'; l = 8; t = 8; r = 8; b = 8 },
      @{ n = 'top only'; l = 0; t = 8; r = 0; b = 0 })) {
    [X]::SetWindowPos($h, [IntPtr]::Zero, $Z.L - $v.l, $Z.T - $v.t, ($Z.R - $Z.L) + $v.l + $v.r, ($Z.B - $Z.T) + $v.t + $v.b, 0x34) | Out-Null
    Start-Sleep -Milliseconds 900
    $tag = $v.n -replace ' ', '-'
    "  [overhang $($v.n)] rect $([X]::Rect($h)) frame $([X]::Frame($h)) zoomed $([X]::IsZoomed($h)); top row hit at x=1000: $([X]::Hit($h, 1000, 0))"
    "     across the left edge at y=350, x 390..413:  $([X]::Pixels(390, 350, 24, $false))"
    "     across the bottom at x=600, y 688..711:     $([X]::Pixels(600, 688, 24, $true))"
    "     across the top at x=1000, y 0..11:           $([X]::Pixels(1000, 0, 12, $true))"
    [X]::Capture(384, 300, 40, 40, 8, "$Scratch\overhang-$kind-$tag-left.png")
    [X]::Capture(384, 670, 40, 40, 8, "$Scratch\overhang-$kind-$tag-bottom.png")
  }
  Clear-Front $h
  Close-TestWindow $h
  $bd.Close()
}
