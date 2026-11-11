package app

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

// browserFixture is a connection whose session ph-app-1 has a browser
// control endpoint (ADR-0035), made as Attach makes it, without the
// remote forward.
type browserFixture struct {
	h *harness
	c *connection
	b *connBrowser
	e *browserEndpoint
}

func newBrowserFixture(t *testing.T) *browserFixture {
	t.Helper()
	h := newHarness(t)
	c := permissionConnection(t, h)
	b := newConnBrowser(h.a, c)
	c.browser = b
	t.Cleanup(b.close)
	ep, err := b.gw.NewEndpoint("ph-app-1")
	if err != nil {
		t.Fatal(err)
	}
	e := &browserEndpoint{b: b, ep: ep, id: sessionIdentity{ID: "$1", Created: "1700000000"},
		caller: chana.BrowserCaller{Session: &proto.SessionInfo{Name: "ph-app-1"}, Origin: proto.Origin{Agent: &proto.AgentOrigin{Kind: proto.AgentClaude}}},
		hosts:  map[string]bool{}, tabs: map[string]browserTabInfo{}}
	b.endpoints[e.id] = e
	b.byEP[ep] = e
	h.a.m.Shown = "ph-app-1"
	h.a.m.Settings.BrowserControl = true
	h.a.browserOn.Store(true)
	return &browserFixture{h: h, c: c, b: b, e: e}
}

// tab makes an agent tab as NewTab does: made at a marker, then its target
// found and its first page loaded.
func (f *browserFixture) tab(t *testing.T, target, load string) *previewTab {
	t.Helper()
	tab, err := f.h.a.newBrowserTab(f.e, "about:blank#phroura-"+target)
	if err != nil {
		t.Fatal(err)
	}
	f.h.a.browserTabFound(tab, target, load)
	if load != "" {
		tab.page.(*fakePage).load("", nil)
	}
	return tab
}

// handoff raises browser.handoff's card for tab; inputs is what the card
// submitted.
func (f *browserFixture) handoff(t *testing.T, id string, tab *previewTab) (chana.PendingRequest, *[]any) {
	t.Helper()
	r, finish := testPermission(t, f.h, id, "ph-app-1")
	r.Kind, r.Method, r.Target, r.GrantKey = proto.RequestInput, proto.MethodBrowserHandoff, "", ""
	r.Params, _ = json.Marshal(proto.BrowserHandoffParams{Why: "Sign in to GitHub"})
	r.BrowserTab = &chana.BrowserTab{ID: tab.id, Host: "github.com"}
	var mu sync.Mutex
	inputs := &[]any{}
	r.Submit = func(input any) bool {
		mu.Lock()
		*inputs = append(*inputs, input)
		mu.Unlock()
		finish(chana.Resolution{Decision: chana.Allow})
		return true
	}
	f.h.a.channelOptions(f.c).OnRequest(r)
	f.h.frame()
	return r, inputs
}

