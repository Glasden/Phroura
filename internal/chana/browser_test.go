package chana

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"phroura/internal/proto"
)

// fakeBrowser is a Browser whose endpoints are per session name.
type fakeBrowser struct {
	mu       sync.Mutex
	state    BrowserState
	attached map[string]proto.BrowserAttachResult
	attaches int
	attachFn func(BrowserCaller) error
	tab      *BrowserTab
}

const fakeCDPToken = "cdp-token-must-stay-out-of-logs"

func (b *fakeBrowser) State() BrowserState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

func (b *fakeBrowser) set(s BrowserState) {
	b.mu.Lock()
	b.state = s
	b.mu.Unlock()
}

func (b *fakeBrowser) Endpoint(c BrowserCaller) (proto.BrowserAttachResult, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.attached[c.Session.Name]
	r.Created = false
	return r, ok
}

func (b *fakeBrowser) Attach(_ context.Context, c BrowserCaller) (proto.BrowserAttachResult, error) {
	if b.attachFn != nil {
		if err := b.attachFn(c); err != nil {
			return proto.BrowserAttachResult{}, err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attaches++
	if b.attached == nil {
		b.attached = map[string]proto.BrowserAttachResult{}
	}
	r := proto.BrowserAttachResult{CDPURL: "ws://127.0.0.1:4000/devtools/browser/" + fakeCDPToken, Session: "phroura-0123456789abcdef", Created: true}
	b.attached[c.Session.Name] = r
	return r, nil
}

func (b *fakeBrowser) HandoffTab(BrowserCaller) (BrowserTab, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tab == nil {
		return BrowserTab{}, false
	}
	return *b.tab, true
}

func browserHarness(t *testing.T, b *fakeBrowser) (*harness, <-chan PendingRequest) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Browser = b })
	t.Cleanup(func() { checkNoSecrets(t, h.rec, fakeCDPToken) })
	return h, cards
}

func TestBrowserAttach(t *testing.T) {
	b := &fakeBrowser{}
	h, cards := browserHarness(t, b)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Methods, proto.MethodBrowserAttach) || !slices.Contains(res.Methods, proto.MethodBrowserHandoff) {
		t.Fatalf("methods %v", res.Methods)
	}
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &pending); err != nil || !pending.Pending {
		t.Fatalf("attach: %+v %v", pending, err)
	}
	r := receiveCard(t, cards)
	if r.Kind != proto.RequestConfirm || r.Method != proto.MethodBrowserAttach || r.GrantKey == "" || r.Session == nil {
		t.Fatalf("card %+v", r)
	}
	if !r.Decide(Allow) {
		t.Fatal("allow")
	}
	var got proto.BrowserAttachResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Created || !strings.Contains(got.CDPURL, fakeCDPToken) {
		t.Fatalf("result %+v", got)
	}
	// The session's next commands get the endpoint back without a card
	// or an Event.
	before := len(h.rec.methods())
	for range 3 {
		got = proto.BrowserAttachResult{}
		if err := call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &got); err != nil {
			t.Fatal(err)
		}
		if got.Created || got.CDPURL == "" {
			t.Fatalf("again %+v", got)
		}
	}
	if n := len(h.rec.methods()); n != before {
		t.Fatalf("events %v", h.rec.methods()[before:])
	}
	select {
	case r := <-cards:
		t.Fatalf("card %+v", r)
	default:
	}
}

func TestBrowserAttachAlwaysAllow(t *testing.T) {
	b := &fakeBrowser{}
	h, cards := browserHarness(t, b)
	c := h.helloed(t)
	var pending proto.PendingResult
	call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &pending)
	receiveCard(t, cards).Decide(AllowAlways)
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil); err != nil {
		t.Fatal(err)
	}
	// The endpoint ends (a reconnection); the grant still holds (§5.5).
	b.mu.Lock()
	b.attached = nil
	b.mu.Unlock()
	var got proto.BrowserAttachResult
	if err := call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &got); err != nil || !got.Created {
		t.Fatalf("granted: %+v %v", got, err)
	}
	// No setting skips the card where there is no grant.
	h.a.opts.Policy.SetLevel(proto.MethodBrowserAttach, Auto)
	h.a.opts.Policy.Revoke(Grant{Session: "ph-test-1", Method: proto.MethodBrowserAttach, Key: browserGrantKey})
	b.mu.Lock()
	b.attached = nil
	b.mu.Unlock()
	pending = proto.PendingResult{}
	if err := call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &pending); err != nil || !pending.Pending {
		t.Fatalf("auto: %+v %v", pending, err)
	}
	receiveCard(t, cards).Decide(Deny)
	wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodeDenied)
	h.a.opts.Policy.SetLevel(proto.MethodBrowserAttach, Disabled)
	wantCode(t, call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, nil), proto.CodePolicyDenied)
}

