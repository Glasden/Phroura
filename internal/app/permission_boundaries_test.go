package app

import (
	"context"
	"io"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestPermissionTmuxOriginRequiresExactSocket(t *testing.T) {
	for _, socket := range []string{"/trusted", ""} {
		snap := proto.TmuxSnapshot{Socket: socket, Sessions: []proto.TmuxSession{tmuxSession("trusted", "/srv", 1, window(true, pane("%1", "claude", proto.AgentClaude, true)))}}
		a := &App{routes: newRoutes(snap, nil, "")}
		c := &connection{ctx: context.Background()}
		c.routesReady.Store(true)
		for _, origin := range []proto.TmuxOrigin{
			{Pane: "%1"}, {Socket: "/trusted"}, {Socket: "/other", Pane: "%1"},
			{Socket: "/trusted/", Pane: "%1"}, {Socket: "/TRUSTED", Pane: "%1"},
			{Socket: "/trusted", Pane: "%1"},
		} {
			owner := a.channelOptions(c).Session(proto.Origin{Tmux: &origin})
			allowed := socket != "" && origin.Socket == socket && origin.Pane == "%1"
			if (owner != nil) != allowed {
				t.Errorf("snapshot %q, origin %+v resolved %v", socket, origin, owner)
			}
		}
	}
	// Display routing retains its existing incomplete-origin fallback.
	snap := proto.TmuxSnapshot{Socket: "/trusted", Sessions: []proto.TmuxSession{tmuxSession("trusted", "/srv", 1, window(true, pane("%1", "sh", "", true)))}}
	if newRoutes(snap, nil, "").resolve(proto.Origin{Tmux: &proto.TmuxOrigin{Pane: "%1"}}) == nil {
		t.Fatal("display fallback changed")
	}
}

func permissionRevision(a *App) uint64 {
	// Only the UI thread changes this policy in these fixtures.
	return reflect.ValueOf(&a.permissions).Elem().FieldByName("revision").Uint()
}

func TestPermissionTabRouteChangesInvalidateResolution(t *testing.T) {
	for _, mode := range []string{"detach", "close tab", "reattach", "mount"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			c.routesReady.Store(true)
			tab := "t_A"
			h.a.terminals["A"] = &terminalTab{id: tab}
			h.a.m.Mounted = []string{"A"}
			if mode == "mount" {
				h.a.m.Mounted = nil
			}
			h.a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("A", "/srv", 1)}})
			origin := proto.Origin{Tab: &tab}
			before := permissionRevision(h.a)
			owner := h.a.channelOptions(c).Session(origin)
			if (owner != nil) != (mode != "mount") {
				t.Fatal("initial tab route")
			}
			switch mode {
			case "detach":
				h.a.do(view.Action{Kind: view.DoDetach, Session: "A"})
			case "close tab":
				h.a.m.Mounted = nil
				h.a.AfterFrame()
			case "reattach":
				h.a.terminals["A"] = &terminalTab{id: "t_new"}
				h.a.AfterFrame()
			case "mount":
				h.a.m.Mounted = []string{"A"}
				h.a.AfterFrame()
			}
			if permissionRevision(h.a) == before {
				t.Fatal("in-flight tab resolution retained its revision")
			}
			after := h.a.channelOptions(c).Session(origin)
			if (after != nil) != (mode == "mount") {
				t.Fatal("updated tab route")
			}
			stable := permissionRevision(h.a)
			h.a.AfterFrame()
			if permissionRevision(h.a) != stable {
				t.Fatal("unchanged frame invalidated permissions")
			}
		})
	}
}

func TestPermissionDisplayChangesKeepRouteRevision(t *testing.T) {
	h := newHarness(t)
	permissionConnection(t, h)
	h.a.terminals["A"], h.a.terminals["B"] = &terminalTab{id: "t_A"}, &terminalTab{id: "t_B"}
	h.a.m.Mounted = []string{"A", "B"}
	h.a.m.Shown = "A"
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("A", "/a", 1), tmuxSession("B", "/b", 1)}})
	before := permissionRevision(h.a)
	h.a.m.Shown = "B"
	h.a.m.Drawer.Expanded = true
	h.a.m.Panes.RightHidden = true
	h.a.AfterFrame()
	if permissionRevision(h.a) != before {
		t.Fatal("display selection changed permission routing revision")
	}
}

