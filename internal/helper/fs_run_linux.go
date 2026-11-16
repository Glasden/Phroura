//go:build linux

package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"runtime"
	"syscall"
	"unsafe"

	"phroura/internal/proto"
)

const fsRunSupported = true
const fsOPath = 0x200000 // Linux O_PATH, also available on arm64.
const fsMaxProtectedDepth = 256

type fsDir struct{ *os.File }

func (d *fsDir) OpenDir(name string) (*fsDir, error) {
	return d.openDir(name, syscall.O_RDONLY)
}

func (d *fsDir) openDir(name string, access int) (*fsDir, error) {
	fd, err := syscall.Openat(int(d.Fd()), name, access|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	runtime.KeepAlive(d)
	if err != nil {
		return nil, err
	}
	return &fsDir{os.NewFile(uintptr(fd), name)}, nil
}

func (d *fsDir) Lstat(name string) (os.FileInfo, error) {
	// O_PATH|O_NOFOLLOW obtains the link itself without opening a FIFO or
	// device for I/O, and fstat identifies the pinned inode.
	fd, err := syscall.Openat(int(d.Fd()), name, fsOPath|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	runtime.KeepAlive(d)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	return f.Stat()
}

func (d *fsDir) Remove(name string, directory bool) error {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	flags := uintptr(0)
	if directory {
		flags = 0x200 /* AT_REMOVEDIR */
	}
	_, _, errno := syscall.Syscall(syscall.SYS_UNLINKAT, d.Fd(), uintptr(unsafe.Pointer(p)), flags)
	runtime.KeepAlive(d)
	if errno != 0 {
		return errno
	}
	return nil
}

// Resolve the selected item's parent normally, including symlinks. All
// operations on the selected item and its descendants use this pinned handle.
func fsOpenParent(ctx context.Context, absolute string) (*fsDir, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return fsOpenDirectory(path.Dir(absolute))
}

func fsOpenDirectory(name string) (*fsDir, error) {
	f, err := os.OpenFile(name, fsOPath|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return &fsDir{f}, nil
}

func fsDirectoryIdentity(info os.FileInfo) (fsFileID, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fsFileID{}, false
	}
	return fsFileID{dev: uint64(stat.Dev), ino: uint64(stat.Ino)}, true
}

// Walk from the resolved home handle through actual parents. This recognizes
// aliases and bind mounts by identity without trusting path spellings.
func fsCollectProtected(ctx context.Context, home string) (fsProtected, error) {
	dir, err := fsOpenDirectory(home)
	if err != nil {
		return nil, err
	}
	defer func() { dir.Close() }()
	protected := make(fsProtected)
	for range fsMaxProtectedDepth {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		info, err := dir.Stat()
		if err != nil {
			return nil, err
		}
		id, ok := fsDirectoryIdentity(info)
		if !ok {
			return nil, os.ErrInvalid
		}
		if _, seen := protected[id]; seen {
			return nil, os.ErrInvalid
		}
		protected[id] = struct{}{}
		parent, err := dir.openDir("..", fsOPath)
		if err != nil {
			return nil, err
		}
		parentInfo, err := parent.Stat()
		if err != nil {
			parent.Close()
			return nil, err
		}
		if os.SameFile(info, parentInfo) {
			parent.Close()
			return protected, nil
		}
		dir.Close()
		dir = parent
	}
	return nil, os.ErrInvalid
}

func fsSameDevice(a, b os.FileInfo) bool {
	x, ok1 := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && x.Dev == y.Dev
}

func fsErrorReason(err error) string {
	switch {
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return proto.FSFailPermission
	case errors.Is(err, syscall.EBUSY):
		return proto.FSFailBusy
	default:
		return proto.FSFailIO
	}
}
