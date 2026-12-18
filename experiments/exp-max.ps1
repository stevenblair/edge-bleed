param([string[]]$Kinds = @('notepad', 'firefox', 'classic'))
. "$PSScriptRoot\exp.ps1"

# Maximise-to-zone experiments, measured without pixels: maximized state,
# placement, rectangles, and what the app answers under points along the top
# and around the edges.
#   A: maximize normally, then size the maximized window to the zone.
#   B: set the maximized style bit on the window in its zone, without moving it.
# Zone: x 400..1400, from the top of the screen, 700 high.
$Z = @{ L = 400; T = 0; R = 1400; B = 700 }

function Rows($h, $x, $y0, $y1) { $s = ""; for ($y = $y0; $y -le $y1; $y++) { $s += "$([X]::Hit($h, $x, $y)) " }; $s }
function Cols($h, $x0, $x1, $y) { $s = ""; for ($x = $x0; $x -le $x1; $x++) { $s += "$([X]::Hit($h, $x, $y)) " }; $s }
function Report($h, $label) {
  Start-Sleep -Milliseconds 700
  $style = [X]::GetWindowLongW($h, -16)
  "  [$label] rect $([X]::Rect($h)) frame $([X]::Frame($h)) zoomed $([X]::IsZoomed($h)) showCmd $([X]::ShowCmd($h)) normal $([X]::Normal($h)) max-bit $([bool]($style -band 0x01000000)) corner $([X]::GetAttr($h, 33))"
  "     top, x=600, rows 0..12:          $(Rows $h 600 0 12)"
  "     left edge, y=350, x 392..404:     $(Cols $h 392 404 350)"
  "     right edge, y=350, x 1395..1407:  $(Cols $h 1395 1407 350)"
  "     bottom edge, x=600, y 692..704:   $(Rows $h 600 692 704)"
}
function Size($h, $l, $t, $r, $b) { [X]::SetWindowPos($h, [IntPtr]::Zero, $l, $t, $r - $l, $b - $t, 0x14) | Out-Null }
function SysCommand($h, $sc) { [X]::PostMessageW($h, 0x112, [IntPtr]$sc, [IntPtr]::Zero) | Out-Null }   # WM_SYSCOMMAND

foreach ($kind in $Kinds) {
  "=== $kind"
  try { $h = New-TestWindow $kind } catch { "  could not open: $_"; continue }
  Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
  Report $h 'in the zone, restored'

  # How far a real maximize hangs past the work area on each side.
  [X]::ShowWindow($h, 3) | Out-Null   # SW_MAXIMIZE
  Report $h 'maximized normally'
  $m = [X]::Rect($h)
  $wa = [System.Windows.Forms.Screen]::FromHandle($h).WorkingArea
  $ov = @{ L = $wa.Left - $m.L; T = $wa.Top - $m.T; R = $m.R - $wa.Right; B = $m.B - $wa.Bottom }
  "  overhang past the work area: left $($ov.L), top $($ov.T), right $($ov.R), bottom $($ov.B)"

  # A1: maximized window sized to exactly the zone.
  Size $h $Z.L $Z.T $Z.R $Z.B
  Report $h 'A1 maximized, sized to the zone exactly'
  # A2: sized to the zone plus the same overhang, as a real maximize does.
  Size $h ($Z.L - $ov.L) ($Z.T - $ov.T) ($Z.R + $ov.R) ($Z.B + $ov.B)
  Report $h 'A2 maximized, sized to the zone plus overhang'
  # Restore from there.
  SysCommand $h 0xF120   # SC_RESTORE
  Report $h 'A2 then restore'

  # B: back in the zone, set the maximized style bit only.
  Set-ZoneRect $h $Z.L $Z.T ($Z.R - $Z.L) ($Z.B - $Z.T)
  $style = [X]::GetWindowLongW($h, -16)
  [X]::SetWindowLongW($h, -16, $style -bor 0x01000000) | Out-Null
  [X]::SetWindowPos($h, [IntPtr]::Zero, 0, 0, 0, 0, 0x37) | Out-Null   # FRAMECHANGED | NOMOVE | NOSIZE | NOZORDER | NOACTIVATE
  Report $h 'B1 style bit set, in the zone'
  $r = [X]::Rect($h)
  Size $h ($Z.L - $ov.L) ($Z.T - $ov.T) ($Z.R + $ov.R) ($Z.B + $ov.B)
  Report $h 'B2 style bit, plus overhang'
  SysCommand $h 0xF120   # SC_RESTORE, as the restore button sends
  Report $h 'B2 then restore'
  SysCommand $h 0xF030   # SC_MAXIMIZE, as the maximize button sends
  Report $h 'then maximize button'

  Close-TestWindow $h
  Start-Sleep -Milliseconds 800
}
