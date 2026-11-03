package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

// presentCopy presents a copy card whose Submit records what the app
// submits and closes the card, as the channel does.
func presentCopy(t *testing.T, h *harness, c *connection, id string, params proto.ClipboardWriteParams) *pickRequest {
	t.Helper()
	base, finish := testPermission(t, h, id, "ph-app-1")
	r := &pickRequest{finish: finish}
	base.Kind, base.Method, base.Target, base.GrantKey = proto.RequestInput, proto.MethodClipboardWrite, params.Label, ""
	base.Params, _ = json.Marshal(params)
	base.Submit = func(input any) bool {
		select {
		case <-base.Closed:
			return false
		default:
		}
		r.mu.Lock()
		r.submitted = append(r.submitted, input)
		r.mu.Unlock()
		finish(chana.Resolution{Decision: chana.Allow})
		return true
	}
	r.PendingRequest = base
	h.a.presentRequest(c, base)
	until(t, h.p.drain, func() bool { return h.a.pendingCopy(id) != nil })
	return r
}

func (p *fakePlatform) clipboardWrites() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.clipboard...)
}

func TestCopyCardWritesOnlyOnClick(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	var logMu sync.Mutex
	var logs strings.Builder
	a.o.Logf = func(f string, args ...any) { logMu.Lock(); defer logMu.Unlock(); fmt.Fprintf(&logs, f, args...) }
	c := permissionConnection(t, h)
	const text = "postgres://u:hunter2-very-secret@db/app\n"
	chars := len([]rune(text))
	// Out of sight: the request's system notification names the label.
	a.m.Settings.NotifyRequests, p.focused = true, false

	r := presentCopy(t, h, c, "rq_copy", proto.ClipboardWriteParams{Text: text, Label: "DB"})
	if cp := a.pendingCopy(r.ID); cp.Label != "DB" || cp.Text != text || cp.Count != chars || cp.Rest != 0 || cp.Copying || cp.Failed {
		t.Fatalf("card %+v", cp)
	}
	if len(p.clipboardWrites()) != 0 {
		t.Fatal("the clipboard was written before the click")
	}
	if len(p.notifications) != 1 || !strings.Contains(p.notifications[0].Body, "DB") {
		t.Fatalf("request notification %+v", p.notifications)
	}

	// A failed write keeps the card, says so, and logs no text.
	p.mu.Lock()
	p.clipboardErr = errors.New("OpenClipboard failed: " + text)
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoCopy, Request: r.ID})
	until(t, p.drain, func() bool { return a.pendingCopy(r.ID).Failed })
	if cp := a.pendingCopy(r.ID); cp.Copying || len(r.inputs()) != 0 {
		t.Fatalf("after a failed write: %+v, submitted %v", cp, r.inputs())
	}

	// Copy again: one write, the whole text, then the card closes.
	p.mu.Lock()
	p.clipboardErr = nil
	p.mu.Unlock()
	a.do(view.Action{Kind: view.DoCopy, Request: r.ID})
	if !a.pendingCopy(r.ID).Copying || a.pendingCopy(r.ID).Failed {
		t.Fatalf("copying %+v", a.pendingCopy(r.ID))
	}
	a.do(view.Action{Kind: view.DoCopy, Request: r.ID}) // one write at a time
	until(t, p.drain, func() bool { return a.pendingCopy(r.ID) == nil })
	if in := r.inputs(); len(in) != 1 || in[0] != (chana.ClipboardCopied{}) {
		t.Fatalf("submitted %#v", in)
	}
	if got := p.clipboardWrites(); len(got) != 1 || got[0] != text {
		t.Fatalf("clipboard %q", got)
	}
	notices := agentNotices(&a.m, view.NoticeClipboard)
	if len(notices) != 1 || notices[0].Level != view.NoticeSuccess || notices[0].Arg != "DB" || notices[0].Count != chars {
		t.Fatalf("notice %+v", notices)
	}
	if act := lastActivity(a); act.Kind != view.ActClipboard || act.Title != "DB" || act.Count != chars || act.Outcome != view.OutcomeAllowed || act.Error != "" {
		t.Fatalf("activity %+v", act)
	}

	// Ignore: the clipboard stays as it was.
	r2 := presentCopy(t, h, c, "rq_ignore", proto.ClipboardWriteParams{Text: "rm -rf ~"})
	a.do(view.Action{Kind: view.DoDeny, Request: r2.ID})
	until(t, p.drain, func() bool { return a.pendingCopy(r2.ID) == nil })
	if act := lastActivity(a); act.Kind != view.ActClipboard || act.Outcome != view.OutcomeDenied || act.Error != "denied" || act.Count != 8 {
		t.Fatalf("ignored activity %+v", act)
	}
	if len(p.clipboardWrites()) != 1 || len(r2.inputs()) != 0 {
		t.Fatal("an ignored card wrote the clipboard")
	}

	// The text never reaches a notice, a notification, the activity
	// stream or the log (AGENTS.md invariant 3).
	for _, n := range a.m.Notices {
		if strings.Contains(n.Arg+n.Title, "hunter2") {
			t.Fatal("clipboard text reached a notice")
		}
	}
	for _, n := range p.notifications {
		if strings.Contains(n.Title+n.Body, "hunter2") {
			t.Fatal("clipboard text reached a system notification")
		}
	}
	for _, act := range a.m.Activity {
		if strings.Contains(act.Title+act.Detail, "hunter2") {
			t.Fatal("clipboard text reached the activity stream")
		}
	}
	logMu.Lock()
	defer logMu.Unlock()
	if strings.Contains(logs.String(), "hunter2") || !strings.Contains(logs.String(), "clipboard") {
		t.Fatalf("log %q", logs.String())
	}
}

