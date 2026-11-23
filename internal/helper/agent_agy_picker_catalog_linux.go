package helper

import (
	"os"
	"path"
)

// /proc/<pid>/exe refers to the running file, including after an upgrade.
// O_PATH pins execute-only files too.
func pinAgyPickerExecutable(proc string, want os.FileInfo) *os.File {
	f, err := os.OpenFile(path.Join(proc, "exe"), fsOPath, 0)
	if err != nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil || !sameAgyExecutable(want, info) {
		f.Close()
		return nil
	}
	return f
}
