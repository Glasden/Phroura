package fsx

import (
	"context"
	"io"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// openSession can abandon channel creation without closing the shared SSH
// connection. A late channel is closed by the goroutine that created it.
// If the peer never replies, goroutines blocked inside x/crypto/ssh can
// survive until the SSH connection closes. Connect still returns on context
// cancellation or timeout and never closes the shared connection.
// Client therefore shares one pending Connect, using its lifetime context;
// individual waiters must not cancel it and start replacement channel opens.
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

// Connect opens a dedicated SFTP session on client. Its cleanup closes local
// pipes before the SSH channel, so an unresponsive peer cannot block SFTP I/O.
func Connect(ctx context.Context, client *ssh.Client) (*sftp.Client, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s, err := openSession(ctx, client)
	if err != nil {
		return nil, nil, safeError(err)
	}
	// Local pipes let cancellation interrupt SFTP reads and writes even if
	// the peer never acknowledges SSH channel close. Only the dedicated
	// session is closed; the shared SSH connection remains available.
	incoming, incomingWriter := io.Pipe()
	outgoingReader, outgoing := io.Pipe()
	var once sync.Once
	closePipes := func() {
		once.Do(func() {
			incoming.Close()
			incomingWriter.Close()
			outgoingReader.Close()
			outgoing.Close()
			go s.Close()
		})
	}
	type result struct {
		sc  *sftp.Client
		err error
	}
	done := make(chan result)
	go func() {
		wr, err := s.StdinPipe()
		var sc *sftp.Client
		if err == nil {
			var rd, stderr io.Reader
			rd, err = s.StdoutPipe()
			if err == nil {
				stderr, err = s.StderrPipe()
			}
			if err == nil {
				err = s.RequestSubsystem("sftp")
				if err != nil && safeError(err) != ErrClosed {
					err = ErrNoSFTP
				}
			}
			if err == nil {
				go func() { _, _ = io.Copy(io.Discard, stderr) }()
				go func() { _, err := io.Copy(incomingWriter, rd); incomingWriter.CloseWithError(err) }()
				go func() { _, err := io.Copy(wr, outgoingReader); outgoingReader.CloseWithError(err) }()
				sc, err = sftp.NewClientPipe(incoming, outgoing)
			}
		}
		select {
		case done <- result{sc, err}:
		case <-ctx.Done():
			if sc != nil {
				sc.Close()
			}
		}
	}()
	select {
	case r := <-done:
		if ctx.Err() != nil {
			closePipes()
			if r.sc != nil {
				go r.sc.Close()
			}
			return nil, nil, ctx.Err()
		}
		if r.err != nil {
			closePipes()
			return nil, nil, safeError(r.err)
		}
		return r.sc, func() { closePipes(); _ = r.sc.Close() }, nil
	case <-ctx.Done():
		closePipes()
		return nil, nil, ctx.Err()
	}
}
