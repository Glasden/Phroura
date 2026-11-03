package chana

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"

	"phroura/internal/proto"
)

type tunnelOpen struct {
	p      proto.TunnelOpenParams
	remote bool
	owner  *proto.SessionInfo
}

// fakeTunnels stands for the app's tunnels: it lists entries and records
// what the channel asks of it.
type fakeTunnels struct {
	mu      sync.Mutex
	entries []proto.TunnelEntry
	opened  []tunnelOpen
	closed  []string
	// next, when set, replaces entries once they were listed: the
	// tunnels as they are by the time the next list reads them.
	next []proto.TunnelEntry
}

func (f *fakeTunnels) OpenTunnel(_ context.Context, p proto.TunnelOpenParams, remote bool, owner *proto.SessionInfo) (proto.TunnelOpenResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, tunnelOpen{p, remote, owner})
	host, _ := proto.NormalizeHost(p.Host())
	return proto.TunnelOpenResult{ID: "tn_9", RemoteHost: host, RemotePort: p.RemotePort, LocalPort: p.RemotePort, Created: true}, nil
}

func (f *fakeTunnels) ListTunnels() []proto.TunnelEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries := slices.Clone(f.entries)
	if f.next != nil {
		f.entries, f.next = f.next, nil
	}
	return entries
}

func (f *fakeTunnels) CloseTunnel(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, e := range f.entries {
		if e.ID == id {
			f.entries = slices.Delete(f.entries, i, i+1)
			f.closed = append(f.closed, id)
			return nil
		}
	}
	return proto.Errorf(proto.CodeNotFound, "no such tunnel")
}

func (f *fakeTunnels) lastOpen(t *testing.T) tunnelOpen {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.opened) == 0 {
		t.Fatal("no tunnel opened")
	}
	return f.opened[len(f.opened)-1]
}

func (f *fakeTunnels) closedIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.closed)
}

func strPtr(s string) *string { return &s }

func TestTunnelOpenConfirmsOtherHosts(t *testing.T) {
	tunnels := &fakeTunnels{}
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.AgentTunnels = tunnels })
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{proto.MethodTunnelOpen, proto.MethodTunnelList, proto.MethodTunnelClose} {
		if !slices.Contains(res.Methods, m) {
			t.Fatalf("hello lacks %s: %v", m, res.Methods)
		}
	}

	// Loopback, as given: no card, never past the server's loopback.
	var raw json.RawMessage
	if err := call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 8000}, &raw); err != nil {
		t.Fatal(err)
	}
	var opened proto.TunnelOpenResult
	if err := json.Unmarshal(raw, &opened); err != nil || opened.ID != "tn_9" || opened.Warnings == nil {
		t.Fatalf("result %s", raw)
	}
	if got := tunnels.lastOpen(t); got.remote || got.p.Host() != "localhost" || got.owner == nil || got.owner.Name != "ph-test-1" {
		t.Fatalf("loopback open %+v", got)
	}
	if err := call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 8000, RemoteHost: "0.0.0.0"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := tunnels.lastOpen(t); got.remote {
		t.Fatal("0.0.0.0 is the server's own loopback")
	}
	select {
	case r := <-cards:
		t.Fatalf("card for a loopback tunnel: %+v", r)
	default:
	}
	// An IP with a trailing dot is no loopback as given (§5.5), though it
	// normalizes to one.
	var dotted proto.PendingResult
	if err := call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 8000, RemoteHost: "127.0.0.1."}, &dotted); err != nil || !dotted.Pending {
		t.Fatalf("trailing dot: %+v %v", dotted, err)
	}
	if r := receiveCard(t, cards); r.Target != "127.0.0.1:8000" {
		t.Fatalf("trailing dot card %+v", r)
	} else {
		r.Decide(Deny)
	}

	// Another host: a card with the normalized target, per-host grant.
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 5432, RemoteHost: "DB.Internal.", LocalPort: 15432}, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !pending.Pending || r.Method != proto.MethodTunnelOpen || r.Target != "db.internal:5432" || r.GrantKey != "db.internal" || r.Tunnel != nil {
		t.Fatalf("card %+v", r)
	}
	var params proto.TunnelOpenParams
	if json.Unmarshal(r.Params, &params) != nil || params.LocalPort != 15432 {
		t.Fatalf("card params %s", r.Params)
	}
	n := len(tunnels.opened)
	if !r.Decide(AllowAlways) {
		t.Fatal("decide")
	}
	var done proto.TunnelOpenResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &done); err != nil {
		t.Fatal(err)
	}
	if got := tunnels.lastOpen(t); len(tunnels.opened) != n+1 || !got.remote || got.p.LocalPort != 15432 {
		t.Fatalf("confirmed open %+v", got)
	}
	// The grant covers that host, however it is written, and no other.
	if err := call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 6379, RemoteHost: "db.internal"}, &raw); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(raw, &opened) != nil || opened.ID != "tn_9" {
		t.Fatalf("granted host %s", raw)
	}
	if err := call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 5432, RemoteHost: "10.0.3.12"}, &pending); err != nil {
		t.Fatal(err)
	}
	if r := receiveCard(t, cards); r.Target != "10.0.3.12:5432" {
		t.Fatalf("other host %+v", r)
	}

	wantCode(t, call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 80, RemoteHost: "evil.example/x"}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodTunnelOpen, proto.TunnelOpenParams{RemotePort: 0}, nil), proto.CodeInvalidParams)
}

