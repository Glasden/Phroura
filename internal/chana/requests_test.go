package chana

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

func permissionHarness(t *testing.T, tweak func(*Channel)) (*harness, <-chan PendingRequest, *fakeHost) {
	cards := make(chan PendingRequest, 64)
	host := hostFunc(func(context.Context, string, string) ([]string, error) { return nil, nil })
	h := newHarness(t, host, func(a *Channel) {
		a.opts.OnRequest = func(r PendingRequest) { cards <- r }
		if tweak != nil {
			tweak(a)
		}
	})
	return h, cards, host
}
func receiveCard(t *testing.T, cards <-chan PendingRequest) PendingRequest {
	t.Helper()
	select {
	case r := <-cards:
		return r
	case <-time.After(time.Second):
		t.Fatal("no confirmation card")
	}
	return PendingRequest{}
}
func pendingPreview(t *testing.T, c *proto.Conn, raw string) proto.PendingResult {
	t.Helper()
	var p proto.PendingResult
	if err := call(t, c, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: raw}, &p); err != nil {
		t.Fatal(err)
	}
	if !p.Pending || p.RequestID == "" {
		t.Fatalf("not pending: %+v", p)
	}
	return p
}
func waitParams(id string, seconds int) proto.RequestWaitParams {
	return proto.RequestWaitParams{RequestID: id, Timeout: &seconds}
}

func TestPreviewConfirmationLifecycle(t *testing.T) {
	h, cards, host := permissionHarness(t, nil)
	c := h.helloed(t)
	pending := pendingPreview(t, c, "http://Example.COM:8080/path?q=1#frag")
	r := receiveCard(t, cards)
	if r.ID != pending.RequestID || r.Kind != proto.RequestConfirm || r.Method != proto.MethodPreviewOpen || r.GrantKey != "example.com" || r.Expires.Sub(r.Arrived) != 10*time.Minute {
		t.Fatalf("card %+v", r)
	}
	if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 || len(h.tunnels.List()) != 0 {
		t.Fatal("side effect before approval")
	}
	var still proto.PendingResult
	if err := call(t, c, proto.MethodRequestWait, waitParams("", 0), &still); err != nil || still.RequestID != r.ID {
		t.Fatalf("wait without ID %+v %v", still, err)
	}
	// The original CLI may disappear; confirmation and execution survive it.
	c.Close()
	if !r.Decide(Allow) || r.Decide(Deny) {
		t.Fatal("decision was not claimed exactly once")
	}
	c = h.helloed(t)
	var result proto.PreviewOpenResult
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), &result); err != nil {
		t.Fatal(err)
	}
	if result.PreviewID == "" || result.Tunnel != nil || result.LocalURL != "http://example.com:8080/path?q=1#frag" || result.Warnings == nil {
		t.Fatalf("result %+v", result)
	}
	calls, _ := host.snapshot()
	if len(calls) != 1 || calls[0] != result.LocalURL || h.d.count() != 0 {
		t.Fatalf("direct load %v", calls)
	}
	// Retained results have the original result shape, with no method wrapper.
	var raw json.RawMessage
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 0), &raw); err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	json.Unmarshal(raw, &fields)
	if _, ok := fields["method"]; ok || fields["previewId"] != result.PreviewID {
		t.Fatal("wrapped result")
	}
	if err := call(t, c, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: r.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, c, proto.MethodRequestWait, waitParams(r.ID, 0), &result); err != nil {
		t.Fatal("late cancel changed result")
	}
	events, _ := h.rec.snapshot()
	n := 0
	for _, e := range events {
		if e.Method == proto.MethodPreviewOpen {
			n++
			if e.Preview == nil || e.Preview.ID != result.PreviewID || e.Err != nil {
				t.Fatal("missing completion event")
			}
		}
	}
	if n != 1 {
		t.Fatalf("preview events %d", n)
	}
}

