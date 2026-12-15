#!/usr/bin/env bash
# Build Aylmeri and install it for the current user, or under PREFIX.
#
#   ./install.sh                  install to ~/.local
#   PREFIX=/usr/local ./install.sh   (run as a user who may write there)
#   DESTDIR=pkg PREFIX=/usr ./install.sh   stage for a package
#   ./install.sh --no-build       install what ./build already holds
#
# Running it again updates an existing installation. Your conversations,
# evidence, tasks and settings are never touched by this script.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PREFIX=${PREFIX:-$HOME/.local}
DESTDIR=${DESTDIR:-}
APP_ID=io.github.montagoc.aylmeri
build=1
for arg in "$@"; do
  case $arg in
    --no-build) build=0 ;;
    -h|--help) sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "install.sh: unknown option $arg" >&2; exit 2 ;;
  esac
done

need() { command -v "$1" >/dev/null 2>&1 || { echo "install.sh: $1 is needed: $2" >&2; exit 1; }; }

if [ "$build" = 1 ]; then
  need go "install Go 1.25 or newer (Arch: pacman -S go)"
  need pkg-config "install pkgconf (Arch: pacman -S pkgconf)"
  pkg-config --exists webkit2gtk-4.1 || {
    echo "install.sh: WebKitGTK 4.1 is needed to draw the window (Arch: pacman -S webkit2gtk-4.1)" >&2; exit 1; }
  mkdir -p "$here/build"
  echo "Building the command-line tool..."
  (cd "$here" && go build -trimpath -ldflags "-s -w" -o build/aylmeri ./cmd/aylmeri)
  echo "Building the desktop application..."
  (cd "$here/desktop" && go build -trimpath -tags desktop,production,webkit2_41 -ldflags "-s -w" -o ../build/aylmeri-desktop .)
fi
[ -x "$here/build/aylmeri-desktop" ] && [ -x "$here/build/aylmeri" ] || {
  echo "install.sh: nothing built yet; run without --no-build" >&2; exit 1; }

bindir=$PREFIX/bin
datadir=$PREFIX/share
install -Dm755 "$here/build/aylmeri-desktop" "$DESTDIR$bindir/aylmeri-desktop"
install -Dm755 "$here/build/aylmeri" "$DESTDIR$bindir/aylmeri"
for size in 48 64 128 256; do
  install -Dm644 "$here/desktop/packaging/icons/aylmeri-$size.png" \
    "$DESTDIR$datadir/icons/hicolor/${size}x${size}/apps/$APP_ID.png"
done
install -Dm644 "$here/desktop/packaging/icons/aylmeri.svg" \
  "$DESTDIR$datadir/icons/hicolor/scalable/apps/$APP_ID.svg"
mkdir -p "$DESTDIR$datadir/applications"
sed "s|@BINDIR@|$bindir|g" "$here/desktop/packaging/$APP_ID.desktop" \
  > "$DESTDIR$datadir/applications/$APP_ID.desktop"
chmod 644 "$DESTDIR$datadir/applications/$APP_ID.desktop"

# Tell the desktop about the new entry and icon. Skipped when staging a package.
if [ -z "$DESTDIR" ]; then
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q "$datadir/applications" || true
  command -v gtk-update-icon-cache >/dev/null 2>&1 && gtk-update-icon-cache -q -t -f "$datadir/icons/hicolor" 2>/dev/null || true
fi

echo
echo "Aylmeri $("$here/build/aylmeri" version 2>/dev/null | awk '{print $NF}') is installed."
echo "  Application:  $bindir/aylmeri-desktop  (find Aylmeri in your application menu)"
echo "  Command line: $bindir/aylmeri"
case ":$PATH:" in *":$bindir:"*) ;; *) echo "  Note: $bindir is not on your PATH; the menu entry works regardless." ;; esac
echo "To remove it later: ./uninstall.sh"
