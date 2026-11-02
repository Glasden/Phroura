#!/usr/bin/env bash
# Builds both static Linux helpers into internal/deploy/helperbin/bin.
# Run from the repo root: bash scripts/build-helpers.sh
# PHROURA_VERSION optionally sets the version shared with the terminal.
set -euo pipefail

ldflags='-s -w'
if [[ -n "${PHROURA_VERSION:-}" ]]; then
	ldflags+=" -X phroura/internal/version.Version=$PHROURA_VERSION"
fi
for arch in amd64 arm64; do
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags "$ldflags" \
		-o "internal/deploy/helperbin/bin/phroura-linux-$arch" ./cmd/phroura-helper
done
