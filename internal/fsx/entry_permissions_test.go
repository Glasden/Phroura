package fsx

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// entryPacketWriter observes complete packets after directoryWriter has applied
// the permissions and removed any local-only creation marker.
type entryPacketWriter struct {
	io.WriteCloser
	observe func([]byte)
}

func (w entryPacketWriter) Write(p []byte) (int, error) {
	w.observe(p)
	return w.WriteCloser.Write(p)
}

func entryPacketClient(t *testing.T, f *fixture, observe func([]byte)) *Client {
	t.Helper()
	c := New(nil, Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
		f.dials.Add(1)
		cc, peer := net.Pipe()
		srv, err := sftp.NewServer(peer, sftp.WithServerWorkingDirectory(f.home))
		if err != nil {
			cc.Close()
			peer.Close()
			return nil, nil, err
		}
		finished := make(chan struct{})
		go func() { defer close(finished); defer peer.Close(); _ = srv.Serve() }()
		sc, err := NewClientPipe(cc, entryPacketWriter{cc, observe})
		if err != nil {
			cc.Close()
			peer.Close()
			return nil, nil, err
		}
		var once sync.Once
		cleanup := func() { once.Do(func() { cc.Close(); sc.Close() }) }
		t.Cleanup(func() {
			cleanup()
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Error("entry SFTP server did not stop")
			}
		})
		return sc, cleanup, nil
	}})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestEntryCreationPacketsConcurrentWithPrivateWrites(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	modes := make(map[string]uint32)
	counts := make(map[uint32]int)
	c := entryPacketClient(t, f, func(p []byte) {
		if len(p) < 17 || (p[4] != 3 && p[4] != 14) {
			return
		}
		name, ok := packetString(p[9:])
		if !ok || strings.ContainsRune(name, '\x00') || !path.IsAbs(name) {
			t.Errorf("wire path contains a local marker or is invalid: %q", name)
			return
		}
		offset := 13 + len(name)
		if p[4] == 3 {
			if binary.BigEndian.Uint32(p[offset:]) != 2|8|32 {
				t.Error("creation OPEN is not WRITE|CREAT|EXCL")
			}
			offset += 4
		}
		if len(p) != offset+8 || binary.BigEndian.Uint32(p[offset:]) != 4 {
			t.Errorf("wire creation has no mode: %x", p)
			return
		}
		mode := binary.BigEndian.Uint32(p[offset+4:])
		want := uint32(0o600)
		base := path.Base(name)
		if strings.HasPrefix(base, "public-file-") {
			want = 0o666
		} else if strings.HasPrefix(base, "public-dir-") {
			want = 0o777
		} else if p[4] == 14 {
			want = 0o700
		}
		if mode != want {
			t.Errorf("creation of %q requests %04o, want %04o", name, mode, want)
		}
		mu.Lock()
		modes[name] = mode
		counts[mode]++
		mu.Unlock()
	})
	// All operations share one SFTP client and start together. Repeated public
	// and private creations interleave packets without a session-wide mode flag.
	start := make(chan struct{})
	var wg sync.WaitGroup
	const rounds = 8
	for i := range rounds {
		for _, op := range []func() error{
			func() error { return c.CreateFile(t.Context(), path.Join(f.home, fmt.Sprintf("public-file-%d", i))) },
			func() error { return c.Mkdir(t.Context(), path.Join(f.home, fmt.Sprintf("public-dir-%d", i))) },
			func() error {
				_, err := c.Upload(t.Context(), f.home, []UploadFile{uploadSource(fmt.Sprintf("upload-%d", i), "private")}, nil)
				return err
			},
			func() error {
				return c.WriteFile(t.Context(), path.Join(f.home, fmt.Sprintf("write-%d", i)), []byte("private"))
			},
			func() error {
				return c.MkdirAll(t.Context(), path.Join(f.home, fmt.Sprintf("private-dir-%d", i), "child"))
			},
		} {
			wg.Go(func() {
				<-start
				if err := op(); err != nil {
					t.Error(err)
				}
			})
		}
	}
	close(start)
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	for mode, want := range map[uint32]int{0o666: rounds, 0o777: rounds, 0o600: 2 * rounds, 0o700: 2 * rounds} {
		if counts[mode] != want {
			t.Errorf("mode %04o: %d creations, want %d", mode, counts[mode], want)
		}
	}
	if len(modes) != 6*rounds || f.dials.Load() != 1 {
		t.Fatalf("creations=%d, sessions=%d; want %d on one session", len(modes), f.dials.Load(), 6*rounds)
	}
}

