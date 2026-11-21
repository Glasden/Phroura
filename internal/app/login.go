package app

import (
	"bufio"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/view"
)

// errNoPassphrase is the user's "no" to a passphrase: sshx then stops
// using the key (DESIGN §9.10).
var errNoPassphrase = errors.New("no passphrase given")

// askPassphrase is sshx's Passphrase callback for the dial dial is the
// context of: it runs on a goroutine of that dial, shows the dialog and
// waits for the user. The prompt lasts as long as the dial: one that
// ends takes its prompt along, and an ask that comes after it ended, or
// after the user said no to its last passphrase (cancelPassphrase), is
// answered with none.
func (a *App) askPassphrase(dial context.Context, req sshx.PassphraseRequest) ([]byte, error) {
	reply := make(chan []byte, 1)
	a.o.Platform.Post(func() {
		if a.shutdown || dial.Err() != nil || dial == a.passDeclined {
			reply <- nil
			return
		}
		a.dropPassphrase()
		a.passReply, a.passDial = reply, dial
		a.m.Host.Passphrase = &view.PassphrasePrompt{File: req.File, Target: req.Target, Retry: req.Attempt > 1}
	})
	select {
	case p := <-reply:
		if len(p) == 0 {
			return nil, errNoPassphrase
		}
		return p, nil
	case <-dial.Done():
		a.o.Platform.Post(func() {
			if a.passDial == dial {
				a.dropPassphrase()
			}
		})
		return nil, dial.Err()
	case <-a.ctx.Done():
		return nil, a.ctx.Err()
	}
}

// answerPassphrase sends what the user typed to the waiting dial, once.
// The dialog stays, unlocking, until the dial asks again or ends. UI
// thread.
func (a *App) answerPassphrase() {
	p := a.m.Host.Passphrase
	if p == nil || a.passReply == nil || p.Value == "" {
		return
	}
	// The model's copy goes at once; sshx zeroes the bytes after use.
	value := []byte(p.Value)
	p.Value, p.Checking = "", true
	a.passReply <- value
	a.passReply = nil
}

// cancelPassphrase is the user's no: the dialog closes, and when it was
// unlocking, the dial's next ask, if the passphrase was wrong, is answered
// with none too. A dial started afterwards (Retry) asks again. UI thread.
func (a *App) cancelPassphrase() {
	if p := a.m.Host.Passphrase; p != nil && p.Checking {
		a.passDeclined = a.passDial
	}
	a.dropPassphrase()
}

// dropPassphrase closes the dialog, answering a waiting dial with none.
// UI thread.
func (a *App) dropPassphrase() {
	if a.passReply != nil {
		a.passReply <- nil
		a.passReply = nil
	}
	a.passDial = nil
	if p := a.m.Host.Passphrase; p != nil {
		p.Value = ""
		a.m.Host.Passphrase = nil
	}
}

// failureDetail is what Details shows of a failed connection (DESIGN
// §9.10): the host, where ssh_config led, the time and sshx's message,
// which names files and fingerprints but never a passphrase or a key's
// content (AGENTS.md invariant 3). An unknown host key the user may trust
// opens its dialog by itself on the first connection (ADR-0012). UI
// thread.
func (a *App) failureDetail(err error) *view.ConnDetail {
	a.mu.Lock()
	address := a.address
	a.mu.Unlock()
	d := &view.ConnDetail{Target: a.o.Host, Address: address, At: a.now(), Message: err.Error()}
	if d.Address == d.Target {
		d.Address = ""
	}
	a.unknownHost = nil
	var unknown *sshx.UnknownHostError
	var mismatch *sshx.HostKeyMismatchError
	switch {
	case errors.As(err, &unknown):
		e := *unknown
		a.unknownHost = &e
		d.Key = &view.HostKeyDetail{Host: e.Host, Jump: e.Jump, KeyType: e.KeyType, Fingerprint: e.Fingerprint,
			File: e.File, Strict: e.Strict}
		d.Key.Ask = !a.connected && d.Key.Trustable()
	case errors.As(err, &mismatch):
		d.Key = &view.HostKeyDetail{Changed: true, Host: mismatch.Host, Jump: mismatch.Jump, KeyType: mismatch.KeyType,
			Fingerprint: mismatch.Fingerprint, File: mismatch.KnownFile, Line: mismatch.KnownLine}
	}
	return d
}

