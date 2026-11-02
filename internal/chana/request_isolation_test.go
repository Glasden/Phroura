package chana

import (
	"context"
	"encoding/hex"
	"net"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"glaterm/internal/proto"
)

func TestRequestIDRandom(t *testing.T) {
	seen := map[string]bool{}
	for range 256 {
		id := newRequestID()
		random, err := hex.DecodeString(strings.TrimPrefix(id, "rq_"))
		if !strings.HasPrefix(id, "rq_") || err != nil || len(random) < 8 || seen[id] {
			t.Fatal("request ID is not a distinct random identifier")
		}
		seen[id] = true
	}
}

func TestRequestOriginIsolation(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo { return &proto.SessionInfo{Name: o.CWD} }
	})
	owner, other := dialOrigin(t, h, "owner"), dialOrigin(t, h, "other")
	pending := pendingPreview(t, owner, "https://example.com/path?private=query#fragment")
	r := receiveCard(t, cards)
	for _, client := range []*proto.Conn{other, owner} {
		id := pending.RequestID
		if client == owner {
			id = "rq_unknown"
		}
		waitErr := call(t, client, proto.MethodRequestWait, waitParams(id, 0), nil)
		cancelErr := call(t, client, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: id}, nil)
		if wantCode(t, waitErr, proto.CodeNotFound).Message != wantCode(t, cancelErr, proto.CodeNotFound).Message {
			t.Fatal("lookup disclosed request existence")
		}
	}
	select {
	case <-r.Closed:
		t.Fatal("another session cancelled the request")
	default:
	}
	// A second CLI from the same resolved session may recover the result.
	same := dialOrigin(t, h, "owner")
	if err := call(t, same, proto.MethodRequestWait, waitParams(pending.RequestID, 0), nil); err != nil {
		t.Fatal(err)
	}
	r.Decide(Allow)
	var result proto.PreviewOpenResult
	if err := call(t, same, proto.MethodRequestWait, waitParams(pending.RequestID, 1), &result); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.LocalURL, "private=query") {
		t.Fatal("owner did not receive the original result")
	}
	wantCode(t, call(t, other, proto.MethodRequestWait, waitParams(pending.RequestID, 0), nil), proto.CodeNotFound)
	wantCode(t, call(t, other, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: pending.RequestID}, nil), proto.CodeNotFound)
}

func TestRequestUnknownOriginIsolation(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Session = nil })
	owner, other := dialOrigin(t, h, "/owner"), dialOrigin(t, h, "/other")
	p := pendingPreview(t, owner, "https://example.com/")
	r := receiveCard(t, cards)
	wantCode(t, call(t, other, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeNotFound)
	wantCode(t, call(t, other, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: p.RequestID}, nil), proto.CodeNotFound)
	if r.Session != nil {
		t.Fatal("unknown request acquired a session")
	}
	r.Decide(Deny)
}

func TestRequestCallbacksOutsideLock(t *testing.T) {
	cards := make(chan PendingRequest, 1)
	h, _, _ := permissionHarness(t, func(a *Channel) {
		check := func(label string) {
			if !a.requestsMu.TryLock() {
				t.Errorf("%s holds requestsMu", label)
			} else {
				a.requestsMu.Unlock()
			}
			if !a.opts.Policy.mu.TryLock() {
				t.Errorf("%s holds policy mutex", label)
			} else {
				a.opts.Policy.mu.Unlock()
			}
		}
		a.opts.Session = func(proto.Origin) *proto.SessionInfo { check("Session"); return &proto.SessionInfo{Name: "owner"} }
		a.opts.OnRequest = func(r PendingRequest) { check("OnRequest"); cards <- r }
	})
	c := h.helloed(t)
	p := pendingPreview(t, c, "https://example.com/")
	r := receiveCard(t, cards)
	if err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil); err != nil {
		t.Fatal(err)
	}
	h.a.RenameSession("unused", "renamed", func() {
		if !h.a.requestsMu.TryLock() {
			t.Error("publish holds requestsMu")
		} else {
			h.a.requestsMu.Unlock()
		}
		if h.a.opts.Policy.Level(proto.MethodPreviewOpen, Situation{Host: "example.com"}) != Confirm {
			t.Error("publish could not inspect policy")
		}
	})
	if err := call(t, c, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: p.RequestID}, nil); err != nil {
		t.Fatal(err)
	}
	if r.Resolution().Reason != "cancelled" {
		t.Fatal("cancel failed after resolver callbacks")
	}
}

