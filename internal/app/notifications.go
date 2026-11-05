package app

import (
	"crypto/rand"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

type notificationGroup struct {
	id, body string
	title    string // an in-app group's first title
	level    string // and its first level
	at       time.Time
	more     int
}

func (a *App) outOfSight(session string) bool {
	return !a.o.Platform.Focused() || a.m.Page != view.PageMain || session != "" && session != a.m.Watched()
}

func (a *App) notifySession(session, body string) {
	now := a.now()
	group := a.notifications[session]
	if a.m.Settings.NotifyMerge && group.id != "" && now.Sub(group.at) >= 0 && now.Sub(group.at) <= 5*time.Second {
		group.more++
		body = group.body + "\n" + locales.In(i18n.Locale()).NotifyMore(group.more)
	} else {
		group = notificationGroup{id: "phroura-" + rand.Text(), body: body, at: now}
	}
	if a.notifications == nil {
		a.notifications = map[string]notificationGroup{}
	}
	if a.m.Settings.NotifyMerge {
		a.notifications[session] = group
	} else {
		delete(a.notifications, session)
	}
	title := "Phroura"
	if session != "" {
		// Session names come from tmux on the server: untrusted text.
		title = locales.In(i18n.Locale()).NotifyAgentTitle(textsafe.Line(session, 64))
	}
	identity, known := a.sessionIdentity(session)
	a.o.Platform.Notify(Notification{ID: group.id, Title: title, Body: body, OnClick: func() {
		a.notificationClick(session, identity, known)
	}})
}

// notificationClick brings the window up and opens session, only while it
// is still the tmux session the notification came from: one closed and
// made again under its name is another (protocol §5.3's identity).
func (a *App) notificationClick(session string, identity tmuxIdentity, known bool) {
	if a.shutdown {
		return
	}
	a.o.Platform.Activate()
	if session != "" && a.hasRow(session) && !a.replacedSession(session, identity, known) {
		a.do(view.Action{Kind: view.DoOpenSession, Session: session})
	}
	a.m.Page = view.PageMain
}

func testNotification(p Platform, onClick func()) {
	p.Notify(Notification{ID: "phroura-test-" + rand.Text(), Title: "Phroura",
		Body: locales.In(i18n.Locale()).NotifyTestBody(), OnClick: onClick})
}
