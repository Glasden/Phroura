//go:build !linux

package helper

import (
	"path"
	"strconv"

	"glaterm/internal/proto"
)

func (e Env) shmDir() string {
	root := e.ShmRoot
	if root == "" {
		root = "/dev/shm"
	}
	uid := 0
	if e.Getuid != nil {
		uid = e.Getuid()
	}
	return path.Join(root, "glaterm-"+strconv.Itoa(uid))
}
func (s *serveState) storeSecret(p proto.SecretStoreParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "secret storage requires Linux")
}
func (s *serveState) deleteSecret(p proto.SecretDeleteParams) (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "secret storage requires Linux")
}
func (s *serveState) listSecrets() (any, error) {
	return nil, proto.Errorf(proto.CodeUnsupported, "secret storage requires Linux")
}
func (s *serveState) cleanupSecrets(sessions map[string]bool)       {}
func (s *serveState) cleanupSecretsLocked(sessions map[string]bool) {}
