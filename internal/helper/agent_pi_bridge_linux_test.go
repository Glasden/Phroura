package helper

import (
	"context"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"testing"
	"time"
)

func TestPiBridgePeer(t *testing.T) {
	home := t.TempDir()
	dir := path.Join(home, ".phroura", "run", "pi")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// The socket is at the expected path, but the actual peer PID differs.
	pid := os.Getpid() + 1
	name := path.Join(dir, strconv.Itoa(pid)+".sock")
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid, ProcRoot: "/proc"}
	if _, ok := piBridgeCall(ctx, env, pid, piBridgeRequest{Version: piBridgeVersion, Op: "send", Text: "draft"}); ok {
		t.Fatal("connected to a different process")
	}
	deadline, _ := ctx.Deadline()
	if err := server.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	peer, err := server.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := peer.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if n, err := peer.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("wrote to a different process: %d bytes, error %v", n, err)
	}
}
