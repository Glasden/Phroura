//go:build !linux

package helper

import (
	"context"

	"phroura/internal/proto"
)

func (s *serveState) inspectSecretEnv(context.Context, proto.SecretEnvInspectParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "env file storage requires Linux")
}

func (s *serveState) writeSecretEnv(proto.SecretEnvWriteParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "env file storage requires Linux")
}
