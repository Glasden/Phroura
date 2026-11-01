package sshx

import "testing"

func TestWindowsLoginName(t *testing.T) {
	for in, want := range map[string]string{
		`DESKTOP-X\Alice`:  "alice",
		`CORP\Bob.Smith`:   "bob.smith",
		"Grace":            "grace",
		"":                 "",
		`DESKTOP-X\`:       "",
		`NT AUTHORITY\Ünö`: "ünö",
	} {
		if got := windowsLoginName(in); got != want {
			t.Errorf("windowsLoginName(%q) = %q, want %q", in, got, want)
		}
	}
}
