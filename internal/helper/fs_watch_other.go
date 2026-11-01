//go:build !linux

package helper

import (
	"context"

	"glaterm/internal/proto"
)

func newWatchBackend(ctx context.Context, p proto.FSWatchParams) (watchBackend, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "filesystem watching requires Linux")
}
