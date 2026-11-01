//go:build !windows

package sshx

import (
	"os"
	"os/user"
)

// localUser returns the current user's login name.
func localUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}
