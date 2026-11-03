package helper

import (
	"errors"
	"os"

	"phroura/internal/proto"
)

var errNotRegularFile = errors.New(proto.SetupMessageNotRegular)

func openRegularFile(name string) (*os.File, error) { return openFileType(name, 0) }
func openDirectory(name string) (*os.File, error)   { return openFileType(name, os.ModeDir) }

// Check before open so special files cannot block the caller. Check the opened
// descriptor too: the pathname may have changed between Stat and OpenFile.
func openFileType(name string, kind os.FileMode) (*os.File, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode().Type() != kind {
		if kind == 0 {
			return nil, errNotRegularFile
		}
		return nil, os.ErrInvalid
	}
	f, err := os.OpenFile(name, readFileFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Mode().Type() != kind {
		f.Close()
		if kind == 0 {
			return nil, errNotRegularFile
		}
		return nil, os.ErrInvalid
	}
	return f, nil
}
