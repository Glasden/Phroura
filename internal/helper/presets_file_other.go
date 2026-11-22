//go:build !linux

package helper

import "os"

func openPresetFile(*launchDirectory) (*os.File, error) { return nil, os.ErrPermission }
func writePresetBytes(*launchDirectory, []byte) error   { return os.ErrPermission }
