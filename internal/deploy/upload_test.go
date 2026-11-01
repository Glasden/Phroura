package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// Delay each status reply serially, so acknowledging the queued window
// takes longer than the watchdog while individual replies keep arriving.
type slowReplyConn struct {
	net.Conn
	enabled atomic.Bool
	replies atomic.Int64
	stop    chan struct{}
}

func (c *slowReplyConn) Write(b []byte) (int, error) {
	if c.enabled.Load() && len(b) >= 5 && b[4] == 101 { // SSH_FXP_STATUS.
		timer := time.NewTimer(15 * time.Millisecond)
		select {
		case <-timer.C:
		case <-c.stop:
		}
		timer.Stop()
		c.replies.Add(1)
	}
	return c.Conn.Write(b)
}

func TestEnsureSlowAcknowledgements(t *testing.T) {
	old := idleTimeout
	idleTimeout = 150 * time.Millisecond
	defer func() { idleTimeout = old }()
	f := newFixture(t)
	cc, conn := net.Pipe()
	slow := &slowReplyConn{Conn: conn, stop: make(chan struct{})}
	srv, err := sftp.NewServer(slow, sftp.WithServerWorkingDirectory(f.home))
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve()
	sc, err := sftp.NewClientPipe(cc, cc)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	f.sc = sc
	f.closeSFTP = func() { cc.Close(); sc.Close() }
	defer func() { close(slow.stop); f.closeSFTP(); srv.Close() }()
	f.o.Builds["amd64"] = []byte(strings.Repeat("x", 3<<20))
	var progress []Progress
	f.o.Progress = func(p Progress) {
		progress = append(progress, p)
		if p.Sent == 0 {
			slow.enabled.Store(true)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	r, err := f.run(ctx)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("slow acknowledgements stopped deployment after %s: %v", elapsed, err)
	}
	if !r.Deployed || elapsed < 3*idleTimeout || slow.replies.Load() < int64(len(f.o.Builds["amd64"])/uploadChunkSize) {
		t.Fatalf("did not exercise slow upload: %+v, %s, %d replies", r, elapsed, slow.replies.Load())
	}
	total := int64(len(f.o.Builds["amd64"]))
	if len(progress) < 3 || progress[0].Sent != 0 || progress[len(progress)-1].Sent != total {
		t.Fatalf("progress %+v", progress)
	}
	for i, p := range progress {
		if p.Sent > total || i > 0 && p.Sent < progress[i-1].Sent {
			t.Fatalf("non-monotonic progress %+v", progress)
		}
	}
	t.Logf("acknowledged %d bytes in %s with a %s watchdog", total, elapsed, idleTimeout)
}

type writerAtFunc func([]byte, int64) (int, error)

func (f writerAtFunc) WriteAt(b []byte, off int64) (int, error) { return f(b, off) }

func TestWriteChunksShortWrite(t *testing.T) {
	var confirmed atomic.Int64
	err := writeChunks(context.Background(), writerAtFunc(func(b []byte, _ int64) (int, error) { return len(b) - 1, nil }), []byte("test"), &confirmed)
	if !errors.Is(err, io.ErrShortWrite) || confirmed.Load() != 0 {
		t.Fatalf("short write: %v, confirmed %d", err, confirmed.Load())
	}
}

func TestWriteChunksStopsAndJoinsWorkers(t *testing.T) {
	sentinel := errors.New("write rejected")
	fail, release := make(chan struct{}), make(chan struct{})
	entered := make(chan int64, uploadWorkers)
	var calls, active atomic.Int64
	writer := writerAtFunc(func(b []byte, off int64) (int, error) {
		calls.Add(1)
		active.Add(1)
		defer active.Add(-1)
		entered <- off
		if off == 0 {
			<-fail
			return 0, sentinel
		}
		<-release
		return len(b), nil
	})
	done := make(chan error, 1)
	var confirmed atomic.Int64
	go func() {
		done <- writeChunks(context.Background(), writer, make([]byte, 128*uploadChunkSize), &confirmed)
	}()
	// Two active calls ensure that the failing block has another worker to join.
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			close(fail)
			close(release)
			t.Fatal("workers did not start")
		}
	}
	close(fail)
	select {
	case <-done:
		close(release)
		t.Fatal("returned while another worker was writing")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, sentinel) || active.Load() != 0 || calls.Load() > uploadWorkers {
			t.Fatalf("error %v, active %d, dispatched %d", err, active.Load(), calls.Load())
		}
	case <-time.After(time.Second):
		t.Fatal("workers did not finish")
	}
}

func TestBackupAgeFromName(t *testing.T) {
	f := newFixture(t)
	dir := path.Join(f.home, "bin")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The synthetic server clock differs from the terminal's local clock.
	now := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	tests := []struct {
		name   string
		mtime  time.Time
		remove bool
	}{
		{fmt.Sprintf("%s%d-0123456789abcdef", oldPrefix, now.Unix()), now.Add(-2 * time.Hour), false},
		{fmt.Sprintf("%s%d-0123456789abcdef", oldPrefix, now.Add(-2*time.Hour).Unix()), now, true},
		{oldPrefix + "legacy", now.Add(-2 * time.Hour), true},
		{oldPrefix + "invalid-0123456789abcdef", now.Add(-2 * time.Hour), true},
		{fmt.Sprintf("%s%d-invalid", oldPrefix, now.Unix()), now.Add(-2 * time.Hour), true},
	}
	for _, tt := range tests {
		name := path.Join(dir, tt.name)
		mustWrite(t, name, "backup", 0o600)
		if err := os.Chtimes(name, tt.mtime, tt.mtime); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanStale(f.sc, dir, "own", now, nil, func() {}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		_, err := os.Stat(path.Join(dir, tt.name))
		if tt.remove {
			if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("old backup %s: %v", tt.name, err)
			}
		} else if err != nil {
			t.Errorf("removed fresh backup %s: %v", tt.name, err)
		}
	}
}