// gatedSessionRPC waits for a real channel B RPC and lets the UI replace the
// snapshot before its response. No sshd or external connection is involved.
func gatedSessionRPC(t *testing.T, c *connection, snapshot proto.TmuxSnapshot) (<-chan struct{}, func()) {
	t.Helper()
	entered, release, ready := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce)
	client := chanb.Start(c.ctx, nil, chanb.Options{
		OnState: func(s chanb.State) {
			if s.Kind == chanb.Ready {
				select {
				case ready <- struct{}{}:
				default:
				}
			}
		},
		Dial: func(context.Context) (io.ReadWriteCloser, error) {
			left, right := net.Pipe()
			server := proto.NewConn(right, proto.ConnOptions{Handler: func(ctx context.Context, req *proto.Request) (any, error) {
				switch req.Method {
				case proto.MethodHello:
					return proto.ServeHelloResult{Protocol: proto.Version, Tmux: proto.Tool{Available: true}}, nil
				case proto.MethodTmuxSubscribe:
					return snapshot, nil
				case proto.MethodTmuxKillSession, proto.MethodTmuxRename:
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					return struct{}{}, nil
				}
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
			}})
			go server.Run()
			return left, nil
		},
	})
	c.mu.Lock()
	c.serve = client
	c.mu.Unlock()
	t.Cleanup(func() { client.Close() })
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("serve not ready")
	}
	return entered, releaseOnce
}

func TestPermissionLateSessionRPCIgnoresReplacement(t *testing.T) {
	for _, action := range []string{"close", "rename"} {
		for _, changed := range []string{"ID", "Created", "socket"} {
			t.Run(action+"/"+changed, func(t *testing.T) {
				h := newHarness(t)
				c := permissionConnection(t, h)
				old := tmuxSession("A", "/srv", 1)
				old.ID, old.Created = "$1", "2026-11-01T00:00:00Z"
				snapshot := proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{old}}
				h.a.applyTmux(snapshot)
				h.a.tmuxAvailable = true
				entered, release := gatedSessionRPC(t, c, snapshot)
				if action == "close" {
					h.a.closeSession("A")
				} else {
					h.a.renameSession("A", "B")
				}
				select {
				case <-entered:
				case <-time.After(2 * time.Second):
					t.Fatal("session RPC not sent")
				}
				replacement := old
				socket := snapshot.Socket
				switch changed {
				case "ID":
					replacement.ID = "$2"
				case "Created":
					replacement.Created = "2026-11-02T00:00:00Z"
				case "socket":
					socket = "/restarted"
				}
				h.a.applyTmux(proto.TmuxSnapshot{Socket: socket, Sessions: []proto.TmuxSession{replacement}})
				r, finish := testPermission(t, h, "rq_replacement", "A")
				h.a.presentRequest(c, r)
				h.frame()
				h.p.drain()
				release()
				// Wait for the response's UI post, rather than for the replacement to vanish.
				until(t, func() {}, func() bool { h.p.mu.Lock(); defer h.p.mu.Unlock(); return len(h.p.queue) > 0 })
				h.frame()
				if !h.a.hasRow("A") || h.a.hasRow("B") || len(h.a.m.Pending) != 1 || h.a.m.Pending[0].Session != "A" || len(h.a.m.Activity) != 0 {
					t.Fatal("late response changed replacement session or card")
				}
				finish(chana.Resolution{Decision: chana.Cancel, Reason: "cancelled"})
				until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
			})
		}
	}
}

func TestPermissionOutcomeFirstResolutionWins(t *testing.T) {
	for _, winner := range []string{"cancelled", "expired"} {
		for _, cleanup := range []string{"disconnect", "session_closed"} {
			t.Run(winner+"/"+cleanup, func(t *testing.T) {
				h := newHarness(t)
				c := permissionConnection(t, h)
				r, finish := testPermission(t, h, "rq_winner", "ph-app-1")
				h.a.presentRequest(c, r)
				h.frame()
				finish(chana.Resolution{Decision: chana.Cancel, Reason: winner})
				// The winner's archive post remains queued when cleanup reaches the UI.
				if cleanup == "disconnect" {
					h.a.retire(c)
				} else {
					h.a.forgetPermissions("ph-app-1")
				}
				h.frame()
				h.p.drain()
				outcome := view.OutcomeCancelled
				if winner == "expired" {
					outcome = view.OutcomeExpired
				}
				if len(h.a.m.Pending) != 0 || len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Error != winner || h.a.m.Activity[0].Outcome != outcome {
					t.Fatalf("winner replaced by cleanup: %+v", h.a.m.Activity)
				}
				// Later queued notifications and repeated cleanup cannot create another entry.
				h.a.closePermissionCards(c)
				h.a.forgetPermissions("ph-app-1")
				h.frame()
				if len(h.a.m.Activity) != 1 {
					t.Fatal("card archived more than once")
				}
			})
		}
	}
}

