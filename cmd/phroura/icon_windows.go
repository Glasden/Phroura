package main

import (
	"log"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"phroura/internal/app"
	"phroura/internal/ui/locales"
)

// The icon groups in rsrc_windows_amd64.syso (scripts/appicon/build.py).
const (
	idleIconGroup    = 1
	litIconGroup     = 2
	badgeIconGroup   = 3
	updatedIconGroup = 4
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procDestroyIcon      = user32.NewProc("DestroyIcon")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procLoadIconW        = user32.NewProc("LoadIconW")
	procLoadImageW       = user32.NewProc("LoadImageW")
	procSendMessageW     = user32.NewProc("SendMessageW")

	procCoCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

	clsidTaskbarList = windows.GUID{Data1: 0x56fdf344, Data2: 0xfd6d, Data3: 0x11d0, Data4: [8]byte{0x95, 0x8a, 0x00, 0x60, 0x97, 0xc9, 0xa0, 0x90}}
	iidITaskbarList3 = windows.GUID{Data1: 0xea1afb91, Data2: 0x9e28, Data3: 0x4b86, Data4: [8]byte{0x90, 0xe9, 0x9e, 0x9f, 0x8a, 0x5e, 0xef, 0xaf}}
)

// setWindowIcon gives the window the lit icon and its taskbar button the red
// badge, or the idle icon and the gray badge or none (DESIGN §9.18). A button
// pinned to the taskbar, or of a window started from a shortcut, shows the
// shortcut's icon whatever the window's: only the badge shows there, and that
// is how most start the app (ADR-0070).
//
// Both icons are loaded and used as mygo uses the idle one for its window
// classes, one shared handle (never destroyed) for both sizes, so that Windows
// picks the same size from either group and only the flame changes.
// Window.SetIcon would scale a single PNG instead, and its nil for the idle one
// sends a null handle, for which the taskbar button keeps showing the lit icon.
// None of this activates the window.
func (p *platform) setWindowIcon(state app.IconState) {
	module, err := exeModule()
	if err != nil {
		log.Printf("app icon failed (%T)", err)
		return
	}
	hwnd := p.win.NativeHandle()
	setBadge(hwnd, module, state)
	group := uintptr(idleIconGroup)
	if state == app.IconLit {
		group = litIconGroup
	}
	icon, _, _ := procLoadIconW.Call(module, group)
	if icon == 0 {
		log.Printf("app icon %d not found", group)
		return
	}
	const wmSetIcon, iconSmall, iconBig = 0x0080, 0, 1
	procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, icon)
	procSendMessageW.Call(hwnd, wmSetIcon, iconBig, icon)
}

// trayIcon returns the PNG the tray's icon shows, of the same groups as the
// window's, at the size of the taskbar's small icons. mygo takes an icon only
// as a PNG, and the groups hold PNGs (scripts/appicon/build.py).
func trayIcon(lit bool) ([]byte, error) {
	module, err := exeModule()
	if err != nil {
		return nil, err
	}
	m := windows.Handle(module)
	group := windows.ResourceID(idleIconGroup)
	if lit {
		group = litIconGroup
	}
	info, err := windows.FindResource(m, group, windows.RT_GROUP_ICON)
	if err != nil {
		return nil, err
	}
	dir, err := windows.LoadResourceData(m, info)
	if err != nil {
		return nil, err
	}
	const smCxSmIcon = 49
	size, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	id, err := groupIconID(dir, int(size))
	if err != nil {
		return nil, err
	}
	if info, err = windows.FindResource(m, windows.ResourceID(id), windows.RT_ICON); err != nil {
		return nil, err
	}
	return windows.LoadResourceData(m, info)
}

func exeModule() (uintptr, error) {
	var module windows.Handle
	err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module)
	return uintptr(module), err
}

// taskbarList is the shell's ITaskbarList3, of which only these methods are
// called, by their places in its vtable (ShObjIdl_core.h).
type taskbarList struct {
	vtbl *[tbSetOverlayIcon + 1]uintptr
}

const (
	tbHrInit         = 3
	tbSetOverlayIcon = 18
)

var theTaskbar *taskbarList // main thread

// taskbar returns the ITaskbarList3, created on first use, or nil. mygo has
// initialized COM on the main thread, where this runs.
func taskbar() *taskbarList {
	if theTaskbar == nil {
		const clsctxInprocServer = 1
		var tl *taskbarList
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidITaskbarList3)), uintptr(unsafe.Pointer(&tl)))
		if int32(hr) < 0 || tl == nil {
			log.Printf("taskbar unavailable (%#08x)", uint32(hr))
			return nil
		}
		if hr, _, _ := syscall.SyscallN(tl.vtbl[tbHrInit], uintptr(unsafe.Pointer(tl))); int32(hr) < 0 {
			log.Printf("taskbar unavailable (%#08x)", uint32(hr))
			return nil
		}
		theTaskbar = tl
	}
	return theTaskbar
}

// setBadge puts the badge of state on the taskbar button, red or gray, or
// takes it off. Explorer forgets it if it restarts meanwhile; the next change
// puts it back.
func setBadge(hwnd, module uintptr, state app.IconState) {
	tl := taskbar()
	if tl == nil {
		return
	}
	var icon uintptr
	var text *uint16
	if state != app.IconIdle {
		group, words := uintptr(badgeIconGroup), locales.AppIconWaiting()
		if state == app.IconUpdated {
			group, words = updatedIconGroup, locales.AppIconUpdated()
		}
		const imageIcon, smCxSmIcon = 1, 49
		size, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
		icon, _, _ = procLoadImageW.Call(module, group, imageIcon, size, size, 0)
		if icon == 0 {
			log.Printf("badge icon %d not found", group)
			return
		}
		defer procDestroyIcon.Call(icon) // the taskbar keeps a copy
		var err error
		if text, err = windows.UTF16PtrFromString(words); err != nil {
			log.Printf("badge text failed (%T)", err)
			return
		}
	}
	hr, _, _ := syscall.SyscallN(tl.vtbl[tbSetOverlayIcon], uintptr(unsafe.Pointer(tl)), hwnd, icon, uintptr(unsafe.Pointer(text)))
	if int32(hr) < 0 {
		log.Printf("badge failed (%#08x)", uint32(hr))
	}
}
