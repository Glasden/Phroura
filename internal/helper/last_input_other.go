//go:build !linux

package helper

import (
	"context"
	"time"

	"phroura/internal/proto"
)

func (*serveState) recordChatInput(int)                            {}
func (*serveState) recordTerminalInput(context.Context, int) error { return nil }
func (*serveState) lastChatInput(proto.TmuxSession) time.Time      { return time.Time{} }
func (*serveState) cleanupChatInputs(context.Context, time.Time)   {}
