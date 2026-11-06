package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// holdInstanceFile opens path for this process alone, and reports false when
// another process has it. The handle is never closed: Windows closes it as the
// process ends, however it ends, and no child inherits it.
func holdInstanceFile(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if h != windows.InvalidHandle {
		return true, nil
	}
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return false, nil
	}
	return false, err
}
