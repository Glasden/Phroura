#!/usr/bin/env bash
# Builds what a release publishes (docs/adr/0022-release.md), at the version in
# mygo.json, into dist/release:
#
#	assets/phroura-setup-<version>-amd64.exe    the installer
#	assets/phroura-<version>-windows-amd64.zip  the same files, to run from anywhere
#	assets/SHA256SUMS
#	notes.md                                    the version's section of CHANGELOG.md
#
# Needs NSIS (makensis), without which mygo build only warns and makes no
# installer. Run from the repo root: bash scripts/build-release.sh
set -euo pipefail

die() {
	echo "build-release: $*" >&2
	exit 1
}

version="$(python3 -c 'import json; print(json.load(open("mygo.json"))["version"])')"
out=dist/release
stage="$out/windows-amd64"
assets="$out/assets"
installer="phroura-setup-$version-amd64.exe"
archive="phroura-$version-windows-amd64.zip"
app_files=(phroura.exe ghostty-vt.dll)

rm -rf "$out"
mkdir -p "$assets"

awk -v heading="## $version" '
	$0 == heading { found = 1; next }
	found && /^## / { exit }
	found { print }
' CHANGELOG.md >"$out/notes.md"
grep -q '[^[:space:]]' "$out/notes.md" || die "CHANGELOG.md has no section \"## $version\""

PHROURA_VERSION="$version" bash scripts/build-helpers.sh
MYGO_LDFLAGS="-X phroura/internal/version.Version=$version" \
	go run github.com/egoist/mygo/cmd/mygo build -platform windows/amd64 -o "$out"

for f in "$installer" "${app_files[@]}"; do
	[[ -f "$stage/$f" ]] || die "$stage/$f is missing"
done
# The terminal's version is checked where it runs: scripts/smoke-windows.ps1.
helper="internal/deploy/helperbin/bin/phroura-linux-$(go env GOHOSTARCH)"
"$helper" version --json | grep -qF "\"version\":\"$version\"" || die "the helper is not version $version"

cp "$stage/$installer" "$assets/"
(cd "$stage" && python3 -m zipfile -c "../assets/$archive" "${app_files[@]}")
(cd "$assets" && sha256sum "$installer" "$archive" >SHA256SUMS)
ls -l "$assets"