func TestTunnelCloseOwnedAndAmbiguous(t *testing.T) {
	tunnels := &fakeTunnels{entries: []proto.TunnelEntry{
		{ID: "tn_1", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, CreatedBy: proto.TunnelByAgent, Session: strPtr("ph-test-1")},
		{ID: "tn_2", RemoteHost: "10.0.3.12", RemotePort: 8000, LocalPort: 8001, CreatedBy: proto.TunnelByUser, Connections: 2},
		{ID: "tn_3", RemoteHost: "localhost", RemotePort: 5173, LocalPort: 5173, CreatedBy: proto.TunnelByAgent, Session: strPtr("ph-other-1")},
	}}
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.AgentTunnels = tunnels })
	c := h.helloed(t)

	var list proto.TunnelListResult
	if err := call(t, c, proto.MethodTunnelList, proto.TunnelListParams{}, &list); err != nil || len(list.Tunnels) != 3 {
		t.Fatalf("list %+v %v", list, err)
	}
	e := wantCode(t, call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{RemotePort: 8000}, nil), proto.CodeAmbiguous)
	var ids []string
	if b, _ := json.Marshal(e.Data["ids"]); json.Unmarshal(b, &ids) != nil || !slices.Equal(ids, []string{"tn_1", "tn_2"}) {
		t.Fatalf("ambiguous data %v", e.Data)
	}
	wantCode(t, call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{RemotePort: 9999}, nil), proto.CodeNotFound)
	wantCode(t, call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_77"}, nil), proto.CodeNotFound)
	wantCode(t, call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_1", RemotePort: 8000}, nil), proto.CodeInvalidParams)

	// Its own session's agent tunnel: closed at once.
	var closed proto.TunnelCloseResult
	if err := call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_1"}, &closed); err != nil || closed.ID != "tn_1" {
		t.Fatalf("own tunnel: %+v %v", closed, err)
	}
	// Another session's, and the user's: a card showing the tunnel, no grant.
	for _, id := range []string{"tn_3", "tn_2"} {
		var pending proto.PendingResult
		if err := call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: id}, &pending); err != nil || !pending.Pending {
			t.Fatalf("close %s: %+v %v", id, pending, err)
		}
		r := receiveCard(t, cards)
		if r.Tunnel == nil || r.Tunnel.ID != id || r.GrantKey != "" || r.Method != proto.MethodTunnelClose {
			t.Fatalf("card %+v", r)
		}
		if id == "tn_2" && (r.Target != "10.0.3.12:8000" || r.Tunnel.Connections != 2) {
			t.Fatalf("card %+v", r)
		}
		r.Decide(Allow)
		if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &closed); err != nil || closed.ID != id {
			t.Fatalf("closed %+v %v", closed, err)
		}
	}
	if got := tunnels.closedIDs(); !slices.Equal(got, []string{"tn_1", "tn_3", "tn_2"}) {
		t.Fatalf("closed %v", got)
	}
}

// Whose a tunnel is goes by the tunnel as it is when the call is
// authorized: its session gone since it was listed, a new one with the
// name owns none of it (§5.5).
func TestTunnelCloseSeesTheTunnelNow(t *testing.T) {
	tunnels := &fakeTunnels{
		entries: []proto.TunnelEntry{{ID: "tn_1", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, CreatedBy: proto.TunnelByAgent, Session: strPtr("ph-test-1")}},
		next:    []proto.TunnelEntry{{ID: "tn_1", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, CreatedBy: proto.TunnelByAgent}},
	}
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.AgentTunnels = tunnels })
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_1"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("close: %+v %v", pending, err)
	}
	if r := receiveCard(t, cards); r.Tunnel == nil || r.Tunnel.Session != nil {
		t.Fatalf("card %+v", r)
	}
	if len(tunnels.closedIDs()) != 0 {
		t.Fatal("closed as the caller's own")
	}
}

// Without a verified session no tunnel is the caller's own, whatever
// session it was opened for (§5.3).
func TestTunnelCloseWithoutSessionConfirms(t *testing.T) {
	tunnels := &fakeTunnels{entries: []proto.TunnelEntry{
		{ID: "tn_1", RemoteHost: "localhost", RemotePort: 8000, LocalPort: 8000, CreatedBy: proto.TunnelByAgent, Session: strPtr("ph-test-1")},
	}}
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.AgentTunnels = tunnels })
	c := h.dial(t)
	if err := call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Helper: "test", Token: testToken,
		Origin: proto.Origin{PID: 1, Via: proto.ViaCLI}}, nil); err != nil {
		t.Fatal(err)
	}
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_1"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("close: %+v %v", pending, err)
	}
	if r := receiveCard(t, cards); r.Session != nil || r.Tunnel == nil {
		t.Fatalf("card %+v", r)
	}
	if len(tunnels.closedIDs()) != 0 {
		t.Fatal("closed before confirmation")
	}
}

func TestTunnelMethodsAbsentWithoutHost(t *testing.T) {
	h := newHarness(t, nil, nil)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res.Methods, proto.MethodTunnelOpen) {
		t.Fatalf("methods %v", res.Methods)
	}
	wantCode(t, call(t, c, proto.MethodTunnelList, proto.TunnelListParams{}, nil), proto.CodeMethodNotFound)
	wantCode(t, call(t, c, proto.MethodTunnelClose, proto.TunnelCloseParams{ID: "tn_1"}, nil), proto.CodeMethodNotFound)
}