func (f *browserFixture) pending(id string) *view.Request {
	i := slices.IndexFunc(f.h.a.m.Pending, func(r view.Request) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return &f.h.a.m.Pending[i]
}

// An agent tab opens in its session's right pane without showing (§5.6),
// laid out under what shows for the agent's clicks and screenshots, and
// its endpoint learns it for browser.handoff.
func TestBrowserTabsDoNotTakeOver(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	right, hidden := h.a.m.Right, h.a.m.Panes.RightHidden
	tab := f.tab(t, "T1", "https://github.com/login")
	h.frame()
	page := tab.page.(*fakePage)
	if !slices.Equal(page.urls, []string{"about:blank#phroura-T1", "https://github.com/login"}) {
		t.Fatalf("loads %q", page.urls)
	}
	if h.a.m.Right.Chosen != right.Chosen || h.a.m.Panes.RightHidden != hidden {
		t.Fatalf("agent tab took the pane: %+v", h.a.m.Right)
	}
	if tab.model.Browser == nil || !tab.model.Browser.Live || tab.model.Browser.User {
		t.Fatalf("browser %+v", tab.model.Browser)
	}
	if len(h.a.m.Mounts) != 1 || h.a.m.Mounts[0].Tab != tab.id {
		t.Fatalf("mounts %+v", h.a.m.Mounts)
	}
	if info := f.e.tabs["T1"]; info.tab != tab.id || info.host != "github.com" || info.user {
		t.Fatalf("endpoint's tab %+v", info)
	}
	// Its target never found, the tab closes.
	lost, err := h.a.newBrowserTab(f.e, "about:blank#phroura-lost")
	if err != nil {
		t.Fatal(err)
	}
	h.a.browserTabFound(lost, "", "https://example.com/")
	if h.a.previewTab(lost.id) != nil {
		t.Fatal("a tab without a target stayed")
	}
}

// Navigations LoadURL did not start go only to http and https; the tab's
// own marker and about:blank load.
func TestBrowserNavigationsFiltered(t *testing.T) {
	f := newBrowserFixture(t)
	tab := f.tab(t, "T1", "")
	page := tab.page.(*fakePage)
	for raw, want := range map[string]bool{
		"about:blank":            true,
		"about:blank#phroura-T1": true,
		"about:blank#phroura-T2": false,
		"file:///C:/Windows/":    false,
		"javascript:alert(1)":    false,
		"data:text/html,hi":      false,
		// No channel A: nothing it would have to rule on.
		"https://github.com/": false,
	} {
		if got := page.navigate(raw); got != want {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
}

// The tab's Take over and Hand back: who drives it shows on the tab and
// on the handoff card, and handing back answers the card (§5.5, §5.7).
func TestBrowserHandoffFromTab(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	tab := f.tab(t, "T1", "https://github.com/login")
	_, inputs := f.handoff(t, "rq_handoff", tab)
	card := f.pending("rq_handoff")
	if card == nil || card.Kind != view.ReqHandoff || card.Handoff.Why != "Sign in to GitHub" || card.Handoff.Host != "github.com" || card.Handoff.Taken {
		t.Fatalf("card %+v", card)
	}
	h.a.do(view.Action{Kind: view.DoBrowserTakeOver, Tab: tab.id})
	h.frame()
	if !tab.model.Browser.User || !f.pending("rq_handoff").Handoff.Taken || !f.e.tabs["T1"].user {
		t.Fatal("take over did not reach the tab, card and endpoint")
	}
	if len(h.a.m.Mounts) != 0 {
		t.Fatalf("the user's tab is mounted: %+v", h.a.m.Mounts)
	}
	if len(*inputs) != 0 {
		t.Fatal("taking over answered the card")
	}
	h.a.do(view.Action{Kind: view.DoBrowserHandBack, Tab: tab.id})
	until(t, h.frame, func() bool { return f.pending("rq_handoff") == nil })
	if len(*inputs) != 1 || (*inputs)[0] != (chana.BrowserHandedBack{}) {
		t.Fatalf("inputs %v", *inputs)
	}
	if tab.model.Browser.User || len(h.a.m.Mounts) != 1 {
		t.Fatal("handed back tab is not the agent's")
	}
	last := h.a.m.Activity[len(h.a.m.Activity)-1]
	if last.Kind != view.ActHandoff || last.Title != "github.com" || last.Outcome != view.OutcomeAllowed {
		t.Fatalf("activity %+v", last)
	}
}

// Taking over from the card shows the tab, as the user's own click; the
// card's Hand back hands it back.
func TestBrowserHandoffFromCard(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	h.a.m.Panes.RightHidden = true
	tab := f.tab(t, "T1", "https://github.com/login")
	_, inputs := f.handoff(t, "rq_handoff", tab)
	if !h.a.m.Panes.RightHidden {
		t.Fatal("the card opened the right pane")
	}
	h.a.do(view.Action{Kind: view.DoBrowserTakeOver, Request: "rq_handoff"})
	h.frame()
	right := h.a.rightPane("ph-app-1")
	if h.a.m.Panes.RightHidden || right.Chosen < 0 || right.Tabs[right.Chosen].ID != tab.id {
		t.Fatalf("tab not shown: hidden %v, %+v", h.a.m.Panes.RightHidden, right)
	}
	if !tab.model.Browser.User || !f.pending("rq_handoff").Handoff.Taken {
		t.Fatal("not taken over")
	}
	h.a.do(view.Action{Kind: view.DoBrowserHandBack, Request: "rq_handoff"})
	until(t, h.frame, func() bool { return f.pending("rq_handoff") == nil })
	if len(*inputs) != 1 || tab.model.Browser.User {
		t.Fatalf("hand back: inputs %v, user %v", *inputs, tab.model.Browser.User)
	}
}

// Closing the tab ends its handoff card as the tab closed; a card whose tab
// is gone ends so when the user acts on it.
func TestBrowserHandoffTabClosed(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	tab := f.tab(t, "T1", "https://github.com/login")
	r, _ := f.handoff(t, "rq_handoff", tab)
	h.a.destroyRightTab(tab.id)
	h.frame()
	if f.pending("rq_handoff") != nil || r.Resolution().Reason != string(chana.EndTabClosed) {
		t.Fatalf("card after the tab closed: %+v", r.Resolution())
	}
	last := h.a.m.Activity[len(h.a.m.Activity)-1]
	if last.Kind != view.ActHandoff || last.Outcome != view.OutcomeCancelled {
		t.Fatalf("activity %+v", last)
	}
	if _, ok := f.e.tabs["T1"]; ok {
		t.Fatal("the endpoint still has the closed tab")
	}
}

// An ended endpoint gives its tabs to the user: nothing to hand back, no
// shield, no mount (§5.7).
func TestBrowserEndpointEndedGivesTabs(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	tab := f.tab(t, "T1", "https://github.com/login")
	f.e.ep.Close()
	h.a.browserEndpointEnded(f.e)
	if tab.browser.e != nil || tab.model.Browser.Live || !tab.model.Browser.User || len(h.a.m.Mounts) != 0 {
		t.Fatalf("tab after its endpoint ended: %+v, mounts %+v", tab.model.Browser, h.a.m.Mounts)
	}
	h.a.do(view.Action{Kind: view.DoBrowserHandBack, Tab: tab.id})
	h.frame()
	if !tab.model.Browser.User {
		t.Fatal("handed back to no endpoint")
	}
}

// Turning browser control off ends the endpoints and every browser.* card,
// and no other (§5.3).
func TestBrowserTurnedOff(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	tab := f.tab(t, "T1", "https://github.com/login")
	handoff, _ := f.handoff(t, "rq_handoff", tab)
	other, _ := testPermission(t, h, "rq_other", "ph-app-1")
	h.a.channelOptions(f.c).OnRequest(other)
	h.frame()
	h.a.m.Settings.BrowserControl = false
	h.a.syncBrowserState()
	h.frame()
	select {
	case <-f.e.ep.Done():
	default:
		t.Fatal("endpoint outlived the switch")
	}
	if handoff.Resolution().Reason != string(chana.EndBrowserOff) || f.pending("rq_handoff") != nil {
		t.Fatalf("handoff card: %+v", handoff.Resolution())
	}
	if f.pending("rq_other") == nil || other.Resolution().Reason != "" {
		t.Fatal("another method's card ended")
	}
	if f.b.State() != chana.BrowserOff {
		t.Fatalf("state %v", f.b.State())
	}
}

// The switch takes effect on a restart: on without a debugging port, the
// helper is told to restart (§5.3).
func TestBrowserStateNeedsRestart(t *testing.T) {
	f := newBrowserFixture(t)
	f.h.a.syncBrowserState()
	if f.b.State() != chana.BrowserRestart || f.h.a.m.Settings.BrowserControlRunning {
		t.Fatalf("state %v, running %v", f.b.State(), f.h.a.m.Settings.BrowserControlRunning)
	}
	f.h.a.o.BrowserPort = 9333
	f.h.a.syncBrowserState()
	if f.b.State() != chana.BrowserOn || !f.h.a.m.Settings.BrowserControlRunning {
		t.Fatalf("state %v", f.b.State())
	}
}

// A snapshot without the session ends its endpoint (§5.5).
func TestBrowserRetain(t *testing.T) {
	f := newBrowserFixture(t)
	f.b.retain(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "ph-app-1", ID: "$1", Created: "1700000000"}}})
	select {
	case <-f.e.ep.Done():
		t.Fatal("a live session's endpoint ended")
	default:
	}
	// The same name, made again: another session.
	f.b.retain(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "ph-app-1", ID: "$1", Created: "1700000099"}}})
	select {
	case <-f.e.ep.Done():
	default:
		t.Fatal("a gone session's endpoint lived on")
	}
}

