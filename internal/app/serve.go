package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"glaterm/internal/chanb"
	"glaterm/internal/proto"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

// newSessionTimeout bounds tmux.newSession, a few tmux commands on the
// server.
const newSessionTimeout = 15 * time.Second

// codeReason names err by its code alone, never by text the other end sent.
func codeReason(err error) string {
	var pe *proto.Error
	switch {
	case errors.As(err, &pe):
		return proto.ReasonOf(pe.Code)
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, proto.ErrClosed):
		return "closed"
	}
	return "error"
}

// serveClient returns c's channel B, nil before the helper is ready.
func (c *connection) serveClient() *chanb.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.serve
}

func (c *connection) closeServe() {
	if s := c.serveClient(); s != nil {
		_ = s.Close()
	}
}

// live reports whether c is still the connection the UI shows. UI thread.
func (a *App) live(c *connection) bool {
	return !a.shutdown && a.current == c && c.ctx.Err() == nil
}

// startServe starts channel B on c once its helper is ready (protocol §1
// step 3). Its tmux snapshots fill the left column. UI thread.
func (a *App) startServe(c *connection, helper string) {
	// deploy.Ensure always gives the helper's path; an injected Deploy
	// (unit tests) may not, and then there is no channel B.
	if !a.live(c) || c.serveClient() != nil || helper == "" {
		return
	}
	serve := chanb.Start(c.ctx, c.client, chanb.Options{
		HelperPath: helper, TmuxSocket: a.o.TmuxSocket, Logf: a.o.Logf, Dial: a.o.ServeDial,
		OnHello: func(h proto.ServeHelloResult) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.serverHome, a.tmuxAvailable = h.Home, h.Tmux.Available
					a.m.NoTmux = !h.Tmux.Available
					a.setupHello(c, h.Home, h.Tmux.Available)
					switch {
					case !h.Tmux.Available && !a.plainShell:
						a.usePlainShell()
					case h.Tmux.Available:
						// tmux came since: the shells open stay as they
						// are, sessions opened from now on attach.
						a.plainShell = false
					}
				}
			})
		},
		OnTmux: func(s proto.TmuxSnapshot) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.applyTmux(s)
				}
			})
		},
		OnPorts: func(s proto.PortsSnapshot) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.applyPorts(c, s)
				}
			})
		},
		OnState: func(s chanb.State) {
			// The error's type alone: its text may hold the server's.
			a.logf("channel B state %d (%T)", s.Kind, s.Err)
			if s.Kind == chanb.Ready {
				// Calls wait for Ready, which comes after OnHello and the
				// first snapshot; a serve started again lists again.
				a.o.Platform.Post(func() {
					if a.live(c) {
						a.loadHistory(c)
					}
				})
			}
		},
	})
	c.mu.Lock()
	c.serve = serve
	c.mu.Unlock()
}

// applyTmux shows a tmux snapshot in the left column. UI thread.
func (a *App) applyTmux(s proto.TmuxSnapshot) {
	a.tmux = &s
	a.mu.Lock()
	a.tmuxStale = false
	a.mu.Unlock()
	for _, ts := range s.Sessions {
		delete(a.creating, ts.Name)
	}
	a.m.Groups = groupSessions(s, a.serverHome, a.m.Groups, a.m.Host.State != view.ConnConnected,
		func(name string) bool { return a.terminals[name] != nil || a.creating[name] })
	a.m.Groups = attachHistory(a.m.Groups, a.history, a.serverHome, a.now())
	a.showStatuses()
	a.AfterFrame()
}

// newSession makes a session for act (DESIGN §9.13): in its project, or
// else the shown session's, running its agent's launch command typed into
// the session's shell (ADR-0006), and shows it once it is made. UI thread.
func (a *App) newSession(act view.Action) {
	var input string
	if act.Agent != "" {
		if ag := a.agent(act.Agent); ag != nil {
			input = ag.LaunchCommand()
		}
		if input == "" || !proto.ValidInputLine(input) {
			a.logf("new session: no usable launch command for %s", act.Agent)
			a.notify(view.NoticeError, view.NoticeNewCommand)
			return
		}
	}
	a.makeSession(act, input)
}

