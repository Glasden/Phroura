package drive

import (
	"os"

	"golang.org/x/sys/windows"
)

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	enumWindows = user32.NewProc("EnumWindows")
	postMessage = user32.NewProc("PostMessageW")
	// Windows callbacks cannot be freed. Reuse one callback and pass the PID
	// through LPARAM rather than allocating a callback for every App.Close.
	closeWindowCallback = windows.NewCallback(func(hwnd, pid uintptr) uintptr {
		var owner uint32
		_, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &owner)
		if err == nil && owner == uint32(pid) && windows.IsWindowVisible(windows.HWND(hwnd)) {
			// Posting never blocks on the application's window procedure. If a
			// window refuses to close, Close's timeout provides the fallback.
			postMessage.Call(hwnd, 0x0010 /* WM_CLOSE */, 0, 0)
		}
		return 1
	})
)

func closeProcess(process *os.Process) error {
	ok, _, err := enumWindows.Call(closeWindowCallback, uintptr(process.Pid))
	if ok == 0 {
		return err
	}
	return nil
}
