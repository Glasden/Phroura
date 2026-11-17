//go:build !linux

package helper

import (
	"context"

	"phroura/internal/proto"
)

func (*cli) writeHookState(context.Context, hookSource, []byte, *proto.SessionStatusParams) error {
	return nil
}

func readHookStates(context.Context, Env) []hookStateRecord { return nil }
