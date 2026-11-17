//go:build !windows

package main

import (
	"errors"

	"phroura/internal/app"
)

// setWindowIcon does nothing: the icons are resources of the Windows
// executable, the app's only target (DESIGN §9.18).
func (p *platform) setWindowIcon(app.IconState) {}

// trayIcon has no image here, for the same reason: HideToTray minimizes.
func trayIcon(bool) ([]byte, error) { return nil, errors.New("no tray icon") }
