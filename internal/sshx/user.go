package sshx

import "strings"

// windowsLoginName turns the account name Windows reports, "DOMAIN\Alice",
// into the default remote user: without the domain, which a Linux server
// does not know, and in lower case, as OpenSSH for Windows sends it (its
// getpwuid lowercases the name) and as Linux accounts are named.
func windowsLoginName(name string) string {
	if i := strings.LastIndexByte(name, '\\'); i >= 0 {
		name = name[i+1:]
	}
	return strings.ToLower(name)
}
