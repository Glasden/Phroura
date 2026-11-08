package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The peer sends untrusted diagnostics in both message and data.reason.
// Only the operation's fixed localized text may reach notices or logs.
func TestOperationFailureNotices(t *testing.T) {
	const sentinel = "PRIVATE_INJECTED_DIAGNOSTIC"
	a, p, c := deployApp(t, nil)
	var mu sync.Mutex
	var logs strings.Builder
	a.o.Logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&logs, format, args...)
	}
	a.o.ServeDial = func(context.Context) (io.ReadWriteCloser, error) {
		client, server := net.Pipe()
		peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, req *proto.Request) (any, error) {
			switch req.Method {
			case proto.MethodHello:
				return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}}, nil
			case proto.MethodTmuxSubscribe:
				return proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("ph-test-1", "/home/u/test", 1)}}, nil
			case proto.MethodPortsSubscribe:
				return proto.PortsSnapshot{}, nil
			}
			return nil, proto.Errorf(proto.CodeInternalError, sentinel).With("reason", sentinel)
		}})
		go peer.Run()
		return client, nil
	}
	a.startServe(c, "/helper")
	until(t, p.drain, func() bool { return a.tmuxAvailable && !a.historyBusy })
	// Wait until the initial background list has completed too.
	until(t, p.drain, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(logs.String(), "sessions.list failed") && !a.historyBusy
	})
	if len(a.m.Notices) != 0 {
		t.Fatalf("background notices: %+v", a.m.Notices)
	}
	for _, tc := range []struct {
		name   string
		action view.Action
		want   view.NoticeText
	}{
		{"new", view.Action{Kind: view.DoNewSession, Project: "test", Dir: "/test"}, view.NoticeNewFailed},
		{"close", view.Action{Kind: view.DoCloseSession, Session: "ph-test-1"}, view.NoticeCloseFailed},
		{"rename", view.Action{Kind: view.DoRenameSession, Session: "ph-test-1", Name: "ph-test-2"}, view.NoticeRenameFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.m.Notices = nil
			a.do(tc.action)
			until(t, p.drain, func() bool { return len(a.m.Notices) > 0 })
			if got := a.m.Notices; len(got) != 1 || got[0].Level != view.NoticeError || got[0].Text != tc.want {
				t.Fatalf("notices %+v, want %d", got, tc.want)
			}
			if strings.Contains(fmt.Sprint(a.m.Notices), sentinel) {
				t.Fatal("diagnostic leaked into notice")
			}
		})
	}
	// Guards with a ready channel never need an RPC.
	for _, tc := range []struct {
		action view.Action
		want   view.NoticeText
	}{
		{view.Action{Kind: view.DoRenameSession, Session: "old", Name: "invalid.name"}, view.NoticeRenameName},
		{view.Action{Kind: view.DoRenameSession, Session: "old", Name: "a$b"}, view.NoticeRenameName},
		{view.Action{Kind: view.DoRenameSession, Session: "old", Name: `a\b`}, view.NoticeRenameName},
	} {
		a.m.Notices = nil
		a.do(tc.action)
		if len(a.m.Notices) != 1 || a.m.Notices[0].Text != tc.want {
			t.Fatalf("notices %+v", a.m.Notices)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(logs.String(), sentinel) {
		t.Fatal("diagnostic leaked into logs")
	}
}

func TestNoticeGuardsAndDeduplication(t *testing.T) {
	a, _, _ := deployApp(t, nil)
	a.m.Settings.Agents = append(a.m.Settings.Agents, view.Agent{Kind: "custom", Command: "run", Resume: "bad\ncommand"})
	for _, tc := range []struct {
		action view.Action
		want   view.NoticeText
	}{
		{view.Action{Kind: view.DoResume, Agent: "custom", Dir: "/p", ID: "valid-id"}, view.NoticeResumeCommand},
		{view.Action{Kind: view.DoNewSession, Agent: "missing"}, view.NoticeNewCommand},
		{view.Action{Kind: view.DoResume, Agent: "missing"}, view.NoticeResumeInvalid},
		{view.Action{Kind: view.DoResume, Agent: proto.AgentCodex, Dir: "/p", ID: "valid-id"}, view.NoticeNewUnavailable},
		{view.Action{Kind: view.DoNewSession}, view.NoticeNewUnavailable},
		{view.Action{Kind: view.DoCloseSession}, view.NoticeCloseUnavailable},
		{view.Action{Kind: view.DoRenameSession}, view.NoticeRenameUnavailable},
	} {
		a.m.Notices = nil
		a.do(tc.action)
		a.do(tc.action)
		if got := a.m.Notices; len(got) != 1 || got[0].Text != tc.want {
			t.Fatalf("notices %+v, want %d", got, tc.want)
		}
	}
}
