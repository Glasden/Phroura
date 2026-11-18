package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestPiModelBridge(t *testing.T) {
	f := newChatActionFixture(t)
	env := &f.s.cli.env
	home := os.Getenv("HOME")
	env.Getuid, env.ProcRoot = os.Getuid, t.TempDir()
	pid := os.Getpid()
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{pid, 1, pid, pid, "pi", nil}})
	writeTestFile(t, f.interrupt, fmt.Sprintf("%d 0 0 %%2 1\n", pid))
	writeTestFile(t, f.identity, fmt.Sprintf("%%2 %d 1\n", pid))
	socket := path.Join(home, ".phroura", "run", "pi", strconv.Itoa(pid)+".sock")
	binding := strings.Repeat("a", 64)
	p := proto.ChatModelsParams{Agent: proto.AgentPi, Session: "pi", TranscriptPath: "/cfg/sessions/proj/one.jsonl"}
	current := proto.ChatModelSelection{ID: "test/plain", Effort: "off"}
	option := proto.ChatModelOption{ID: current.ID, Efforts: []string{"off"}}
	ctx := context.Background()
	stop := serveTestSocketWith(t, socket, func(conn net.Conn) {
		var request piBridgeRequest
		if json.NewDecoder(conn).Decode(&request) != nil || request.Pane != "%2" || request.TranscriptPath != p.TranscriptPath {
			t.Error("missing model target")
			return
		}
		reply := piBridgeResponse{Version: 1, Current: &current, Binding: binding}
		switch request.Op {
		case "models":
			reply.Models = []proto.ChatModelOption{option, option, {ID: "bad id"}}
		case "model":
			reply.Sent = true // A stale/mismatched acknowledgement must fail closed.
		default:
			t.Error("unexpected bridge operation")
		}
		_ = json.NewEncoder(conn).Encode(reply)
	})
	res, err := f.s.chatModels(ctx, p)
	if err != nil || !res.ValidLive() || len(res.Models) != 1 || *res.Current != current || res.Binding != binding {
		t.Fatalf("catalog %+v, %v", res, err)
	}
	p.CurrentOnly = true
	res, err = f.s.chatModels(ctx, p)
	if err != nil || !res.ValidLive() || len(res.Models) != 0 || *res.Current != current {
		t.Fatalf("current %+v, %v", res, err)
	}
	set := proto.ChatModelParams{Agent: p.Agent, Session: p.Session, TranscriptPath: p.TranscriptPath, Binding: binding, Model: "test/other"}
	got, err := f.s.chatModel(ctx, set)
	if err != nil || got.Sent || got.Reason != proto.ChatReasonUnknown {
		t.Fatalf("mismatched acknowledgement %+v, %v", got, err)
	}
	stop()
	serveTestSocket(t, socket, `{"version":1,"reason":"unknown"}`)
	res, err = f.s.chatModels(ctx, p)
	if err != nil || !res.ValidLive() || res.Current != nil || res.Binding != "" || res.Reason != proto.ChatReasonUnknown {
		t.Fatalf("old extension %+v, %v", res, err)
	}
}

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
