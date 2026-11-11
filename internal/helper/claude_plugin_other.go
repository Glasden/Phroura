//go:build !linux

package helper

import "os"

func updateClaudePlugin(string, bool) error { return os.ErrInvalid }
