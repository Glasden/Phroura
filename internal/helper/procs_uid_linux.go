package helper

import (
	"os"
	"syscall"
)

func processOwnedBy(info os.FileInfo, e Env) bool {
	uid := 0
	if e.Getuid != nil {
		uid = e.Getuid()
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(uid)
}
