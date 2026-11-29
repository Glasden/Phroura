//go:build !linux

package helper

import "os"

func (*cli) openClaudeCommandsFile(string) (*os.File, os.FileInfo) { return nil, nil }
