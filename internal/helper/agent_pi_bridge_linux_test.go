package helper

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestPiSelfStateWaitingIsQuestion(t *testing.T) {
	home := t.TempDir()
	pid := os.Getpid()
	name := path.Join(home, ".phroura", "run", "pi", strconv.Itoa(pid)+".sock")
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid, ProcRoot: "/proc"}
	const record = "/home/u/.pi/agent/sessions/--home-u-box--/2026-11-02T14-15-03-270Z_session.jsonl"
	for _, tc := range []struct{ state, waiting string }{
		{proto.StateWaiting, proto.AgentWaitingQuestion},
		{proto.StateIdle, ""},
		{proto.StateRunning, ""},
	} {
		stop := serveTestSocket(t, name, fmt.Sprintf(
			`{"version":1,"pid":%d,"pane":"%%2","state":%q,"sessionId":"019a65de-02c0","transcriptPath":%q,"leaf":"a1b2c3d4","generation":"gen-1"}`,
			pid, tc.state, record))
		state, session, transcript, waiting := piAgent{}.ReadSelfState(env, pid, nil)
		stop()
		if state != tc.state || session != "019a65de-02c0" || transcript != record || waiting != tc.waiting {
			t.Fatalf("%s: state %q, session %q, transcript %q, waiting %q", tc.state, state, session, transcript, waiting)
		}
	}
}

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