func TestRequestDecisionsBusyAndExpiry(t *testing.T) {
	for _, mode := range []string{"deny", "cancel RPC", "cancel UI", "expire"} {
		t.Run(mode, func(t *testing.T) {
			h, cards, host := permissionHarness(t, func(a *Channel) {
				if mode == "expire" {
					a.confirmTTL = 80 * time.Millisecond
				}
			})
			c := h.helloed(t)
			p := pendingPreview(t, c, "https://example.com/")
			r := receiveCard(t, cards)
			if mode != "expire" {
				// Another pane in the same session shares its pending slot.
				other := h.dial(t)
				if err := call(t, other, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: proto.Origin{Tmux: &proto.TmuxOrigin{Pane: "%4", Socket: "/tmp/tmux-1000/default"}}}, nil); err != nil {
					t.Fatal(err)
				}
				_, err := preview(t, other, proto.PreviewOpenParams{URL: "https://other.example/"})
				if e := wantCode(t, err, proto.CodeBusy); e.Data["requestId"] != p.RequestID {
					t.Fatalf("busy %+v", e)
				}
			}
			code := proto.CodeDenied
			switch mode {
			case "deny":
				r.Decide(Deny)
			case "cancel RPC":
				code = proto.CodeCancelled
				if err := call(t, c, proto.MethodRequestCancel, proto.RequestCancelParams{}, nil); err != nil {
					t.Fatal(err)
				}
			case "cancel UI":
				code = proto.CodeCancelled
				r.Decide(Cancel)
			case "expire":
				code = proto.CodeExpired
			}
			wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(r.ID, 1), nil), code)
			select {
			case <-r.Closed:
			default:
				t.Fatal("card stayed open")
			}
			if r.Decide(Allow) {
				t.Fatal("terminal decision was undone")
			}
			if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 {
				t.Fatal("unapproved action executed")
			}
		})
	}
}

func TestRequestNotificationAndWaitInOriginalCall(t *testing.T) {
	h, cards, _ := permissionHarness(t, nil)
	nc, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	notifications := make(chan proto.RequestPendingParams, 1)
	c := proto.NewConn(nc, proto.ConnOptions{OnNotify: func(method string, p json.RawMessage) {
		if method == proto.NotifyRequestPending {
			var n proto.RequestPendingParams
			json.Unmarshal(p, &n)
			notifications <- n
		}
	}})
	go c.Run()
	t.Cleanup(func() { c.Close() })
	if _, err := hello(t, c, testToken, proto.Version); err != nil {
		t.Fatal(err)
	}
	answer := make(chan error, 1)
	go func() {
		var result proto.PreviewOpenResult
		answer <- call(t, c, proto.MethodPreviewOpen, proto.PreviewOpenParams{URL: "https://example.com/", Wait: 2}, &result)
	}()
	r := receiveCard(t, cards)
	select {
	case n := <-notifications:
		if n.RequestID != r.ID || n.Kind != proto.RequestConfirm {
			t.Fatal("pending notification")
		}
	case <-time.After(time.Second):
		t.Fatal("no immediate notification")
	}
	select {
	case <-answer:
		t.Fatal("original call did not wait")
	default:
	}
	r.Decide(Allow)
	if err := <-answer; err != nil {
		t.Fatal(err)
	}
}

func dialOrigin(t *testing.T, h *harness, session string) *proto.Conn {
	t.Helper()
	c := h.dial(t)
	if err := call(t, c, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Token: testToken, Origin: proto.Origin{PID: 5, CWD: session}}, nil); err != nil {
		t.Fatal(err)
	}
	return c
}
func TestGrantsIsolatedRenamedRevokedAndDisabled(t *testing.T) {
	h, cards, host := permissionHarness(t, func(a *Channel) {
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
			if o.CWD == "unknown" {
				return nil
			}
			return &proto.SessionInfo{Name: o.CWD}
		}
	})
	a := dialOrigin(t, h, "one")
	b := dialOrigin(t, h, "two")
	p := pendingPreview(t, a, "http://EXAMPLE.COM./")
	r := receiveCard(t, cards)
	r.Decide(AllowAlways)
	if err := call(t, a, proto.MethodRequestWait, waitParams(p.RequestID, 1), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := preview(t, a, proto.PreviewOpenParams{URL: "https://example.com:8443/x"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cards:
		t.Fatal("remembered host asked twice")
	default:
	}
	pendingPreview(t, b, "http://example.com/")
	other := receiveCard(t, cards)
	if other.Session.Name != "two" {
		t.Fatal("grant leaked between sessions")
	}
	other.Decide(Deny)
	pendingPreview(t, a, "http://elsewhere.example/")
	receiveCard(t, cards).Decide(Deny)
	h.a.RenameSession("one", "renamed", nil)
	renamed := dialOrigin(t, h, "renamed")
	if _, err := preview(t, renamed, proto.PreviewOpenParams{URL: "http://example.com/"}); err != nil {
		t.Fatal(err)
	}
	h.a.opts.Policy.SetLevel(proto.MethodPreviewOpen, Disabled)
	_, err := preview(t, renamed, proto.PreviewOpenParams{URL: "http://example.com/"})
	wantCode(t, err, proto.CodePolicyDenied)
	h.a.opts.Policy.SetLevel(proto.MethodPreviewOpen, Auto)
	h.a.ForgetSession("renamed")
	pendingPreview(t, renamed, "http://example.com/")
	receiveCard(t, cards).Decide(Deny)
	unknown := dialOrigin(t, h, "unknown")
	pendingPreview(t, unknown, "http://example.com/")
	receiveCard(t, cards).Decide(AllowAlways)
	pendingPreview(t, unknown, "http://example.com/")
	receiveCard(t, cards).Decide(Deny)
	if h.d.count() != 0 {
		t.Fatal("external host tunneled")
	}
	if calls, _ := host.snapshot(); len(calls) < 3 {
		t.Fatal("approved loads missing")
	}
}

func TestRequestRetentionAndConnectionEnd(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.resultTTL = 50 * time.Millisecond })
	c := h.helloed(t)
	p := pendingPreview(t, c, "http://example.com/")
	r := receiveCard(t, cards)
	r.Decide(Deny)
	wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeDenied)
	deadline := time.Now().Add(time.Second)
	for {
		err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil)
		e, ok := proto.AsError(err)
		if ok && e.Code == proto.CodeNotFound {
			break
		}
		if !ok || e.Code != proto.CodeDenied || time.Now().After(deadline) {
			t.Fatalf("retention: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	p = pendingPreview(t, c, "http://example.com/")
	r = receiveCard(t, cards)
	waiting := make(chan error, 1)
	go func() { waiting <- call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 5), nil) }()
	if err := h.a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-waiting; err == nil {
		t.Fatal("connection did not end waiting call")
	}
	select {
	case <-r.Closed:
	default:
		t.Fatal("connection left a card open")
	}
	if r.Resolution().Reason != "connection_lost" || r.Decide(Allow) {
		t.Fatal("stale request survived")
	}
	fresh, _, _ := permissionHarness(t, nil)
	newClient := fresh.helloed(t)
	wantCode(t, call(t, newClient, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeNotFound)
}

