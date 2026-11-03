#!/usr/bin/env bash
# Builds the reference screens' window for the Windows desktop into
# dist/view-e2e (docs/DESIGN.md §12 level 4): view-e2e.exe, the test
# binary of internal/ui/view with -tags e2e (see its e2e_test.go);
# e2e.exe, the scenarios that start and drive it (internal/ui/view/e2e);
# drive.exe, which talks to mygo's automation socket by hand; and
# ghostty-vt.dll next to them for the terminal, checked against the
# SHA-256 the plugin pins. Run from the repo root, then on the desktop, in
# that directory:
#
#	e2e.exe -test.v [-test.run Focus] [-out dir]
set -euo pipefail

out=dist/view-e2e
mkdir -p "$out"
GOOS=windows GOARCH=amd64 go test -c -tags e2e -o "$out/view-e2e.exe" ./internal/ui/view
GOOS=windows GOARCH=amd64 go test -c -o "$out/e2e.exe" ./internal/ui/view/e2e
GOOS=windows GOARCH=amd64 go build -o "$out/drive.exe" ./cmd/drive

bash scripts/ghostty-dll.sh "$out"
ls -l "$out"
