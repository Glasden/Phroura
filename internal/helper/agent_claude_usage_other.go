//go:build !linux

package helper

import (
	"context"

	"phroura/internal/proto"
)

func (*cli) writeClaudeUsage(context.Context, usageRecord, string) {}
func (*cli) readClaudeUsage(context.Context) []proto.AgentUsage    { return nil }
