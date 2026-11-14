package app

import (
	"slices"
	"time"
)

// chatOpenWait is how long a session the user opened waits for its agent to name its
// record, and so to show its Chat (ADR-0054): a new session's agent names it as it
// starts, and a snapshot as the connection comes up. Past it, what names a record is
// something else, as an agent the user started by hand, and the terminal stays.
const chatOpenWait = 15 * time.Second

// chatOpenDefault takes the user opening a session in a tab of its own, as the setting
// to open sessions in their Chat would have it (ADR-0054): a Chat on offer shows at
// once, and one not yet waits for its agent to name its record. An agent with no Chat
// never names one, and leaves the terminal as it was. UI thread.
func (a *App) chatOpenDefault(name string) {
	delete(a.chatWant, name)
	for n, at := range a.chatWant {
		if time.Since(at) > chatOpenWait {
			delete(a.chatWant, n)
		}
	}
	if !a.m.Settings.ChatOpen || a.m.NoTmux {
		return
	}
	if cs := a.chats[name]; cs != nil && cs.pane.Available {
		if !cs.pane.On {
			a.chatShow(name, true)
		}
		return
	}
	if a.chatWant == nil {
		a.chatWant = map[string]time.Time{}
	}
	a.chatWant[name] = time.Now()
}

// chatOpenWanted shows the Chat a session the user just opened waited for, as its
// record is named. It is still the user's doing (AGENTS.md invariant 4): it shows only
// once, only while the tab is open, and not after the user typed into the terminal or
// chose a view of their own since. UI thread.
func (a *App) chatOpenWanted(name string, cs *chatState) {
	at, ok := a.chatWant[name]
	if !ok {
		return
	}
	delete(a.chatWant, name)
	if cs.pane.On || time.Since(at) > chatOpenWait || !a.m.Settings.ChatOpen || a.m.NoTmux ||
		!slices.Contains(a.m.Mounted, name) || a.typedSince(name, at) {
		return
	}
	a.chatShow(name, true)
}

// typedSince says that the user typed into session's terminal, or sent to it, after at.
func (a *App) typedSince(session string, at time.Time) bool {
	a.spawnMu.Lock()
	defer a.spawnMu.Unlock()
	return a.inputAt[session].After(at)
}
