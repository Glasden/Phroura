//go:build !linux

package helper

// Deployment targets Linux; elsewhere hooks still remain silent.
func (c *cli) writeHookLog(kind, reason, category string) {}
