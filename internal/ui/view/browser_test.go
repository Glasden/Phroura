package view

import (
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// browserRequests are browser control's cards (ADR-0035): browser.attach,
// a local network host, and browser.handoff before and after the user took
// the tab, then expired.
func browserRequests(l lang, now time.Time) []Request {
	origin := func(id string, kind RequestKind) Request {
		return Request{ID: id, Kind: kind, Session: "ph-atlas-1", Agent: "Claude Code", Dir: "~/atlas-web",
			Arrived: now.Add(-10 * time.Second), Expires: now.Add(9 * time.Minute)}
	}
	attach := origin("browser-attach", ReqConfirm)
	attach.Confirm = &Confirm{Method: ConfirmBrowserAttach, Grant: "*"}
	host := origin("browser-host", ReqConfirm)
	host.Confirm = &Confirm{Method: ConfirmBrowserHost, Target: "192.168.1.1", Grant: "192.168.1.1"}
	why := l.s("登录 GitHub 后交还，我接着改仓库的 Pages 设置。", "Sign in to GitHub and hand it back; I'll go on with the repository's Pages settings.")
	handoff := origin("browser-handoff", ReqHandoff)
	handoff.Expires = now.Add(29 * time.Minute)
	handoff.Handoff = &Handoff{Why: why, Host: "github.com"}
	taken := origin("browser-taken", ReqHandoff)
	taken.Expires = now.Add(27 * time.Minute)
	taken.Handoff = &Handoff{Why: why, Host: "github.com", Taken: true}
	expired := origin("browser-expired", ReqHandoff)
	expired.Expired = true
	expired.Handoff = &Handoff{Why: why}
	return []Request{attach, host, handoff, taken, expired}
}

// browserModel shows an agent's web tab in front: driven by the agent, or
// with user, by the user.
func browserModel(t testing.TB, l lang, now time.Time, user bool) *Model {
	m := mainModel(t, l, now, false)
	m.Right.Tabs = append([]RightTab{{ID: "browser-gh", Kind: TabPreview, Title: "GitHub", Agent: true,
		Preview: &Preview{URL: "https://github.com/atlas/atlas-web/settings/pages", Page: page(t), Browser: &BrowserTab{Live: true, User: user}}}},
		m.Right.Tabs...)
	m.Right.Chosen = 0
	return m
}

var browserScreens = []screen{
	{name: "browser-cards", w: 1176, h: 980,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = browserRequests(l, now)
			return m
		},
		draw: cardSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmBrowserAttach(), tx.ConfirmBrowserAttachNote(), tx.CardGrantBrowser(), tx.ConfirmBrowserHost(), "192.168.1.1",
				tx.CardHandoffTitle(), tx.CardHandoffTake(), tx.CardHandoffBack(), tx.CardHandoffTaken(), tx.CardHandoffNote(), "github.com", tx.ActivityHandoffAction()}
		}},
	{name: "browser-agent", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return browserModel(t, l, now, false) },
		want: func(tx locales.Messages) []string {
			return []string{tx.BrowserAgentDriving(), tx.CardHandoffTake()}
		}},
	{name: "browser-user", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model { return browserModel(t, l, now, true) },
		want:  func(tx locales.Messages) []string { return []string{tx.BrowserHandBack()} }},
	// Tall enough for the switch below the methods: on, and waiting for a
	// restart to take effect.
	{name: "browser-settings", w: 1440, h: 1900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := settingsGroupModel(t, l, now, setPermissions)
			m.Settings.BrowserControl = true
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.SettingsPermBrowser(), tx.SettingsPermBrowserAttach(), tx.SettingsPermBrowserHandoff(),
				tx.SettingsBrowserControlSwitch(), tx.SettingsBrowserControlRestart()}
		}},
}

func TestBrowserScreens(t *testing.T) { runScreens(t, browserScreens) }

// The shield takes the user's pointer off the page the agent drives, and
// its button gives the tab to the user; the user's tab offers it back.
func TestBrowserTabControls(t *testing.T) {
	var acts []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := browserModel(t, "en", now, false)
		m.Do = func(a Action) { acts = append(acts, a) }
		return m
	})
	tt.Frame()
	tx := locales.In("en")
	if err := tt.Click(tx.CardHandoffTake()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(acts) != 1 || acts[0].Kind != DoBrowserTakeOver || acts[0].Tab != "browser-gh" {
		t.Fatalf("take over: %+v", acts)
	}
	m.Right.Tabs[0].Preview.Browser.User = true
	tt.Frame()
	if tt.HasText(tx.BrowserAgentDriving()) {
		t.Fatal("shield over the user's tab")
	}
	if err := tt.Click(tx.BrowserHandBack()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(acts) != 2 || acts[1].Kind != DoBrowserHandBack || acts[1].Tab != "browser-gh" {
		t.Fatalf("hand back: %+v", acts)
	}
	// Its endpoint gone, the tab is the user's alone: nothing to hand back.
	m.Right.Tabs[0].Preview.Browser.Live = false
	tt.Frame()
	if tt.HasText(tx.BrowserHandBack()) || tt.HasText(tx.BrowserAgentDriving()) {
		t.Fatalf("ended endpoint: %q", tt.Texts())
	}
}

// A handoff card's buttons: Take over and Ignore, then Hand back.
func TestHandoffCard(t *testing.T) {
	var acts []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Pending = []Request{browserRequests("en", now)[2]}
		m.Pending[0].Arrived = now.Add(-time.Minute)
		m.Drawer.Expanded = true
		m.Do = func(a Action) { acts = append(acts, a) }
		return m
	})
	tt.Frame()
	tx := locales.In("en")
	if err := tt.Click(tx.CardHandoffTake()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(acts) != 1 || acts[0].Kind != DoBrowserTakeOver || acts[0].Request != "browser-handoff" {
		t.Fatalf("take over: %+v", acts)
	}
	m.Pending[0].Handoff.Taken = true
	tt.Frame()
	if tt.HasText(tx.CardIgnore()) {
		t.Fatal("ignore offered once taken")
	}
	if err := tt.Click(tx.CardHandoffBack()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(acts) != 2 || acts[1].Kind != DoBrowserHandBack || acts[1].Request != "browser-handoff" {
		t.Fatalf("hand back: %+v", acts)
	}
}
