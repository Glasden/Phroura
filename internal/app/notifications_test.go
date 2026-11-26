package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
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
				if n.Body != textsafe.Line(s.Params.Message, 200) || len([]rune(n.Body)) > 200 || n.Title != "ph-app-1" {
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

func turnEnd(name string) chana.Status {
	s := status(name, proto.StateIdle, "", "")
	s.Params.TurnEnd = true
	return s
}

func TestTurnEndNotificationsVisibility(t *testing.T) {
	for _, tc := range []struct {
		name    string
		focused bool
		page    view.Page
		shown   string
		want    int
	}{
		{"visible", true, view.PageMain, "ph-app-1", 0},
		{"unfocused", false, view.PageMain, "ph-app-1", 1},
		{"settings", true, view.PageSettings, "ph-app-1", 1},
		{"other session", true, view.PageMain, "other", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			a, p := h.a, h.p
			a.addSession("ph-app-1")
			p.focused = tc.focused
			a.m.Page, a.m.Shown = tc.page, tc.shown
			a.AfterFrame()
			panes, right := a.m.Panes, a.m.Right.Chosen
			a.applyStatus(turnEnd("ph-app-1"))
			if len(p.notifications) != tc.want || p.activations != 0 || a.m.Page != tc.page || a.m.Shown != tc.shown || a.m.Panes != panes || a.m.Right.Chosen != right {
				t.Fatalf("%d notifications, or the end of a turn took over", len(p.notifications))
			}
			if tc.want == 1 && p.notifications[0].Body != locales.In(i18n.Locale()).NotifyTurnEndBody() {
				t.Fatalf("body %q", p.notifications[0].Body)
			}
		})
	}
}

// TestTurnEndNotifiedOnce: a turn's end counts once however many report it, and
// a new turn's end counts whichever way it comes (protocol appendix B).
func TestTurnEndNotifiedOnce(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const name = "ph-app-1"
	a.addSession(name)
	p.focused = false
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	step := func(desc string, by time.Duration, s chana.Status, want int) {
		t.Helper()
		now = now.Add(by)
		a.applyStatus(s)
		if len(p.notifications) != want {
			t.Fatalf("%s: %d notifications, want %d", desc, len(p.notifications), want)
		}
	}
	running := status(name, proto.StateRunning, "", "")
	idle := status(name, proto.StateIdle, "", "")
	step("session start", 0, idle, 0)
	step("turn runs", time.Second, running, 0)
	step("Stop", time.Second, turnEnd(name), 1)
	step("notify after Stop", 300*time.Millisecond, turnEnd(name), 1)
	step("another Stop, counted from the last", 4900*time.Millisecond, turnEnd(name), 1)
	step("idle prompt", 60*time.Second, idle, 1)
	step("a quick turn", time.Second, running, 1)
	step("its end", time.Second, turnEnd(name), 2)
	step("only notify, the next turn", time.Minute, turnEnd(name), 3)
	step("interrupted, no turnEnd", time.Second, running, 3)
	step("back to idle without a turn's end", time.Second, idle, 3)
}

// TestTurnEndWithoutReply: a turn that ended in no reply (ADR-0122) is still a
// turn's end. The user's cancel tells them nothing; an error or a limit says it
// stopped, not the last reply nor "replied".
func TestTurnEndWithoutReply(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const name = "ph-app-1"
	a.addSession(name)
	p.focused = false
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	running := status(name, proto.StateRunning, "", "")
	a.applyStatus(running)
	quiet := turnEnd(name)
	quiet.Params.End = proto.StatusEndInterrupted
	quiet.Params.Background = &proto.StatusBackground{Other: 1}
	a.applyStatus(quiet)
	if len(p.notifications) != 0 {
		t.Fatalf("notified a cancelled turn: %+v", p.notifications)
	}
	if r := a.row(t, name); !r.Updated || r.Background.Total() == 0 {
		t.Fatalf("the turn's end did not count: updated %v, background %+v", r.Updated, r.Background)
	}
	now = now.Add(time.Minute)
	a.applyStatus(running)
	now = now.Add(time.Second)
	a.applyStatus(turnEnd(name))
	if len(p.notifications) != 1 {
		t.Fatalf("the next reply was not told: %d", len(p.notifications))
	}
	now = now.Add(time.Minute)
	a.applyStatus(running)
	now = now.Add(time.Second)
	failed := turnEnd(name)
	failed.Params.End, failed.Params.Message = proto.StatusEndError, "an older reply"
	a.applyStatus(failed)
	if len(p.notifications) != 2 || p.notifications[1].Body != locales.In(i18n.Locale()).NotifyTurnEndStoppedBody() {
		t.Fatalf("a turn stopped short: %+v", p.notifications)
	}
}

