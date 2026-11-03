package main

import "golang.org/x/sys/windows"

func downloadsDirectory() string {
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil && dir != "" {
		return dir
	}
	return fallbackDownloadsDirectory()
}

// OpenLocal runs on the approved transfer's worker, without marshaling shell I/O
// onto mygo's UI thread.
func (p *platform) OpenLocal(localPath string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(localPath)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
