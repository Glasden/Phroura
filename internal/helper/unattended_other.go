//go:build !linux

package helper

import (
	"context"
	"errors"

	"phroura/internal/proto"
)

func (s *serveState) serveUnattended() int {
	return s.cli.fail(proto.Errorf(proto.CodeUnsupported, "unattended serve is only supported on Linux"))
}

func (*serveState) scheduleUnattendedCheck(context.Context) {}

func startUnattended(Env, string) error { return errors.ErrUnsupported }
