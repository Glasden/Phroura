package main

import "golang.org/x/sys/windows"

func downloadsDirectory() string {
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil && dir != "" {
		return dir
	}
	return fallbackDownloadsDirectory()
}