func TestRequestExecutionAndCancellationRace(t *testing.T) {
	entered, finish := make(chan struct{}), make(chan struct{})
	var executions atomic.Int32
	h, cards, host := permissionHarness(t, nil)
	host.setShow(func(ctx context.Context, _, _ string) ([]string, error) {
		executions.Add(1)
		close(entered)
		select {
		case <-finish:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	c := h.helloed(t)
	p := pendingPreview(t, c, "http://example.com/")
	r := receiveCard(t, cards)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() { r.Decide(Allow) })
	}
	wg.Wait()
	<-entered
	if err := call(t, c, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: p.RequestID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, c, proto.MethodRequestWait, waitParams("", 0), nil); err != nil {
		t.Fatal(err)
	}
	close(finish)
	if err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 1), nil); err != nil {
		t.Fatal(err)
	}
	if executions.Load() != 1 {
		t.Fatal("duplicate execution")
	}
}

func TestDisplayRateLimitAndExemptions(t *testing.T) {
	a := newChannel(Options{}, testToken)
	defer a.Close()
	for range 30 {
		if err := a.rate("one", proto.MethodPreviewOpen); err != nil {
			t.Fatal(err)
		}
	}
	e := wantCode(t, a.rate("one", proto.MethodPreviewOpen), proto.CodeRateLimited)
	if e.Data["retryAfter"] == nil {
		t.Fatal("missing retryAfter")
	}
	for _, method := range []string{proto.MethodHello, proto.MethodPing, proto.MethodSessionStatus, proto.MethodAgentModel, proto.MethodAgentContext, proto.MethodRequestWait, proto.MethodRequestCancel, "tunnel.list", "tunnel.close"} {
		if err := a.rate("one", method); err != nil {
			t.Fatalf("exempt %s", method)
		}
	}
	if err := a.rate("two", proto.MethodPreviewOpen); err != nil {
		t.Fatal("cross-session rate limit")
	}
	a.requestsMu.Lock()
	for i := range a.rates["one"] {
		a.rates["one"][i] = time.Now().Add(-time.Minute - time.Second)
	}
	a.requestsMu.Unlock()
	if err := a.rate("one", proto.MethodPreviewOpen); err != nil {
		t.Fatal("rolling window did not recover")
	}
}

