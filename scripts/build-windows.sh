#!/usr/bin/env bash
# Builds the terminal for Windows into dist/phroura: phroura.exe, a GUI
# executable (no console window), and ghostty-vt.dll next to it, which the
# terminal plugin loads at run time, checked against the SHA-256 the plugin
# pins. Run from the repo root.
#
#	bash scripts/build-windows.sh          # phroura.exe
#	bash scripts/build-windows.sh -e2e     # also mygo's automation plugin (-tags e2e), drive.exe and e2e.exe
#
# With -e2e, another process drives the window through the socket
# MYGO_AUTOMATION names (AGENTS.md verification level 4): drive.exe by hand,
# e2e.exe with the scenarios of cmd/phroura/e2e, whose documentation says how
# to run them.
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
	GOOS=windows GOARCH=amd64 go build -o "$out/drive.exe" ./cmd/drive
	GOOS=windows GOARCH=amd64 go test -c -o "$out/e2e.exe" ./cmd/phroura/e2e
fi

bash scripts/ghostty-dll.sh "$out"
ls -l "$out"