func TestPermissionRouteRevisionRechecked(t *testing.T) {
	h, cards, host := permissionHarness(t, func(a *Channel) {
		a.opts.Policy.remember("trusted", proto.MethodPreviewOpen, "example.com")
		a.opts.Session = func(proto.Origin) *proto.SessionInfo {
			// Simulate a route changing during the external resolver callback.
			a.opts.Policy.InvalidateRoutes()
			return &proto.SessionInfo{Name: "trusted"}
		}
	})
	c := h.helloed(t)
	p := pendingPreview(t, c, "https://example.com/")
	r := receiveCard(t, cards)
	if r.Session != nil || r.CurrentSession() != nil {
		t.Fatal("stale resolver result used as a verified session")
	}
	if calls, _ := host.snapshot(); len(calls) != 0 {
		t.Fatal("stale route borrowed a grant")
	}
	if err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil); err != nil {
		t.Fatal(err)
	}
	r.Decide(Deny)
}

func TestPreviewRejectsChannelToken(t *testing.T) {
	h, cards, host := permissionHarness(t, nil)
	c := h.helloed(t)
	encoded := ""
	for _, b := range []byte(testToken) {
		encoded += "%" + hex.EncodeToString([]byte{b})
	}
	for _, raw := range []string{
		"https://example.com/" + testToken,
		"https://example.com/?value=" + testToken,
		"https://example.com/#" + testToken,
		"https://user:" + testToken + "@example.com/",
		"https://example.com/" + encoded,
	} {
		_, err := preview(t, c, proto.PreviewOpenParams{URL: raw})
		e := wantCode(t, err, proto.CodeInvalidParams)
		if strings.Contains(e.Error(), testToken) || strings.Contains(e.Error(), raw) {
			t.Fatal("URL leaked in rejection")
		}
	}
	select {
	case <-cards:
		t.Fatal("protected URL created a confirmation card")
	default:
	}
	if calls, _ := host.snapshot(); len(calls) != 0 || h.d.count() != 0 {
		t.Fatal("protected URL had side effects")
	}
	checkNoSecrets(t, h.rec, testToken)
}

func TestRequestTargetTokenSanitized(t *testing.T) {
	cards := make(chan PendingRequest, 1)
	a := newChannel(Options{OnRequest: func(r PendingRequest) { cards <- r }}, testToken)
	defer a.Close()
	left, right := net.Pipe()
	s := &session{a: a, identity: proto.Origin{PID: 1, CWD: "/srv"}}
	server := proto.NewConn(left, proto.ConnOptions{Handler: func(ctx context.Context, req *proto.Request) (any, error) {
		return s.authorize(ctx, req, Situation{}, 0, "https://example.com/"+url.PathEscape(testToken), "", func(context.Context, *proto.SessionInfo, any) (any, error) {
			t.Error("unapproved action executed")
			return nil, nil
		})
	}})
	client := proto.NewConn(right, proto.ConnOptions{})
	go server.Run()
	go client.Run()
	defer server.Close()
	defer client.Close()
	if err := call(t, client, "file.download", nil, nil); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if strings.Contains(r.Target, testToken) || !strings.Contains(r.Target, "[redacted]") {
		t.Fatal("unsanitized OnRequest target")
	}
	r.Decide(Deny)
}

func TestGrantReconcileNameReuse(t *testing.T) {
	p := &Policy{}
	p.remember("A", proto.MethodPreviewOpen, "one.example")
	p.ReconcileSessions(map[string]string{"A": "B"})
	if p.allowed("A", proto.MethodPreviewOpen, "one.example") || !p.allowed("B", proto.MethodPreviewOpen, "one.example") {
		t.Fatal("replacement inherited renamed session's grant")
	}
	p.remember("A", proto.MethodPreviewOpen, "replacement.example")
	p.ReconcileSessions(map[string]string{"A": ""})
	if p.allowed("A", proto.MethodPreviewOpen, "replacement.example") || !p.allowed("B", proto.MethodPreviewOpen, "one.example") {
		t.Fatal("same-name recreation retained a grant or revoked the survivor")
	}
	p.remember("A", proto.MethodPreviewOpen, "two.example")
	p.ReconcileSessions(map[string]string{"A": "B", "B": "A"})
	if !p.allowed("A", proto.MethodPreviewOpen, "one.example") || !p.allowed("B", proto.MethodPreviewOpen, "two.example") || p.allowed("A", proto.MethodPreviewOpen, "two.example") {
		t.Fatal("simultaneous rename mixed grants")
	}
}

