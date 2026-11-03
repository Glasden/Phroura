package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// An agent's tunnels are the panel's: opened with its session as owner,
// listed with the user's, closed with their auto-close timer.
func TestAgentTunnelsShareThePanel(t *testing.T) {
	a, p, _, _ := tunnelsApp(t, &portDialer{})
	c := a.current
	at := connectionTunnels{a, c}
	owner := &proto.SessionInfo{Name: "ph-app-1"}

	opened, err := at.OpenTunnel(a.ctx, proto.TunnelOpenParams{RemotePort: 30311}, false, owner)
	if err != nil || opened.RemoteHost != "localhost" || !opened.Created || opened.Warnings == nil {
		t.Fatalf("open: %+v %v", opened, err)
	}
	until(t, p.drain, func() bool { return len(a.m.Tunnels) == 1 })
	if v := a.m.Tunnels[0]; v.ID != opened.ID || v.Source != view.TunnelSource(tunnel.Agent) || v.Session != "ph-app-1" {
		t.Fatalf("panel %+v", v)
	}
	// Past the server's loopback only when confirmed.
	if _, err := at.OpenTunnel(a.ctx, proto.TunnelOpenParams{RemotePort: 5432, RemoteHost: "10.0.3.12"}, false, owner); err == nil {
		t.Fatal("an unconfirmed tunnel to another host")
	}
	remote, err := at.OpenTunnel(a.ctx, proto.TunnelOpenParams{RemotePort: 5432, RemoteHost: "10.0.3.12"}, true, owner)
	if err != nil {
		t.Fatal(err)
	}
	user, _, err := c.tunnels.EnsureFrom(a.ctx, "127.0.0.1", 30312, 0, tunnel.User, "")
	if err != nil {
		t.Fatal(err)
	}

	list := at.ListTunnels()
	if len(list) != 3 {
		t.Fatalf("list %+v", list)
	}
	byID := map[string]proto.TunnelEntry{}
	for _, e := range list {
		byID[e.ID] = e
	}
	if e := byID[opened.ID]; e.CreatedBy != proto.TunnelByAgent || e.Session == nil || *e.Session != "ph-app-1" || e.RemotePort != 30311 {
		t.Fatalf("agent entry %+v", e)
	}
	if e := byID[user.ID]; e.CreatedBy != proto.TunnelByUser || e.Session != nil || e.RemoteHost != "127.0.0.1" {
		t.Fatalf("user entry %+v", e)
	}
	if b, _ := json.Marshal(byID[user.ID]); !strings.Contains(string(b), `"session":null`) {
		t.Fatalf("user entry on the wire %s", b)
	}

	if err := at.CloseTunnel(a.ctx, remote.ID); err != nil {
		t.Fatal(err)
	}
	if err := at.CloseTunnel(a.ctx, remote.ID); err == nil {
		t.Fatal("closed twice")
	} else if pe, ok := proto.AsError(err); !ok || pe.Code != proto.CodeNotFound {
		t.Fatalf("second close %v", err)
	}
	until(t, p.drain, func() bool { return len(a.m.Tunnels) == 2 })
}

func TestTunnelCards(t *testing.T) {
	params, _ := json.Marshal(proto.TunnelOpenParams{RemotePort: 5432, RemoteHost: "10.0.3.12", LocalPort: 15432})
	got := permissionSubject(chana.PendingRequest{Method: proto.MethodTunnelOpen, Target: "10.0.3.12:5432", GrantKey: "10.0.3.12", Params: params})
	if q := got.Confirm; got.Kind != view.ReqConfirm || q.Method != view.ConfirmTunnel || q.Target != "10.0.3.12:5432" || q.Local != "127.0.0.1:15432" {
		t.Fatalf("open card %+v", q)
	}
	params, _ = json.Marshal(proto.TunnelOpenParams{RemotePort: 5432, RemoteHost: "10.0.3.12"})
	if q := permissionSubject(chana.PendingRequest{Method: proto.MethodTunnelOpen, Target: "10.0.3.12:5432", Params: params}).Confirm; q.Local != "" {
		t.Fatalf("no local port asked: %+v", q)
	}
	session := "ph-api-1"
	got = permissionSubject(chana.PendingRequest{Method: proto.MethodTunnelClose, Target: "10.0.3.12:5432",
		Tunnel: &proto.TunnelEntry{ID: "tn_2", RemoteHost: "10.0.3.12", RemotePort: 5432, LocalPort: 15432, CreatedBy: proto.TunnelByAgent, Session: &session, Connections: 2}})
	if q := got.Confirm; q.Method != view.ConfirmCloseTunnel || q.Local != "127.0.0.1:15432" || q.Owner != "ph-api-1" || q.Conns != 2 {
		t.Fatalf("close card %+v", q)
	}
	got = permissionSubject(chana.PendingRequest{Method: proto.MethodTunnelClose, Target: "localhost:8000",
		Tunnel: &proto.TunnelEntry{ID: "tn_3", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, CreatedBy: proto.TunnelByUser}})
	if q := got.Confirm; q.Owner != "" {
		t.Fatalf("the user's tunnel %+v", q)
	}
}

