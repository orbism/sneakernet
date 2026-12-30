#!/bin/sh
# ./install.sh             build and install to ~/.local/bin (set PREFIX to change)
# ./install.sh uninstall   remove it, keeping your settings
set -eu
cd "$(dirname "$0")"

bin="${PREFIX:-$HOME/.local}/bin/snet"

if [ "${1:-}" = uninstall ]; then
  rm -f "$bin"
  echo "snet removed (settings kept in ${XDG_CONFIG_HOME:-$HOME/.config}/sneakernet)"
  exit
fi

command -v go >/dev/null || { echo "Install Go first: https://go.dev/dl or 'brew install go'"; exit 1; }
mkdir -p "$(dirname "$bin")"
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$bin" .
echo "Installed $("$bin" --version) as $bin"

case ":$PATH:" in
  *":$(dirname "$bin"):"*) echo "Run: snet" ;;
  *) echo "Add $(dirname "$bin") to your PATH, then run: snet" ;;
esac
