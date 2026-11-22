package helper

import (
	"os"
	"path"
	"syscall"
)

func openPresetFile(dir *launchDirectory) (*os.File, error) {
	fd, err := syscall.Openat(int(dir.Fd()), publishedPresetsName, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), publishedPresetsName)
	var stat syscall.Stat_t
	if syscall.Fstat(fd, &stat) != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Uid != uint32(dir.uid) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func writePresetBytes(dir *launchDirectory, data []byte) error {
	if f, err := openPresetFile(dir); err == nil {
		f.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeStandinFile(dir.File, publishedPresetsName, data)
}

func writeStandinFile(dir *os.File, name string, data []byte) error {
	f, err := os.CreateTemp(fdPath(dir), ".standin-*")
	if err != nil {
		return err
	}
	temp := path.Base(f.Name())
	defer syscall.Unlinkat(int(dir.Fd()), temp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return syscall.Renameat(int(dir.Fd()), temp, int(dir.Fd()), name)
}
