#!/usr/bin/env bash
# Remove the Aylmeri programs, menu entry and icons installed by install.sh.
#
#   ./uninstall.sh                 remove from ~/.local
#   PREFIX=/usr/local ./uninstall.sh
#
# Your conversations, evidence, tasks, reports and settings are kept. The
# script prints where they are so you can remove them yourself if you wish.
set -euo pipefail

PREFIX=${PREFIX:-$HOME/.local}
DESTDIR=${DESTDIR:-}
APP_ID=io.github.montagoc.aylmeri
bindir=$PREFIX/bin
datadir=$PREFIX/share

removed=0
for f in "$bindir/aylmeri-desktop" "$bindir/aylmeri" \
         "$datadir/applications/$APP_ID.desktop" \
         "$datadir/icons/hicolor/scalable/apps/$APP_ID.svg" \
         "$datadir/icons/hicolor/48x48/apps/$APP_ID.png" \
         "$datadir/icons/hicolor/64x64/apps/$APP_ID.png" \
         "$datadir/icons/hicolor/128x128/apps/$APP_ID.png" \
         "$datadir/icons/hicolor/256x256/apps/$APP_ID.png"; do
  if [ -e "$DESTDIR$f" ]; then rm -f -- "$DESTDIR$f"; removed=$((removed + 1)); fi
done
if [ -z "$DESTDIR" ]; then
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q "$datadir/applications" || true
  command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f "$datadir/icons/hicolor" 2>/dev/null || true
fi

echo "Removed $removed installed file(s) from $PREFIX."
echo "Your data was kept:"
for d in "${XDG_DATA_HOME:-$HOME/.local/share}/aylmeri" "${XDG_CONFIG_HOME:-$HOME/.config}/aylmeri" \
         "${XDG_STATE_HOME:-$HOME/.local/state}/aylmeri" "${XDG_CACHE_HOME:-$HOME/.cache}/aylmeri" \
         "${XDG_DATA_HOME:-$HOME/.local/share}/aylmeri-desktop" "${XDG_CACHE_HOME:-$HOME/.cache}/aylmeri-desktop"; do
  [ -e "$d" ] && echo "  $d"
done
echo "(The two aylmeri-desktop folders are the window's own cache; they hold none of your work.)"
echo "Tokens saved for Ollama connections stay in your desktop keyring under \"$APP_ID\"."
