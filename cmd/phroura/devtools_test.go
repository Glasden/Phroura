package main

import (
	"testing"

	"github.com/egoist/mygo"
)

// The inspector takes Ctrl+Shift+C before the terminal does: it stays off
// unless PHROURA_DEVTOOLS=1 asks for it.
func TestDevToolsOffByDefault(t *testing.T) {
	for env, want := range map[string]mygo.DevTools{
		"":     mygo.DevToolsDisabled,
		"0":    mygo.DevToolsDisabled,
		"true": mygo.DevToolsDisabled,
		"1":    mygo.DevToolsEnabled,
	} {
		if got := devTools(env); got != want {
			t.Errorf("devTools(%q) = %v, want %v", env, got, want)
		}
	}
}
