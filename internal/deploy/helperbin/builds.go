// Package helperbin holds the helper builds embedded in the terminal.
package helperbin

import "embed"

//go:embed bin
var files embed.FS

// Builds returns the available Linux helper builds, keyed by GOARCH.
func Builds() map[string][]byte {
	builds := make(map[string][]byte)
	for _, arch := range []string{"amd64", "arm64"} {
		if b, err := files.ReadFile("bin/glaterm-linux-" + arch); err == nil {
			builds[arch] = b
		}
	}
	return builds
}
