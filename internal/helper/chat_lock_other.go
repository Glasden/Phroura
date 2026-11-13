//go:build !linux

package helper

import (
	"context"
	"phroura/internal/proto"
	"time"
)

type chatPaneLock struct{}

func (*chatPaneLock) Close() error         { return nil }
func (*chatPaneLock) lastClear() time.Time { return time.Time{} }
func (*chatPaneLock) recordClear(time.Time) error {
	return proto.Errorf(proto.CodeUnsupported, "chat actions are unavailable")
}
func (*serveState) lockChatPane(int) (*chatPaneLock, bool, error) {
	return nil, false, proto.Errorf(proto.CodeUnsupported, "chat actions are unavailable")
}
func (*serveState) cleanupChatLocks(context.Context, time.Time) {}
