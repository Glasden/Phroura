package sshx

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSessionLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		// What sshd answers past MaxSessions.
		{"sshd", &ssh.OpenChannelError{Reason: ssh.ConnectionFailed, Message: "open failed"}, true},
		{"wrapped", fmt.Errorf("open session: %w", &ssh.OpenChannelError{Reason: ssh.ConnectionFailed}), true},
		{"shortage", &ssh.OpenChannelError{Reason: ssh.ResourceShortage}, true},
		{"policy", &ssh.OpenChannelError{Reason: ssh.Prohibited}, false},
		{"unknown channel type", &ssh.OpenChannelError{Reason: ssh.UnknownChannelType}, false},
		{"other", errors.New("EOF"), false},
		{"nil", nil, false},
	} {
		if got := SessionLimit(tc.err); got != tc.want {
			t.Errorf("%s: SessionLimit = %v, want %v", tc.name, got, tc.want)
		}
	}
}
