#!/usr/bin/env bash
# Puts ghostty-vt.dll into the given directory, next to the Windows
# executables built there: mygo's terminal plugin loads it at run time from
# beside the exe. The file is checked against the SHA-256 the plugin pins
# and downloaded only when it is missing or differs. Run from the repo root:
#
#	bash scripts/ghostty-dll.sh dist/phroura
set -euo pipefail

out="${1:?usage: ghostty-dll.sh <dir>}"
mkdir -p "$out"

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
