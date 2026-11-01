#!/usr/bin/env bash
# Builds the reference screens' window for the Windows desktop into
# dist/view-e2e (docs/DESIGN.md §12 level 4): view-e2e.exe, the test
# binary of internal/ui/view with -tags e2e (see its e2e_test.go),
# drive.exe, which talks to mygo's automation socket, and ghostty-vt.dll
# next to them for the terminal, checked against the SHA-256 the plugin
# pins. Run from the repo root.
set -euo pipefail

out=dist/view-e2e
mkdir -p "$out"
GOOS=windows GOARCH=amd64 go test -c -tags e2e -o "$out/view-e2e.exe" ./internal/ui/view
GOOS=windows GOARCH=amd64 go build -o "$out/drive.exe" ./spikes/01-mainlink/drive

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
