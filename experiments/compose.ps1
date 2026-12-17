# Joins the saved border captures for each kind into one labelled image.
Add-Type -AssemblyName System.Drawing
foreach ($kind in 'firefox', 'notepad', 'classic') {
  $names = '0-before', '1-square-corners', '2-no-border', '3-no-nc-rendering'
  $imgs = $names | ForEach-Object { [System.Drawing.Image]::FromFile("$PSScriptRoot\border-$kind-$_.png") }
  [int]$w = ($imgs | Measure-Object -Property Width -Sum).Sum + 10 * ($imgs.Count - 1)
  [int]$h = $imgs[0].Height + 30
  $out = New-Object System.Drawing.Bitmap -ArgumentList $w, $h
  $g = [System.Drawing.Graphics]::FromImage($out)
  $g.Clear([System.Drawing.Color]::Black)
  $font = New-Object System.Drawing.Font('Segoe UI', 12)
  $x = 0
  for ($i = 0; $i -lt $imgs.Count; $i++) {
    $g.DrawImage($imgs[$i], $x, 30)
    $g.DrawString("$kind $($names[$i])", $font, [System.Drawing.Brushes]::White, $x + 4, 4)
    $x += $imgs[$i].Width + 10
  }
  $out.Save("$PSScriptRoot\border-$kind.png")
  $g.Dispose(); $out.Dispose(); $imgs | ForEach-Object { $_.Dispose() }
}