// resume makes a session in act's project resuming its agent's
// conversation act.ID: the agent's resume command, {id} replaced, typed
// into the session's shell (ADR-0006). The ID came from the server, so it
// is checked again before it goes into a command line (protocol §6.7).
// UI thread.
func (a *App) resume(act view.Action) {
	ag := a.agent(act.Agent)
	if ag == nil || act.Dir == "" || !proto.ValidAgentSessionID(act.ID) {
		a.logf("resume: no such agent, or the conversation's ID is not valid")
		a.notify(view.NoticeError, view.NoticeResumeInvalid)
		return
	}
	input := strings.ReplaceAll(ag.ResumeCommand(), "{id}", act.ID)
	if input == "" || !proto.ValidInputLine(input) {
		a.logf("resume: no usable resume command for %s", act.Agent)
		a.notify(view.NoticeError, view.NoticeResumeCommand)
		return
	}
	act.Name = ""
	a.makeSession(act, input)
}

// agent returns the settings of the agent of kind, nil for none.
func (a *App) agent(kind string) *view.Agent {
	for i := range a.m.Settings.Agents {
		if a.m.Settings.Agents[i].Kind == kind {
			return &a.m.Settings.Agents[i]
		}
	}
	return nil
}

// makeSession makes the session act asks for, typing input into its shell
// once it starts, and shows it once it is made. UI thread.
func (a *App) makeSession(act view.Action, input string) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil || !a.tmuxAvailable {
		a.logf("new session: channel B or tmux is not available")
		a.notify(view.NoticeError, view.NoticeNewUnavailable)
		return
	}
	serve := c.serveClient()
	project, dir := act.Project, act.Dir
	if dir == "" {
		project, dir = a.groupOf(a.m.Shown)
	}
	if dir == "" {
		project, dir = "~", "~"
	}
	name := act.Name
	switch {
	case name == "":
		name = view.SessionName(project, a.sessionTaken)
	case !proto.ValidSessionName(name) || a.sessionTaken(name):
		// The view checked it against the rows it showed: the server may
		// have changed since.
		a.logf("new session: the name is invalid or taken")
		a.notify(view.NoticeError, view.NoticeNewName)
		return
	}
	a.creating[name] = true
	p := proto.TmuxNewSessionParams{Name: name, CWD: dir, Input: input, Options: map[string]string{"status": "off"}}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, newSessionTimeout)
		defer cancel()
		_, err := serve.NewSession(ctx, p)
		if err != nil {
			// The code's own reason: the launch command stays out of the
			// log, and so does any text serve sent (data.reason included).
			a.logf("new session failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if err != nil {
				delete(a.creating, name)
				if a.live(c) {
					a.notify(view.NoticeError, view.NoticeNewFailed)
				}
				return
			}
			if a.live(c) {
				a.placeSession(project, dir, name, act.Agent)
				a.openSession(name)
			}
		})
	})
}

// sessionCallTimeout bounds tmux.killSession and tmux.renameSession.
const sessionCallTimeout = 10 * time.Second

// closeSession ends the session named name, which the user confirmed
// (DESIGN §9.13), and takes it out of the window once it is gone. UI
// thread.
func (a *App) closeSession(name string) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil || !a.tmuxAvailable {
		a.logf("close session: channel B or tmux is not available")
		a.notify(view.NoticeError, view.NoticeCloseUnavailable)
		return
	}
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, sessionCallTimeout)
		defer cancel()
		err := serve.KillSession(ctx, name)
		gone := err == nil
		if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotFound {
			gone = true
		}
		if !gone {
			a.logf("close session failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !gone && a.live(c) {
				a.notify(view.NoticeError, view.NoticeCloseFailed)
			}
			if gone && a.live(c) {
				a.dropSession(name)
			}
		})
	})
}

// dropSession takes the session named name out of the window, as it no
// longer exists: its row, its terminal tab and its right island. UI
// thread.
func (a *App) dropSession(name string) {
	if tab := a.terminals[name]; tab != nil {
		delete(a.terminals, name)
		if tab.close != nil {
			go tab.close()
		}
	}
	if i := slices.Index(a.m.Mounted, name); i >= 0 {
		a.m.Mounted = slices.Delete(a.m.Mounted, i, i+1)
		if a.m.Shown == name {
			a.m.Shown = ""
			if len(a.m.Mounted) > 0 {
				a.m.Shown = a.m.Mounted[min(i, len(a.m.Mounted)-1)]
			}
		}
	}
	for id, p := range a.pages {
		if p.owner == name {
			a.destroyPage(id)
		}
	}
	delete(a.rights, name)
	delete(a.m.Ended, name)
	for i := range a.m.Groups {
		a.m.Groups[i].Sessions = slices.DeleteFunc(a.m.Groups[i].Sessions, func(s widget.Session) bool { return s.Name == name })
	}
	a.m.Groups = slices.DeleteFunc(a.m.Groups, func(g view.Group) bool { return len(g.Sessions) == 0 })
	a.AfterFrame()
}

