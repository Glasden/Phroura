package drive

import (
	"errors"
	"hash/fnv"
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	enumWindows = user32.NewProc("EnumWindows")
	findWindow  = user32.NewProc("FindWindowExW")
	classLong   = user32.NewProc("GetClassLongPtrW")
	postMessage = user32.NewProc("PostMessageW")
	sendMessage = user32.NewProc("SendMessageW")

	notifyIconRect = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconGetRect")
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

// windowOfClass finds the process's first window of a class of mygo's (mygo
// internal/windows/app.go), showing or not.
func (a *App) windowOfClass(name string) (uintptr, error) {
	class, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	var hwnd uintptr
	for {
		hwnd, _, _ = findWindow.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return 0, errors.New("the app has no window of class " + name)
		}
		var owner uint32
		if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &owner); err == nil && owner == uint32(a.cmd.Process.Pid) {
			return hwnd, nil
		}
	}
}

// appWindow finds mygo's hidden window of the process, which owns its tray icons.
func (a *App) appWindow() (uintptr, error) { return a.windowOfClass("MyGoApp") }

// CloseHidden asks the app's window to close though it is hidden, as another
// program may: RequestClose asks only the windows that show.
func (a *App) CloseHidden() error {
	hwnd, err := a.windowOfClass("MyGoWindow")
	if err != nil {
		return err
	}
	if ok, _, err := postMessage.Call(hwnd, 0x0010 /* WM_CLOSE */, 0, 0); ok == 0 {
		return err
	}
	return nil
}

// trayNumber is the number mygo gives the tray icon of an ID (mygo
// internal/windows/tray.go).
func trayNumber(id string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(id))
	return h.Sum32() | 1<<31
}

// ClickTrayIcon tells the app that the user clicked its tray icon of id, by the
// message the notification area sends then (mygo internal/windows/tray.go):
// clicking the icon itself would mean clicking on the user's desktop. Unlike the
// user's click, this gives the app no right to the foreground.
func (a *App) ClickTrayIcon(id string) error {
	hwnd, err := a.appWindow()
	if err != nil {
		return err
	}
	const wmAppTray, wmLButtonUp = 0x8000 + 3, 0x0202
	if ok, _, err := postMessage.Call(hwnd, wmAppTray, uintptr(trayNumber(id)), wmLButtonUp); ok == 0 {
		return err
	}
	return nil
}

// TrayIconShown reports whether the notification area holds the app's tray
// icon of id, whether on the taskbar or in its overflow.
func (a *App) TrayIconShown(id string) bool {
	hwnd, err := a.appWindow()
	if err != nil {
		return false
	}
	ident := struct { // NOTIFYICONIDENTIFIER
		Size uint32
		Wnd  uintptr
		ID   uint32
		GUID windows.GUID
	}{Wnd: hwnd, ID: trayNumber(id)}
	ident.Size = uint32(unsafe.Sizeof(ident))
	var r windows.Rect
	hr, _, _ := notifyIconRect.Call(uintptr(unsafe.Pointer(&ident)), uintptr(unsafe.Pointer(&r)))
	return int32(hr) >= 0
}

// HoldFile opens path for this process alone until release, which may be called
// more than once. It fails while another process has the file.
func HoldFile(path string) (release func(), err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if h == windows.InvalidHandle {
		return nil, err
	}
	return sync.OnceFunc(func() { windows.CloseHandle(h) }), nil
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
