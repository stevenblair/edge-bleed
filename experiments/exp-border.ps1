param([string[]]$Kinds = @('firefox', 'notepad', 'classic'))
. "$PSScriptRoot\exp.ps1"

# Border experiment: from another process, try to make a zoned window look like
# a maximized one: square corners, no 1px border, no shadow. Captures the top
# left corner after each step, against a grey backdrop.
$zx = 400; $zy = 250; $zw = 1000; $zh = 700
foreach ($kind in $Kinds) {
  "=== $kind"
  $bd = New-Backdrop 300 150 1200 900
  $h = New-TestWindow $kind
  Set-ZoneRect $h $zx $zy $zw $zh
  Set-Front $h
  "rect $([X]::Rect($h)) frame $([X]::Frame($h)) class $([X]::Cls($h))"
  "attrs before: corner(33) $([X]::GetAttr($h, 33)), border colour(34) $([X]::GetAttr($h, 34)), nc rendering(2) $([X]::GetAttr($h, 2))"
  $steps = @(
    @{ name = '0 before'; attr = 0; value = 0 },
    @{ name = '1 square corners'; attr = 33; value = 1 },          # DWMWCP_DONOTROUND
    @{ name = '2 no border'; attr = 34; value = -2 },              # DWMWA_COLOR_NONE 0xFFFFFFFE
    @{ name = '3 no nc rendering'; attr = 2; value = 1 }           # DWMNCRP_DISABLED
  )
  $shots = @()
  foreach ($s in $steps) {
    if ($s.attr -ne 0) {
      $hr = [X]::SetAttr($h, $s.attr, $s.value)
      "$($s.name): set attr $($s.attr) = $($s.value) -> hr 0x$($hr.ToString('x')), reads $([X]::GetAttr($h, $s.attr))"
    }
    Start-Sleep -Milliseconds 400
    $f = [X]::Frame($h)
    $path = "$Scratch\border-$kind-$($s.name -replace ' ', '-').png"
    [X]::Capture($f.L - 16, $f.T - 16, 40, 40, 8, $path)
    $shots += $path
    "   pixels across the top edge, from 6 above to 3 inside, at x+300: $([X]::Pixels($f.L + 300, $f.T - 6, 9, $true))"
    "   pixels across the left edge, from 6 outside to 3 inside, at y+300: $([X]::Pixels($f.L - 6, $f.T + 300, 9, $false))"
  }
  # Side by side, labelled.
  $imgs = $shots | ForEach-Object { [System.Drawing.Image]::FromFile($_) }
  $w = ($imgs | Measure-Object -Property Width -Sum).Sum + 10 * ($imgs.Count - 1)
  [int]$outW = $w; [int]$outH = $imgs[0].Height + 30
  $out = New-Object System.Drawing.Bitmap -ArgumentList $outW, $outH
  $g = [System.Drawing.Graphics]::FromImage($out)
  $g.Clear([System.Drawing.Color]::Black)
  $font = New-Object System.Drawing.Font('Segoe UI', 12)
  $x = 0
  for ($i = 0; $i -lt $imgs.Count; $i++) {
    $g.DrawImage($imgs[$i], $x, 30)
    $g.DrawString($steps[$i].name, $font, [System.Drawing.Brushes]::White, $x + 4, 4)
    $x += $imgs[$i].Width + 10
  }
  $out.Save("$Scratch\border-$kind.png")
  $g.Dispose(); $out.Dispose(); $imgs | ForEach-Object { $_.Dispose() }
  Clear-Front $h
  Close-TestWindow $h
  $bd.Close()
  Start-Sleep -Milliseconds 500
}
