package fsx

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// fixture uses real SFTP packets; hooks can stop a server handler until cleanup.
type fixture struct {
	home   string
	hooks  *handlers
	dials  atomic.Int32
	closes atomic.Int32
	stop   chan struct{}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{home: t.TempDir(), stop: make(chan struct{})}
	t.Cleanup(func() { close(f.stop) })
	return f
}

func (f *fixture) dial(t *testing.T) func(context.Context) (*sftp.Client, func(), error) {
	return func(ctx context.Context) (*sftp.Client, func(), error) {
		f.dials.Add(1)
		cc, peer := net.Pipe()
		var serve func() error
		if f.hooks == nil {
			srv, err := sftp.NewServer(peer, sftp.WithServerWorkingDirectory(f.home))
			if err != nil {
				cc.Close()
				peer.Close()
				return nil, nil, err
			}
			serve = srv.Serve
		} else {
			srv := sftp.NewRequestServer(peer, sftp.Handlers{FileGet: f.hooks, FileList: f.hooks})
			serve = srv.Serve
		}
		finished := make(chan struct{})
		go func() { defer close(finished); defer peer.Close(); _ = serve() }()
		sc, err := sftp.NewClientPipe(cc, cc)
		if err != nil {
			cc.Close()
			return nil, nil, err
		}
		var once sync.Once
		cleanup := func() {
			once.Do(func() {
				f.closes.Add(1)
				cc.Close()
				sc.Close()
			})
		}
		t.Cleanup(func() {
			cleanup()
			// A blocked handler is released by fixture cleanup after this one.
			if f.hooks == nil {
				select {
				case <-finished:
				case <-time.After(time.Second):
					t.Error("SFTP server did not stop")
				}
			}
		})
		return sc, cleanup, nil
	}
}

func (f *fixture) client(t *testing.T, idle time.Duration) *Client {
	c := New(nil, Options{IdleTimeout: idle, Dial: f.dial(t)})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("operation did not reach expected state")
	}
}

func awaitError(t *testing.T, ch <-chan error, want error) {
	t.Helper()
	select {
	case err := <-ch:
		if !errors.Is(err, want) {
			t.Fatalf("got %v, want %v", err, want)
		}
	case <-time.After(time.Second):
		t.Fatal("operation did not return promptly")
	}
}

func eventually(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !fn() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("condition did not become true")
		}
	}
}

func TestLazyIdleAndClose(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 25*time.Millisecond)
	if f.dials.Load() != 0 {
		t.Fatal("New opened SFTP")
	}
	ctx := context.Background()
	for range 2 {
		home, err := c.Home(ctx)
		if err != nil || home != f.home {
			t.Fatalf("Home: %q, %v", home, err)
		}
	}
	if f.dials.Load() != 1 {
		t.Fatal("session not reused")
	}
	eventually(t, func() bool { return f.closes.Load() == 1 })
	if _, err := c.Home(ctx); err != nil || f.dials.Load() != 2 {
		t.Fatalf("idle session not reopened: %v, dials %d", err, f.dials.Load())
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Home(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("operation after close: %v", err)
	}
}

func TestInvalidArgumentsDoNotDial(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	ctx := context.Background()
	for _, p := range []string{"", ".", "relative", "C:\\file"} {
		if _, err := c.Stat(ctx, p); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Stat(%q): %v", p, err)
		}
		if _, _, err := c.ReadDir(ctx, p, 0); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("ReadDir(%q): %v", p, err)
		}
		if _, err := c.ReadFile(ctx, p, ReadOptions{Max: 1}); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("ReadFile(%q): %v", p, err)
		}
	}
	for _, max := range []int64{0, -1} {
		if _, err := c.ReadFile(ctx, "/file", ReadOptions{Max: max}); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if f.dials.Load() != 0 {
		t.Fatal("invalid arguments sent requests")
	}
}

