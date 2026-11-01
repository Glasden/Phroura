//go:build e2e

package main

// The automation plugin lets another process drive the app through the
// socket MYGO_AUTOMATION names: test builds only (AGENTS.md verification
// level 4).
import _ "github.com/egoist/mygo/plugins/automation"