func TestBrowserSwitch(t *testing.T) {
	b := &fakeBrowser{state: BrowserOff}
	h, cards := browserHarness(t, b)
	c := h.helloed(t)
	// Off comes first: before invalid params, a missing session, a level.
	h.a.opts.Policy.SetLevel(proto.MethodBrowserAttach, Disabled)
	for _, m := range []string{proto.MethodBrowserAttach, proto.MethodBrowserHandoff} {
		e := wantCode(t, call(t, c, m, map[string]any{"wait": -1}, nil), proto.CodePolicyDenied)
		if e.Data["cause"] != proto.SpawnCauseOff || !strings.Contains(e.Message, proto.BrowserOffMessage) {
			t.Fatalf("%s: %+v", m, e)
		}
	}
	h.a.opts.Policy.SetLevel(proto.MethodBrowserAttach, "")
	b.set(BrowserRestart)
	e := wantCode(t, call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, nil), proto.CodeNotReady)
	if !strings.Contains(e.Message, proto.BrowserRestartMessage) {
		t.Fatalf("restart %+v", e)
	}
	// Turned off while the card waits: approving it does not attach.
	b.set(BrowserOn)
	var pending proto.PendingResult
	call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &pending)
	r := receiveCard(t, cards)
	b.set(BrowserOff)
	r.Decide(Allow)
	wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodePolicyDenied)
	if b.attaches != 0 {
		t.Fatal("attached while off")
	}
	// The terminal ends the cards it has as it turns off.
	b.set(BrowserOn)
	call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, &pending)
	r = receiveCard(t, cards)
	r.End(EndBrowserOff)
	e = wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodePolicyDenied)
	if e.Data["cause"] != proto.SpawnCauseOff {
		t.Fatalf("ended %+v", e)
	}
}

func TestBrowserUnresolved(t *testing.T) {
	b := &fakeBrowser{tab: &BrowserTab{ID: "t1"}}
	h, _ := browserHarness(t, b)
	h.a.opts.Session = func(proto.Origin) *proto.SessionInfo { return nil }
	c := h.helloed(t)
	for _, m := range []string{proto.MethodBrowserAttach, proto.MethodBrowserHandoff} {
		e := wantCode(t, call(t, c, m, proto.BrowserHandoffParams{Why: "log in"}, nil), proto.CodePolicyDenied)
		if e.Data["cause"] != proto.SpawnCauseUnresolved {
			t.Fatalf("%s: %+v", m, e)
		}
	}
}

func TestBrowserAttachNoForward(t *testing.T) {
	b := &fakeBrowser{attachFn: func(BrowserCaller) error {
		return proto.Errorf(proto.CodeUnsupported, "%s", proto.BrowserNoForwardMessage)
	}}
	h, cards := browserHarness(t, b)
	h.a.opts.Policy.remember("ph-test-1", proto.MethodBrowserAttach, browserGrantKey)
	c := h.helloed(t)
	e := wantCode(t, call(t, c, proto.MethodBrowserAttach, proto.BrowserAttachParams{}, nil), proto.CodeUnsupported)
	if e.Message != proto.BrowserNoForwardMessage {
		t.Fatalf("%+v", e)
	}
	select {
	case r := <-cards:
		t.Fatalf("card %+v", r)
	default:
	}
}

