package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"glaterm/internal/chana"
	"glaterm/internal/proto"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

func TestPermissionSessionIdentityRenameReuse(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		for _, mode := range []string{"rename and reuse", "same-name recreation", "creation time changed", "missing ID", "socket changed"} {
			t.Run(fmt.Sprintf("%s/reconnect=%v", mode, reconnect), func(t *testing.T) {
				h := newHarness(t)
				c := permissionConnection(t, h)
				old := tmuxSession("A", "/srv/web", 1, window(true, pane("%1", "claude", proto.AgentClaude, true)))
				old.ID, old.Created = "$1", "2026-11-01T00:00:00Z"
				snap := proto.TmuxSnapshot{Socket: "/tmp/tmux-test/default", Sessions: []proto.TmuxSession{old}}
				h.a.applyTmux(snap)
				r, finish := testPermission(t, h, "rq_identity", "A")
				h.a.presentRequest(c, r)
				h.frame()
				if reconnect {
					h.a.invalidatePermissionRoutes()
				}
				next := snap
				next.Sessions = append([]proto.TmuxSession(nil), snap.Sessions...)
				survives := mode == "rename and reuse"
				switch mode {
				case "rename and reuse":
					next.Sessions[0].Name = "B"
					replacement := old
					replacement.ID = "$2"
					replacement.Windows = nil
					next.Sessions = append(next.Sessions, replacement)
				case "same-name recreation":
					next.Sessions[0].ID = "$2"
				case "creation time changed":
					next.Sessions[0].Created = "2026-11-02T00:00:00Z"
				case "missing ID":
					next.Sessions[0].ID = ""
				case "socket changed":
					next.Socket = "/tmp/tmux-restarted/default"
				}
				h.a.applyTmux(next)
				h.frame()
				if survives {
					if len(h.a.m.Pending) != 1 || h.a.m.Pending[0].Session != "B" {
						t.Fatalf("card did not follow stable identity: %+v", h.a.m.Pending)
					}
					if h.a.row(t, "A").State == widget.SessionPending || h.a.row(t, "B").State != widget.SessionPending {
						t.Fatal("replacement inherited old card marker")
					}
					// A late rename response must not move the newly created A to B.
					h.a.renamed("A", "B")
					if !h.a.hasRow("A") || h.a.m.Pending[0].Session != "B" {
						t.Fatal("late rename moved the replacement")
					}
					finish(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
					until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
					if h.a.m.Activity[len(h.a.m.Activity)-1].Session != "B" {
						t.Fatal("renamed card archived under replacement")
					}
				} else {
					if len(h.a.m.Pending) != 0 || len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Outcome != view.OutcomeSessionClosed || h.a.m.Activity[0].Error != "session_closed" {
						t.Fatalf("old identity remained active: %+v %+v", h.a.m.Pending, h.a.m.Activity)
					}
					if r.Decide(chana.AllowAlways) {
						t.Fatal("ended session's card still accepted approval")
					}
				}
			})
		}
	}
}

func TestPermissionSessionIdentityDestroyedThenRebuilt(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	old := tmuxSession("A", "/srv/web", 1)
	old.ID, old.Created = "$1", "2026-11-01T00:00:00Z"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{old}})
	r, _ := testPermission(t, h, "rq_gone", "A")
	h.a.presentRequest(c, r)
	h.frame()
	h.a.applyTmux(proto.TmuxSnapshot{})
	rebuilt := old
	rebuilt.ID = "$2"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{rebuilt}})
	h.frame()
	if len(h.a.m.Pending) != 0 || h.a.row(t, "A").State == widget.SessionPending || r.Decide(chana.Allow) {
		t.Fatal("recreated name revived an old request")
	}
}

func TestPermissionSessionIdentitySwapsNames(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	a, b := tmuxSession("A", "/srv/a", 1), tmuxSession("B", "/srv/b", 1)
	a.ID, b.ID = "$1", "$2"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{a, b}})
	one, finishOne := testPermission(t, h, "rq_A", "A")
	two, finishTwo := testPermission(t, h, "rq_B", "B")
	h.a.presentRequest(c, one)
	h.a.presentRequest(c, two)
	h.frame()
	a.Name, b.Name = "B", "A"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{a, b}})
	if len(h.a.m.Pending) != 2 || h.a.m.Pending[0].Session != "B" || h.a.m.Pending[1].Session != "A" {
		t.Fatalf("simultaneous rename mixed cards: %+v", h.a.m.Pending)
	}
	finishOne(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
	finishTwo(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
	until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
}

func TestPermissionUnknownRoutesDoNotUseDisplayFallback(t *testing.T) {
	for _, stale := range []bool{false, true} {
		for _, hasRoutes := range []bool{false, true} {
			t.Run(fmt.Sprintf("stale=%v/routes=%v", stale, hasRoutes), func(t *testing.T) {
				a := &App{snapshot: &proto.SessionInfo{Name: "trusted"}, tmuxStale: stale}
				if hasRoutes {
					snapshot := proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("trusted", "/srv", 1, window(true, pane("%1", "claude", proto.AgentClaude, true)))}}
					a.routes = newRoutes(snapshot, map[string]string{"trusted": "t_1", "absent": "t_missing"}, "trusted")
				}
				c := &connection{ctx: context.Background()}
				c.routesReady.Store(true)
				origin := proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmux", Pane: "%999"}}
				if owner := a.channelOptions(c).Session(origin); owner != nil {
					t.Fatalf("unknown pane borrowed %q", owner.Name)
				}
				if stale && a.session(origin) != nil {
					t.Fatal("stale display fallback escaped to session routing")
				}
				tab := "t_missing"
				if a.permissionSession(proto.Origin{Tab: &tab}) != nil {
					t.Fatal("tab absent from snapshot used as a verified session")
				}
				if hasRoutes && !stale {
					if owner := a.permissionSession(proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmux", Pane: "%1"}}); owner == nil || owner.Name != "trusted" {
						t.Fatal("verified route unavailable")
					}
				}
			})
		}
	}
}

