#!/usr/bin/env bash
# Builds the terminal for Windows into dist/phroura: phroura.exe, a GUI
# executable (no console window), and ghostty-vt.dll next to it, which the
# terminal plugin loads at run time, checked against the SHA-256 the plugin
# pins. Run from the repo root.
#
#	bash scripts/build-windows.sh          # phroura.exe
#	bash scripts/build-windows.sh -e2e     # also mygo's automation plugin (-tags e2e) and drive.exe
#
# With -e2e, another process drives the window through the socket
# MYGO_AUTOMATION names (AGENTS.md verification level 4).
set -euo pipefail

tags=()
if [[ "${1:-}" == "-e2e" ]]; then
	tags=(-tags e2e)
fi

bash scripts/build-helpers.sh
ldflags='-H=windowsgui'
if [[ -n "${PHROURA_VERSION:-}" ]]; then
	ldflags+=" -X phroura/internal/version.Version=$PHROURA_VERSION"
fi

out=dist/phroura
mkdir -p "$out"
GOOS=windows GOARCH=amd64 go build "${tags[@]}" -ldflags "$ldflags" -o "$out/phroura.exe" ./cmd/phroura
if [[ ${#tags[@]} -gt 0 ]]; then
	GOOS=windows GOARCH=amd64 go build -o "$out/drive.exe" ./spikes/01-mainlink/drive
fi

plugin="$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)/plugins/terminal/mygo-plugin.json"
read -r url sum < <(python3 -c '
import json, sys
f = json.load(open(sys.argv[1]))["libraries"][0]["files"]["windows-amd64"]
print(f["url"], f["sha256"])' "$plugin")
dll="$out/ghostty-vt.dll"
if ! echo "$sum  $dll" | sha256sum -c --status 2>/dev/null; then
	curl -fsSL -o "$dll.tmp" "$url"
	echo "$sum  $dll.tmp" | sha256sum -c --status || { echo "ghostty-vt.dll: SHA-256 mismatch" >&2; rm -f "$dll.tmp"; exit 1; }
	mv "$dll.tmp" "$dll"
fi
ls -l "$out"
