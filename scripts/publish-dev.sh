#!/usr/bin/env bash
# Builds a committed revision, signs its development update, and publishes it
# to a local directory served to Phroura over SFTP (ADR-0036).
# Run from the repo root: bash scripts/publish-dev.sh [-rev <commit>] [-dir <directory>]
set -euo pipefail

die() {
	echo "publish-dev: $*" >&2
	exit 1
}

rev=main
publish_dir="$HOME/.phroura/updates/windows-amd64"
while [[ $# -gt 0 ]]; do
	case "$1" in
		-rev|-dir)
			[[ $# -ge 2 && -n "$2" ]] || die "$1 needs a value"
			if [[ "$1" == -rev ]]; then rev="$2"; else publish_dir="$2"; fi
			shift 2
			;;
		*) die "usage: bash scripts/publish-dev.sh [-rev <commit>] [-dir <directory>]" ;;
	esac
done

root="$(git rev-parse --show-toplevel)"
[[ "$PWD" == "$root" ]] || die "run from the repository root"
commit="$(git rev-parse --verify --end-of-options "$rev^{commit}")"
short="$(git rev-parse --short=7 "$commit")"
count="$(git rev-list --count "$commit")"
keys="${PHROURA_UPDATE_KEYS:-${XDG_CONFIG_HOME:-$HOME/.config}/mygo/update-keys}"
[[ -f "$keys/mygo-update.key" && -f "$keys/mygo-update.pub" ]] || \
	die "update keys are missing; create them with: go run github.com/egoist/mygo/cmd/mygo keygen"
keys="$(cd "$keys" && pwd -P)"
publish_dir="$(python3 -c 'import os, sys; print(os.path.abspath(sys.argv[1]))' "$publish_dir")"

tmp="$(mktemp -d)"
worktree="$tmp/source"
out="$tmp/output"
archive_tmp=
published_tmp=
manifest_tmp=
cleanup() {
	local result=$?
	trap - EXIT
	if [[ -d "$worktree" ]]; then
		git -C "$root" worktree remove --force "$worktree" || result=1
	fi
	[[ -z "$archive_tmp" ]] || rm -f -- "$archive_tmp"
	[[ -z "$published_tmp" ]] || rm -f -- "$published_tmp"
	[[ -z "$manifest_tmp" ]] || rm -f -- "$manifest_tmp"
	rm -rf -- "$tmp"
	exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
git worktree add --detach "$worktree" "$commit"

# Read configuration and history only from the detached, committed source.
version="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["version"] + "-main." + sys.argv[2])' "$worktree/mygo.json" "$count")"
[[ "$version" =~ ^[0-9A-Za-z.-]+$ && "$version" != *..* ]] || die "invalid development version"
python3 - "$worktree" "$publish_dir" "$keys/mygo-update.pub" "$version" "$commit" <<'PY'
import json
import pathlib
import re
import subprocess
import sys

source, destination, public_key, version, commit = sys.argv[1:]
source = pathlib.Path(source)
record = pathlib.Path(destination) / "published.json"
previous = json.loads(record.read_text()) if record.exists() else {}
last = previous.get("commit")
if last and not re.fullmatch(r"[0-9a-f]{40,64}", last):
    sys.exit("publish-dev: invalid commit in published.json")

def git(*args):
    return subprocess.check_output(["git", "-C", str(source), *args], text=True).strip()

if last:
    revision_range = f"{last}..{commit}"
    total = int(git("rev-list", "--count", revision_range))
    notes = git("log", "-30", "--format=- %s (%h)", revision_range)
    if total > 30:
        notes += f"\n\n还有 {total - 30} 个提交"
    if not notes:
        # Rebuilding the same commit must still give mygo a nonempty section.
        notes = git("log", "-1", "--format=- %s (%h)", commit)
else:
    notes = git("log", "-1", "--format=- %s (%h)", commit)
changelog = source / "DEV-CHANGELOG.md"
changelog.write_text(f"## {version}\n\n{notes}\n")
config_file = source / "mygo.json"
config = json.loads(config_file.read_text())
config["version"] = version
config["updates"] = {
    "publicKey": pathlib.Path(public_key).read_text().strip(),
    "url": "https://updates.phroura.invalid/dev",
    "deltas": 0,
    "changelog": str(changelog),
}
config_file.write_text(json.dumps(config, ensure_ascii=False, indent=2) + "\n")
PY

(
	cd "$worktree"
	PHROURA_VERSION="$version+$short" bash scripts/build-helpers.sh
	# Do not allow shell tracing to expose the signing key, including with bash -x.
	set +x
	MYGO_UPDATER_PRIVATE_KEY="$(cat "$keys/mygo-update.key")" \
		MYGO_LDFLAGS="-X phroura/internal/version.Version=$version+$short -X phroura/internal/version.Channel=dev" \
		go run github.com/egoist/mygo/cmd/mygo build -platform windows/amd64 -skip-installer -o "$out"
)

# mygo writes update artifacts next to the executable in <out>/windows-amd64.
stage="$out/windows-amd64"
manifest=update-windows-amd64.json
archive="phroura-$version-windows-amd64.tar.gz"
[[ -f "$stage/$manifest" ]] || die "missing $manifest in $stage"
[[ -f "$stage/$archive" ]] || die "missing $archive in $stage"
python3 - "$stage/$manifest" "$version" "$archive" <<'PY'
import json
import sys

filename, version, archive = sys.argv[1:]
manifest = json.load(open(filename))
if manifest["version"] != version:
    sys.exit("publish-dev: manifest version does not match the build")
if manifest["url"] != "https://updates.phroura.invalid/dev/" + archive:
    sys.exit("publish-dev: manifest URL does not match the archive")
PY

mkdir -p -- "$publish_dir"
previous="$(python3 - "$publish_dir/$manifest" "$version" <<'PY'
import json
import pathlib
import re
import sys

manifest = pathlib.Path(sys.argv[1])
version = json.loads(manifest.read_text())["version"] if manifest.exists() else ""
if version and (not re.fullmatch(r"[0-9A-Za-z.-]+", version) or ".." in version):
    sys.exit("publish-dev: invalid previous version")
print(version if version != sys.argv[2] else "")
PY
)"
archive_tmp="$(mktemp "$publish_dir/.archive.XXXXXX")"
cp -- "$stage/$archive" "$archive_tmp"
chmod 644 "$archive_tmp"
mv -f -- "$archive_tmp" "$publish_dir/$archive"
archive_tmp=

# The manifest after its archive: every visible manifest already has its
# archive. The record of what was published after the manifest, so that the
# next notes start where the last published ones ended.
manifest_tmp="$(mktemp "$publish_dir/.manifest.XXXXXX")"
cp -- "$stage/$manifest" "$manifest_tmp"
chmod 644 "$manifest_tmp"
mv -f -- "$manifest_tmp" "$publish_dir/$manifest"
manifest_tmp=

published_tmp="$(mktemp "$publish_dir/.published.XXXXXX")"
python3 - "$version" "$commit" >"$published_tmp" <<'PY'
import json
import sys
print(json.dumps({"version": sys.argv[1], "commit": sys.argv[2]}))
PY
chmod 644 "$published_tmp"
mv -f -- "$published_tmp" "$publish_dir/published.json"
published_tmp=

python3 - "$publish_dir" "$archive" "$previous" <<'PY'
import pathlib
import re
import sys

directory, current, previous = sys.argv[1:]
archives = [p for p in pathlib.Path(directory).iterdir()
            if re.fullmatch(r"phroura-[0-9A-Za-z.-]+-windows-amd64\.tar\.gz", p.name)
            and p.is_file() and p.name != current]
# When republishing the same commit, retain the earlier archive as well.
keep = f"phroura-{previous}-windows-amd64.tar.gz" if previous else ""
if not keep and archives:
    keep = max(archives, key=lambda p: p.stat().st_mtime_ns).name
for archive in archives:
    if archive.name != keep:
        archive.unlink()
PY

echo "Version: $version"
echo "Commit: $commit"
echo "Directory: $publish_dir"
