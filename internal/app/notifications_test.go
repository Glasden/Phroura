package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

func TestWaitingNotificationsVisibilityAndTransition(t *testing.T) {
	for _, tc := range []struct {
		name    string
		focused bool
		page    view.Page
		shown   string
		want    bool
	}{
		{"visible", true, view.PageMain, "ph-app-1", false},
		{"unfocused", false, view.PageMain, "ph-app-1", true},
		{"settings", true, view.PageSettings, "ph-app-1", true},
		{"other session", true, view.PageMain, "other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			a, p := h.a, h.p
			p.focused = tc.focused
			a.m.Page, a.m.Shown = tc.page, tc.shown
			a.AfterFrame()
			panes, right := a.m.Panes, a.m.Right.Chosen
			s := status("ph-app-1", proto.StateWaiting, "", "")
			s.Params.Message = "\x00\u202eagent\n" + strings.Repeat("中", 250)
			a.applyStatus(s)
			a.applyStatus(s)
			want := 0
			if tc.want {
				want = 1
			}
			if len(p.notifications) != want || p.activations != 0 || a.m.Page != tc.page || a.m.Shown != tc.shown || a.m.Panes != panes || a.m.Right.Chosen != right {
				t.Fatal("visibility, transition or passive delivery differs")
			}
			if tc.want {
				n := p.notifications[0]
				if n.Body != textsafe.Line(s.Params.Message, 200) || len([]rune(n.Body)) > 200 || n.Title != locales.In(i18n.Locale()).NotifyAgentTitle("ph-app-1") {
					t.Fatal("untrusted notification message was not bounded and cleaned")
				}
			}
			a.m.Settings.NotifyWaiting = false
			a.applyStatus(status("ph-app-1", proto.StateRunning, "", ""))
			a.applyStatus(s)
			if len(p.notifications) != want {
				t.Fatal("waiting switch ignored")
			}
		})
	}
}

func TestNotificationMergeAndClick(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	a.addSession("other")
	a.terminals["other"] = &terminalTab{id: "other"}
	a.m.Shown = "ph-app-1"
	a.m.Page = view.PageSettings
	a.notifySession("other", "first")
	first := p.notifications[0]
	now = now.Add(time.Second)
	a.notifySession("other", "second")
	now = now.Add(time.Second)
	a.notifySession("other", "third")
	if n := p.notifications[2]; n.ID != first.ID || n.Body != "first\n"+locales.In(i18n.Locale()).NotifyMore(2) {
		t.Fatal("notifications did not replace with first body and merged count")
	}
	a.notifySession("ph-app-1", "independent")
	if p.notifications[3].ID == first.ID {
		t.Fatal("different sessions merged")
	}
	now = now.Add(3*time.Second + time.Nanosecond)
	a.notifySession("other", "outside window")
	if p.notifications[4].ID == first.ID {
		t.Fatal("merge window did not expire from first arrival")
	}
	a.m.Settings.NotifyMerge = false
	a.notifySession("other", "unmerged")
	a.notifySession("other", "also unmerged")
	if p.notifications[5].ID == p.notifications[6].ID || strings.Contains(p.notifications[6].Body, "\n") {
		t.Fatal("merge switch ignored")
	}
	if a.m.Shown != "ph-app-1" || a.m.Page != view.PageSettings || p.activations != 0 {
		t.Fatal("notification arrival changed page or session")
	}
	first.OnClick()
	if p.activations != 1 || a.m.Shown != "other" || a.m.Page != view.PageMain {
		t.Fatal("user click did not activate and open session")
	}
	a.m.Groups = nil
	a.m.Shown = "stay"
	a.m.Page = view.PageSettings
	first.OnClick()
	if p.activations != 2 || a.m.Shown != "stay" || a.m.Page != view.PageMain {
		t.Fatal("click resurrected removed session")
	}
}