func TestBrowserHandoff(t *testing.T) {
	b := &fakeBrowser{}
	h, cards := browserHarness(t, b)
	c := h.helloed(t)
	e := wantCode(t, call(t, c, proto.MethodBrowserHandoff, proto.BrowserHandoffParams{Why: "log in"}, nil), proto.CodeNotFound)
	if e.Message != proto.BrowserNoTabMessage {
		t.Fatalf("no tab %+v", e)
	}
	wantCode(t, call(t, c, proto.MethodBrowserHandoff, proto.BrowserHandoffParams{}, nil), proto.CodeInvalidParams)
	b.tab = &BrowserTab{ID: "t1", Host: "github.com"}
	handoff := func(why string) (proto.PendingResult, PendingRequest) {
		t.Helper()
		var pending proto.PendingResult
		if err := call(t, c, proto.MethodBrowserHandoff, proto.BrowserHandoffParams{Why: why}, &pending); err != nil || !pending.Pending {
			t.Fatalf("handoff: %+v %v", pending, err)
		}
		return pending, receiveCard(t, cards)
	}
	pending, r := handoff("log in " + testToken)
	if r.Kind != proto.RequestInput || r.BrowserTab == nil || r.BrowserTab.ID != "t1" || r.BrowserTab.Host != "github.com" ||
		strings.Contains(r.Target, testToken) || !strings.HasPrefix(r.Target, "log in") || r.GrantKey != "" {
		t.Fatalf("card %+v", r)
	}
	if r.Decide(Allow) {
		t.Fatal("allowed without the user's hand-back")
	}
	if !r.Submit(BrowserHandedBack{}) {
		t.Fatal("submit")
	}
	var got proto.BrowserHandoffResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &got); err != nil || !got.HandedBack {
		t.Fatalf("result %+v %v", got, err)
	}
	// Ignored, it is denied; the tab closed, it is cancelled with a cause.
	pending, r = handoff("log in")
	r.Decide(Deny)
	wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodeDenied)
	pending, r = handoff("log in")
	r.End(EndTabClosed)
	e = wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodeCancelled)
	if e.Data["cause"] != proto.BrowserCauseTabClosed {
		t.Fatalf("closed %+v", e)
	}
	for _, ev := range h.rec.methods() {
		if ev == proto.MethodBrowserHandoff {
			return
		}
	}
	t.Fatal("no activity entry")
}

func TestAskBrowserHost(t *testing.T) {
	b := &fakeBrowser{}
	h, cards := browserHarness(t, b)
	c := h.helloed(t)
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	caller := BrowserCaller{Session: owner, SessionIdentity: fixtureSessionIdentity(owner.Name), Identity: proto.Origin{PID: 4242, CWD: "/home/u/proj", Via: proto.ViaCLI,
		Tmux: &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"}}}
	var allowed int
	id, err := h.a.AskBrowserHost(caller, "192.168.1.1", func() { allowed++ })
	if err != nil || !strings.HasPrefix(id, "rq_") {
		t.Fatalf("ask %q %v", id, err)
	}
	r := receiveCard(t, cards)
	if r.Method != proto.MethodBrowserNavigate || r.Kind != proto.RequestConfirm || r.GrantKey != "192.168.1.1" || r.Target != "192.168.1.1" {
		t.Fatalf("card %+v", r)
	}
	// One card a session at a time.
	_, err = h.a.AskBrowserHost(caller, "nas.local", nil)
	if e := wantCode(t, err, proto.CodeBusy); e.Data["requestId"] != id {
		t.Fatalf("busy %+v", e)
	}
	r.Decide(AllowAlways)
	// The agent collects it from its session with phroura wait.
	var got proto.BrowserNavigateResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: id}, &got); err != nil || got.Host != "192.168.1.1" {
		t.Fatalf("wait %+v %v", got, err)
	}
	if allowed != 0 || !h.a.BrowserHostAllowed(caller, "192.168.1.1") || h.a.BrowserHostAllowed(caller, "nas.local") ||
		h.a.BrowserHostAllowed(BrowserCaller{Session: &proto.SessionInfo{Name: "other"}}, "192.168.1.1") {
		t.Fatal("grant")
	}
	if _, err := h.a.AskBrowserHost(BrowserCaller{}, "nas.local", nil); err == nil {
		t.Fatal("asked for no session")
	}
}

type fakeHosts map[string]bool

func (h fakeHosts) Allowed(host string) bool { return h[host] }
func (h fakeHosts) Allow(host string)        { h[host] = true }

