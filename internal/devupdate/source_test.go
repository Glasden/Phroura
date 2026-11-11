package devupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"phroura/internal/fsx"
)

const testDir = "/home/test/.phroura/updates/windows-amd64"
const testArchive = "phroura-0.1.0-main.512-windows-amd64.tar.gz"

type fakeFiles struct {
	homeErr  error
	download func(context.Context, string, io.Writer) (fsx.Info, error)
}

func (f *fakeFiles) Home(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "/home/test", f.homeErr
}

func (f *fakeFiles) Download(ctx context.Context, p string, w io.Writer) (fsx.Info, error) {
	return f.download(ctx, p, w)
}

func dataFiles(t *testing.T, name, data string, failure error) *fakeFiles {
	t.Helper()
	return &fakeFiles{download: func(ctx context.Context, p string, w io.Writer) (fsx.Info, error) {
		if p != testDir+"/"+name {
			t.Errorf("download path = %q", p)
		}
		if failure != nil {
			return fsx.Info{}, failure
		}
		_, err := io.WriteString(w, data)
		// Like fsx, replace an unrecognized local writer error.
		if err != nil {
			err = errors.New("SFTP operation failed")
		}
		return fsx.Info{}, err
	}}
}

func TestManifest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		data    string
		failure error
		want    error
	}{
		{"normal", `{"version":"0.1.0-main.512"}`, nil, nil},
		{"at limit", strings.Repeat("x", manifestLimit), nil, nil},
		{"too large", strings.Repeat("x", manifestLimit+1), nil, errTooLarge},
		{"missing", "", fmt.Errorf("download: %w", fsx.ErrNotFound), ErrNoUpdates},
		{"permission", "", fsx.ErrPermission, fsx.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(dataFiles(t, manifestName, tc.data, tc.failure))
			for _, prereleases := range []bool{false, true} {
				r, err := s.Manifest(t.Context(), prereleases)
				if !errors.Is(err, tc.want) {
					t.Fatalf("Manifest: %v, want %v", err, tc.want)
				}
				if err != nil {
					if r != nil {
						t.Fatal("failed Manifest returned a reader")
					}
					continue
				}
				data, err := io.ReadAll(r)
				r.Close()
				if err != nil || string(data) != tc.data {
					t.Fatalf("read: %d bytes, %v", len(data), err)
				}
			}
		})
	}
}

func TestArchiveNames(t *testing.T) {
	for _, rawURL := range []string{
		"https://updates.phroura.invalid/dev/" + testArchive,
		"http://other.invalid/a/" + testArchive + "?ignored=1#ignored",
		"sftp://ignored.invalid/" + testArchive,
		"/dev/" + testArchive,
		"https://ignored.invalid/dev/phroura-%30.1.0-main.512-windows-amd64.tar.gz",
	} {
		t.Run(rawURL, func(t *testing.T) {
			r, err := New(dataFiles(t, testArchive, "archive", nil)).Open(t.Context(), rawURL)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			data, err := io.ReadAll(r)
			if err != nil || string(data) != "archive" {
				t.Fatalf("read: %q, %v", data, err)
			}
		})
	}
}

