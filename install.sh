#!/bin/sh
# Install or update the gotunnel client from the latest GitHub release.
#
#   curl -fsSL https://raw.githubusercontent.com/jd-php/gotunnel/main/install.sh | sh
#
# Installs to the directory of an existing gotunnel on PATH, else /usr/local/bin
# (using sudo if needed). Set GOTUNNEL_INSTALL_DIR to choose another directory.
set -eu

repo=https://github.com/jd-php/gotunnel

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) echo "gotunnel: unsupported OS $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "gotunnel: unsupported CPU $(uname -m)" >&2; exit 1 ;;
esac

if [ -n "${GOTUNNEL_INSTALL_DIR:-}" ]; then
  dir=$GOTUNNEL_INSTALL_DIR
elif existing=$(command -v gotunnel 2>/dev/null); then
  dir=$(dirname "$existing")
else
  dir=/usr/local/bin
fi

asset="gotunnel_${os}_${arch}.tar.gz"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $asset ..."
curl -fsSL -o "$tmp/$asset" "$repo/releases/latest/download/$asset"
curl -fsSL -o "$tmp/checksums.txt" "$repo/releases/latest/download/checksums.txt"

want=$(awk -v f="$asset" '$2 == f { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp/$asset" | awk '{ print $1 }')
else
  got=$(shasum -a 256 "$tmp/$asset" | awk '{ print $1 }')
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "gotunnel: checksum mismatch, not installing" >&2
  exit 1
fi

tar -xzf "$tmp/$asset" -C "$tmp"
bin=$(find "$tmp" -type f -name gotunnel | head -n 1)

sudo=""
mkdir -p "$dir" 2>/dev/null || true
if [ ! -d "$dir" ] || [ ! -w "$dir" ]; then
  sudo=sudo
  echo "Installing to $dir (needs sudo) ..."
  sudo mkdir -p "$dir"
fi
$sudo install -m 755 "$bin" "$dir/gotunnel"

echo "Installed $("$dir/gotunnel" -version) to $dir/gotunnel"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "Note: $dir is not on your PATH. Add it, e.g.: export PATH=\"$dir:\$PATH\"" ;;
esac
echo "Run 'gotunnel' in a project folder to share it. Update later with: gotunnel update"
