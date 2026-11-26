//go:build !linux

package helper

import (
	"context"
	"os"

	"phroura/internal/proto"
)

func watchDirectoryIdentity(info os.FileInfo) string { return "" }

func newWatchBackend(ctx context.Context, p proto.FSWatchParams, viewRoots ...string) (watchBackend, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "filesystem watching requires Linux")
}
