//go:build !linux

package helper

import "os"

func pinAgyPickerExecutable(string, os.FileInfo) *os.File { return nil }
