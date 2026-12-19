#!/bin/sh
# butterflyNET installer for Linux and macOS.
# Downloads the butterflynet program for this computer from the latest GitHub release,
# checks it against SHA256SUMS from the same release and starts it.
# Read it before running: it does nothing else.
set -eu

REPO="Gosha4len/butterflynet"
BASE="https://github.com/$REPO/releases/latest/download"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "This system is not supported: $(uname -s)"; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "This processor is not supported: $(uname -m)"; exit 1 ;;
esac

file="butterflynet-$os-$arch"
dir="$(mktemp -d)"
trap 'rm -rf "$dir"' EXIT INT TERM

echo "butterflyNET: downloading $file"
curl -fsSL --proto '=https' -o "$dir/$file" "$BASE/$file"
curl -fsSL --proto '=https' -o "$dir/SHA256SUMS" "$BASE/SHA256SUMS"

want="$(awk -v f="$file" '$2 == f || $2 == "*"f {print $1}' "$dir/SHA256SUMS")"
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$dir/$file" | awk '{print $1}')"
else
  got="$(shasum -a 256 "$dir/$file" | awk '{print $1}')"
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "The checksum does not match: the file was damaged or replaced. Nothing was installed."
  exit 1
fi
echo "Checksum OK"
chmod 755 "$dir/$file"

# the installer needs a keyboard even when this script came through a pipe
if [ "$os" = linux ] && [ "$(id -u)" != 0 ]; then
  sudo "$dir/$file" "$@" </dev/tty
else
  "$dir/$file" "$@" </dev/tty
fi