// TestTurnEndParked: a turn that parked to wait for what it left behind (an agy
// swarm's coordinator on swarm_wait, ADR-0127) ends, with no news: no
// notification and no "updated". The reply after it is told.
func TestTurnEndParked(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const name = "ph-app-1"
	a.addSession(name)
	p.focused = false
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	running := status(name, proto.StateRunning, "", "")
	parked := turnEnd(name)
	parked.Params.End = proto.StatusEndParked
	parked.Params.Background = &proto.StatusBackground{Other: 1}
	for range 3 {
		a.applyStatus(running)
		now = now.Add(time.Minute)
		a.applyStatus(parked)
		now = now.Add(time.Minute)
	}
	if len(p.notifications) != 0 {
		t.Fatalf("notified a parked turn: %+v", p.notifications)
	}
	if r := a.row(t, name); r.Updated || r.Background.Total() == 0 || r.State != widget.SessionIdle {
		t.Fatalf("a parked turn: updated %v, background %+v, state %v", r.Updated, r.Background, r.State)
	}
	a.applyStatus(running)
	now = now.Add(time.Second)
	done := turnEnd(name)
	done.Params.Message = "The review is done."
	a.applyStatus(done)
	if len(p.notifications) != 1 || !strings.Contains(p.notifications[0].Body, "The review is done.") {
		t.Fatalf("the reply after parking: %+v", p.notifications)
	}
	if r := a.row(t, name); !r.Updated {
		t.Fatal("the reply after parking did not mark the row")
	}
}

func TestTurnEndNotificationSwitches(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const name = "ph-app-1"
	a.addSession(name)
	p.focused = false
	running, waiting := status(name, proto.StateRunning, "", ""), status(name, proto.StateWaiting, "", "")

	a.m.Settings.NotifyTurnEnd = false
	a.applyStatus(turnEnd(name))
	if len(p.notifications) != 0 {
		t.Fatal("the turn end switch was ignored")
	}
	if a.applyStatus(waiting); len(p.notifications) != 1 {
		t.Fatal("the turn end switch silenced waiting")
	}

	a.m.Settings.NotifyTurnEnd, a.m.Settings.NotifyWaiting = true, false
	a.applyStatus(running)
	if a.applyStatus(waiting); len(p.notifications) != 1 {
		t.Fatal("the waiting switch was ignored")
	}
	a.applyStatus(running)
	if a.applyStatus(turnEnd(name)); len(p.notifications) != 2 {
		t.Fatal("the waiting switch silenced the turn end")
	}
}

