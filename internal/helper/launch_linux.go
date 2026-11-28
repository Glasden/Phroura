package helper

import (
	"errors"
	"os"
	"path"
	"syscall"
)

// Pin the directory descriptor throughout each operation. NOFOLLOW and fstat
// check the opened object, so a path swap cannot redirect reads or writes.
type launchDirectory struct {
	*os.File
	uid int
}

func (c *cli) launchDir(create bool) (*launchDirectory, error) {
	return openLaunchDirectory(c.env, create)
}

func openLaunchDirectory(env Env, create bool) (*launchDirectory, error) {
	home, err := env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	fd, err := syscall.Openat(int(parent.Fd()), ".phroura", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) && create {
		if err = syscall.Mkdirat(int(parent.Fd()), ".phroura", 0700); err != nil && !errors.Is(err, syscall.EEXIST) {
			return nil, err
		}
		fd, err = syscall.Openat(int(parent.Fd()), ".phroura", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), ".phroura")
	info, err := f.Stat()
	if err != nil || !processOwnedBy(info, env) {
		f.Close()
		return nil, os.ErrPermission
	}
	uid := 0
	if env.Getuid != nil {
		uid = env.Getuid()
	}
	return &launchDirectory{File: f, uid: uid}, nil
}

func (d *launchDirectory) open(name string) (*os.File, error) {
	fd, err := syscall.Openat(int(d.Fd()), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Uid != uint32(d.uid) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (d *launchDirectory) lock() error {
	for {
		err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

func (d *launchDirectory) write(name string, b []byte) error {
	// Recheck immediately before publishing; rename replaces the entry itself.
	if f, err := d.open(name); err == nil {
		f.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(fdPath(d.File), "."+name+"-*")
	if err != nil {
		return err
	}
	temp := path.Base(f.Name())
	defer syscall.Unlinkat(int(d.Fd()), temp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	_, writeErr := f.Write(b)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return syscall.Renameat(int(d.Fd()), temp, int(d.Fd()), name)
}
