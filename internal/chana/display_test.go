package chana

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"phroura/internal/proto"
)

type displayHost struct {
	mu       sync.Mutex
	notified []proto.NotifyParams
	owners   []*proto.SessionInfo
	clips    []proto.ClipboardWriteParams
	shown    string
	clipErr  error
}

func (d *displayHost) Notify(_ context.Context, p proto.NotifyParams, _ proto.Origin, owner *proto.SessionInfo) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notified = append(d.notified, p)
	d.owners = append(d.owners, owner)
	if d.shown == "" {
		return proto.ShownSystem, nil
	}
	return d.shown, nil
}

func (d *displayHost) WriteClipboard(_ context.Context, p proto.ClipboardWriteParams, _ proto.Origin, _ *proto.SessionInfo) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.clipErr != nil {
		return d.clipErr
	}
	d.clips = append(d.clips, p)
	return nil
}

// clipboardText stands for a password an agent copies: it must reach the
// clipboard and nothing else.
const clipboardText = "postgres://u:hunter2-very-secret@db/app"

func TestNotifyPassesRedactedWordsOn(t *testing.T) {
	host := &displayHost{shown: proto.ShownInApp}
	h := newHarness(t, nil, func(a *Channel) { a.opts.Notifier, a.opts.Clipboard = host, host })
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Methods, proto.MethodNotify) || !slices.Contains(res.Methods, proto.MethodClipboardWrite) {
		t.Fatalf("methods %v", res.Methods)
	}
	var r proto.NotifyResult
	if err := call(t, c, proto.MethodNotify, proto.NotifyParams{Body: "done " + testToken, Title: "CI", Level: proto.NotifySuccess}, &r); err != nil {
		t.Fatal(err)
	}
	if r.Shown != proto.ShownInApp {
		t.Fatalf("shown %q", r.Shown)
	}
	host.mu.Lock()
	got, owner := host.notified[0], host.owners[0]
	host.mu.Unlock()
	if strings.Contains(got.Body, testToken) || got.Title != "CI" || got.Level != proto.NotifySuccess {
		t.Fatalf("notifier got %+v", got)
	}
	if owner == nil || owner.Name != "ph-test-1" {
		t.Fatalf("owner %+v", owner)
	}
	wantCode(t, call(t, c, proto.MethodNotify, proto.NotifyParams{Body: " "}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodNotify, proto.NotifyParams{Body: "x", Level: "loud"}, nil), proto.CodeInvalidParams)
	events, logs := h.rec.snapshot()
	for _, e := range events {
		if strings.Contains(e.Summary, "done") {
			t.Fatalf("notification body in an event: %+v", e)
		}
	}
	for _, line := range logs {
		if strings.Contains(line, "done") {
			t.Fatalf("notification body logged: %s", line)
		}
	}
}

func TestDisplayMethodsAbsentWithoutHost(t *testing.T) {
	h := newHarness(t, nil, nil)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res.Methods, proto.MethodNotify) || slices.Contains(res.Methods, proto.MethodClipboardWrite) {
		t.Fatalf("methods %v", res.Methods)
	}
	wantCode(t, call(t, c, proto.MethodNotify, proto.NotifyParams{Body: "x"}, nil), proto.CodeMethodNotFound)
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "x"}, nil), proto.CodeMethodNotFound)
}