func TestRequestAndTestNotifications(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	p.focused = true
	a.m.Shown = "ph-app-1"
	r, _ := testPermission(t, h, "visible", "ph-app-1")
	a.presentRequest(c, r)
	p.drain()
	if len(p.notifications) != 0 {
		t.Fatal("visible request notified")
	}
	a.m.Page = view.PageSettings
	r, _ = testPermission(t, h, "hidden", "ph-app-1")
	r.Target = "\u202e\n" + strings.Repeat("字", 100)
	a.presentRequest(c, r)
	p.drain()
	if len(p.notifications) != 1 || p.notifications[0].Body != locales.In(i18n.Locale()).NotifyRequestBody(textsafe.Line(r.Target, 80)) {
		t.Fatal("hidden request target not sanitized")
	}
	a.m.Page = view.PageMain
	r, _ = testPermission(t, h, "unowned", "")
	a.presentRequest(c, r)
	p.drain()
	if len(p.notifications) != 1 {
		t.Fatal("unowned request treated as hidden session")
	}
	p.focused = false
	r, _ = testPermission(t, h, "unowned hidden", "")
	r.Target = ""
	a.presentRequest(c, r)
	p.drain()
	if n := p.notifications[1]; n.Title != "Phroura" || n.Body != locales.In(i18n.Locale()).NotifyRequestBody(r.Method) {
		t.Fatal("unowned request missing method fallback")
	}
	a.m.Settings.NotifyRequests = false
	r, _ = testPermission(t, h, "disabled", "")
	a.presentRequest(c, r)
	p.drain()
	if len(p.notifications) != 2 {
		t.Fatal("request switch ignored")
	}
	a.m.Settings.NotifyWaiting = false
	a.do(view.Action{Kind: view.DoTestNotification})
	if len(p.notifications) != 3 || p.notifications[2].Body != locales.In(i18n.Locale()).NotifyTestBody() {
		t.Fatal("test notification obeyed switches")
	}
	a.m.Page = view.PageSettings
	p.notifications[2].OnClick()
	if p.activations != 1 || a.m.Page != view.PageMain {
		t.Fatal("test click did not return to app")
	}
	// A queued request already closed has nothing to ask the user about.
	r, finish := testPermission(t, h, "closed", "")
	finish(chana.Resolution{Decision: chana.Cancel, Reason: "expired"})
	a.m.Settings.NotifyRequests = true
	a.presentRequest(c, r)
	p.drain()
	if len(p.notifications) != 3 {
		t.Fatal("closed request notified")
	}
}

func TestIdleShellTestNotification(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	s.Model().Page = view.PageSettings
	s.Model().Settings.NotifyWaiting, s.Model().Settings.NotifyRequests = false, false
	s.do(view.Action{Kind: view.DoTestNotification})
	if len(p.notifications) != 1 || p.activations != 0 {
		t.Fatal("idle test notification missing or activated without click")
	}
	p.notifications[0].OnClick()
	if p.activations != 1 || s.Model().Page != view.PageMain {
		t.Fatal("idle test click did not activate")
	}
}

// A session's name comes from tmux on the server: the title is cleaned like
// any other untrusted line, and a click opens the session only while it is
// still the one the notification came from.
func TestNotificationTitleAndReplacedSession(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	name := "ph-\u202eevil\u2066" + strings.Repeat("x", 100)
	a.addSession(name)
	a.terminals[name] = &terminalTab{id: name}
	a.tmux = &proto.TmuxSnapshot{Socket: "/tmp/tmux-1/default", Sessions: []proto.TmuxSession{
		{Name: name, ID: "$1", Created: "2026-11-03T00:00:00Z", Windows: []proto.TmuxWindow{}},
	}}
	a.m.Shown, a.m.Page = "ph-app-1", view.PageSettings
	a.notifySession(name, "body")
	n := p.notifications[0]
	if n.Title != locales.In(i18n.Locale()).NotifyAgentTitle(textsafe.Line(name, 64)) || strings.ContainsAny(n.Title, "\u202e\u2066") || len([]rune(n.Title)) > 84 {
		t.Fatalf("title not cleaned: %q", n.Title)
	}
	// Closed and made again under the same name: another session.
	a.tmux.Sessions[0].ID, a.tmux.Sessions[0].Created = "$7", "2026-11-03T01:00:00Z"
	n.OnClick()
	if p.activations != 1 || a.m.Shown != "ph-app-1" || a.m.Page != view.PageMain {
		t.Fatal("click opened a replaced session")
	}
	a.tmux.Sessions[0].ID, a.tmux.Sessions[0].Created = "$1", "2026-11-03T00:00:00Z"
	a.m.Page = view.PageSettings
	n.OnClick()
	if p.activations != 2 || a.m.Shown != name || a.m.Page != view.PageMain {
		t.Fatal("click did not open the same session")
	}
}
