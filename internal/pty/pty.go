package pty

import (
	"errors"
	"fmt"
	"io"
	"sync"

	"golang.org/x/crypto/ssh"
)

// PTY is a remote command in a pseudo-terminal; it is the Conn of a mygo
// terminal.Terminal (io.ReadWriteCloser plus Resize(cols, rows int) error,
// which the terminal calls with its grid size).
type PTY struct {
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader

	mu         sync.Mutex // guards cols and rows
	cols, rows int

	closeOnce sync.Once
	closeErr  error

	waitOnce sync.Once
	waitErr  error
}

// Default size of a PTY opened with no size.
const (
	defaultCols = 80
	defaultRows = 24
)

// Open runs command on the server in a pseudo-terminal of cols×rows cells
// (80×24 when either is not positive), with TERM xterm-256color.
func Open(client *ssh.Client, command string, cols, rows int) (*PTY, error) {
	if cols <= 0 || rows <= 0 {
		cols, rows = defaultCols, defaultRows
	}
	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		session.Close()
		return nil, fmt.Errorf("request pty: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		session.Close()
		return nil, fmt.Errorf("stdin: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		session.Close()
		return nil, fmt.Errorf("stdout: %w", err)
	}
	// With a pty the server sends the command's stderr on stdout. No
	// command is the login shell, as ssh without one.
	start := func() error { return session.Start(command) }
	if command == "" {
		start = session.Shell
	}
	if err := start(); err != nil {
		session.Close()
		return nil, fmt.Errorf("start command: %w", err)
	}
	return &PTY{session: session, stdin: stdin, stdout: stdout, cols: cols, rows: rows}, nil
}

// Read reads what the command writes to the terminal. It returns io.EOF once
// the session has ended.
func (p *PTY) Read(b []byte) (int, error) { return p.stdout.Read(b) }

// Write writes to the command's terminal, as typing does.
func (p *PTY) Write(b []byte) (int, error) { return p.stdin.Write(b) }

// Close closes the session, which hangs up the command. It is safe to call
// more than once.
func (p *PTY) Close() error {
	p.closeOnce.Do(func() {
		if err := p.session.Close(); err != nil && !errors.Is(err, io.EOF) {
			p.closeErr = err
		}
	})
	return p.closeErr
}

// Resize tells the server the terminal is now cols×rows cells. Sizes that
// are not positive, and the size the PTY already has, are ignored.
func (p *PTY) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if cols == p.cols && rows == p.rows {
		return nil
	}
	if err := p.session.WindowChange(rows, cols); err != nil {
		return fmt.Errorf("window change: %w", err)
	}
	p.cols, p.rows = cols, rows
	return nil
}

// Wait waits for the remote command to exit and returns its error, as
// ssh.Session.Wait does. It is safe to call more than once, and from more
// than one goroutine.
func (p *PTY) Wait() error {
	p.waitOnce.Do(func() { p.waitErr = p.session.Wait() })
	return p.waitErr
}
