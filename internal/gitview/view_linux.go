package gitview

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func realDirectory(name string) (string, error) {
	dir, err := os.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())))
}

func bootID() string {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	id := strings.ReplaceAll(strings.TrimSpace(string(data)), "-", "")
	if !validBootID(id) {
		return ""
	}
	return id
}

func pidNamespace() uint64 {
	target, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return 0
	}
	inode, ok := strings.CutPrefix(target, "pid:[")
	inode, closed := strings.CutSuffix(inode, "]")
	value, err := strconv.ParseUint(inode, 10, 64)
	if !ok || !closed || err != nil {
		return 0
	}
	return value
}

func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func writeNewFile(name string, data []byte) error {
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

func openHEAD(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
