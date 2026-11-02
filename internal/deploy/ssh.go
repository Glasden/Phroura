package deploy

import (
	"bytes"
	"context"
	"errors"
	"io"

	"golang.org/x/crypto/ssh"
)

type sshExecutor struct{ client *ssh.Client }

// openSession can abandon channel creation without closing the shared SSH
// connection. A late channel is closed by the goroutine that created it.
// If the peer never replies, goroutines blocked inside x/crypto/ssh can
// survive until the SSH connection closes. Ensure still returns on context
// cancellation or timeout and never closes the shared connection.
func openSession(ctx context.Context, client *ssh.Client) (*ssh.Session, error) {
	type result struct {
		session *ssh.Session
		err     error
	}
	done := make(chan result)
	go func() {
		s, err := client.NewSession()
		select {
		case done <- result{s, err}:
		case <-ctx.Done():
			if s != nil {
				s.Close()
			}
		}
	}()
	select {
	case r := <-done:
		return r.session, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type limitedOutput struct {
	bytes.Buffer
	limit    int
	exceeded chan struct{}
}

func (w *limitedOutput) Write(b []byte) (int, error) {
	if len(b) > w.limit-w.Len() {
		if w.exceeded != nil {
			select {
			case w.exceeded <- struct{}{}:
			default:
			}
		}
		return 0, errors.New("exec stdout exceeds size limit")
	}
	return w.Buffer.Write(b)
}

func (ex sshExecutor) Run(ctx context.Context, command string, limit int) ([]byte, error) {
	s, err := openSession(ctx, ex.client)
	if err != nil {
		return nil, err
	}
	out := &limitedOutput{limit: limit, exceeded: make(chan struct{}, 1)}
	s.Stdout, s.Stderr = out, io.Discard
	done := make(chan error, 1)
	go func() { defer s.Close(); done <- s.Run(command) }()
	select {
	case err := <-done:
		return out.Bytes(), err
	case <-out.exceeded:
		go s.Close()
		return nil, errors.New("exec stdout exceeds size limit")
	case <-ctx.Done():
		go s.Close()
		return nil, ctx.Err()
	}
}
