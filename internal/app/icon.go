package app

import "phroura/internal/ui/widget"

// IconState is what the app icon shows (DESIGN §9.18, ADR-0070).
type IconState int

const (
	// IconIdle: the idle icon, no dot.
	IconIdle IconState = iota
	// IconUpdated: the idle icon, a gray dot on the taskbar button, for what
	// happened unseen.
	IconUpdated
	// IconLit: the lit icon and a kiln-red dot, for a request or an agent
	// waiting for the user.
	IconLit
)

// iconState is the most that any session asks of the user, as the left
// column's markers say (§9.2): a request of Phroura's, whichever session
// it came from, or a red dot lights the icon; neutral dots alone give the
// gray dot. Nothing after Shutdown: the App that replaces this one shows its own.
func (a *App) iconState() IconState {
	if a.shutdown {
		return IconIdle
	}
	if len(a.m.Pending) > 0 {
		return IconLit
	}
	state := IconIdle
	for _, g := range a.m.Groups {
		for _, s := range g.Sessions {
			switch widget.SessionAttention(s) {
			case widget.AttentionNeeded:
				return IconLit
			case widget.AttentionUpdated:
				state = IconUpdated
			}
		}
	}
	return state
}

// syncIcon shows iconState on the app icon when it changed. Not frames
// alone call it but the changes too: a minimized window, or one in the tray,
// where the icon matters most, may draw none. Call it where the rows are
// whole: within a regroup, they wait for the statuses it puts back. UI thread.
func (a *App) syncIcon() {
	if state := a.iconState(); state != a.icon {
		a.icon = state
		a.o.Platform.SetIcon(state)
	}
}

// iconSoon syncs the icon once the UI thread's task at hand is over, with
// the rows whole again: an edit of one row may come halfway through a
// regroup. Edits in a row make one sync. UI thread.
func (a *App) iconSoon() {
	if !a.iconDue {
		a.iconDue = true
		a.o.Platform.Post(func() {
			a.iconDue = false
			a.syncIcon()
		})
	}
}

// seeShown clears what came unseen to the session in front of the user, by
// the sight notifications go by (DESIGN §9.6): the window has the keyboard
// and shows it, on the main page. UI thread.
func (a *App) seeShown() {
	if w := a.m.Watched(); w != "" && !a.outOfSight(w) {
		a.editSession(w, func(s *widget.Session) {
			if s.Updated || s.Unread > 0 {
				s.Updated, s.Unread = false, 0
			}
		})
	}
}

// quietChildren takes back the "updated" a child session's own finished turn
// gave its row (DESIGN §9.2): its parent brings the reply back, and a row
// the user never opens would keep the taskbar's gray dot (ADR-0084). The
// user can ask for it with NotifySubagents. It reports whether a row
// changed. UI thread.
func (a *App) quietChildren() bool {
	if a.m.Settings.NotifySubagents {
		return false
	}
	changed := false
	for gi := range a.m.Groups {
		for si := range a.m.Groups[gi].Sessions {
			if s := &a.m.Groups[gi].Sessions[si]; s.Child != "" && s.Updated {
				s.Updated, changed = false, true
			}
		}
	}
	return changed
}

// syncChildNews applies NotifySubagents as it changes: off clears what
// children already marked; on marks only the turns that end after it, as a
// child's row that stays idle is no news again. UI thread.
func (a *App) syncChildNews() {
	if on := a.m.Settings.NotifySubagents; on != a.childNews {
		a.childNews = on
		if a.quietChildren() {
			a.iconSoon()
		}
	}
}
