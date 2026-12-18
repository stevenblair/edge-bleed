#!/bin/sh
# Rebuilds the app icon and the Windows resource that carries it.
#
# Needs ImageMagick (magick), Python 3, and GNU windres from MinGW or TDM-GCC. Go links
# ../rsrc_windows_amd64.syso into every Windows amd64 build automatically, so
# run this only when the icon changes, and commit the results.
#
# 40 px and larger use icon-large.svg, which adds the pointer; 32 px and
# smaller use icon-small.svg, the window and tab strip only, as in the tray.
set -e
cd "$(dirname "$0")"
for s in 256 64 48 40; do magick -background none -density 384 icon-large.svg -resize ${s}x${s} png32:icon-$s.png; done
for s in 32 24 20 16; do magick -background none -density 768 icon-small.svg -resize ${s}x${s} png32:icon-$s.png; done
python pack_ico.py edge-bleed.ico icon-16.png icon-20.png icon-24.png icon-32.png icon-40.png icon-48.png icon-64.png icon-256.png
rm icon-*.png
windres -O coff -F pe-x86-64 -i edge-bleed.rc -o ../rsrc_windows_amd64.syso
