#!/usr/bin/env bash
# Builds every butterflyNET program and SHA256SUMS into dist/ for a GitHub release.
#   scripts/release.sh v1.0.0 github-user
set -euo pipefail
ver="${1:?version, like v1.0.0}"
owner="${2:?GitHub user that owns the repository}"
cd "$(dirname "$0")/.."
out=dist
mkdir -p "$out"
ld="-s -w -buildid= -X github.com/OWNER/butterflynet/internal/app.Version=$ver"
for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os="${t%/*}"; arch="${t#*/}"; name="butterflynet-$os-$arch"; [ "$os" = windows ] && name="$name.exe"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$ld" -o "$out/$name" ./cmd/butterflynet
  echo "built $name"
done
sed "s#OWNER/butterflynet#$owner/butterflynet#" scripts/install.sh > "$out/install.sh"
sed "s#OWNER/butterflynet#$owner/butterflynet#" scripts/install.ps1 > "$out/install.ps1"
(cd "$out" && shasum -a 256 butterflynet-* install.sh install.ps1 > SHA256SUMS)
cat "$out/SHA256SUMS"