// trustHostKey adds the unknown host key the user saw to known_hosts and
// connects again (ADR-0012): the key the failed dial was shown, not
// whatever the next one is. UI thread.
func (a *App) trustHostKey() {
	d := a.m.Host.Detail
	e := a.unknownHost
	if d == nil || !d.Key.Trustable() || d.Key.Trusting || e == nil {
		return
	}
	d.Key.Trusting, d.Key.TrustFailed = true, false
	a.worker(func() {
		err := sshx.AddKnownHost(e)
		if err != nil {
			a.logf("known_hosts write failed (%T)", err)
		} else {
			a.logf("host key added to known_hosts")
		}
		a.o.Platform.Post(func() {
			if a.shutdown || a.m.Host.Detail != d {
				return
			}
			d.Key.Trusting = false
			if err != nil {
				d.Key.TrustFailed = true
				return
			}
			a.unknownHost = nil
			switch {
			case !a.connected && a.o.Reconnect != nil:
				// A first connection starts afresh: "connecting", not
				// "reconnecting".
				a.o.Reconnect()
			case a.manager != nil:
				a.manager.RetryNow()
			}
		})
	})
}

// listTimeout bounds the listing of tmux sessions before the remembered
// tabs reopen.
var listTimeout = 5 * time.Second // a variable for tests

// openInitial opens the first connection's tabs (DESIGN §9.14): those
// the window had open on this host last time that still run, the one it
// showed first, the rest once the helper is checked as a reconnection's
// are; Session when none is left or none was kept. A connection lost
// before they opened leaves it to the next one. UI thread.
func (a *App) openInitial(c *connection) {
	if a.o.LoadTabs == nil {
		a.m.ReleaseHeld()
		a.restoreSession(a.o.Session, false)
		a.tabsReady = true
		return
	}
	a.o.LoadTabs(func(tabs localstate.Tabs) {
		if !a.live(c) || a.tabsReady {
			return
		}
		if len(tabs.Sessions) == 0 {
			a.m.ReleaseHeld()
			a.restoreSession(a.o.Session, false)
			a.tabsReady = true
			return
		}
		sep := proto.NewTmuxSep()
		command := a.tmuxCommand() + " list-sessions -F " + shellQuote("#{session_name}"+sep)
		a.worker(func() {
			running := listSessions(c, command, sep)
			a.o.Platform.Post(func() {
				if a.live(c) && !a.tabsReady {
					a.reopenTabs(c, tabs, running)
				}
			})
		})
	})
}

// listSessions returns the names of the tmux sessions on c's server, an
// empty set when tmux says there are none (it is missing or runs no
// server: the command exits non-zero), and nil when it could not tell:
// the connection failed, or the server did not answer in time, the
// channel's opening included.
func listSessions(c *connection, command, sep string) map[string]bool {
	ctx, cancel := context.WithTimeout(c.ctx, listTimeout)
	defer cancel()
	result := make(chan map[string]bool, 1)
	// x/crypto cannot cancel a channel's opening: a server that never
	// answers it keeps runList waiting until the connection closes. Its
	// session closes as soon as it opens, ctx being done by then.
	go func() { result <- runList(ctx, c, command, sep) }()
	select {
	case names := <-result:
		return names
	case <-ctx.Done():
		return nil
	}
}

// runList runs listSessions' command, its session closed once ctx ends.
func runList(ctx context.Context, c *connection, command, sep string) map[string]bool {
	s, err := c.client.NewSession()
	if err != nil {
		return nil
	}
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	defer s.Close()
	out, err := s.Output(command)
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return map[string]bool{}
	}
	if err != nil {
		return nil
	}
	return parseSessionList(string(out), sep)
}

