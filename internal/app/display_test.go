package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
)

// awaitDisplay runs a display call as channel A would, on its own
// goroutine, draining what it posts to the UI thread until it returns.
func awaitDisplay[T any](t *testing.T, h *harness, call func() (T, error)) (T, error) {
	t.Helper()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() { v, err := call(); done <- result{v, err} }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h.p.drain()
		select {
		case r := <-done:
			h.p.drain()
			return r.v, r.err
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("display call did not return")
		}
		time.Sleep(time.Millisecond)
	}
}

func agentNotices(m *view.Model, text view.NoticeText) []view.Notice {
	var out []view.Notice
	for _, n := range m.Notices {
		if n.Text == text {
			out = append(out, n)
		}
	}
	return out
}

func TestAgentNotifyGoesWhereTheSessionShows(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	p.focused = true
	a.m.Page, a.m.Shown = view.PageMain, "ph-app-1"
	panes, right := a.m.Panes, a.m.Right.Chosen
	d := connectionDisplay{a, c}
	owner := &proto.SessionInfo{Name: "ph-app-1"}
	notify := func(params proto.NotifyParams, owner *proto.SessionInfo) string {
		t.Helper()
		shown, err := awaitDisplay(t, h, func() (string, error) { return d.Notify(t.Context(), params, proto.Origin{}, owner) })
		if err != nil {
			t.Fatal(err)
		}
		return shown
	}

	if got := notify(proto.NotifyParams{Body: "tests pass", Title: "CI", Level: proto.NotifySuccess}, owner); got != proto.ShownInApp {
		t.Fatalf("visible session: %s", got)
	}
	now = now.Add(2 * time.Second)
	notify(proto.NotifyParams{Body: "second"}, owner)
	notices := agentNotices(&a.m, view.NoticeAgent)
	if len(notices) != 1 || notices[0].Arg != "tests pass" || notices[0].Title != "CI" || notices[0].More != 1 ||
		notices[0].Level != view.NoticeSuccess || notices[0].Session != "ph-app-1" || len(p.notifications) != 0 {
		t.Fatalf("in-app merge: %+v, %d system", notices, len(p.notifications))
	}
	// Past the merge window a new group starts, with its own key.
	now = now.Add(6 * time.Second)
	notify(proto.NotifyParams{Body: "third", Level: proto.NotifyError}, owner)
	notices = agentNotices(&a.m, view.NoticeAgent)
	if len(notices) != 2 || notices[1].Key == notices[0].Key || notices[1].More != 0 || notices[1].Level != view.NoticeError {
		t.Fatalf("new group: %+v", notices)
	}

	// Out of sight: a system notification, the title its body's first line.
	a.m.Shown = "other"
	if got := notify(proto.NotifyParams{Body: "built", Title: "Deploy"}, owner); got != proto.ShownSystem {
		t.Fatalf("hidden session: %s", got)
	}
	n := p.notifications[len(p.notifications)-1]
	if n.Body != "Deploy\nbuilt" || n.Title != locales.In(i18n.Locale()).NotifyAgentTitle("ph-app-1") {
		t.Fatalf("system notification %+v", n)
	}
	// No session: never in the window, titled Phroura.
	a.m.Shown = "ph-app-1"
	if got := notify(proto.NotifyParams{Body: "orphan"}, nil); got != proto.ShownSystem || p.notifications[len(p.notifications)-1].Title != "Phroura" {
		t.Fatalf("unknown session: %s", got)
	}
	if p.activations != 0 || a.m.Panes != panes || a.m.Right.Chosen != right || a.m.Page != view.PageMain {
		t.Fatal("a notification moved the window, the page or the panes")
	}
	var said []string
	for _, act := range a.m.Activity {
		if act.Kind == view.ActNotify {
			said = append(said, act.Title)
		}
	}
	if !slices.Equal(said, []string{"CI · tests pass", "second", "third", "Deploy · built", "orphan"}) {
		t.Fatalf("activity %q", said)
	}
}

func TestAgentClipboardShowsLabelAndLengthOnly(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	d := connectionDisplay{a, c}
	const text = "postgres://u:hunter2-very-secret@db/app\n"
	owner := &proto.SessionInfo{Name: "ph-app-1"}
	if _, err := awaitDisplay(t, h, func() (struct{}, error) {
		return struct{}{}, d.WriteClipboard(t.Context(), proto.ClipboardWriteParams{Text: text, Label: "DB"}, proto.Origin{}, owner)
	}); err != nil {
		t.Fatal(err)
	}
	if len(p.clipboard) != 1 || p.clipboard[0] != text {
		t.Fatalf("clipboard %q", p.clipboard)
	}
	notices := agentNotices(&a.m, view.NoticeClipboard)
	if len(notices) != 1 || notices[0].Arg != "DB" || notices[0].Count != len([]rune(text)) || notices[0].Session != "ph-app-1" {
		t.Fatalf("notice %+v", notices)
	}
	if len(p.notifications) != 0 {
		t.Fatal("clipboard writes never send system notifications")
	}
	act := a.m.Activity[len(a.m.Activity)-1]
	if act.Kind != view.ActClipboard || act.Title != "DB" || act.Count != len([]rune(text)) {
		t.Fatalf("activity %+v", act)
	}
	for _, n := range a.m.Notices {
		if strings.Contains(n.Arg+n.Title, "hunter2") {
			t.Fatal("clipboard text reached a notice")
		}
	}
	for _, act := range a.m.Activity {
		if strings.Contains(act.Title+act.Detail, "hunter2") {
			t.Fatal("clipboard text reached the activity stream")
		}
	}

	p.clipboardErr = errors.New("OpenClipboard failed: " + text)
	_, err := awaitDisplay(t, h, func() (struct{}, error) {
		return struct{}{}, d.WriteClipboard(context.Background(), proto.ClipboardWriteParams{Text: text}, proto.Origin{}, owner)
	})
	if pe, ok := proto.AsError(err); !ok || pe.Code != proto.CodeNotReady || strings.Contains(pe.Error(), "hunter2") {
		t.Fatalf("clipboard failure %v", err)
	}
}

func TestAgentToastsSayTheAgentsWords(t *testing.T) {
	h := newHarness(t)
	a := h.a
	h.frame()
	a.m.Notices = append(a.m.Notices,
		view.Notice{Level: view.NoticeSuccess, Text: view.NoticeAgent, Session: "ph-app-1", Title: "CI", Arg: "tests\u202e pass", Key: "k", More: 2},
		view.Notice{Text: view.NoticeClipboard, Session: "", Arg: "DB", Count: 41, Key: ""})
	h.frame()
	h.frame()
	texts := strings.Join(h.tt.Texts(), "\n")
	tx := locales.In("en")
	for _, want := range []string{tx.NotifyAgentTitle("ph-app-1"), "“CI\ntests pass”\n" + tx.NotifyMore(2), tx.NoticeUnknownAgent(),
		tx.NoticeClipboardLabel(tx.SessionQuote("DB"), 41)} {
		if !strings.Contains(texts, want) {
			t.Errorf("toasts lack %q:\n%s", want, texts)
		}
	}
	uitest.Save(t, h.tt, "agent-toasts")
	if strings.Contains(texts, "\u202e") {
		t.Fatal("a bidi control reached a toast")
	}
}
