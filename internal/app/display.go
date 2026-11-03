package app

import (
	"context"
	"crypto/rand"
	"slices"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

// connectionDisplay shows what the agents of c tell the user: notify and
// clipboard.write (protocol §5.5). Its methods run on channel goroutines.
type connectionDisplay struct {
	app *App
	c   *connection
}

// notifyMerge is how long after a session's first notification later ones
// merge into it (§5.5 notify, DESIGN §9.6).
const notifyMerge = 5 * time.Second

func (d connectionDisplay) Notify(ctx context.Context, p proto.NotifyParams, _ proto.Origin, owner *proto.SessionInfo) (string, error) {
	a := d.app
	done := make(chan string, 1)
	a.o.Platform.Post(func() {
		if !a.live(d.c) {
			done <- ""
			return
		}
		done <- a.agentNotify(p, owner)
	})
	select {
	case shown := <-done:
		if shown == "" {
			return "", proto.Errorf(proto.CodeNotReady, "the window is closing")
		}
		return shown, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// agentNotify shows an agent's notification in the window while its
// session's tab shows in the focused window, else as a system
// notification, and records it in the activity stream (DESIGN §9.6). It
// never moves the focus, the tab or the window (AGENTS.md invariant 4).
// UI thread.
func (a *App) agentNotify(p proto.NotifyParams, owner *proto.SessionInfo) string {
	session := ""
	if owner != nil {
		session = owner.Name
	}
	said := p.Body
	if p.Title != "" {
		said = p.Title + " · " + p.Body
	}
	a.addActivity(view.Activity{Time: a.now(), Session: session, Kind: view.ActNotify, Title: said})
	if session == "" || a.outOfSight(session) {
		body := textsafe.Block(p.Body, proto.MaxNotifyBody)
		if title := textsafe.Line(p.Title, proto.MaxNotifyTitle); title != "" {
			// A system notification has no frame for the agent's words:
			// its title is the agent's, its own title the body's first line.
			body = title + "\n" + body
		}
		a.notifySession(session, body)
		return proto.ShownSystem
	}
	now := a.now()
	group, merging := a.inAppNotices[session]
	if !a.m.Settings.NotifyMerge || !merging || now.Sub(group.at) < 0 || now.Sub(group.at) > notifyMerge {
		group = notificationGroup{id: rand.Text(), body: p.Body, title: p.Title, level: p.LevelOrDefault(), at: now}
	} else {
		group.more++
	}
	if a.inAppNotices == nil {
		a.inAppNotices = map[string]notificationGroup{}
	}
	a.inAppNotices[session] = group
	a.notifyAgent(view.Notice{Level: noticeLevel(group.level), Text: view.NoticeAgent,
		Arg: group.body, Title: group.title, Session: session, Key: group.id, More: group.more})
	return proto.ShownInApp
}

// notifyAgent asks for an agent's toast; a later notice of the same group
// queued before the next frame takes the earlier one's place.
func (a *App) notifyAgent(n view.Notice) {
	if a.shutdown {
		return
	}
	a.m.Notices = slices.DeleteFunc(a.m.Notices, func(q view.Notice) bool { return q.Text == n.Text && q.Key == n.Key })
	a.m.Notices = append(a.m.Notices, n)
}

func noticeLevel(level string) view.NoticeLevel {
	switch level {
	case proto.NotifySuccess:
		return view.NoticeSuccess
	case proto.NotifyWarning:
		return view.NoticeWarning
	case proto.NotifyError:
		return view.NoticeError
	}
	return view.NoticeInfo
}

func (d connectionDisplay) WriteClipboard(ctx context.Context, p proto.ClipboardWriteParams, _ proto.Origin, owner *proto.SessionInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a := d.app
	// Off the UI thread: another program may hold the clipboard a while.
	if err := a.o.Platform.WriteClipboard(p.Text); err != nil {
		// Never the platform's message: nothing of the text may reach it.
		return proto.Errorf(proto.CodeNotReady, "the clipboard is busy")
	}
	chars := utf8.RuneCountInString(p.Text)
	session := ""
	if owner != nil {
		session = owner.Name
	}
	label := p.Label
	a.o.Platform.Post(func() {
		if !a.live(d.c) {
			return
		}
		// The label and the length only: the text is never shown, logged
		// or kept (AGENTS.md invariant 3), and no system notification,
		// which Windows keeps in its notification center (DESIGN §9.6).
		a.notifyAgent(view.Notice{Level: view.NoticeInfo, Text: view.NoticeClipboard, Arg: label, Count: chars, Session: session, Key: session})
		a.addActivity(view.Activity{Time: a.now(), Session: session, Kind: view.ActClipboard, Title: label, Count: chars})
	})
	return nil
}

// addActivity records an entry in the activity stream, which keeps the
// latest 200. UI thread.
func (a *App) addActivity(act view.Activity) {
	a.m.Activity = append(a.m.Activity, act)
	if len(a.m.Activity) > 200 {
		a.m.Activity = slices.Clone(a.m.Activity[len(a.m.Activity)-200:])
	}
}