// TestMkdirParentsUsesTheUmask checks that each folder MkdirParents makes
// asks for 0777, for the server's umask to narrow, and is not changed after,
// as the private MkdirAll's are.
func TestMkdirParentsUsesTheUmask(t *testing.T) {
	f := newFixture(t)
	var mu sync.Mutex
	var mkdirs []uint32
	setstats := 0
	c := entryPacketClient(t, f, func(p []byte) {
		if len(p) < 9 {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch p[4] {
		case 14: // SSH_FXP_MKDIR
			name, ok := packetString(p[9:])
			offset := 13 + len(name)
			if !ok || strings.ContainsRune(name, '\x00') || len(p) != offset+8 || binary.BigEndian.Uint32(p[offset:]) != 4 {
				t.Errorf("MKDIR without a mode or with the marker: %x", p)
				return
			}
			mkdirs = append(mkdirs, binary.BigEndian.Uint32(p[offset+4:]))
		case 9, 10: // SSH_FXP_SETSTAT, SSH_FXP_FSETSTAT
			setstats++
		}
	})
	if err := c.MkdirParents(t.Context(), path.Join(f.home, "a", "b")); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(mkdirs, []uint32{0o777, 0o777}) || setstats != 0 {
		t.Fatalf("MKDIR modes %o, SETSTATs %d; want 0777 twice and none", mkdirs, setstats)
	}
}

func TestEntryPermissionsOnSplitPackets(t *testing.T) {
	for _, tc := range []struct {
		typ   byte
		name  string
		flags uint32
		attrs uint32
		mode  uint32
	}{
		{3, umaskCreation + "/file", 2 | 8 | 32, 0, 0o666},
		{14, umaskCreation + "/dir", 0, 0, 0o777},
		{3, "/file", 2 | 8 | 32, 0, 0o600},
		{14, "/dir", 0, 0, 0o700},
		{3, "/read", 1, 0, 0},
		{3, "/explicit", 2 | 8 | 32, 4, 0},
		{14, "/explicit", 0, 4, 0},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.typ, strings.TrimPrefix(tc.name, umaskCreation)), func(t *testing.T) {
			p := binary.BigEndian.AppendUint32(nil, 0)
			p = append(p, tc.typ)
			p = binary.BigEndian.AppendUint32(p, 123)
			p = binary.BigEndian.AppendUint32(p, uint32(len(tc.name)))
			p = append(p, tc.name...)
			if tc.typ == 3 {
				p = binary.BigEndian.AppendUint32(p, tc.flags)
			}
			p = binary.BigEndian.AppendUint32(p, tc.attrs)
			if tc.attrs != 0 {
				p = binary.BigEndian.AppendUint32(p, 0o640)
			}
			binary.BigEndian.PutUint32(p, uint32(len(p)-4))
			out := &uploadPacketBuffer{}
			w := &directoryWriter{WriteCloser: out, budget: &directoryBudget{}}
			for _, b := range p {
				if n, err := w.Write([]byte{b}); n != 1 || err != nil {
					t.Fatalf("Write: %d, %v", n, err)
				}
			}
			got := out.Bytes()
			if tc.mode == 0 {
				if !bytes.Equal(got, p) {
					t.Fatal("changed a non-creation or explicit attributes")
				}
				return
			}
			name, ok := packetString(got[9:])
			if !ok || name != strings.TrimPrefix(tc.name, umaskCreation) || got[4] != tc.typ || binary.BigEndian.Uint32(got[5:]) != 123 {
				t.Fatalf("changed creation path/type/id: %x", got)
			}
			if int(binary.BigEndian.Uint32(got)) != len(got)-4 || binary.BigEndian.Uint32(got[len(got)-8:]) != 4 || binary.BigEndian.Uint32(got[len(got)-4:]) != tc.mode {
				t.Fatalf("creation attributes: %x", got)
			}
		})
	}
}
