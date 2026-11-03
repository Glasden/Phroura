//go:build !linux

package helper

import "phroura/internal/proto"

func (c *cli) localSecret(command string, args []string) int {
	return c.fail(proto.Errorf(proto.CodeUnsupported, "local secrets require Linux"))
}
