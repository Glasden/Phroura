// Package claudeagents gives the records Claude Code left of its own subagents and
// workflows (spike S21, sanitized) to the scenarios on the Windows desktop, which run
// far from this directory and put them on a real server. The helper's own tests read
// the same files from disk. Being under testdata, it is part of no build but a test's
// that names it.
package claudeagents

import "embed"

// FS holds the scenarios the desktop's use: each a configuration directory of Claude
// Code's, with one conversation under projects/-home-u-proj.
//
//go:embed running wf-running done wf-done
var FS embed.FS
