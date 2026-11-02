package fsx

import (
	"context"
	"errors"
	"io"
)

// Download follows symlinks and streams an entire regular file without a size
// limit. It never writes to w after returning, even when canceled.
func (c *Client) Download(ctx context.Context, p string, w io.Writer) (Info, error) {
	p, err := absolute(p)
	if err != nil {
		return Info{}, pathError("download", p, err)
	}
	s, err := c.acquire(ctx)
	if err != nil {
		return Info{}, pathError("download", p, err)
	}
	defer c.release(s)
	// Retiring SFTP interrupts calls that have no context API. Unlike run, this
	// operation owns an external writer, so its I/O must finish before returning.
	stop := context.AfterFunc(ctx, func() {
		c.mu.Lock()
		c.retireLocked(s)
		c.mu.Unlock()
	})
	defer stop()
	info, err := download(ctx, s, p, w)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	err = safeError(err)
	c.mu.Lock()
	if errors.Is(err, ErrClosed) || ctx.Err() != nil {
		c.retireLocked(s)
	}
	if c.current != s && err == nil {
		err = ErrClosed
	}
	c.mu.Unlock()
	if err != nil {
		return Info{}, pathError("download", p, err)
	}
	return info, nil
}

func download(ctx context.Context, s *session, p string, w io.Writer) (Info, error) {
	fi, err := s.sc.Stat(p)
	if err != nil {
		return Info{}, err
	}
	if !fi.Mode().IsRegular() {
		return Info{}, &NotRegularError{Kind: kind(fi.Mode())}
	}
	f, err := s.sc.Open(p)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	fi, err = f.Stat()
	if err != nil {
		return Info{}, err
	}
	if !fi.Mode().IsRegular() {
		return Info{}, &NotRegularError{Kind: kind(fi.Mode())}
	}
	// io.Copy uses the file's WriteTo, which keeps several reads in flight:
	// one read at a time would wait a round trip for every 32 KiB.
	if _, err := io.Copy(ctxWriter{ctx, w}, f); err != nil {
		return Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	return fileInfo(p, fi), nil
}

// ctxWriter stops a copy at the first write after ctx is done.
type ctxWriter struct {
	ctx context.Context
	w   io.Writer
}

func (cw ctxWriter) Write(p []byte) (int, error) {
	if err := cw.ctx.Err(); err != nil {
		return 0, err
	}
	return cw.w.Write(p)
}