func TestInvalidArchiveNames(t *testing.T) {
	f := &fakeFiles{download: func(context.Context, string, io.Writer) (fsx.Info, error) {
		t.Fatal("invalid name reached SFTP")
		return fsx.Info{}, nil
	}}
	for _, name := range []string{
		"", ".", "..", "%2e%2e", testArchive + "/", "other.tar.gz",
		"phroura--windows-amd64.tar.gz", "phroura-1-windows-arm64.tar.gz",
		"phroura-1-windows-amd64.zip", "phroura-..-windows-amd64.tar.gz",
		"phroura-1%2F2-windows-amd64.tar.gz", "phroura-1%2f2-windows-amd64.tar.gz",
		"phroura-1%5C2-windows-amd64.tar.gz", `phroura-1\2-windows-amd64.tar.gz`,
		"phroura-1%252F2-windows-amd64.tar.gz", "phroura-1%00-windows-amd64.tar.gz",
		"phroura-1%ZZ-windows-amd64.tar.gz", "phroura-1+hash-windows-amd64.tar.gz",
		"phroura-1..2-windows-amd64.tar.gz", "phroura-1_windows-amd64.tar.gz",
	} {
		t.Run(name, func(t *testing.T) {
			r, err := New(f).Open(t.Context(), "https://ignored.invalid/dev/"+name)
			if !errors.Is(err, errArchiveName) || r != nil {
				t.Fatalf("Open: %v, %v", r, err)
			}
		})
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestArchiveLimit(t *testing.T) {
	// Generate and discard chunks, keeping memory bounded even at 512 MiB.
	for _, size := range []int64{archiveLimit, archiveLimit + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := &fakeFiles{download: func(ctx context.Context, p string, w io.Writer) (fsx.Info, error) {
				_, err := io.CopyN(w, zeros{}, size)
				if err != nil {
					err = errors.New("SFTP operation failed")
				}
				return fsx.Info{}, err
			}}
			r, err := New(f).Open(t.Context(), "/"+testArchive)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			n, err := io.Copy(io.Discard, r)
			var want error
			if size > archiveLimit {
				want = errTooLarge
			}
			if n != archiveLimit || !errors.Is(err, want) {
				t.Fatalf("read = %d, %v, want %d, %v", n, err, archiveLimit, want)
			}
		})
	}
}

func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("transfer did not stop promptly")
	}
}

func TestCancelAndClose(t *testing.T) {
	for _, blockedWrite := range []bool{false, true} {
		for _, closeReader := range []bool{false, true} {
			t.Run(fmt.Sprintf("write=%t/close=%t", blockedWrite, closeReader), func(t *testing.T) {
				started, stopped := make(chan struct{}), make(chan struct{})
				f := &fakeFiles{download: func(ctx context.Context, p string, w io.Writer) (fsx.Info, error) {
					defer close(stopped)
					close(started)
					if blockedWrite {
						_, err := io.WriteString(w, "blocked without consumer")
						return fsx.Info{}, err
					}
					<-ctx.Done()
					return fsx.Info{}, ctx.Err()
				}}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				r, err := New(f).Open(ctx, "/"+testArchive)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				await(t, started)
				if closeReader {
					r.Close()
				} else {
					cancel()
				}
				await(t, stopped)
				_, err = r.Read(make([]byte, 1))
				want := error(context.Canceled)
				if closeReader {
					want = io.ErrClosedPipe
				}
				if !errors.Is(err, want) {
					t.Fatalf("read after cancel/close: %v, want %v", err, want)
				}
			})
		}
	}
}

func TestCanceledManifestAndHomeErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := &fakeFiles{}
	if _, err := New(f).Manifest(ctx, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Manifest: %v", err)
	}
	if _, err := New(f).Open(ctx, "/"+testArchive); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Open: %v", err)
	}
	f.homeErr = fsx.ErrClosed
	if _, err := New(f).Manifest(t.Context(), false); !errors.Is(err, fsx.ErrClosed) {
		t.Fatalf("Home error: %v", err)
	}
}

func TestManifestCancellationDuringDownload(t *testing.T) {
	started := make(chan struct{})
	f := &fakeFiles{download: func(ctx context.Context, p string, w io.Writer) (fsx.Info, error) {
		close(started)
		<-ctx.Done()
		return fsx.Info{}, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := New(f).Manifest(ctx, false); !errors.Is(err, context.Canceled) {
			t.Errorf("Manifest cancellation: %v", err)
		}
	}()
	await(t, started)
	cancel()
	await(t, done)
}

func TestArchiveDownloadError(t *testing.T) {
	r, err := New(dataFiles(t, testArchive, "", fsx.ErrPermission)).Open(t.Context(), "/"+testArchive)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := io.ReadAll(r); !errors.Is(err, fsx.ErrPermission) {
		t.Fatalf("download error: %v", err)
	}
}
