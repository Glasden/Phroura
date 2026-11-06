//go:build unix

package drive

import (
	"errors"
	"os"
	"syscall"
)

func closeProcess(process *os.Process) error { return process.Signal(syscall.SIGTERM) }

// WindowHasOwnIcon is for the scenarios on Windows; there is no such icon here.
func (a *App) WindowHasOwnIcon() bool { return false }

// ClickTrayIcon is for the scenarios on Windows.
func (a *App) ClickTrayIcon(string) error { return errors.New("no tray here") }

// CloseHidden is for the scenarios on Windows.
func (a *App) CloseHidden() error { return errors.New("no hidden window here") }

// TrayIconShown is for the scenarios on Windows.
func (a *App) TrayIconShown(string) bool { return false }

// HoldFile is for the scenarios on Windows.
func HoldFile(string) (func(), error) { return nil, errors.New("no exclusive files here") }
