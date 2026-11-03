package fsx

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrFileChanged means the opened file no longer matches the confirmed metadata.
var ErrFileChanged = errors.New("file changed since confirmation")

var errDownloadLimit = errors.New("confirmed download size reached")

type downloadExpectation struct {
	size    int64
	modTime time.Time
}

// Download follows symlinks and streams an entire regular file without a size
// limit. It never writes to w after returning, even when canceled.
func (c *Client) Download(ctx context.Context, p string, w io.Writer) (Info, error) {
	return c.download(ctx, p, w, nil)
}

// DownloadExpect checks the opened handle against the confirmation and writes at
// most size bytes. Appending during the copy does not extend the saved file.
func (c *Client) DownloadExpect(ctx context.Context, p string, w io.Writer, size int64, modTime time.Time) (Info, error) {
	if size < 0 {
		return Info{}, ErrFileChanged
	}
	return c.download(ctx, p, w, &downloadExpectation{size: size, modTime: modTime})
}

func (c *Client) download(ctx context.Context, p string, w io.Writer, expected *downloadExpectation) (Info, error) {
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
	info, err := download(ctx, s, p, w, expected)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	// This locally generated sentinel has a fixed message and no remote text.
	// Keep its identity instead of passing it through generic SFTP error mapping.
	if errors.Is(err, ErrFileChanged) {
		return Info{}, ErrFileChanged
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

func download(ctx context.Context, s *session, p string, w io.Writer, expected *downloadExpectation) (Info, error) {
	fi, err := s.sc.Stat(p)
	if err != nil {
		return Info{}, err
	}
	if !fi.Mode().IsRegular() {
		if expected != nil {
			return Info{}, ErrFileChanged
		}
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
		if expected != nil {
			return Info{}, ErrFileChanged
		}
		return Info{}, &NotRegularError{Kind: kind(fi.Mode())}
	}
	if expected != nil && (fi.Size() != expected.size || !fi.ModTime().Equal(expected.modTime)) {
		return Info{}, ErrFileChanged
	}
	var limit *downloadLimitWriter
	if expected != nil {
		if expected.size == 0 {
			return fileInfo(p, fi), nil
		}
		limit = &downloadLimitWriter{w: w, remaining: expected.size}
		w = limit
	}
	// io.Copy uses the file's WriteTo, which keeps several reads in flight:
	// one read at a time would wait a round trip for every 32 KiB.
	if _, err := io.Copy(ctxWriter{ctx, w}, f); err != nil && !errors.Is(err, errDownloadLimit) {
		return Info{}, err
	}
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	if limit != nil && limit.remaining != 0 {
		return Info{}, ErrFileChanged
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

// Returning a sentinel at the byte limit stops sftp.File.WriteTo while retaining
// its concurrent reads. Wrapping the reader in io.LimitReader would lose them.
type downloadLimitWriter struct {
	w         io.Writer
	remaining int64
}

func (w *downloadLimitWriter) Write(p []byte) (int, error) {
	if w.remaining == 0 {
		return 0, errDownloadLimit
	}
	if int64(len(p)) > w.remaining {
		p = p[:w.remaining]
	}
	n, err := w.w.Write(p)
	w.remaining -= int64(n)
	if err != nil {
		return n, err
	}
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	if w.remaining == 0 {
		return n, errDownloadLimit
	}
	return n, nil
}
