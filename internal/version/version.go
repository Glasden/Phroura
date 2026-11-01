// Package version holds the version of glaterm, shared by the terminal and
// the helper: both are always built from the same commit (AGENTS.md
// invariant 2), so one value serves both.
package version

// Version is the software version. Release builds set it with
// -ldflags "-X glaterm/internal/version.Version=…".
var Version = "0.1.0-dev"