func TestClipboardWriteLimitAndSilence(t *testing.T) {
	host := &displayHost{}
	h := newHarness(t, nil, func(a *Channel) { a.opts.Clipboard = host })
	c := h.helloed(t)
	if err := call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: clipboardText, Label: "DB " + testToken}, nil); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	got := host.clips[0]
	host.mu.Unlock()
	if got.Text != clipboardText || strings.Contains(got.Label, testToken) || !strings.HasPrefix(got.Label, "DB ") {
		t.Fatalf("clipboard got label %q", got.Label)
	}
	// The same session from another connection: one write per 10 s.
	other := h.helloed(t)
	err := wantCode(t, call(t, other, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "again"}, nil), proto.CodeRateLimited)
	var retry int
	if b, _ := json.Marshal(err.Data["retryAfter"]); json.Unmarshal(b, &retry) != nil || retry < 1 || retry > proto.ClipboardRateLimit {
		t.Fatalf("retryAfter %v", err.Data)
	}
	// A rename keeps the session's count.
	sessionKey := func(name string) string { return OriginKey(proto.Origin{}, &proto.SessionInfo{Name: name}) }
	h.a.ReconcileSessions(map[string]string{"ph-test-1": "ph-test-9"})
	if err := h.a.clipboardTake(sessionKey("ph-test-9"), false); err == nil {
		t.Fatal("a rename reset the clipboard's limit")
	}
	h.a.ReconcileSessions(map[string]string{"ph-test-9": "ph-test-1"})
	// Refused writes are not counted: the limit runs from the first.
	h.a.requestsMu.Lock()
	for key := range h.a.clipboards {
		h.a.clipboards[key] = h.a.clipboards[key].Add(-clipboardRate)
	}
	h.a.requestsMu.Unlock()
	if err := call(t, other, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "again"}, nil); err != nil {
		t.Fatal(err)
	}
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: strings.Repeat("x", proto.MaxClipboardBytes+1)}, nil), proto.CodeInvalidParams)

	events, logs := h.rec.snapshot()
	for _, e := range events {
		if b, _ := json.Marshal(e); strings.Contains(string(b), "hunter2") {
			t.Fatalf("clipboard text in an event: %s", b)
		}
	}
	for _, line := range logs {
		if strings.Contains(line, "hunter2") {
			t.Fatalf("clipboard text logged: %s", line)
		}
	}
}

// What is kept per session follows a tmux snapshot's changes at once:
// swaps both ways, a gone session's name taken by a renamed one.
func TestRenameSessionKeys(t *testing.T) {
	key := func(name string) string { return OriginKey(proto.Origin{}, &proto.SessionInfo{Name: name}) }
	other := OriginKey(proto.Origin{PID: 7, CWD: "/w"}, nil)
	m := map[string]int{key("a"): 1, key("b"): 2, key("c"): 3, other: 4}
	got := renameSessionKeys(m, map[string]string{"a": "b", "b": "a", "x": "y"})
	if !maps.Equal(got, map[string]int{key("a"): 2, key("b"): 1, key("c"): 3, other: 4}) {
		t.Fatalf("swap: %v", got)
	}
	got = renameSessionKeys(got, map[string]string{"c": "a", "a": ""})
	if !maps.Equal(got, map[string]int{key("a"): 3, key("b"): 1, other: 4}) {
		t.Fatalf("reuse: %v", got)
	}
}

func TestClipboardConfirmationCardHoldsNoText(t *testing.T) {
	host := &displayHost{}
	h, cards, _ := permissionHarness(t, func(a *Channel) {
		a.opts.Clipboard = host
		a.opts.Policy.SetLevel(proto.MethodClipboardWrite, Confirm)
	})
	c := h.helloed(t)
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: clipboardText, Label: "DB"}, &pending); err != nil {
		t.Fatal(err)
	}
	r := receiveCard(t, cards)
	if !pending.Pending || r.Method != proto.MethodClipboardWrite || r.Target != "DB" || r.GrantKey != "" {
		t.Fatalf("card %+v", r)
	}
	if !r.Decide(Allow) {
		t.Fatal("decide")
	}
	var done proto.ClipboardWriteResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &done); err != nil {
		t.Fatal(err)
	}
	host.mu.Lock()
	if len(host.clips) != 1 || host.clips[0].Text != clipboardText {
		t.Fatalf("clips %d", len(host.clips))
	}
	host.mu.Unlock()
	// The clipboard's own limit counts a confirmed write too: the next
	// within it is refused, before any card.
	err := call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: clipboardText, Label: "DB"}, nil)
	if e := wantCode(t, err, proto.CodeRateLimited); e.Data["retryAfter"] == nil {
		t.Fatalf("no retryAfter: %+v", e)
	}
	noCard(t, cards)
}
