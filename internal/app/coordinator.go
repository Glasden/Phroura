package app

import (
	"context"
	"strings"
	"unicode"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func coordinatorContainsToken(c *connection, system string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	channel := c.channel
	c.mu.Unlock()
	return channel != nil && channel.SpawnPresetContainsToken(chana.SpawnPreset{System: system})
}

func editCoordinatorSystem(m *view.Model, c *connection, act view.Action) {
	system := act.System
	if act.Kind == view.DoResetCoordinatorSystem || system == "" {
		system = proto.DefaultCoordinatorSystem
	}
	if !proto.ValidCoordinatorSystem(system) || strings.ContainsFunc(system, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) || coordinatorContainsToken(c, system) {
		queueNotice(m, view.NoticeError, view.NoticeCoordinatorSystem)
		return
	}
	m.Settings.CoordinatorSystem = system
	m.Settings.CoordinatorDefault = system == proto.DefaultCoordinatorSystem
}

func coordinatorRole(role string) string {
	if role == proto.RoleCoordinator {
		return role
	}
	return ""
}

// historyRole distinguishes an ordinary listed conversation from an unlisted one.
func (a *App) historyRole(agent, id string) (role string, listed bool) {
	for _, s := range a.history {
		if s.Agent == agent && s.ID == id {
			return coordinatorRole(s.Role), true
		}
	}
	return "", false
}

func (a *App) resumeRole(act view.Action) string {
	if role, listed := a.historyRole(act.Agent, act.ID); listed {
		return role
	}
	if row, ok := a.resumable[act.Session]; ok && row.conversation.Agent == act.Agent && row.conversation.ID == act.ID {
		return coordinatorRole(row.conversation.Role)
	}
	return ""
}

// A session-wide role can identify a conversation when the snapshot has only
// one coordinator-capable process and that process belongs to the conversation.
func resumableCoordinatorRole(ts proto.TmuxSession, agent, id string) string {
	if ts.Role != proto.RoleCoordinator || !proto.CanCoordinate(agent) {
		return ""
	}
	var only *proto.PaneAgent
	for _, window := range ts.Windows {
		for _, pane := range window.Panes {
			p := pane.Agent
			if p == nil || !proto.CanCoordinate(p.Kind) {
				continue
			}
			if only != nil {
				return ""
			}
			only = p
		}
	}
	if only != nil && only.Kind == agent && (only.SessionID == "" || only.SessionID == id) {
		return ts.Role
	}
	return ""
}

func (a *App) canStartCoordinator(agent, resume string) bool {
	a.syncLaunchSettings()
	state, show := a.m.CoordinatorEntry(agent)
	// The switch disables starting new coordinators. Existing conversations
	// retain their role on resume and their delegations obey the switch.
	return show && a.tmuxAvailable &&
		(state == view.CoordinatorAvailable || state == view.CoordinatorOff && resume != "" &&
			a.m.CoordinatorSynced && a.m.ServerCard == nil)
}

func (a *App) makeCoordinatorSession(act view.Action, resume string) {
	if !a.canStartCoordinator(act.Agent, resume) {
		a.notify(view.NoticeError, view.NoticeNewUnavailable)
		return
	}
	a.prepareSession(act, resume == "", func(c *connection, serve *chanb.Client, project, dir string, persistProject bool) string {
		a.startCoordinatorSession(c, serve, act, project, dir, resume, persistProject)
		return ""
	})
}

func (a *App) startCoordinatorSession(c *connection, serve *chanb.Client, act view.Action, project, dir, resume string, persistProject bool) {
	// A worktree ownership check may have yielded since the user's click.
	if !a.canStartCoordinator(act.Agent, resume) {
		a.notify(view.NoticeError, view.NoticeNewUnavailable)
		return
	}
	cols, rows := a.sessionStartGrid("")
	p := proto.LaunchStartParams{Agent: act.Agent, CWD: dir, Role: proto.RoleCoordinator, Resume: resume, Cols: cols, Rows: rows}
	epoch := c.launchEpoch
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, newSessionTimeout)
		defer cancel()
		result, err := serve.LaunchStart(ctx, p)
		if err == nil && !proto.ValidNewSessionName(result.Name) {
			err = proto.Errorf(proto.CodeInternalError, "invalid launch session name")
		}
		if err != nil {
			a.logf("coordinator session start failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			if !a.live(c) {
				return
			}
			if err != nil {
				a.notify(view.NoticeError, view.NoticeNewFailed)
				return
			}
			if c.serveClient() != serve || c.launchEpoch != epoch {
				return
			}
			name := result.Name
			// Serve can reuse a name while its previous terminal is still in exit grace.
			if old := a.terminals[name]; old != nil && a.search.tab == old {
				a.m.Search.Open = false
				a.stopSearch(false)
			}
			a.discardTerminal(name)
			delete(a.m.Ended, name)
			delete(a.m.NoSlot, name)
			// Serve picks the name, so it can be a resumable row's until the next
			// snapshot: that row's conversation is not this session's.
			a.forgetResumable(name)
			if resume != "" {
				a.noteResumed(name, act.Agent, resume)
				if row, ok := a.resumable[act.Session]; ok && row.conversation.Agent == act.Agent && row.conversation.ID == resume {
					a.forgetResumable(act.Session)
				}
			}
			a.showMadeSession(project, dir, name, act.Agent, persistProject, true)
		})
	})
}