// With no web view open, WebView2's browser process is not running and
// nothing listens on its debugging port: the gateway's asking opens a blank
// page that starts it, which closes with the last endpoint.
func TestBrowserKeeper(t *testing.T) {
	f := newBrowserFixture(t)
	h := f.h
	port, err := tunnel.FreeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	h.a.o.BrowserPort = port
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := f.b.Upstream(ctx); err == nil {
		t.Fatal("upstream with nothing listening")
	}
	h.p.drain()
	if h.a.browserKeeper == nil || len(h.p.pages) != 1 || h.p.pages[0].url != "about:blank" {
		t.Fatalf("keeper %v, pages %d", h.a.browserKeeper, len(h.p.pages))
	}
	if h.p.pages[0].navigate("https://example.com/") {
		t.Fatal("the keeper navigated")
	}
	h.a.keepBrowser()
	if len(h.p.pages) != 1 {
		t.Fatal("a second keeper")
	}
	// An endpoint lives on: the keeper stays.
	h.a.dropBrowserKeeper()
	if h.a.browserKeeper == nil {
		t.Fatal("keeper dropped under a live endpoint")
	}
	f.b.mu.Lock()
	delete(f.b.endpoints, f.e.id)
	f.b.mu.Unlock()
	h.a.browserEndpointEnded(f.e)
	if h.a.browserKeeper != nil || h.p.pages[0].destroyed != 1 {
		t.Fatal("keeper outlived the endpoints")
	}
}