// renameSession renames the session named name to newName, as the user
// typed it (DESIGN §9.16). UI thread.
func (a *App) renameSession(name, newName string) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil || !a.tmuxAvailable {
		a.logf("rename session: channel B or tmux is not available")
		a.notify(view.NoticeError, view.NoticeRenameUnavailable)
		return
	}
	if name == newName || !proto.ValidSessionName(newName) || a.sessionTaken(newName) {
		a.logf("rename session: the name is invalid or taken")
		a.notify(view.NoticeError, view.NoticeRenameName)
		return
	}
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, sessionCallTimeout)
		defer cancel()
		err := serve.RenameSession(ctx, name, newName)
		if err != nil {
			a.logf("rename session failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if err != nil && a.live(c) {
				a.notify(view.NoticeError, view.NoticeRenameFailed)
			}
			if err == nil && a.live(c) {
				a.renamed(name, newName)
			}
		})
	})
}

// renamed moves what the window keeps of the session old to its new name:
// its terminal tab, whose tmux client follows the rename, its right
// island and previews, its row and what the activity and the requests say
// of it. UI thread.
func (a *App) renamed(old, name string) {
	if tab := a.terminals[old]; tab != nil {
		delete(a.terminals, old)
		a.terminals[name] = tab
	}
	for i, n := range a.m.Mounted {
		if n == old {
			a.m.Mounted[i] = name
		}
	}
	if a.m.Shown == old {
		a.m.Shown = name
	}
	if a.rightSession == old {
		a.rightSession = name
	}
	if r := a.rights[old]; r != nil {
		delete(a.rights, old)
		a.rights[name] = r
	}
	if a.m.Ended[old] {
		delete(a.m.Ended, old)
		a.m.Ended[name] = true
	}
	for _, p := range a.pages {
		if p.owner == old {
			p.owner = name
		}
	}
	a.editSession(old, func(s *widget.Session) { s.Name = name })
	for i := range a.m.Activity {
		if a.m.Activity[i].Session == old {
			a.m.Activity[i].Session = name
		}
	}
	for i := range a.m.Pending {
		if a.m.Pending[i].Session == old {
			a.m.Pending[i].Session = name
		}
	}
	a.AfterFrame()
}

// usePlainShell turns the window to a server without tmux (DESIGN
// §9.13): its terminals run the login shell, opened again as such, since
// the tmux they ran is not there. UI thread.
func (a *App) usePlainShell() {
	a.plainShell = true
	for _, name := range slices.Clone(a.m.Mounted) {
		if tab := a.terminals[name]; tab != nil {
			delete(a.terminals, name)
			if tab.close != nil {
				go tab.close()
			}
			a.openSession(name)
		}
	}
	a.AfterFrame()
}

// groupOf returns the project and the directory of the session named name.
func (a *App) groupOf(name string) (project, dir string) {
	for _, g := range a.m.Groups {
		for _, s := range g.Sessions {
			if s.Name == name {
				return g.Project, g.Dir
			}
		}
	}
	return "", ""
}

// sessionTaken reports whether a session is named name, or being made.
func (a *App) sessionTaken(name string) bool {
	if a.creating[name] {
		return true
	}
	if a.tmux != nil {
		for _, s := range a.tmux.Sessions {
			if s.Name == name {
				return true
			}
		}
	}
	return a.hasRow(name)
}

// hasRow reports whether the left column has a row for the session named
// name.
func (a *App) hasRow(name string) bool {
	found := false
	a.editSession(name, func(*widget.Session) { found = true })
	return found
}

// placeSession shows a session just made in its project's group, before
// the snapshot that tells of it.
func (a *App) placeSession(project, dir, name, agent string) {
	if a.hasRow(name) {
		return
	}
	s := widget.Session{Name: name, Icon: icons.SquareTerminal, State: widget.SessionShell,
		Offline: a.m.Host.State != view.ConnConnected}
	if agent != "" {
		s.Icon, s.State, s.Status = agentIcon(agent), widget.SessionIdle, agentName(agent)
	}
	for i := range a.m.Groups {
		if a.m.Groups[i].Dir == dir {
			a.m.Groups[i].Sessions = append(a.m.Groups[i].Sessions, s)
			return
		}
	}
	a.m.Groups = append(a.m.Groups, view.Group{Project: project, Dir: dir, Sessions: []widget.Session{s}})
}
