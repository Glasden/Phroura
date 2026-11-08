//go:build unix

package helper

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"phroura/internal/proto"
)

func openChatFile(name string, env Env) (*os.File, os.FileInfo, string, error) {
	if env.Getuid == nil {
		return nil, nil, "", chatNotFound()
	}
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, "", errChatMissing
	}
	if err != nil {
		return nil, nil, "", chatNotFound()
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !processOwnedBy(info, env) {
		f.Close()
		return nil, nil, "", chatNotFound()
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		f.Close()
		return nil, nil, "", proto.Errorf(proto.CodeUnsupported, "chat files are unsupported")
	}
	return f, info, fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}
