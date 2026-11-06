//go:build !windows

package main

import "errors"

// setWindowIconLit does nothing: the lit icon is a resource of the Windows
// executable, the app's only target (DESIGN §9.18).
func (p *platform) setWindowIconLit(bool) {}

// trayIcon has no image here, for the same reason: HideToTray minimizes.
func trayIcon(bool) ([]byte, error) { return nil, errors.New("no tray icon") }
