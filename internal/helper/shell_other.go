//go:build !linux

package helper

import (
	"context"
	"os"
)

func shellCanExecute(file string) bool                 { return false }
func waitShellExit(pid int)                            {}
func shellExit(state *os.ProcessState) (*int, string)  { return nil, "" }
func openShellDirectory(name string) (*os.File, error) { return openDirectory(name) }
func shellDirectoryPath(dir *os.File) string           { return dir.Name() }
func (s *serveState) appendShellHistory(context.Context, shellHistoryEntry) error {
	return os.ErrInvalid
}
func (s *serveState) openShellHistory(context.Context, bool) (*os.File, *os.File, error) {
	return nil, nil, os.ErrNotExist
}
func (s *serveState) saveShellOutput(job string, output string) (string, error) {
	return "", os.ErrInvalid
}
