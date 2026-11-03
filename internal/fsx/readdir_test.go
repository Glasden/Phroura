package fsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func TestReadDirSizePreflight(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int64
		want error
	}{
		{"below", maxDirectorySize - 1, nil},
		{"equal", maxDirectorySize, nil},
		{"above", maxDirectorySize + 1, ErrTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{statSize: tt.size}
			c := f.client(t, 0)
			entries, total, err := c.ReadDir(context.Background(), "/dir", 2)
			if !errors.Is(err, tt.want) {
				t.Fatalf("ReadDir: %v, want %v", err, tt.want)
			}
			if tt.want != nil {
				if entries != nil || total != 0 || f.hooks.lists.Load() != 0 || f.hooks.stats.Load() != 1 {
					t.Fatalf("oversized directory listed: %d/%d, lists %d, stats %d", len(entries), total, f.hooks.lists.Load(), f.hooks.stats.Load())
				}
			} else if len(entries) != 2 || total != 2005 || f.hooks.lists.Load() != 1 || f.hooks.stats.Load() != 2 {
				t.Fatalf("listing/count changed: %d/%d, lists %d, stats %d", len(entries), total, f.hooks.lists.Load(), f.hooks.stats.Load())
			}
		})
	}
	for p, want := range map[string]error{"/missing": ErrNotFound, "/denied": ErrPermission} {
		t.Run(p, func(t *testing.T) {
			f := newFixture(t)
			f.hooks = &handlers{}
			c := f.client(t, 0)
			if _, _, err := c.ReadDir(context.Background(), p, 1); !errors.Is(err, want) {
				t.Fatalf("preflight: %v, want %v", err, want)
			}
			if f.hooks.lists.Load() != 0 {
				t.Fatal("listed after failed preflight")
			}
		})
	}
}

func TestReadDirTimeoutClosesSession(t *testing.T) {
	for _, parentCancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "independent deadline", true: "parent cancellation"}[parentCancel], func(t *testing.T) {
			f := newFixture(t)
			reached := make(chan struct{})
			f.hooks = &handlers{block: func(method, _ string) {
				if method == "List" {
					close(reached)
					<-f.stop
				}
			}}
			c := f.client(t, 0)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				entries, total, err := c.ReadDir(ctx, "/dir", 2)
				if entries != nil || total != 0 {
					t.Errorf("partial listing returned: %d/%d", len(entries), total)
				}
				done <- err
			}()
			await(t, reached)
			if parentCancel {
				cancel()
				awaitError(t, done, context.Canceled)
			} else {
				// Exercise the production limit, so the test cannot pass merely
				// because its caller supplied a shorter deadline.
				select {
				case err := <-done:
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("listing timeout: %v", err)
					}
				case <-time.After(readDirTimeout + 2*time.Second):
					t.Fatal("listing did not enforce its own deadline")
				}
			}
			eventually(t, func() bool { return f.closes.Load() == 1 })
			if _, err := c.Stat(context.Background(), "/ok"); err != nil || f.dials.Load() != 2 {
				t.Fatalf("session not reopened after timeout/cancellation: %v, dials %d", err, f.dials.Load())
			}
		})
	}
}

type unsafeDirectoryServer struct {
	handlers
	entries infoList
}

func (s *unsafeDirectoryServer) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if r.Method == "List" {
		return s.entries, nil
	}
	return s.handlers.Filelist(r)
}

func TestReadDirRejectsUnsafeNamesBeforeFollowingLinks(t *testing.T) {
	for _, limit := range []int{1, 10} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			srv := &unsafeDirectoryServer{}
			for _, name := range []string{"", ".", "..", "x/.", "x/..", "x/../..", "/", "bad\x00name"} {
				srv.entries = append(srv.entries, fakeInfo{name: name, mode: fs.ModeSymlink})
			}
			srv.entries = append(srv.entries, fakeInfo{name: "good"}, fakeInfo{name: "next"})
			c := New(nil, Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
				cc, peer := net.Pipe()
				server := sftp.NewRequestServer(peer, sftp.Handlers{FileList: srv})
				go func() { defer peer.Close(); _ = server.Serve() }()
				client, err := NewClientPipe(cc, cc)
				return client, func() { cc.Close(); client.Close() }, err
			}})
			defer c.Close()
			entries, total, err := c.ReadDir(context.Background(), "/dir", limit)
			if err != nil || total != 2 || len(entries) != min(limit, 2) {
				t.Fatalf("ReadDir: entries=%+v total=%d err=%v", entries, total, err)
			}
			for _, info := range entries {
				if info.Name != "good" && info.Name != "next" || info.Path != path.Join("/dir", info.Name) {
					t.Fatalf("unsafe entry survived: %+v", info)
				}
			}
			if srv.links.Load() != 0 || srv.stats.Load() != 1 {
				t.Fatal("invalid name was followed before being discarded")
			}
		})
	}
}

