package deploy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"

	"github.com/pkg/sftp"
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

func connectSFTP(ctx context.Context, client *ssh.Client) (*sftp.Client, func(), error) {
	s, err := openSession(ctx, client)
	if err != nil {
		return nil, nil, err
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
		if r.err != nil {
			closePipes()
			return nil, nil, r.err
		}
		return r.sc, func() { closePipes(); _ = r.sc.Close() }, nil
	case <-ctx.Done():
		closePipes()
		return nil, nil, ctx.Err()
	}
}