func TestPermissionActivityURLRedacted(t *testing.T) {
	for _, mode := range []string{"allow", "deny", "cancel", "expired", "disconnect", "session closed"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			r, finish := testPermission(t, h, "rq_archive", "gt-app-1")
			r.Target = "https://user:password@example.com/path?token=private#secret"
			h.a.presentRequest(c, r)
			h.frame()
			switch mode {
			case "allow":
				h.a.do(view.Action{Kind: view.DoAllow, Request: r.ID})
			case "deny":
				h.a.do(view.Action{Kind: view.DoDeny, Request: r.ID})
			case "cancel":
				h.a.do(view.Action{Kind: view.DoCancel, Request: r.ID})
			case "expired":
				finish(chana.Resolution{Decision: chana.Cancel, Reason: "expired"})
			case "disconnect":
				h.a.retire(c)
			case "session closed":
				h.a.forgetPermissions("gt-app-1")
			}
			until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
			if len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Request.Target != "https://example.com/path" {
				t.Fatalf("sensitive URL archived: %+v", h.a.m.Activity)
			}
			if !strings.Contains(r.Target, "token=private") {
				t.Fatal("archive redaction mutated the request's input")
			}
		})
	}
}

func TestPermissionQueuedCardFollowsIdentity(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	a := tmuxSession("A", "/srv/a", 1)
	a.ID = "$1"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{a}})
	r, finish := testPermission(t, h, "rq_queued", "A")
	current := &proto.SessionInfo{Name: "A"}
	r.CurrentSession = func() *proto.SessionInfo { copy := *current; return &copy }
	h.a.presentRequest(c, r)
	b := a
	b.Name = "B"
	replacement := a
	replacement.ID = "$2"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{b, replacement}})
	current = &proto.SessionInfo{Name: "B"}
	h.frame()
	if len(h.a.m.Pending) != 1 || h.a.m.Pending[0].Session != "B" {
		t.Fatal("queued card used its old session name")
	}
	finish(chana.Resolution{Decision: chana.Deny, Reason: "denied"})
	until(t, h.frame, func() bool { return len(h.a.m.Pending) == 0 })
}

func TestPermissionQueuedClosedCardSkipsReplacement(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	a := tmuxSession("A", "/srv/a", 1)
	a.ID = "$1"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{a}})
	r, finish := testPermission(t, h, "rq_closed_queued", "A")
	h.a.presentRequest(c, r)
	replacement := a
	replacement.ID = "$2"
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{replacement}})
	finish(chana.Resolution{Decision: chana.Cancel, Reason: "session_closed"})
	h.frame()
	if len(h.a.m.Pending) != 0 || h.a.row(t, "A").State == widget.SessionPending || len(h.a.m.Activity) != 1 || h.a.m.Activity[0].Error != "session_closed" {
		t.Fatal("queued old card reached the replacement")
	}
}

func TestPermissionRoutesWaitForThisConnectionSnapshot(t *testing.T) {
	snapshot := proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("trusted", "/srv", 1, window(true, pane("%1", "claude", proto.AgentClaude, true)))}}
	a := &App{routes: newRoutes(snapshot, nil, "")}
	c := &connection{ctx: context.Background()}
	origin := proto.Origin{Tmux: &proto.TmuxOrigin{Socket: "/tmux", Pane: "%1"}}
	// Even if an old queued snapshot has published routes, it cannot mark this
	// new connection's first snapshot ready.
	if a.channelOptions(c).Session(origin) != nil {
		t.Fatal("new connection borrowed previous connection's routes")
	}
	c.routesReady.Store(true)
	if owner := a.channelOptions(c).Session(origin); owner == nil || owner.Name != "trusted" {
		t.Fatal("current connection's verified snapshot was ignored")
	}
	c.routesReady.Store(false)
	if a.channelOptions(c).Session(origin) != nil {
		t.Fatal("expired connection snapshot remained usable")
	}
}