// 按需生成，服务端不用先创建海量 FileInfo；计数能证明客户端提前停止。
type generatedDirectory struct {
	info   fs.FileInfo
	count  int64
	sent   atomic.Int64
	closed atomic.Int32
}

func (g *generatedDirectory) ListAt(dst []fs.FileInfo, offset int64) (int, error) {
	n := int(min(int64(len(dst)), g.count-offset))
	for i := range n {
		dst[i] = g.info
	}
	g.sent.Add(int64(n))
	if offset+int64(n) == g.count {
		return n, io.EOF
	}
	return n, nil
}
func (g *generatedDirectory) Close() error { g.closed.Add(1); return nil }

type budgetDirectoryServer struct {
	handlers
	listing *generatedDirectory
}

func (s *budgetDirectoryServer) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if r.Method == "List" {
		return s.listing, nil
	}
	return s.handlers.Filelist(r)
}

type extendedDirectoryInfo struct{ fakeInfo }

func (f extendedDirectoryInfo) Extended() []sftp.StatExtended {
	return []sftp.StatExtended{{ExtType: "large", ExtData: strings.Repeat("a", 1800)}}
}

func TestReadDirHardBudgetWithMisreportedSize(t *testing.T) {
	for _, tc := range []struct {
		name       string
		info       fs.FileInfo
		maxEntries int64
	}{
		{"entry count", fakeInfo{name: "x"}, maxDirectoryEntries + 1000},
		{"names and longnames", fakeInfo{name: strings.Repeat("x", 800)}, maxDirectoryBytes/800 + 1000},
		{"extended attributes", extendedDirectoryInfo{fakeInfo{name: "x"}}, maxDirectoryBytes/1800 + 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listing := &generatedDirectory{info: tc.info, count: 1_000_000}
			srv := &budgetDirectoryServer{handlers: handlers{statSize: 1}, listing: listing}
			var dials atomic.Int32
			c := New(nil, Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
				dials.Add(1)
				cc, peer := net.Pipe()
				server := sftp.NewRequestServer(peer, sftp.Handlers{FileList: srv})
				go func() { defer peer.Close(); _ = server.Serve() }()
				sc, err := NewClientPipe(cc, cc)
				return sc, func() { cc.Close(); sc.Close() }, err
			}})
			defer c.Close()
			entries, total, err := c.ReadDir(context.Background(), "/dir", 2)
			if !errors.Is(err, ErrTooLarge) || entries != nil || total != 0 {
				t.Fatalf("ReadDir: %d/%d %v", len(entries), total, err)
			}
			if sent := listing.sent.Load(); sent == 0 || sent >= listing.count || sent > tc.maxEntries {
				t.Fatalf("did not stop early: sent=%d total=%d", sent, listing.count)
			}
			if listing.closed.Load() != 1 {
				t.Fatal("directory handle was not closed")
			}
			if _, err := c.Stat(context.Background(), "/ok"); err != nil || dials.Load() != 1 {
				t.Fatalf("budget failure broke shared SFTP: %v, dials=%d", err, dials.Load())
			}
		})
	}
}

// A directory of tens of thousands of entries, its size misreported,
// lists its first entries and counts them all (DESIGN §9.11.5): the
// budget stops only what no real listing needs.
func TestReadDirBudgetAllowsLargeDirectories(t *testing.T) {
	listing := &generatedDirectory{info: fakeInfo{name: "node_modules_entry"}, count: 50_000}
	srv := &budgetDirectoryServer{handlers: handlers{statSize: 1}, listing: listing}
	c := New(nil, Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
		cc, peer := net.Pipe()
		server := sftp.NewRequestServer(peer, sftp.Handlers{FileList: srv})
		go func() { defer peer.Close(); _ = server.Serve() }()
		sc, err := NewClientPipe(cc, cc)
		return sc, func() { cc.Close(); sc.Close() }, err
	}})
	defer c.Close()
	entries, total, err := c.ReadDir(context.Background(), "/dir", 2)
	if err != nil || len(entries) != 2 || total != 50_000 {
		t.Fatalf("ReadDir: %d/%d %v", len(entries), total, err)
	}
}
