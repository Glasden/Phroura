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
GOOS=windows GOARCH=amd64 go build -o "$out/drive.exe" ./cmd/drive

bash scripts/ghostty-dll.sh "$out"
ls -l "$out"
