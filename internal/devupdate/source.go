// Package devupdate reads signed development updates over an existing SFTP
// connection. Signature verification and installation belong to mygo.Updater.
package devupdate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"

	"phroura/internal/fsx"
)

const (
	// Same naming rule as mygo's internal/update.ManifestName.
	manifestName  = "update-windows-amd64.json"
	manifestLimit = 64 << 10
	archiveLimit  = 512 << 20
)

// ErrNoUpdates means this server has not published a development update.
var ErrNoUpdates = errors.New("no development updates published")

var (
	errTooLarge    = errors.New("development update exceeds size limit")
	errArchiveName = errors.New("invalid development update archive name")
	archiveName    = regexp.MustCompile(`^phroura-[0-9A-Za-z.-]+-windows-amd64\.tar\.gz$`)
)

// Files is the context-aware, sanitized subset of fsx.Client used by Source.
// Download must stop using w before returning and honor context cancellation.
type Files interface {
	Home(ctx context.Context) (string, error)
	Download(ctx context.Context, p string, w io.Writer) (fsx.Info, error)
}

var _ Files = (*fsx.Client)(nil)

// Source implements mygo.UpdateSource for the server's windows-amd64 feed.
type Source struct{ files Files }

// New uses files without taking ownership of the shared SFTP client.
func New(files Files) *Source { return &Source{files: files} }

func (s *Source) directory(ctx context.Context) (string, error) {
	home, err := s.files.Home(ctx)
	if err != nil {
		return "", err
	}
	return path.Join(home, ".phroura", "updates", "windows-amd64"), nil
}

// Manifest reads the single development feed, regardless of prereleases.
func (s *Source) Manifest(ctx context.Context, prereleases bool) (io.ReadCloser, error) {
	dir, err := s.directory(ctx)
	if err != nil {
		return nil, err
	}
	var data bytes.Buffer
	w := &limitWriter{w: &data, remaining: manifestLimit}
	_, err = s.files.Download(ctx, path.Join(dir, manifestName), w)
	if w.exceeded {
		return nil, errTooLarge
	}
	if errors.Is(err, fsx.ErrNotFound) {
		return nil, ErrNoUpdates
	}
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(data.Bytes())), nil
}

// Open streams only a validated basename from the feed directory. The URL's
// scheme and host are deliberately ignored; no HTTP request is made.
func (s *Source) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errArchiveName
	}
	escaped := u.EscapedPath()
	name, err := url.PathUnescape(escaped[strings.LastIndex(escaped, "/")+1:])
	if err != nil || !archiveName.MatchString(name) || strings.Contains(name, "..") {
		return nil, errArchiveName
	}
	dir, err := s.directory(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	r, pw := io.Pipe()
	// A canceled transfer may be blocked in PipeWriter.Write, not SFTP I/O.
	// Closing the writer wakes both that write and a waiting consumer, while
	// preserving the cancellation error for the consumer.
	stop := context.AfterFunc(ctx, func() { _ = pw.CloseWithError(ctx.Err()) })
	go func() {
		defer cancel()
		defer stop()
		w := &limitWriter{w: pw, remaining: archiveLimit}
		_, err := s.files.Download(ctx, path.Join(dir, name), w)
		// fsx sanitizes writer errors, so preserve our own limit separately.
		if w.exceeded {
			err = errTooLarge
		}
		_ = pw.CloseWithError(err)
	}()
	return &stream{PipeReader: r, cancel: cancel}, nil
}

type stream struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (s *stream) Close() error {
	err := s.PipeReader.Close()
	s.cancel()
	return err
}

// limitWriter allows exactly the limit and stops on the first extra byte.
type limitWriter struct {
	w         io.Writer
	remaining int64
	exceeded  bool
}

func (w *limitWriter) Write(p []byte) (int, error) {
	tooLarge := int64(len(p)) > w.remaining
	if tooLarge {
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
	if tooLarge {
		w.exceeded = true
		return n, errTooLarge
	}
	return n, nil
}