// TestCloseReplyAfterSnapshotDropsSession: the snapshot without the closed
// session can come before the kill's reply. The reply still takes the
// session out of the window: snapshots keep a mounted row, so nothing else
// would.
func TestCloseReplyAfterSnapshotDropsSession(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	old := tmuxSession("A", "/srv", 1)
	old.ID, old.Created = "$1", "2026-11-01T00:00:00Z"
	snapshot := proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{old}}
	tab := &terminalTab{id: "t_A", connection: c}
	h.a.terminals["A"] = tab
	h.a.m.Mounted, h.a.m.Shown = []string{"A"}, "A"
	h.a.applyTmux(snapshot)
	h.a.tmuxAvailable = true
	entered, release := gatedSessionRPC(t, c, snapshot)
	h.a.closeSession("A")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("close not sent")
	}
	empty := proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{}}
	h.a.applyTmux(empty)
	h.p.drain()
	release()
	until(t, func() {}, func() bool { h.p.mu.Lock(); defer h.p.mu.Unlock(); return len(h.p.queue) > 0 })
	h.p.drain()
	h.a.applyTmux(empty)
	if h.a.hasRow("A") || h.a.terminals["A"] != nil || len(h.a.m.Mounted) != 0 {
		t.Fatalf("closed session kept: row %v, tab %v, mounted %v", h.a.hasRow("A"), h.a.terminals["A"] != nil, h.a.m.Mounted)
	}
}

// TestSessionFailureNoticesBeforeFirstSnapshot: closing or renaming a
// session made before its first snapshot still says when it failed.
func TestSessionFailureNoticesBeforeFirstSnapshot(t *testing.T) {
	for _, action := range []string{"close", "rename"} {
		t.Run(action, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			h.a.m.Settings.Agents = nil // no history requests
			h.a.o.ServeDial = func(context.Context) (io.ReadWriteCloser, error) {
				left, right := net.Pipe()
				peer := proto.NewConn(right, proto.ConnOptions{Handler: func(_ context.Context, req *proto.Request) (any, error) {
					switch req.Method {
					case proto.MethodHello:
						return proto.ServeHelloResult{Protocol: proto.Version, Tmux: proto.Tool{Available: true}}, nil
					case proto.MethodTmuxSubscribe:
						return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}, nil
					case proto.MethodPortsSubscribe:
						return proto.PortsSnapshot{}, nil
					case proto.MethodTmuxNewSession:
						return proto.TmuxNewSessionResult{Name: "ph-web-1"}, nil
					}
					return nil, proto.Errorf(proto.CodeInternalError, "operation failed")
				}})
				go peer.Run()
				return left, nil
			}
			h.a.startServe(c, "/helper")
			t.Cleanup(func() { c.closeServe() })
			until(t, h.p.drain, func() bool { return c.routesReady.Load() })
			h.a.newSession(view.Action{Project: "web", Dir: "/srv/web"})
			until(t, h.p.drain, func() bool { return h.a.hasRow("ph-web-1") })
			if _, known := h.a.sessionIdentity("ph-web-1"); known {
				t.Fatal("the new session's snapshot came already")
			}
			h.p.drain()
			h.a.m.Notices = nil
			want := view.NoticeCloseFailed
			if action == "close" {
				h.a.closeSession("ph-web-1")
			} else {
				want = view.NoticeRenameFailed
				h.a.renameSession("ph-web-1", "B")
			}
			until(t, func() {}, func() bool { h.p.mu.Lock(); defer h.p.mu.Unlock(); return len(h.p.queue) > 0 })
			h.p.drain()
			if got := h.a.m.Notices; len(got) != 1 || got[0].Text != want {
				t.Fatalf("notices %+v, want %v", got, want)
			}
		})
	}
}
