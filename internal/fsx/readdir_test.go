package fsx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path"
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
				client, err := sftp.NewClientPipe(cc, cc)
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
