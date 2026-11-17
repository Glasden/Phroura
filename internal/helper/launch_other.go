//go:build !linux

package helper

import "os"

// The helper ships for Linux; other platforms fail closed for private settings.
type launchDirectory struct{ *os.File }

func (*cli) launchDir(bool) (*launchDirectory, error) { return nil, os.ErrPermission }
func (*launchDirectory) open() (*os.File, error)      { return nil, os.ErrPermission }
func (*launchDirectory) lock() error                  { return os.ErrPermission }
func (*launchDirectory) write([]byte) error           { return os.ErrPermission }
func launchFileMissing(err error) bool                { return os.IsNotExist(err) }
