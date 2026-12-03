package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/localsettings"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestShellAlwaysAllowedSavesFromBackgroundServer(t *testing.T) {
	o := shellOptions(t)
	existing := localsettings.AlwaysAllowed{Host: "second", Method: proto.MethodBrowserAttach, Key: "*"}
	store := &settingsRecorder{value: localsettings.Snapshot{
		ServersRead: true, AlwaysAllowed: []localsettings.AlwaysAllowed{existing},
		Preview: localsettings.Preview{BrowserControl: localsettings.Of(true)},
	}}
	o.Settings = store
	s, p := testShell(t, o)
	if !slices.Equal(s.Model().Settings.AlwaysAllowed, []view.AlwaysAllowed{view.AlwaysAllowed(existing)}) {
		t.Fatal("idle model did not load the server grants")
	}
	first, second := connectTwo(t, s, p)
	c := permissionConnection(t, &harness{a: first})
	c.routesReady.Store(true)
	snapshot := permissionTestSnapshot()
	first.applyTmux(snapshot)
	ch := startPermissionChannel(t, first, c)
	caller := chana.BrowserCaller{
		Session:         &proto.SessionInfo{Name: "ph-app-1"},
		SessionIdentity: chana.SessionIdentity{Socket: snapshot.Socket, ID: "$1", Created: "1700000000"},
		Identity:        proto.Origin{Tmux: &proto.TmuxOrigin{Socket: snapshot.Socket, Pane: "%1"}},
	}
	if first.channelOptions(c).SSHAlias != "first" || second.channelOptions(c).SSHAlias != "second" {
		t.Fatal("channel options did not use each App's SSH alias")
	}
	g := localsettings.AlwaysAllowed{Host: "first", Method: proto.MethodBrowserNavigate, Key: "nas.local"}
	want := []view.AlwaysAllowed{view.AlwaysAllowed(existing), view.AlwaysAllowed(g)}
	saves := store.sets
	const raw = "http://nas.local/"
	if _, _, err := ch.BrowserLoad(t.Context(), caller, noHosts{}, raw); err == nil {
		t.Fatal("background navigation did not ask")
	}
	p.drain()
	if len(first.m.Pending) != 1 {
		t.Fatal("background channel did not show a request")
	}
	id := first.m.Pending[0].ID
	r := first.permissionCards[id].request
	first.m.Do(view.Action{Kind: view.DoAllowAlwaysAll, Request: id})
	if r.Resolution().Decision != chana.AllowAlwaysAll || s.app != second {
		t.Fatal("action did not allow the background request or switched the current server")
	}
	if !slices.Equal(first.m.Settings.AlwaysAllowed, want) || !slices.Equal(second.m.Settings.AlwaysAllowed, want) {
		t.Fatal("grant did not reach both models")
	}
	if got := store.value.AlwaysAllowed; !slices.Equal(got, []localsettings.AlwaysAllowed{existing, g}) || store.sets != saves+1 {
		t.Fatalf("saved grants %+v in %d writes", got, store.sets-saves)
	}
	if got, _, err := ch.BrowserLoad(t.Context(), caller, noHosts{}, raw); err != nil || got != raw {
		t.Fatalf("background channel did not apply the published grant: %v", err)
	}
	second.m.Settings.AlwaysAllowed = slices.Delete(second.m.Settings.AlwaysAllowed, 1, 2)
	s.AfterFrame()
	if got := store.value.AlwaysAllowed; !slices.Equal(got, []localsettings.AlwaysAllowed{existing}) || store.sets != saves+2 {
		t.Fatalf("settings removal did not save: %+v", got)
	}
	for _, a := range []*App{first, second} {
		if !slices.Equal(a.m.Settings.AlwaysAllowed, want[:1]) || !slices.Equal(a.appliedAlwaysAllowed, want[:1]) {
			t.Fatal("settings removal did not reach both Apps")
		}
	}
	if _, _, err := ch.BrowserLoad(t.Context(), caller, noHosts{}, raw); err == nil {
		t.Fatal("background channel still allowed the revoked host")
	}
	p.drain()
	if len(first.m.Pending) != 1 || first.permissionCards[first.m.Pending[0].ID].request.Method != g.Method {
		t.Fatal("the same background connection did not raise a new navigation card")
	}
	first.m.Do(view.Action{Kind: view.DoDeny, Request: first.m.Pending[0].ID})
}