func TestCancelAndCloseBlockedCalls(t *testing.T) {
	for _, method := range []string{"Stat", "Open", "Read", "Readlink", "List", "Realpath"} {
		for _, closeClient := range []bool{false, true} {
			t.Run(method+map[bool]string{false: "/cancel", true: "/close"}[closeClient], func(t *testing.T) {
				f := newFixture(t)
				reached := make(chan struct{})
				otherReached := make(chan struct{})
				var once sync.Once
				f.hooks = &handlers{block: func(m, p string) {
					if p == "/other" {
						<-f.stop
					}
					if m == method && (p == "/blocked" || method == "Realpath") {
						once.Do(func() { close(reached) })
						<-f.stop
					}
				}}
				c := f.client(t, 10*time.Millisecond)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					var err error
					switch method {
					case "Readlink":
						_, err = c.Stat(ctx, "/blocked")
					case "List":
						_, _, err = c.ReadDir(ctx, "/blocked", 0)
					case "Realpath":
						_, err = c.Home(ctx)
					default:
						_, err = c.ReadFile(ctx, "/blocked", ReadOptions{Max: 10})
					}
					done <- err
				}()
				await(t, reached)
				// An active call must survive well beyond the idle timeout.
				time.Sleep(25 * time.Millisecond)
				if f.closes.Load() != 0 {
					t.Fatal("active session was closed as idle")
				}
				// A second blocked operation must wake when the first retires SFTP.
				other := make(chan error, 1)
				go func() {
					_, err := run(context.Background(), c, func(s *session) (string, error) {
						close(otherReached)
						return s.sc.RealPath("/other")
					})
					other <- err
				}()
				await(t, otherReached)
				if closeClient {
					closed := make(chan error, 1)
					go func() { closed <- c.Close() }()
					awaitError(t, closed, nil)
					awaitError(t, done, ErrClosed)
				} else {
					cancel()
					awaitError(t, done, context.Canceled)
				}
				awaitError(t, other, ErrClosed)
				eventually(t, func() bool { return f.closes.Load() == 1 })
				if !closeClient {
					if _, err := c.Stat(context.Background(), "/ok"); err != nil || f.dials.Load() != 2 {
						t.Fatalf("reopen: %v, dials %d", err, f.dials.Load())
					}
				}
			})
		}
	}
}

func TestCancelDuringDial(t *testing.T) {
	for _, closeClient := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "close"}[closeClient], func(t *testing.T) {
			reached, stopped := make(chan struct{}), make(chan struct{})
			c := New(nil, Options{Dial: func(ctx context.Context) (*sftp.Client, func(), error) {
				close(reached)
				<-ctx.Done()
				close(stopped)
				return nil, nil, ctx.Err()
			}})
			defer c.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := c.Home(ctx); done <- err }()
			await(t, reached)
			want := error(context.Canceled)
			if closeClient {
				c.Close()
				want = ErrClosed
			} else {
				cancel()
			}
			awaitError(t, done, want)
			if !closeClient {
				select {
				case <-stopped:
					t.Fatal("canceling a waiter canceled the shared Dial")
				default:
				}
				c.Close()
			}
			await(t, stopped)
		})
	}
}

func TestErrorsAreClassifiedAndSanitized(t *testing.T) {
	for _, tt := range []struct{ in, want error }{
		{sftp.ErrSSHFxNoSuchFile, ErrNotFound},
		{sftp.ErrSSHFxPermissionDenied, ErrPermission},
		{&sftp.StatusError{Code: 2}, ErrNotFound},
		{&sftp.StatusError{Code: 3}, ErrPermission},
		{&sftp.StatusError{Code: 10}, ErrNotFound},
		{&sftp.StatusError{Code: 7}, ErrClosed},
		{&ssh.OpenChannelError{Reason: ssh.Prohibited, Message: "UNTRUSTED"}, ErrNoSession},
		{&ssh.OpenChannelError{Reason: ssh.ResourceShortage, Message: "UNTRUSTED"}, ErrNoSession},
		{&fs.PathError{Op: "UNTRUSTED", Path: "UNTRUSTED", Err: fs.ErrPermission}, ErrPermission},
		{errors.New("UNTRUSTED"), errIO},
	} {
		err := pathError("read", "/safe", tt.in)
		if !errors.Is(err, tt.want) || strings.Contains(err.Error(), "UNTRUSTED") {
			t.Errorf("got %v, want %v", err, tt.want)
		}
	}
}

// handlers supplies deterministic pseudo-files, including size-zero data.
type handlers struct {
	block     func(method, p string)
	opens     atomic.Int32
	stats     atomic.Int32
	lists     atomic.Int32
	statSize  int64
	links     atomic.Int32
	homes     atomic.Int32
	readBytes atomic.Int64
	opened    atomic.Bool
	swap      atomic.Bool
	stat      func(string) (fs.FileInfo, error)
}

func (h *handlers) call(m, p string) {
	if h.block != nil {
		h.block(m, p)
	}
}

type fakeInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return f.size }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Unix(100, 0) }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

type infoList []fs.FileInfo

func (l infoList) ListAt(dst []fs.FileInfo, off int64) (int, error) {
	if off >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(dst, l[off:])
	if int(off)+n == len(l) {
		return n, io.EOF
	}
	return n, nil
}

