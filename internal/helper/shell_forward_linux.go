package helper

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"syscall"
)

func (s *serveState) saveShellOutput(job, output string) (string, error) {
	base, dir, err := s.shellDirectory(true)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	out, err := shellPrivateDir(dir, "out", s.shellUID(), true)
	if err != nil {
		return "", err
	}
	defer out.Close()
	fd := int(out.Fd())
	prefix := job + "-" + s.cli.env.now().UTC().Format("20060102T150405Z") + "-"
	for range 16 {
		var suffix [2]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return "", err
		}
		name := prefix + hex.EncodeToString(suffix[:]) + ".txt"
		fileFD, err := syscall.Openat(fd, name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
		if errors.Is(err, syscall.EEXIST) {
			continue
		}
		if err != nil {
			return "", err
		}
		file := os.NewFile(uintptr(fileFD), name)
		err = file.Chmod(0600)
		if err == nil {
			_, err = io.WriteString(file, output)
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = syscall.Unlinkat(fd, name)
			return "", err
		}
		return path.Join(base, "out", name), nil
	}
	return "", os.ErrExist
}