// TestTurnEndNotificationSkipsChildren: a child's reply goes to its parent,
// unless the user asked for children's turns too (ADR-0084).
func TestTurnEndNotificationSkipsChildren(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const name = "ph-app-child"
	a.addSession(name)
	a.editSession(name, func(row *widget.Session) { row.Child = "ph-app-1" })
	p.focused = false
	if a.m.Settings.NotifySubagents {
		t.Fatal("children's turns notify by default")
	}
	a.applyStatus(status(name, proto.StateRunning, "", ""))
	if a.applyStatus(turnEnd(name)); len(p.notifications) != 0 {
		t.Fatal("a child's turn end notified")
	}
	a.m.Settings.NotifySubagents = true
	a.applyStatus(status(name, proto.StateRunning, "", ""))
	if a.applyStatus(turnEnd(name)); len(p.notifications) != 1 {
		t.Fatal("the sub-agent switch was ignored")
	}
	a.m.Settings.NotifyTurnEnd = false
	a.applyStatus(status(name, proto.StateRunning, "", ""))
	if a.applyStatus(turnEnd(name)); len(p.notifications) != 1 {
		t.Fatal("the sub-agent switch overrode the turn end switch")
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
	if n.Title != textsafe.Line(name, 64) || strings.ContainsAny(n.Title, "\u202e\u2066") || len([]rune(n.Title)) > 64 {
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

// The title calls the session what its row and tab do (DESIGN §9.6): tmux's
// name until the agent's conversation has a title, then that title, cleaned
// as any other untrusted line; a name the user gave stays.
func TestNotificationTitleFollowsTheRow(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const named, id, renamed, other = "ph-app-2", "0f6b1c9e-2d4a-4e8b-9c3f-5a7d8e1b2c4d", "login-work", "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	a.addSession(named)
	a.addSession(renamed)
	a.m.Page, a.m.Settings.NotifyMerge = view.PageSettings, false
	a.notifySession(named, "before")
	title := "Fix the login\u202e page"
	a.history = []proto.AgentSession{{Agent: proto.AgentClaude, ID: id, Title: title}, {Agent: proto.AgentClaude, ID: other, Title: "Not shown"}}
	a.applyStatus(status(named, proto.StateRunning, proto.AgentClaude, id))
	a.applyStatus(status(renamed, proto.StateRunning, proto.AgentClaude, other))
	if r := a.row(t, named); r.Title != title {
		t.Fatalf("row title %q", r.Title)
	}
	a.notifySession(named, "after")
	a.notifySession(renamed, "renamed")
	var got []string
	for _, n := range p.notifications {
		got = append(got, n.Title)
	}
	want := []string{named, textsafe.Line(title, 64), renamed}
	if !slices.Equal(got, want) {
		t.Fatalf("titles %q, want %q", got, want)
	}
	if strings.Contains(got[1], "\u202e") {
		t.Fatal("a bidi control reached a notification's title")
	}
}

func TestReplyOpening(t *testing.T) {
	long := strings.Repeat("长", 300)
	for _, tc := range []struct{ name, reply, want string }{
		{"empty", "", ""},
		{"one", "修好了。", "修好了。"},
		{"three of four", "第一句。第二句！第三句？第四句。", "第一句。第二句！第三句？"},
		{"english", "Fixed it. All tests pass! One issue remains? A fourth.", "Fixed it. All tests pass! One issue remains?"},
		{"names keep their dots", "See main.go and v1.2 for it. Done.", "See main.go and v1.2 for it. Done."},
		{"markdown", "## Result\n\n**Fixed it**: the check in `main.go` was reversed.", "Fixed it: the check in main.go was reversed."},
		// As Claude Code 2.1.319 sent it in a Stop hook.
		{"a real reply", "## Result\n\n**Fixed it**: the check in `main.go` was reversed. All tests pass! One small issue remains open.", "Fixed it: the check in main.go was reversed. All tests pass! One small issue remains open."},
		{"list and quote", "- first item\n1. second item\n> third item", "first item second item third item"},
		{"lines are sentences", "修好了\n测试也过了", "修好了 测试也过了"},
		{"code is skipped", "```go\nx := 1.\n```\n改好了。", "改好了。"},
		{"tables and rules", "| a | b |\n|---|---|\n---\n表格之后。", "表格之后。"},
		{"only code", "```\nx\n```", ""},
		{"only a heading", "# Title", ""},
		{"link", "See [the doc](https://example.com/a) now.", "See the doc now."},
		{"closers", "他说“好了。”然后走了。", "他说“好了。”然后走了。"},
		{"stops together", "真的吗？！是的。", "真的吗？！是的。"},
		{"a long first sentence is cut", long, strings.Repeat("长", openingMax-1) + "…"},
		{"stops before overflowing", strings.Repeat("短", 100) + "。" + strings.Repeat("长", 40) + "。", strings.Repeat("短", 100) + "。"},
		{"cleaned", "a‮b\x00c。", "abc。"},
		{"a cut reply loses its partial sentence", "第一句。" + strings.Repeat("长", proto.MaxStatusMessageLen-4), "第一句。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := replyOpening(tc.reply); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTurnEndNotificationBody(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	const name = "ph-app-1"
	a.addSession(name)
	p.focused = false
	s := turnEnd(name)
	s.Params.Message = "**修好了**。测试都过了。"
	a.applyStatus(s)
	if len(p.notifications) != 1 || p.notifications[0].Body != "修好了。测试都过了。" {
		t.Fatalf("notifications %+v", p.notifications)
	}
	a.applyStatus(status(name, proto.StateRunning, "", ""))
	a.applyStatus(turnEnd(name))
	if len(p.notifications) != 2 || p.notifications[1].Body == "" {
		t.Fatalf("notifications %+v", p.notifications)
	}
	// The reply is for the notification: the row still names the agent (DESIGN §9.2).
	s = status(name, proto.StateIdle, proto.AgentClaude, "")
	s.Params.TurnEnd, s.Params.Message = true, "the reply"
	a.applyStatus(status(name, proto.StateRunning, "", ""))
	a.applyStatus(s)
	if r := a.row(t, name); r.Status != view.AgentInfoOf(proto.AgentClaude).Name {
		t.Fatalf("row status %q", r.Status)
	}
}
