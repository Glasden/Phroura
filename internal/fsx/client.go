// Package fsx provides bounded access to server files over SFTP. Writes are
// limited to exclusive uploads, file creation and replacement, directory
// creation, rename/move, permission changes and removal.
package fsx

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Options struct {
	IdleTimeout time.Duration // Defaults to 60 seconds.
	Logf        func(format string, args ...any)
	// Dial replaces Connect in tests. Its context belongs to Client, not to
	// any one operation: canceling a waiter must not abandon channel creation.
	// 自定义 Dial 用 NewClientPipe 创建 client，以施加目录预算。
	// Cleanup must interrupt client I/O;
	// close the underlying transport before closing the SFTP client.
	Dial func(ctx context.Context) (*sftp.Client, func(), error)
}

type Client struct {
	mu      sync.Mutex
	o       Options
	current *session
	closed  bool
}

type session struct {
	ready   chan struct{}
	done    chan struct{}
	cancel  context.CancelFunc
	sc      *sftp.Client
	cleanup func()
	err     error
	active  int
	timer   *time.Timer
	idle    uint64
	homeMu  sync.Mutex
	home    string
}

func New(client *ssh.Client, o Options) *Client {
	if o.IdleTimeout <= 0 {
		o.IdleTimeout = time.Minute
	}
	if o.Dial == nil {
		o.Dial = func(ctx context.Context) (*sftp.Client, func(), error) { return Connect(ctx, client) }
	}
	return &Client{o: o}
}

// retireLocked never waits for network I/O, including a pending Dial.
func (c *Client) retireLocked(s *session) {
	if c.current != s {
		return
	}
	c.current = nil
	if s.timer != nil {
		s.timer.Stop()
	}
	close(s.done)
	s.cancel()
	if s.cleanup != nil {
		go s.cleanup()
	}
}

func (c *Client) idleLocked(s *session) {
	s.idle++
	idle := s.idle
	s.timer = time.AfterFunc(c.o.IdleTimeout, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.current == s && s.active == 0 && s.idle == idle {
			c.retireLocked(s)
		}
	})
}

func (c *Client) dial(ctx context.Context, s *session) {
	sc, cleanup, err := c.o.Dial(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != s {
		if cleanup != nil {
			go cleanup()
		}
		return
	}
	if err == nil && (sc == nil || cleanup == nil) {
		err = errIO
	}
	s.sc, s.cleanup, s.err = sc, cleanup, safeError(err)
	close(s.ready)
	if err != nil {
		// Keep the failure until a caller observes it, including when all
		// waiters canceled before Dial returned. No failed transport is kept.
		s.cancel()
		if s.cleanup != nil {
			go s.cleanup()
			s.cleanup = nil
		}
	} else {
		c.idleLocked(s)
	}
}

func (c *Client) acquire(ctx context.Context) (*session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrClosed
	}
	s := c.current
	if s == nil {
		life, cancel := context.WithCancel(context.Background())
		s = &session{ready: make(chan struct{}), done: make(chan struct{}), cancel: cancel}
		c.current = s
		go c.dial(life, s)
	}
	c.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-s.done:
	case <-s.ready:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		// An acquire has not started SFTP I/O. Keep the same pending Dial
		// for later callers, even if no waiters remain. Otherwise every
		// short deadline could leave another NewSession blocked in SSH.
		select {
		case <-s.ready:
			return nil, err
		default:
			return nil, fmt.Errorf("%w: %w", ErrNoSession, err)
		}
	}
	if s.err != nil {
		c.retireLocked(s)
		return nil, s.err
	}
	if c.current != s {
		return nil, ErrClosed
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.idle++
	s.active++
	return s, nil
}

func (c *Client) release(s *session) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s.active--
	if c.current == s && s.active == 0 {
		c.idleLocked(s)
	}
}

// run bounds even SFTP calls without context support. Closing a session wakes
// its other callers with ErrClosed; none of them wait for a blocked peer.
func run[T any](ctx context.Context, c *Client, fn func(*session) (T, error)) (value T, err error) {
	s, err := c.acquire(ctx)
	if err != nil {
		return value, err
	}
	defer c.release(s)
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, err := fn(s)
		done <- result{v, err}
	}()
	select {
	case <-ctx.Done():
		err = ctx.Err()
	case <-s.done:
		err = ErrClosed
	case r := <-done:
		value, err = r.value, safeError(r.err)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	c.mu.Lock()
	if c.current != s && ctx.Err() == nil {
		err = ErrClosed
	}
	if errors.Is(err, ErrClosed) || ctx.Err() != nil {
		c.retireLocked(s)
	}
	c.mu.Unlock()
	if err != nil {
		var zero T
		return zero, err
	}
	return value, nil
}

// Close permanently closes this client without waiting for remote responses.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.current != nil {
		c.retireLocked(c.current)
	}
	return nil
}
