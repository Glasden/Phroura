package drive

import (
	"os"

	"golang.org/x/sys/windows"
)

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	enumWindows = user32.NewProc("EnumWindows")
	findWindow  = user32.NewProc("FindWindowExW")
	classLong   = user32.NewProc("GetClassLongPtrW")
	postMessage = user32.NewProc("PostMessageW")
	sendMessage = user32.NewProc("SendMessageW")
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

// WindowHasOwnIcon reports whether a window of the app was given an icon other
// than its class's with WM_SETICON. It only reads, the window's handle and not
// what the taskbar shows, which may keep an icon the window no longer has.
func (a *App) WindowHasOwnIcon() bool {
	const wmGetIcon, iconBig, gclpHIcon = 0x007F, 1, ^uintptr(13) // -14
	var hwnd uintptr
	for {
		hwnd, _, _ = findWindow.Call(0, hwnd, 0, 0)
		if hwnd == 0 {
			return false
		}
		var owner uint32
		_, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &owner)
		if err != nil || owner != uint32(a.cmd.Process.Pid) || !windows.IsWindowVisible(windows.HWND(hwnd)) {
			continue
		}
		icon, _, _ := sendMessage.Call(hwnd, wmGetIcon, iconBig, 0)
		class, _, _ := classLong.Call(hwnd, gclpHIcon)
		if icon != 0 && icon != class {
			return true
		}
	}
}
