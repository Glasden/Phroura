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
	shown    string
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

// clipboardText stands for a password an agent offers: it may show on the
// card, and reach nothing else.
const clipboardText = "postgres://u:hunter2-very-secret@db/app"

func TestNotifyPassesRedactedWordsOn(t *testing.T) {
	host := &displayHost{shown: proto.ShownInApp}
	h := newHarness(t, nil, func(a *Channel) { a.opts.Notifier = host })
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Methods, proto.MethodNotify) {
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

// clipboard.write offers its text on a card, whatever the settings say
// short of disabling it: the host writes the clipboard only as the user
// clicks Copy, then submits (§5.5). The text reaches no event, log or
// card target.
func TestClipboardCopyCard(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Copies = true })
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Methods, proto.MethodClipboardWrite) {
		t.Fatalf("methods %v", res.Methods)
	}
	offer := func(p proto.ClipboardWriteParams) (proto.PendingResult, PendingRequest) {
		t.Helper()
		var pending proto.PendingResult
		if err := call(t, c, proto.MethodClipboardWrite, p, &pending); err != nil || !pending.Pending {
			t.Fatalf("offer: %+v %v", pending, err)
		}
		return pending, receiveCard(t, cards)
	}
	pending, r := offer(proto.ClipboardWriteParams{Text: clipboardText, Label: "DB " + testToken})
	if r.Kind != proto.RequestInput || r.Method != proto.MethodClipboardWrite || r.GrantKey != "" ||
		!strings.HasPrefix(r.Target, "DB ") || strings.Contains(r.Target, testToken) || r.Expires.Sub(r.Arrived) != h.a.inputTTL {
		t.Fatalf("card %+v", r)
	}
	// Its card is the request's only way through: no Allow, and one card
	// a session at a time.
	if r.Decide(Allow) || r.Decide(AllowAlways) {
		t.Fatal("allowed without the copy")
	}
	busy := wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "again"}, nil), proto.CodeBusy)
	if busy.Data["requestId"] != pending.RequestID {
		t.Fatalf("busy %+v", busy)
	}
	if !r.Submit(ClipboardCopied{}) {
		t.Fatal("submit")
	}
	var done proto.ClipboardWriteResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &done); err != nil {
		t.Fatal(err)
	}
	// Ignored, it is denied.
	pending, r = offer(proto.ClipboardWriteParams{Text: clipboardText})
	if !r.Decide(Deny) {
		t.Fatal("deny")
	}
	wantCode(t, call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil), proto.CodeDenied)
	// No setting makes it write unseen; disabled, it is refused.
	for _, level := range []Level{Auto, Confirm} {
		h.a.opts.Policy.SetLevel(proto.MethodClipboardWrite, level)
		pending, r = offer(proto.ClipboardWriteParams{Text: clipboardText})
		if r.Kind != proto.RequestInput {
			t.Fatalf("%s: card %+v", level, r)
		}
		r.Decide(Cancel)
	}
	h.a.opts.Policy.SetLevel(proto.MethodClipboardWrite, Disabled)
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: clipboardText}, nil), proto.CodePolicyDenied)
	h.a.opts.Policy.SetLevel(proto.MethodClipboardWrite, "")
	// Text the user could paste anywhere holds no token.
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "key " + strings.ToUpper(testToken)}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{}, nil), proto.CodeInvalidParams)
	wantCode(t, call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: "x", Wait: 601}, nil), proto.CodeInvalidParams)
	noCard(t, cards)

	events, logs := h.rec.snapshot()
	copied := 0
	for _, e := range events {
		if b, _ := json.Marshal(e); strings.Contains(string(b), "hunter2") {
			t.Fatalf("clipboard text in an event: %s", b)
		}
		if e.Method == proto.MethodClipboardWrite && e.Err == nil {
			copied++
		}
	}
	if copied != 1 {
		t.Fatalf("%d copies recorded", copied)
	}
	for _, line := range logs {
		if strings.Contains(line, "hunter2") {
			t.Fatalf("clipboard text logged: %s", line)
		}
	}
}

// A copy the user waited on returns once the user clicked Copy.
func TestClipboardCopyWaits(t *testing.T) {
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Copies = true })
	c := h.helloed(t)
	done := make(chan error, 1)
	go func() {
		var res proto.ClipboardWriteResult
		done <- call(t, c, proto.MethodClipboardWrite, proto.ClipboardWriteParams{Text: clipboardText, Wait: 30}, &res)
	}()
	r := receiveCard(t, cards)
	r.Submit(ClipboardCopied{})
	if err := <-done; err != nil {
		t.Fatal(err)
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
