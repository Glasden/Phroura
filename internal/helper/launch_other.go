//go:build !linux

package helper

import "os"

// The helper ships for Linux; other platforms fail closed for private settings.
type launchDirectory struct{ *os.File }

func (*cli) launchDir(bool) (*launchDirectory, error)         { return nil, os.ErrPermission }
func openLaunchDirectory(Env, bool) (*launchDirectory, error) { return nil, os.ErrPermission }
func (*launchDirectory) open(string) (*os.File, error)        { return nil, os.ErrPermission }
func (*launchDirectory) lock() error                          { return os.ErrPermission }
func (*launchDirectory) write(string, []byte) error           { return os.ErrPermission }
