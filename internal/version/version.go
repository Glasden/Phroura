// Package version holds the version of Phroura, shared by the terminal and
// the helper: both are always built from the same commit (AGENTS.md
// invariant 2), so one value serves both.
package version

// Version is the software version. Release builds set it to the version in
// mygo.json with -ldflags "-X phroura/internal/version.Version=…"
// (scripts/build-release.sh).
var Version = "dev"

// Channel is "dev" in builds of scripts/publish-dev.sh, which update
// themselves from the server they connect to (ADR-0036); empty otherwise.
var Channel = ""
