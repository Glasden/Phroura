package chanb

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"phroura/internal/proto"
)

func serveCommand(o Options) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	cmd := quote(o.HelperPath) + " " + proto.ServeCommand + " " + proto.ServeStdio
	if o.TmuxSocket != "" {
		cmd += " " + proto.ServeTmuxSocket + " " + quote(o.TmuxSocket)
	}
	return cmd
}

// openSession abandons channel creation without closing the shared SSH client.
// Its creator closes late sessions. As with deploy.openSession, a peer that
// never answers can leave an SSH worker blocked until the shared client closes.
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

// sessionStream closes the session without waiting: x/crypto/ssh sends
// the close under the channel's write lock, which a wedged connection can
// hold, and its streams end only once the peer answers the close, or with
// the SSH connection.
type sessionStream struct {
	io.Reader
	io.Writer
	session *ssh.Session
	once    sync.Once
}

func (s *sessionStream) Close() error {
	s.once.Do(func() { go s.session.Close() })
	return nil
}

func (c *Client) dialSSH(ctx context.Context, client *ssh.Client) (io.ReadWriteCloser, error) {
	if client == nil {
		return nil, errors.New("channel B requires an SSH client")
	}
	s, err := openSession(ctx, client)
	if err != nil {
		return nil, err
	}
	stdin, err := s.StdinPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	stdout, err := s.StdoutPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	stderr, err := s.StderrPipe()
	if err != nil {
		s.Close()
		return nil, err
	}
	stream := &sessionStream{Reader: stdout, Writer: stdin, session: s}
	// stderr is drained, or it would fill the channel's window and stall
	// stdout, but never logged: it carries whatever the login shell's rc
	// files print, which may include secrets (invariant 3).
	go io.Copy(io.Discard, stderr)
	started := make(chan error, 1)
	go func() { started <- s.Start(serveCommand(c.opts)) }()
	select {
	case err := <-started:
		if err != nil {
			stream.Close()
			return nil, err
		}
		return stream, nil
	case <-ctx.Done():
		// Start waits for the exec request's reply, which a peer may never
		// send: it ends with the session or the SSH connection.
		stream.Close()
		return nil, ctx.Err()
	}
}
