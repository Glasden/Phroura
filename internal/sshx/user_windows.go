package sshx

import (
	"os"
	"os/user"
)

// localUser returns the default remote user: the current account's name as
// OpenSSH for Windows sends it (windowsLoginName).
func localUser() string {
	if u, err := user.Current(); err == nil {
		if name := windowsLoginName(u.Username); name != "" {
			return name
		}
	}
	return windowsLoginName(os.Getenv("USERNAME"))
}
