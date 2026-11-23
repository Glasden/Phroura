package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"syscall"
	"time"
)

type statsDirectory struct {
	*statuslineCache
}

func (c *cli) openStatsDir(create bool) (*statsDirectory, error) {
	base, err := c.launchDir(create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	dir, err := privateDir(int(base.Fd()), "stats", base.uid, create)
	if err != nil {
		return nil, err
	}
	return &statsDirectory{&statuslineCache{File: dir, uid: base.uid}}, nil
}

func (d *statsDirectory) name() string { return fdPath(d.File) }

func (d *statsDirectory) atomic(name string, data []byte) error {
	return atomicPrivateFile(d.File, name, data)
}

func (d *statsDirectory) open(name string, appendFile bool) (*os.File, error) {
	if !appendFile {
		return d.statuslineCache.open(name)
	}
	return d.openWrite(name, syscall.O_RDWR|syscall.O_APPEND)
}

func (d *statsDirectory) openWrite(name string, flags int) (*os.File, error) {
	fd, err := syscall.Openat(int(d.Fd()), name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_CREAT, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Mode&07777 != 0600 || stat.Uid != uint32(d.uid) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (d *statsDirectory) locked(ctx context.Context, fn func() error) error {
	// A fresh file description is necessary for flock to serialize goroutines.
	dir, err := os.Open(d.name())
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := statsFlock(ctx, dir); err != nil {
		return err
	}
	return fn()
}

func (d *statsDirectory) scanLock(ctx context.Context) (*os.File, error) {
	f, err := d.openWrite(".scan.lock", syscall.O_RDWR)
	if err != nil {
		return nil, err
	}
	if err := statsFlock(ctx, f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func statsFlock(ctx context.Context, f *os.File) error {
	for ctx.Err() == nil {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		t := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
		case <-t.C:
		}
		t.Stop()
	}
	return ctx.Err()
}

func statsFileIdentity(info os.FileInfo) (dev, ino uint64) {
	s, ok := info.Sys().(*syscall.Stat_t)
	if ok {
		return uint64(s.Dev), uint64(s.Ino)
	}
	return 0, 0
}

func statsOpenTranscript(name string, env Env) (*os.File, os.FileInfo, error) {
	fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path.Base(name))
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !processOwnedBy(info, env) {
		f.Close()
		return nil, nil, os.ErrPermission
	}
	return f, info, nil
}
