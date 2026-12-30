#!/bin/bash
# Builds "dist/Omarchy Installer.exe" in the pinned Go toolchain. Needs podman.
# The boot files in app/assets come from boot/build-grub.sh.
set -euo pipefail
cd "$(dirname "$0")"
for file in app/assets/omarchy-setup.{efi,cfg}; do
  [[ -s $file ]] || { echo "Missing $file: run boot/build-grub.sh first." >&2; exit 1; }
done
cmp -s boot/omarchy-setup.cfg app/assets/omarchy-setup.cfg || { echo "app/assets/omarchy-setup.cfg is out of date." >&2; exit 1; }
# A typo in the page would only show as an empty window.
if command -v node >/dev/null; then
  sed -n '/^<script>/,/^<\/script>/p' app/ui/index.html | sed '1s/^<script>//; $d' | node --input-type=module --check -
fi
version=$(sed -n 's/.*"ProductVersion": "\([0-9.]*\)".*/\1/p' app/winres/winres.json)
[[ -n $version ]] || { echo "app/winres/winres.json has no ProductVersion." >&2; exit 1; }
mkdir -p dist
exec podman run --rm -v "$PWD:/p" -v owi-go:/go -v owi-gocache:/root/.cache -e VERSION="$version" -w /p/app docker.io/library/golang:1.27 sh -euc '
  go test ./internal/...
  go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64
  GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w -X main.version=$VERSION" -o "../dist/Omarchy Installer.exe" .
  GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "../dist/omarchy-installer-cli.exe" .
'
