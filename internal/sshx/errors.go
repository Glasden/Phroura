package sshx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ConnectError reports a failed TCP connection (including a ProxyJump channel)
// or a TCP/handshake timeout. AuthStarted is conservatively true once the first
// host key check succeeds, before the server can receive even "none" auth. A
// retry after that point could count as another failed login and trigger fail2ban.
type ConnectError struct {
	Addr        string // host:port of the failed hop
	Timeout     bool
	Duration    time.Duration // actual timeout budget selected for this hop
	AuthStarted bool
	Err         error
}

func (e *ConnectError) Error() string {
	if e.Timeout {
		return fmt.Sprintf("ssh: connect to %s: timed out after %s: %v", e.Addr, e.Duration, e.Err)
	}
	return fmt.Sprintf("ssh: connect to %s: %v", e.Addr, e.Err)
}

func (e *ConnectError) Unwrap() error { return e.Err }

// AuthenticationError reports failure after the initial host key check succeeds,
// including when the server offers no supported authentication method.
// Files contains only local key file names (paths), never their contents.
type AuthenticationError struct {
	Target string // user@host:port
	Files  []string
	Err    error
}

func (e *AuthenticationError) Error() string {
	if len(e.Files) == 0 {
		return fmt.Sprintf("ssh: authentication as %s failed (no keys offered; the server may not accept public key authentication): %v", e.Target, e.Err)
	}
	return fmt.Sprintf("ssh: authentication as %s failed (offered keys: %s): %v",
		e.Target, strings.Join(e.Files, ", "), e.Err)
}

func (e *AuthenticationError) Unwrap() error { return e.Err }

// Retryable classifies reconnect failures, including wrapped ProxyJump errors.
// ConnectError before authentication (TCP refusal, unreachable host, DNS failure,
// TCP timeout or initial key exchange timeout) and HandshakeError are retryable:
// even "none" authentication cannot have reached the failing hop. Channel-open
// refusals are terminal unless the jump host reports ssh.ConnectionFailed;
// configuration errors and unknown dial errors are never ConnectError.
// AuthenticationError and ConnectError after authentication starts are terminal
// to avoid fail2ban. UnknownHostError, HostKeyMismatchError and NoIdentityError
// require user intervention. Cancellation, nil and all unrecognized errors
// (including configuration, known_hosts I/O and host certificate errors) fail
// closed. A caller's context deadline is terminal too; only a timeout classified
// by Dial as ConnectError may be retried.
func Retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var auth *AuthenticationError
	var unknown *UnknownHostError
	var mismatch *HostKeyMismatchError
	var noID *NoIdentityError
	if errors.As(err, &auth) || errors.As(err, &unknown) || errors.As(err, &mismatch) || errors.As(err, &noID) {
		return false
	}
	var connect *ConnectError
	if errors.As(err, &connect) {
		return !connect.AuthStarted
	}
	var handshake *HandshakeError
	return errors.As(err, &handshake) && !errors.Is(err, context.DeadlineExceeded)
}
