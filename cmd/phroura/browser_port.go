package main

import (
	"os"
	"strconv"
	"strings"

	"phroura/internal/tunnel"
)

// webViewArgsEnv adds arguments to the browser process WebView2 starts,
// which mygo reads as it creates the environment (internal/windows).
const webViewArgsEnv = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"

// useDebuggingPort starts WebView2 with a DevTools port on a free loopback
// port, for browser control's gateway (ADR-0035, protocol §5.7), and returns
// it; 0 when there is none. Chromium binds the port to 127.0.0.1 only
// (AGENTS.md invariant 5). It must run before the first web view: the port
// is fixed for the browser process's life, so turning browser control on
// takes a restart (§5.3).
func useDebuggingPort() int {
	port, err := tunnel.FreeLoopbackPort()
	if err != nil {
		return 0
	}
	args := strings.TrimSpace(os.Getenv(webViewArgsEnv) + " --remote-debugging-port=" + strconv.Itoa(port))
	if os.Setenv(webViewArgsEnv, args) != nil {
		return 0
	}
	return port
}