// Which session created an agent's tunnel follows renames, and a session
// that is gone owns none: not even a new one that takes its name.
func TestAgentTunnelsFollowSessions(t *testing.T) {
	a, p, _, _ := tunnelsApp(t, &portDialer{})
	at := connectionTunnels{a, a.current}
	open := func(port int, session string) string {
		t.Helper()
		res, err := at.OpenTunnel(a.ctx, proto.TunnelOpenParams{RemotePort: port}, false, &proto.SessionInfo{Name: session})
		if err != nil {
			t.Fatal(err)
		}
		return res.ID
	}
	renamed, gone := open(30321, "ph-a-1"), open(30322, "ph-b-1")
	a.reconcilePermissions(map[string]string{"ph-a-1": "ph-c-1", "ph-b-1": ""})
	sessions := map[string]*string{}
	for _, e := range at.ListTunnels() {
		sessions[e.ID] = e.Session
	}
	if s := sessions[renamed]; s == nil || *s != "ph-c-1" {
		t.Fatalf("renamed session's tunnel %v", s)
	}
	if s := sessions[gone]; s != nil {
		t.Fatalf("gone session's tunnel still %q's", *s)
	}
	until(t, p.drain, func() bool {
		for _, v := range a.m.Tunnels {
			if v.ID == renamed && v.Session != "ph-c-1" {
				return false
			}
		}
		return true
	})
}

// An agent's tunnel actions reach the activity stream, the ones no card
// asked about included (protocol §5.6 rule 4).
func TestTunnelActivity(t *testing.T) {
	h := newHarness(t)
	c := permissionConnection(t, h)
	session := &proto.SessionInfo{Name: "ph-app-1"}
	h.a.connectionEvent(c, chana.Event{Time: h.tt.Now(), Method: proto.MethodTunnelOpen, Session: session,
		Tunnel: &chana.TunnelEvent{ID: "tn_4", Target: "db.internal:5432", LocalPort: 15432}})
	h.a.connectionEvent(c, chana.Event{Time: h.tt.Now(), Method: proto.MethodTunnelClose, Session: session,
		Tunnel: &chana.TunnelEvent{ID: "tn_4", Target: "db.internal:5432", LocalPort: 15432}})
	h.a.connectionEvent(c, chana.Event{Time: h.tt.Now(), Method: proto.MethodTunnelOpen, Session: session,
		Tunnel: &chana.TunnelEvent{Target: "localhost:9"}, Err: proto.Errorf(proto.CodeTunnelFailed, "refused")})
	h.a.connectionEvent(c, chana.Event{Time: h.tt.Now(), Method: proto.MethodTunnelList, Session: session})
	// A call that ran as its connection ended is recorded all the same.
	c.cancel()
	h.a.connectionEvent(c, chana.Event{Time: h.tt.Now(), Method: proto.MethodTunnelClose, Session: session,
		Tunnel: &chana.TunnelEvent{ID: "tn_5", Target: "localhost:8080", LocalPort: 8080}})
	h.frame()
	acts := h.a.m.Activity
	if len(acts) != 4 || acts[3].Kind != view.ActTunnelClose || acts[3].Detail != "localhost:8080" {
		t.Fatalf("activity %+v", acts)
	}
	if a := acts[0]; a.Kind != view.ActTunnelOpen || a.Session != "ph-app-1" || a.Detail != "db.internal:5432" || a.Count != 15432 || a.Error != "" {
		t.Fatalf("open %+v", a)
	}
	if a := acts[1]; a.Kind != view.ActTunnelClose || a.Detail != "db.internal:5432" {
		t.Fatalf("close %+v", a)
	}
	if a := acts[2]; a.Kind != view.ActTunnelOpen || a.Error != "tunnel_failed" || a.Count != 0 {
		t.Fatalf("failed open %+v", a)
	}
	h.a.m.Drawer.Expanded, h.a.m.Drawer.AllSessions = true, true
	h.frame()
	h.frame()
	for _, s := range []string{"Opened a tunnel", "Closed a tunnel", "db.internal:5432 → localhost:15432"} {
		if !slices.Contains(h.tt.Texts(), s) {
			t.Errorf("drawer lacks %q: %q", s, h.tt.Texts())
		}
	}
}
