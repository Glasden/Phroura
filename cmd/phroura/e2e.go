//go:build e2e

package main

// The automation plugin lets another process drive the app through the
// socket MYGO_AUTOMATION names: test builds only (AGENTS.md verification
// level 4).
import _ "github.com/egoist/mygo/plugins/automation"

// appName keeps a test build's data on this machine apart from the
// installed terminal's, which may be running beside it: mygo names
// %AppData%\<name> and %LocalAppData%\<name>\WebView2 after it. The window
// title carries it, so the taskbar tells the two apart.
const appName = "Phroura E2E"
