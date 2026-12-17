param([string[]]$Kinds = @('classic', 'notepad', 'firefox'))
. "$PSScriptRoot\exp.ps1"
# Where each app reports its caption buttons (8 minimize, 9 maximize, 20 close),
# so a mouse hook could catch clicks on the maximize button. Restored, in the zone.
foreach ($kind in $Kinds) {
  $h = New-TestWindow $kind
  Set-ZoneRect $h 400 0 1000 700
  $f = [X]::Frame($h)
  $runs = @(); $prev = $null; $start = 0
  for ($x = $f.R - 200; $x -le $f.R; $x++) {
    $c = [X]::Hit($h, $x, $f.T + 15)
    if ($c -ne $prev) { if ($prev -ne $null) { $runs += "$prev@$($start - $f.R)..$($x - 1 - $f.R)" }; $prev = $c; $start = $x }
  }
  $runs += "$prev@$($start - $f.R)..0"
  $col = ""; for ($y = $f.T; $y -lt $f.T + 50; $y += 2) { $col += "$([X]::Hit($h, $f.R - 70, $y)) " }
  "$kind  row 15 from 200px left of the right edge: $($runs -join '  ')"
  "$kind  column 70px from the right edge, every 2 rows: $col"
  Close-TestWindow $h; Start-Sleep -Milliseconds 800
}
