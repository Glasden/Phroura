//go:build !linux

package helper

import (
	"context"
	"os"

	"phroura/internal/proto"
)

const fsRunSupported = false

type fsDir struct{ *os.File }

func fsOpenParent(context.Context, string) (*fsDir, error) { return nil, os.ErrInvalid }
func (*fsDir) Lstat(string) (os.FileInfo, error)           { return nil, os.ErrInvalid }
func (*fsDir) OpenDir(string) (*fsDir, error)              { return nil, os.ErrInvalid }
func (*fsDir) Remove(string, bool) error                   { return os.ErrInvalid }
func fsSameDevice(os.FileInfo, os.FileInfo) bool           { return false }
func fsErrorReason(error) string                           { return proto.FSFailIO }

func fsCollectProtected(context.Context, string) (fsProtected, error) { return nil, os.ErrInvalid }
func fsDirectoryIdentity(os.FileInfo) (fsFileID, bool)                { return fsFileID{}, false }

func fsOpenDirectory(string) (*fsDir, error) { return nil, os.ErrInvalid }
