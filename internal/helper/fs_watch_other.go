//go:build !linux

package helper

import (
	"context"
	"os"

	"glaterm/internal/proto"
)

func watchDirectoryIdentity(info os.FileInfo) string { return "" }

func newWatchBackend(ctx context.Context, p proto.FSWatchParams) (watchBackend, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "filesystem watching requires Linux")
}