func TestCopyCardShowsTheStartOfLongTexts(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	text := strings.Repeat("é", view.CopyPreviewRunes+1000)
	a.m.Settings.NotifyRequests, p.focused = true, false
	r := presentCopy(t, h, c, "rq_long", proto.ClipboardWriteParams{Text: text})
	// No label: the request's notification names the card, not the text.
	if len(p.notifications) != 1 || !strings.Contains(p.notifications[0].Body, locales.In(i18n.Locale()).CardCopyTitle()) || strings.Contains(p.notifications[0].Body, "éé") {
		t.Fatalf("request notification %+v", p.notifications)
	}
	cp := a.pendingCopy(r.ID)
	if len([]rune(cp.Text)) != view.CopyPreviewRunes || cp.Rest != 1000 || cp.Count != view.CopyPreviewRunes+1000 || cp.Label != "" {
		t.Fatalf("card: %d shown, %d more, %d in all", len([]rune(cp.Text)), cp.Rest, cp.Count)
	}
	a.do(view.Action{Kind: view.DoCopy, Request: r.ID})
	until(t, p.drain, func() bool { return a.pendingCopy(r.ID) == nil })
	if got := p.clipboardWrites(); len(got) != 1 || got[0] != text {
		t.Fatal("Copy did not copy the whole text")
	}
	if n := agentNotices(&a.m, view.NoticeClipboard); len(n) != 1 || n[0].Arg != "" || n[0].Count != view.CopyPreviewRunes+1000 {
		t.Fatalf("notice %+v", n)
	}
}

func TestCopyCardEndingWhileWriting(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	r := presentCopy(t, h, c, "rq_end", proto.ClipboardWriteParams{Text: "make deploy", Label: "deploy"})
	a.do(view.Action{Kind: view.DoCopy, Request: r.ID})
	// The agent withdraws it before the write's result is back.
	r.finish(chana.Resolution{Decision: chana.Cancel, Reason: "cancelled"})
	until(t, p.drain, func() bool { return a.pendingCopy(r.ID) == nil })
	if len(r.inputs()) != 0 {
		t.Fatalf("submitted to a closed request: %v", r.inputs())
	}
	if act := lastActivity(a); act.Kind != view.ActClipboard || act.Outcome != view.OutcomeCancelled {
		t.Fatalf("activity %+v", act)
	}
	// The clipboard holds the text: the toast says so.
	if got := p.clipboardWrites(); len(got) != 1 || len(agentNotices(&a.m, view.NoticeClipboard)) != 1 {
		t.Fatalf("clipboard %q, notices %+v", got, a.m.Notices)
	}
	// A click on a card already gone does nothing.
	a.do(view.Action{Kind: view.DoCopy, Request: r.ID})
	p.drain()
	if len(p.clipboardWrites()) != 1 {
		t.Fatal("a closed card wrote the clipboard")
	}
}

func TestCopiedToastSaysTheLabelOnly(t *testing.T) {
	h := newHarness(t)
	a := h.a
	h.frame()
	a.copied("DB\u202e", 41)
	h.frame()
	h.frame()
	texts := strings.Join(h.tt.Texts(), "\n")
	tx := locales.In(i18n.Locale())
	if want := tx.NoticeCopiedLabel(tx.SessionQuote("DB"), 41); !strings.Contains(texts, want) {
		t.Errorf("toasts lack %q:\n%s", want, texts)
	}
	if strings.Contains(texts, "\u202e") {
		t.Fatal("a bidi control reached a toast")
	}
	a.copied("", 7)
	h.frame()
	h.frame()
	if want := tx.NoticeCopied(7); !strings.Contains(strings.Join(h.tt.Texts(), "\n"), want) {
		t.Errorf("toasts lack %q", want)
	}
}

// TestCopySubjectCountsWhatTheCardCannotShow counts invisible characters
// and the line breaks the text ends with over the whole text, a leading
// BOM and past what the card shows too.
func TestCopySubjectCountsWhatTheCardCannotShow(t *testing.T) {
	params, _ := json.Marshal(proto.ClipboardWriteParams{Text: "\ufeffecho" + strings.Repeat("a", view.CopyPreviewRunes) + "\u202e\r\n\n"})
	cp := copySubject(chana.PendingRequest{Target: "cmd", Params: params}).Copy
	if cp.Hidden != 2 || cp.Breaks != 2 || cp.Label != "cmd" || cp.Rest == 0 {
		t.Fatalf("card %+v", *cp)
	}
}
