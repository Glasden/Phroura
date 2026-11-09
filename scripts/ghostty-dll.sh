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

python=python3
python_check='import sys; sys.exit(sys.version_info[0] != 3)'
if ! "$python" -c "$python_check" >/dev/null 2>&1; then
	python=python
	if ! "$python" -c "$python_check" >/dev/null 2>&1; then
		echo "ghostty-vt.dll: Python 3 is required (python3 or python)" >&2
		exit 1
	fi
fi

plugin="$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)/plugins/terminal/mygo-plugin.json"
# Bash supplies the newline so native Windows Python cannot append CRLF.
metadata=$("$python" -c '
import json, sys
f = json.load(open(sys.argv[1]))["libraries"][0]["files"]["windows-amd64"]
print(f["url"], f["sha256"], end="")' "$plugin")
read -r url sum <<< "$metadata"
dll="$out/ghostty-vt.dll"
if ! echo "$sum  $dll" | sha256sum -c --status 2>/dev/null; then
	curl -fsSL -o "$dll.tmp" "$url"
	echo "$sum  $dll.tmp" | sha256sum -c --status || { echo "ghostty-vt.dll: SHA-256 mismatch" >&2; rm -f "$dll.tmp"; exit 1; }
	mv "$dll.tmp" "$dll"
fi