func permissionTestSnapshot() proto.TmuxSnapshot {
	return proto.TmuxSnapshot{Socket: "/tmp/tmux-1000/default", Sessions: []proto.TmuxSession{{
		Name: "ph-app-1", ID: "$1", Created: "1700000000",
		Windows: []proto.TmuxWindow{{Panes: []proto.TmuxPane{{ID: "%1"}}}},
	}}}
}

// readyBrowser is browser control turned on with no endpoints.
type readyBrowser struct{}

func (readyBrowser) State() chana.BrowserState { return chana.BrowserOn }
func (readyBrowser) Endpoint(chana.BrowserCaller) (proto.BrowserAttachResult, bool) {
	return proto.BrowserAttachResult{}, false
}
func (readyBrowser) Attach(context.Context, chana.BrowserCaller) (proto.BrowserAttachResult, error) {
	return proto.BrowserAttachResult{}, proto.Errorf(proto.CodeNotReady, "no endpoints in this fixture")
}
func (readyBrowser) HandoffTab(chana.BrowserCaller) (chana.BrowserTab, bool) {
	return chana.BrowserTab{}, false
}

func startPermissionChannel(t *testing.T, a *App, c *connection) *chana.Channel {
	t.Helper()
	server, _, _ := sentinelSSH(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	client, err := server.dial(ctx)
	if err != nil {
		t.Fatalf("dial fixture SSH: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	opts := a.channelOptions(c)
	opts.Previewer = nil
	if c.browser == nil {
		// Production connections always have a browser; local network
		// grants need one that is on (BrowserHostAllowed).
		opts.Browser = readyBrowser{}
	}
	ch, err := chana.Start(client, opts)
	if err != nil {
		t.Fatalf("start fixture channel: %v", err)
	}
	t.Cleanup(func() { _ = ch.Close() })
	c.mu.Lock()
	c.channel = ch
	c.mu.Unlock()
	return ch
}

func TestAlwaysAllowedRetainedBrowserTabRequiresLiveEndpoint(t *testing.T) {
	f := newBrowserFixture(t)
	a := f.h.a
	a.o.BrowserPort = 9222
	snapshot := permissionTestSnapshot()
	f.c.routesReady.Store(true)
	a.applyTmux(snapshot)
	f.e.caller.SessionIdentity = chana.SessionIdentity{Socket: snapshot.Socket, ID: "$1", Created: "1700000000"}
	f.e.caller.Identity = proto.Origin{Tmux: &proto.TmuxOrigin{Socket: snapshot.Socket, Pane: "%1"}}
	ch := startPermissionChannel(t, a, f.c)
	a.addAlwaysAllowed(view.AlwaysAllowed{Host: a.o.Host, Method: proto.MethodBrowserNavigate, Key: "nas.local"})
	tab := f.tab(t, "T1", "https://example.org/")
	const raw = "http://nas.local/"
	if !a.browserNavigates(tab, raw) {
		t.Fatal("live endpoint could not use its session's persistent grant")
	}
	snapshot.Sessions = slices.Clone(snapshot.Sessions)
	snapshot.Sessions[0].Created = "1700000001"
	a.applyTmux(snapshot)
	if ch.BrowserReachable(f.e.callerOf(), f.e, raw, nil) || a.browserNavigates(tab, raw) {
		t.Fatal("the replaced session's endpoint inherited the grant")
	}
	a.browserEndpointEnded(f.e)
	if a.previewTab(tab.id) != tab || tab.browser.e != nil || a.browserNavigates(tab, raw) {
		t.Fatal("the retained tab used its stale session name")
	}
}

func TestAlwaysAllowedBrowserEndpointSurvivesRenameAndPaneLoss(t *testing.T) {
	f := newBrowserFixture(t)
	a := f.h.a
	a.o.BrowserPort = 9222
	snapshot := permissionTestSnapshot()
	f.c.routesReady.Store(true)
	a.applyTmux(snapshot)
	f.e.caller.SessionIdentity = chana.SessionIdentity{Socket: snapshot.Socket, ID: "$1", Created: "1700000000"}
	f.e.caller.Identity = proto.Origin{Tmux: &proto.TmuxOrigin{Socket: snapshot.Socket, Pane: "%1"}}
	ch := startPermissionChannel(t, a, f.c)
	caller := f.e.callerOf()
	const sessionHost = "http://nas.local/"
	if _, _, err := ch.BrowserLoad(t.Context(), caller, f.e, sessionHost); err == nil {
		t.Fatal("navigation did not ask for a session grant")
	}
	f.h.p.drain()
	if len(a.m.Pending) != 1 {
		t.Fatal("navigation card was not presented")
	}
	a.do(view.Action{Kind: view.DoAllowAlways, Request: a.m.Pending[0].ID})
	a.addAlwaysAllowed(view.AlwaysAllowed{Host: a.o.Host, Method: proto.MethodBrowserNavigate, Key: "files.local"})

	snapshot.Sessions = slices.Clone(snapshot.Sessions)
	snapshot.Sessions[0].Name = "ph-app-renamed"
	snapshot.Sessions[0].Windows = []proto.TmuxWindow{{Panes: []proto.TmuxPane{{ID: "%2"}}}}
	a.applyTmux(snapshot)
	if a.channelOptions(f.c).Session(caller.Identity) != nil || f.e.callerOf().Session.Name != "ph-app-1" {
		t.Fatal("test needs the endpoint's old name and its vanished original pane")
	}
	for _, raw := range []string{sessionHost, "http://files.local/"} {
		if !ch.BrowserReachable(caller, f.e, raw, nil) {
			t.Fatalf("same endpoint lost its grant for %s during rename", raw)
		}
	}
	if _, _, err := ch.BrowserLoad(t.Context(), caller, f.e, "http://new.local/"); err == nil {
		t.Fatal("ungranted host did not ask")
	}
	f.h.p.drain()
	if len(a.m.Pending) != 1 || a.m.Pending[0].Session != "ph-app-renamed" {
		t.Fatal("new navigation card did not use the current session name")
	}
	a.do(view.Action{Kind: view.DoDeny, Request: a.m.Pending[0].ID})
}

func TestAlwaysAllowedQueuedBrowserCardEndsWhenControlIsOff(t *testing.T) {
	f := newBrowserFixture(t)
	a := f.h.a
	r, _ := testPermission(t, f.h, "rq_late_browser", "ph-app-1")
	r.Method, r.GrantKey = proto.MethodBrowserAttach, "*"
	a.channelOptions(f.c).OnRequest(r)
	a.m.Settings.BrowserControl = false
	a.syncBrowserState()
	f.h.p.drain()
	a.do(view.Action{Kind: view.DoAllowAlwaysAll, Request: r.ID})
	if r.Resolution().Reason != string(chana.EndBrowserOff) || f.pending(r.ID) != nil || len(a.m.Settings.AlwaysAllowed) != 0 {
		t.Fatal("the late browser card could still grant persistent control")
	}
}

func TestAlwaysAllowedOnlyAfterWinningLocalApproval(t *testing.T) {
	for _, mode := range []string{"expired", "ended", "unresolved", "keyless", "spawn"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			r, finish := testPermission(t, h, "rq_always", "ph-app-1")
			switch mode {
			case "expired":
				r.Decide = func(chana.Decision) bool {
					finish(chana.Resolution{Decision: chana.Cancel, Reason: "expired"})
					return true
				}
			case "ended":
				r.Decide = func(chana.Decision) bool {
					finish(chana.Resolution{Decision: chana.Cancel, Reason: string(chana.EndSessionClosed)})
					return false
				}
			case "unresolved":
				r.Session = nil
			case "keyless":
				r.GrantKey = ""
			case "spawn":
				r.Method = proto.MethodAgentSpawn
			}
			h.a.presentRequest(c, r)
			h.p.drain()
			h.a.do(view.Action{Kind: view.DoAllowAlwaysAll, Request: r.ID})
			h.p.drain()
			store := &settingsRecorder{}
			s := shellOf(h.a)
			s.o.Settings = store
			s.saveSettings()
			if got := store.value.AlwaysAllowed; len(got) != 0 {
				t.Fatalf("unexpected saved grants %+v", got)
			}
			if len(h.a.m.Settings.Subagents.Places) != 0 || len(h.a.permissions.Grants()) != 0 {
				t.Fatal("server approval created other grants")
			}
		})
	}
}