func TestPreviewTargetsCannotBypassConfirmation(t *testing.T) {
	for _, tc := range []struct {
		url     string
		invalid bool
	}{
		{"http://127.0.0.1.nip.io/", false}, {"http://[::ffff:127.0.0.1]/", false},
		{"http://localhost@evil.com/", false}, {"http://0x7f000001/", true}, {"http://127.1/", true},
		{"http://127.0.0.1./", true}, {"http://ＬＯＣＡＬＨＯＳＴ/", false}, {"http://ＥＸＡＭＰＬＥ.com/", false},
	} {
		t.Run(tc.url, func(t *testing.T) {
			h, cards, host := permissionHarness(t, nil)
			c := h.helloed(t)
			if tc.invalid {
				_, err := preview(t, c, proto.PreviewOpenParams{URL: tc.url})
				wantCode(t, err, proto.CodeInvalidParams)
			} else {
				pendingPreview(t, c, tc.url)
				r := receiveCard(t, cards)
				r.Decide(Deny)
			}
			if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 || len(h.tunnels.List()) != 0 {
				t.Fatal("URL spelling bypassed confirmation")
			}
		})
	}
}

func TestGrantsPersistAcrossConnections(t *testing.T) {
	policy := &Policy{}
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Policy = policy })
	c := h.helloed(t)
	p := pendingPreview(t, c, "https://example.com/")
	receiveCard(t, cards).Decide(AllowAlways)
	if err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 1), nil); err != nil {
		t.Fatal(err)
	}
	h.a.Close()
	fresh, again, _ := permissionHarness(t, func(a *Channel) { a.opts.Policy = policy })
	if _, err := preview(t, fresh.helloed(t), proto.PreviewOpenParams{URL: "http://example.com:8080/"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-again:
		t.Fatal("reconnect lost grant")
	default:
	}
	if policy.allowed("ph-test-1", "tunnel.open", "example.com") {
		t.Fatal("grant leaked across methods")
	}
}

func TestInputRequestMechanism(t *testing.T) {
	cards := make(chan PendingRequest, 1)
	a := newChannel(Options{OnRequest: func(r PendingRequest) { cards <- r }}, testToken)
	defer a.Close()
	left, right := net.Pipe()
	var submitted atomic.Int32
	s := &session{a: a, identity: proto.Origin{PID: 7, CWD: "/project"}}
	server := proto.NewConn(left, proto.ConnOptions{Handler: func(ctx context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodRequestWait {
			result, _, err := s.requestWait(ctx, req)
			return result, err
		}
		return s.authorize(ctx, req, Situation{}, 0, "", "", func(_ context.Context, _ *proto.SessionInfo, input any) (any, error) {
			if input != "private-input-sentinel" {
				return nil, proto.Errorf(proto.CodeInvalidParams, "bad submission")
			}
			submitted.Add(1)
			return map[string]bool{"stored": true}, nil
		})
	}})
	client := proto.NewConn(right, proto.ConnOptions{})
	go server.Run()
	go client.Run()
	defer server.Close()
	defer client.Close()
	var pending proto.PendingResult
	if err := call(t, client, "secret.request", map[string]any{"names": []string{"KEY"}}, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if r.Kind != proto.RequestInput || r.Expires.Sub(r.Arrived) != 30*time.Minute || r.Submit == nil || submitted.Load() != 0 {
		t.Fatal("input lifecycle")
	}
	if r.Decide(Allow) || r.Decide(AllowAlways) {
		t.Fatal("input approved without a form submission")
	}
	if !r.Submit("private-input-sentinel") || r.Submit("again") {
		t.Fatal("input submitted more than once")
	}
	var raw json.RawMessage
	if err := call(t, client, proto.MethodRequestWait, waitParams(pending.RequestID, 1), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"stored":true}` || submitted.Load() != 1 {
		t.Fatalf("input result %s", raw)
	}
}

func TestLoopbackConfirmationHasNoSideEffects(t *testing.T) {
	h, cards, host := permissionHarness(t, func(a *Channel) { a.opts.Policy.SetLevel(proto.MethodPreviewOpen, Confirm) })
	c := h.helloed(t)
	pendingPreview(t, c, "http://localhost:5173/")
	r := receiveCard(t, cards)
	if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 || len(h.tunnels.List()) != 0 {
		t.Fatal("loopback tunnel or page created before approval")
	}
	r.Decide(Deny)
}

func TestPreviewNormalizedGrantKey(t *testing.T) {
	h, cards, _ := permissionHarness(t, nil)
	c := h.helloed(t)
	p := pendingPreview(t, c, "https://bücher.example/")
	r := receiveCard(t, cards)
	if r.GrantKey != "xn--bcher-kva.example" || r.Target != "https://xn--bcher-kva.example/" {
		t.Fatalf("host %s %s", r.GrantKey, r.Target)
	}
	r.Decide(AllowAlways)
	if err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 1), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := preview(t, c, proto.PreviewOpenParams{URL: "http://XN--BCHER-KVA.EXAMPLE.:8443/"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cards:
		t.Fatal("equivalent IDN host asked twice")
	default:
	}
}
