//go:build !unix

package helper

import (
	"os"

	"phroura/internal/proto"
)

func openChatFile(string, Env) (*os.File, os.FileInfo, string, error) {
	return nil, nil, "", proto.Errorf(proto.CodeUnsupported, "chat files are unsupported")
}