// parseSessionList reads listSessions' command's output, one name a line.
func parseSessionList(output, sep string) map[string]bool {
	names := map[string]bool{}
	lines := bufio.NewScanner(strings.NewReader(proto.TmuxPrinted(output, sep)))
	for lines.Scan() {
		if name := strings.TrimSuffix(lines.Text(), sep); validSession(name) {
			names[name] = true
		}
	}
	return names
}

// reopenTabs mounts the remembered tabs still running, in their order,
// with any the user opened meanwhile after them, and shows the one shown
// last (or Session, when it was asked for). With running nil, unknown,
// it mounts them all: a connection lost meanwhile leaves them to the
// next one, which restores the mounted tabs. UI thread.
func (a *App) reopenTabs(c *connection, tabs localstate.Tabs, running map[string]bool) {
	shown := tabs.Shown
	var keep []string
	for _, name := range tabs.Sessions {
		if (running == nil || running[name]) && validSession(name) && !slices.Contains(keep, name) {
			keep = append(keep, name)
		}
	}
	a.tabsReady = true
	if len(keep) == 0 {
		a.m.ReleaseHeld()
		a.restoreSession(a.o.Session, false)
		return
	}
	if a.restoreOnly == nil {
		a.restoreOnly = map[string]bool{}
	}
	for _, name := range keep {
		// A tab explicitly opened while the saved list loaded stays a user opening.
		if !slices.Contains(a.m.Mounted, name) && !(a.o.SessionGiven && name == a.o.Session) {
			a.restoreOnly[name] = true
		}
	}
	layout := tabs.Panes.Clean(func(name string) bool { return slices.Contains(keep, name) })
	if layout != nil {
		shown = layout.FocusStack().Active
	}
	if a.o.SessionGiven {
		shown = a.o.Session
	} else if !slices.Contains(keep, shown) {
		shown = keep[0]
	}
	// Before anything saves the tabs again, leaving these out.
	a.chatRestore(tabs.Chat, keep)
	mounted := slices.Clone(keep)
	for _, name := range a.m.Mounted {
		if !slices.Contains(mounted, name) {
			mounted = append(mounted, name)
		}
	}
	for _, name := range mounted {
		a.addSession(name)
	}
	a.m.RestoreTabs(layout, mounted, shown)
	a.restoreSession(shown, a.restoreOnly[shown])
	if c.helperChecked {
		a.restoreTabs(c)
		return
	}
	c.restore = func() { a.restoreTabs(c) }
	a.after(restoreFallback, func() { a.runRestore(c) })
}

// syncTabMemory tells the shell the tabs open now, for the next run
// (DESIGN §9.14): once the first connection's tabs are open, and without
// tmux never, its tabs being login shells. UI thread.
func (a *App) syncTabMemory() {
	if !a.tabsReady || a.plainShell || a.o.TabsChanged == nil || a.shutdown {
		return
	}
	var tabs []string
	for _, name := range a.m.Mounted {
		if !a.m.Ended[name] {
			tabs = append(tabs, name)
		}
	}
	shown := a.m.Shown
	if !slices.Contains(tabs, shown) {
		shown = ""
	}
	layout := a.m.Layout.Clean(func(name string) bool { return slices.Contains(tabs, name) })
	if layout != nil {
		shown = layout.FocusStack().Active
	}
	if layout.Plain() {
		layout = nil
	}
	chats := a.chatRefs(tabs)
	if a.tabsSaved && slices.Equal(tabs, a.savedTabs) && shown == a.savedShown && panes.Equal(layout, a.savedPanes) && maps.Equal(chats, a.savedChats) {
		return
	}
	a.tabsSaved, a.savedTabs, a.savedShown, a.savedChats = true, tabs, shown, chats
	a.savedPanes = layout.Clone()
	a.o.TabsChanged(localstate.Tabs{Sessions: slices.Clone(tabs), Shown: shown, Panes: layout, Chat: maps.Clone(chats)})
}
