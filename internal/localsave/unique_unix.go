//go:build !windows

package localsave

import "os"

// A sibling hard link publishes the completed file atomically with no overwrite.
func publishUnique(source, destination string) error { return os.Link(source, destination) }