func TestBrowserLoad(t *testing.T) {
	b := &fakeBrowser{}
	h, cards := browserHarness(t, b)
	page := pageServer(t)
	h.d.route("127.0.0.1:5173", page.Listener.Addr().String())
	c := h.helloed(t)
	caller := BrowserCaller{Session: &proto.SessionInfo{Name: "ph-test-1"}, SessionIdentity: fixtureSessionIdentity("ph-test-1"), Identity: proto.Origin{PID: 4242, CWD: "/home/u/proj", Via: proto.ViaCLI,
		Tmux: &proto.TmuxOrigin{Pane: "%3", Socket: "/tmp/tmux-1000/default"}}}
	hosts := fakeHosts{}
	ctx := t.Context()
	for _, raw := range []string{"file:///etc/passwd", "javascript:alert(1)", "data:text/html,x", "edge://settings", "http://example.com/?t=" + testToken} {
		if _, _, err := h.a.BrowserLoad(ctx, caller, hosts, raw); err == nil || !strings.HasPrefix(err.Error(), "Phroura: ") || strings.Contains(err.Error(), testToken) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if load, tun, err := h.a.BrowserLoad(ctx, caller, hosts, "https://example.com/a?b=c"); err != nil || tun != nil || load != "https://example.com/a?b=c" {
		t.Fatalf("public %q %v %v", load, tun, err)
	}
	if load, _, err := h.a.BrowserLoad(ctx, caller, hosts, "about:blank"); err != nil || load != "about:blank" {
		t.Fatalf("blank %q %v", load, err)
	}
	// A server port goes through a tunnel, as preview.open's.
	load, tun, err := h.a.BrowserLoad(ctx, caller, hosts, "http://localhost:5173/app")
	if err != nil || tun == nil || tun.RemotePort != 5173 || load != "http://localhost:"+strconv.Itoa(tun.LocalPort)+"/app" {
		t.Fatalf("loopback %q %+v %v", load, tun, err)
	}
	tunnelPort := func(p int) bool { return p == tun.LocalPort }
	if !h.a.BrowserReachable(caller, hosts, load, tunnelPort) || h.a.BrowserReachable(caller, hosts, "http://127.0.0.1:9/", tunnelPort) {
		t.Fatal("loopback reachability")
	}
	// A local network host asks once; allowed, it loads.
	_, _, err = h.a.BrowserLoad(ctx, caller, hosts, "http://192.168.1.1/admin")
	if err == nil || !strings.Contains(err.Error(), "local network; asked the user (rq_") {
		t.Fatalf("lan %v", err)
	}
	if h.a.BrowserReachable(caller, hosts, "http://192.168.1.1/x", tunnelPort) {
		t.Fatal("reachable before allowed")
	}
	_, _, err = h.a.BrowserLoad(ctx, caller, hosts, "http://nas.local/")
	if err == nil || !strings.Contains(err.Error(), "another request") {
		t.Fatalf("busy %v", err)
	}
	r := receiveCard(t, cards)
	r.Decide(Allow)
	var got proto.BrowserNavigateResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: r.ID}, &got); err != nil || got.Host != "192.168.1.1" {
		t.Fatalf("wait %+v %v", got, err)
	}
	if load, _, err := h.a.BrowserLoad(ctx, caller, hosts, "http://192.168.1.1/admin"); err != nil || load != "http://192.168.1.1/admin" {
		t.Fatalf("allowed %q %v", load, err)
	}
	if !h.a.BrowserReachable(caller, hosts, "http://192.168.1.1/x", tunnelPort) || h.a.BrowserHostAllowed(caller, "192.168.1.1") {
		t.Fatal("allowed once: this endpoint only")
	}
	for raw, want := range map[string]bool{
		"https://example.com/": true, "wss://example.com/s": true, "data:image/png;base64,AA": true, "blob:https://example.com/1": true,
		"file:///c:/x": false, "http://10.0.0.2/": false, "ws://127.0.0.1:1/": false, "chrome://gpu": false,
		"https://example.com/?" + testToken: false,
	} {
		if got := h.a.BrowserReachable(caller, hosts, raw, tunnelPort); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}
