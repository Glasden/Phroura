package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"syscall"
)

const shellHistoryFile = "history.jsonl"

func (s *serveState) shellDirectory(create bool) (string, *os.File, error) {
	home, err := s.cli.env.homeDir()
	if err != nil {
		return "", nil, err
	}
	if !path.IsAbs(home) {
		return "", nil, os.ErrInvalid
	}
	parent, err := openDirectory(home)
	if err != nil {
		return "", nil, err
	}
	defer parent.Close()
	uid := s.shellUID()
	base, err := shellPrivateDir(parent, ".phroura", uid, create)
	if err != nil {
		return "", nil, err
	}
	defer base.Close()
	dir, err := shellPrivateDir(base, "shell", uid, create)
	return path.Join(home, ".phroura", "shell"), dir, err
}

func shellPrivateDir(parent *os.File, name string, uid int, create bool) (*os.File, error) {
	fd := int(parent.Fd())
	dir, err := privateDir(fd, name, uid, false)
	if !create || !os.IsNotExist(err) {
		return dir, err
	}
	if err := syscall.Mkdirat(fd, name, 0700); err != nil {
		if os.IsExist(err) {
			return privateDir(fd, name, uid, false)
		}
		return nil, err
	}
	// A restrictive umask may have removed read/search permissions. Pin
	// the newly created directory without following a replacement link.
	pinFD, err := syscall.Openat(fd, name, shellOPath|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	pin := os.NewFile(uintptr(pinFD), name)
	defer pin.Close()
	var stat syscall.Stat_t
	if err := syscall.Fstat(pinFD, &stat); err != nil || stat.Uid != uint32(uid) || stat.Mode&07077 != 0 {
		return nil, os.ErrPermission
	}
	if stat.Mode&07777 != 0700 {
		if err := os.Chmod(fdPath(pin), 0700); err != nil {
			return nil, err
		}
	}
	return privateDir(fd, name, uid, false)
}

func (s *serveState) shellUID() int {
	if s.cli.env.Getuid != nil {
		return s.cli.env.Getuid()
	}
	return os.Getuid()
}

func (s *serveState) openShellHistory(ctx context.Context, create bool) (*os.File, *os.File, error) {
	_, dir, err := s.shellDirectory(create)
	if err != nil {
		return nil, nil, err
	}
	flags := syscall.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	if create {
		flags |= syscall.O_APPEND
	}
	history := path.Join(fdPath(dir), shellHistoryFile)
	for ctx.Err() == nil {
		fd, err := syscall.Openat(int(dir.Fd()), shellHistoryFile, flags, 0600)
		if create && os.IsNotExist(err) {
			if err := createShellHistory(dir, history); err == nil || os.IsExist(err) {
				continue
			} else {
				dir.Close()
				return nil, nil, err
			}
		}
		if err != nil {
			dir.Close()
			return nil, nil, err
		}
		file := os.NewFile(uintptr(fd), shellHistoryFile)
		var stat syscall.Stat_t
		if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode != syscall.S_IFREG|0600 || stat.Uid != uint32(s.shellUID()) {
			file.Close()
			dir.Close()
			return nil, nil, os.ErrPermission
		}
		if err := statsFlock(ctx, file); err != nil {
			file.Close()
			dir.Close()
			return nil, nil, err
		}
		// An appender may have opened the old inode before a trim renamed
		// the replacement. Locking that old inode does not grant write access.
		locked, err := file.Stat()
		if err != nil {
			file.Close()
			dir.Close()
			return nil, nil, err
		}
		current, err := os.Lstat(history)
		if err == nil && os.SameFile(locked, current) {
			return dir, file, nil
		}
		if err != nil && !os.IsNotExist(err) {
			file.Close()
			dir.Close()
			return nil, nil, err
		}
		file.Close()
	}
	dir.Close()
	return nil, nil, ctx.Err()
}

func createShellHistory(dir *os.File, history string) error {
	temp, err := createShellHistoryTemp(dir)
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Close(); err != nil {
		return err
	}
	// Publish the already-private inode exclusively so concurrent openers
	// never see a file whose mode is still restricted by umask.
	return os.Link(temp.Name(), history)
}

func createShellHistoryTemp(dir *os.File) (*os.File, error) {
	temp, err := os.CreateTemp(fdPath(dir), ".history-*")
	if err != nil {
		return nil, err
	}
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		os.Remove(temp.Name())
		return nil, err
	}
	return temp, nil
}

func (s *serveState) appendShellHistory(ctx context.Context, entry shellHistoryEntry) error {
	dir, file, err := s.openShellHistory(ctx, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	defer file.Close()
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if size != 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return trimShellHistory(ctx, dir, file)
}

func trimShellHistory(ctx context.Context, dir, file *os.File) error {
	const (
		highWater = 2400
		keep      = 2000
	)
	var offsets [keep]int64
	var count int
	var start, end int64
	reader := bufio.NewReaderSize(file, 32<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := reader.ReadSlice('\n')
		end += int64(len(data))
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && err != io.EOF {
			return err
		}
		if start != end {
			offsets[count%keep] = start
			count++
			start = end
		}
		if err == io.EOF {
			break
		}
	}
	if count <= highWater {
		return nil
	}
	if _, err := file.Seek(offsets[(count-keep)%keep], io.SeekStart); err != nil {
		return err
	}
	temp, err := createShellHistoryTemp(dir)
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = io.Copy(temp, file)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	fd := int(dir.Fd())
	return syscall.Renameat(fd, path.Base(temp.Name()), fd, shellHistoryFile)
}