func TestRequestSessionClosedAndRenameReuse(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo { return &proto.SessionInfo{Name: o.CWD} }
	})
	owner := dialOrigin(t, h, "A")
	p := pendingPreview(t, owner, "https://example.com/")
	r := receiveCard(t, cards)
	h.a.ReconcileSessions(map[string]string{"A": "B"})
	if r.CurrentSession().Name != "B" {
		t.Fatal("pending request stayed on reused name")
	}
	// The original raw origin survives renaming even before its route catches up.
	if err := call(t, owner, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil); err != nil {
		t.Fatal(err)
	}
	replacement := dialRequestOrigin(t, h, proto.Origin{PID: 6, CWD: "A"})
	wantCode(t, call(t, replacement, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeNotFound)
	wantCode(t, call(t, replacement, proto.MethodRequestCancel, proto.RequestCancelParams{RequestID: p.RequestID}, nil), proto.CodeNotFound)
	moved := dialOrigin(t, h, "B")
	if err := call(t, moved, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil); err != nil {
		t.Fatal(err)
	}
	h.a.ForgetSession("B")
	if r.Resolution().Reason != "session_closed" || r.Decide(Allow) {
		t.Fatal("closed session kept its request")
	}
	wantCode(t, call(t, moved, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeNotFound)
}

func TestPermissionUnknownRouteDoesNotBorrowGrant(t *testing.T) {
	var verified atomic.Bool
	verified.Store(true)
	h, cards, host := permissionHarness(t, func(a *Channel) {
		a.opts.Policy.remember("trusted", proto.MethodPreviewOpen, "example.com")
		a.opts.Session = func(proto.Origin) *proto.SessionInfo {
			if verified.Load() {
				return &proto.SessionInfo{Name: "trusted"}
			}
			return nil
		}
	})
	c := h.helloed(t)
	verified.Store(false)
	pendingPreview(t, c, "https://example.com/")
	r := receiveCard(t, cards)
	if r.Session != nil {
		t.Fatal("unknown origin borrowed cached hello session")
	}
	if calls, _ := host.snapshot(); len(calls) != 0 {
		t.Fatal("unknown origin used trusted grant")
	}
	r.Decide(Deny)
}

func TestRequestSessionClosedInOriginalCall(t *testing.T) {
	h, cards, _ := permissionHarness(t, nil)
	c := h.helloed(t)
	answer := make(chan error, 1)
	go func() {
		_, err := preview(t, c, proto.PreviewOpenParams{URL: "https://example.com/", Wait: 2})
		answer <- err
	}()
	r := receiveCard(t, cards)
	h.a.ForgetSession("gt-test-1")
	e := wantCode(t, <-answer, proto.CodeCancelled)
	if e.Data["cause"] != "session_closed" || r.Resolution().Reason != "session_closed" {
		t.Fatal("closed session did not terminate the original call")
	}
}

func TestRequestSessionClosedDiscardsRetainedResult(t *testing.T) {
	h, cards, _ := permissionHarness(t, nil)
	c := h.helloed(t)
	p := pendingPreview(t, c, "https://example.com/?private=value")
	r := receiveCard(t, cards)
	r.Decide(AllowAlways)
	if err := call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 1), nil); err != nil {
		t.Fatal(err)
	}
	h.a.ForgetSession("gt-test-1")
	wantCode(t, call(t, c, proto.MethodRequestWait, waitParams(p.RequestID, 0), nil), proto.CodeNotFound)
	if h.a.opts.Policy.allowed("gt-test-1", proto.MethodPreviewOpen, "example.com") {
		t.Fatal("ended session kept its grant")
	}
}