func (h *handlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	h.call(r.Method, r.Filepath)
	h.stats.Add(1)
	if r.Filepath == "/denied" {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	if r.Filepath == "/missing" {
		return nil, sftp.ErrSSHFxNoSuchFile
	}
	if r.Filepath == "/unsafe" {
		return nil, errors.New("UNTRUSTED FILE CONTENT")
	}
	if h.stat != nil {
		fi, err := h.stat(r.Filepath)
		return infoList{fi}, err
	}
	if r.Method == "List" {
		h.lists.Add(1)
		list := make(infoList, 2005)
		for i := range list {
			list[i] = fakeInfo{name: "plain", mode: 0}
		}
		list[0] = fakeInfo{name: "z", mode: 0}
		list[1] = fakeInfo{name: "a", mode: 0}
		return list, nil
	}
	mode := fs.FileMode(0)
	if h.swap.Load() && h.opened.Load() {
		mode = fs.ModeNamedPipe
	}
	return infoList{fakeInfo{name: path.Base(r.Filepath), size: h.statSize, mode: mode}}, nil
}

func (h *handlers) Lstat(r *sftp.Request) (sftp.ListerAt, error) {
	if r.Filepath == "/blocked" {
		return infoList{fakeInfo{name: "blocked", mode: fs.ModeSymlink}}, nil
	}
	return h.Filelist(r)
}

func (h *handlers) Readlink(p string) (string, error) {
	h.call("Readlink", p)
	h.links.Add(1)
	return "/ok", nil
}

func (h *handlers) RealPath(p string) (string, error) {
	h.call("Realpath", p)
	h.homes.Add(1)
	return "/home/test", nil
}

type countedReader struct {
	h *handlers
	*strings.Reader
}

func (r countedReader) ReadAt(b []byte, off int64) (int, error) {
	r.h.call("Read", "/blocked")
	n, err := r.Reader.ReadAt(b, off)
	r.h.readBytes.Add(int64(n))
	return n, err
}

func (h *handlers) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	h.call("Open", r.Filepath)
	h.opens.Add(1)
	h.opened.Store(true)
	return countedReader{h: h, Reader: strings.NewReader("abcdefghij")}, nil
}

func TestPseudoFilesAndDirectoryBudget(t *testing.T) {
	f := newFixture(t)
	f.hooks = &handlers{}
	c := f.client(t, 0)
	ctx := context.Background()
	for range 2 {
		if _, err := c.Home(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if f.hooks.homes.Load() != 1 {
		t.Fatal("home was not cached")
	}
	for _, tt := range []struct {
		max  int64
		want string
		cut  bool
	}{{4, "abcd", true}, {10, "abcdefghij", false}, {20, "abcdefghij", false}} {
		before := f.hooks.readBytes.Load()
		got, err := c.ReadFile(ctx, "/zero", ReadOptions{Max: tt.max})
		if err != nil || string(got.Data) != tt.want || got.Truncated != tt.cut || got.Info.Size != 0 {
			t.Fatalf("zero-size read: %+v, %v", got, err)
		}
		if f.hooks.readBytes.Load()-before > tt.max+1 {
			t.Fatal("read exceeded cap plus probe")
		}
	}
	for _, limit := range []int{0, -1, 2, 3000} {
		before := f.hooks.stats.Load()
		list, total, err := c.ReadDir(ctx, "/dir", limit)
		want := min(limit, 2005)
		if limit <= 0 {
			want = 2000
		}
		if err != nil || total != 2005 || len(list) != want {
			t.Fatalf("directory limit %d: %d/%d, %v", limit, len(list), total, err)
		}
		if list[0].Name != "z" || list[1].Name != "a" {
			t.Fatal("directory listing was sorted")
		}
		if f.hooks.stats.Load()-before != 2 || f.hooks.links.Load() != 0 {
			t.Fatal("ordinary entries caused extra requests")
		}
	}
	for p, want := range map[string]error{"/denied": ErrPermission, "/missing": ErrNotFound, "/unsafe": errIO} {
		if _, err := c.ReadFile(ctx, p, ReadOptions{Max: 1}); !errors.Is(err, want) || strings.Contains(err.Error(), "UNTRUSTED") {
			t.Fatalf("ReadFile(%q): %v", p, err)
		}
	}
	// Verify that the handle is checked again before any read.
	f.hooks.swap.Store(true)
	f.hooks.opened.Store(false)
	before := f.hooks.readBytes.Load()
	if _, err := c.ReadFile(ctx, "/swapped", ReadOptions{Max: 10}); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("changed handle type: %v", err)
	}
	if f.hooks.readBytes.Load() != before {
		t.Fatal("read a non-regular handle")
	}
}

func TestConcurrentReuse(t *testing.T) {
	f := newFixture(t)
	c := f.client(t, 0)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := c.Stat(context.Background(), f.home); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if f.dials.Load() != 1 {
		t.Fatal("concurrent callers opened multiple sessions")
	}
}
