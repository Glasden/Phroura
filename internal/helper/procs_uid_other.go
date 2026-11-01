//go:build !linux

package helper

import "os"

func processOwnedBy(info os.FileInfo, e Env) bool { return false }
