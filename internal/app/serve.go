package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// newSessionTimeout bounds tmux.newSession and launch.start.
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
	if !a.live(c) || c.serveClosing || c.serveClient() != nil || helper == "" {
		return
	}
	c.serveBarrier()
	c.serveGeneration++
	generation := c.serveGeneration
	// Called only by posted UI updates, after Start's client is stored.
	live := func() bool { return a.live(c) && c.serveGeneration == generation }
	serve := chanb.Start(c.ctx, c.client, chanb.Options{
		HelperPath: helper, TmuxSocket: a.o.TmuxSocket, Logf: a.o.Logf, Dial: a.o.ServeDial,
		OnHello: func(h proto.ServeHelloResult) {
			c.finishServeAttempt()
			a.o.Platform.Post(func() {
				if live() {
					c.launchReady = true
					c.launchEpoch++
					c.launchSent = nil
					c.launchApplied = nil
					c.presetsSent = nil
					a.syncLaunchSettings()
					a.syncSpawnSettings()
					a.syncPublishedPresets()
					a.resetAgentModels()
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
					// Home can become known before the first snapshot. Update
					// folder labels without migrating from an older snapshot.
					a.m.Groups = a.reorderProjects(a.m.Groups)
					a.projectCandidates()
				}
			})
		},
		OnTmux: func(s proto.TmuxSnapshot) {
			a.o.Platform.Post(func() {
				if live() {
					a.applyTmux(s)
					c.routesReady.Store(true)
				}
			})
		},
		OnFS: func(e chanb.FSEvent) {
			a.o.Platform.Post(func() {
				if live() {
					a.dispatchFS(c, e)
				}
			})
		},
		OnChatRows: func(p proto.ChatRowsParams) {
			a.o.Platform.Post(func() {
				if live() {
					a.chatRows(p)
				}
			})
		},
		OnSubagents: func(p proto.SubagentsChangedParams) {
			a.o.Platform.Post(func() {
				if live() {
					a.subagentsChanged(p)
				}
			})
		},
		OnSwarmPosts: func(p proto.SwarmPostsParams) {
			a.o.Platform.Post(func() {
				if live() {
					a.swarmPosts(p)
				}
			})
		},
		OnStats: func(p proto.StatsChangedParams) {
			a.o.Platform.Post(func() {
				if live() {
					a.statsChanged(p)
				}
			})
		},
		OnTurns: func(p proto.TurnsChangedParams) {
			a.o.Platform.Post(func() {
				if live() {
					a.chatBarTurnsChanged(p)
				}
			})
		},
		OnGitJob: func(j proto.GitJob) {
			a.o.Platform.Post(func() {
				if live() {
					a.gitJobEnded(c, j)
				}
			})
		},
		OnFSJob: func(j proto.FSJob) {
			a.o.Platform.Post(func() {
				if live() {
					a.fsJob(c, j)
				}
			})
		},
		OnShellJob: func(j proto.ShellJob) {
			a.o.Platform.Post(func() {
				if live() {
					c.shell.update(j)
				}
			})
		},
		OnPorts: func(s proto.PortsSnapshot) {
			a.o.Platform.Post(func() {
				if live() {
					a.applyPorts(c, s)
				}
			})
		},
		OnState: func(s chanb.State) {
			if s.Kind == chanb.Restarting || s.Kind == chanb.Failed {
				c.finishServeAttempt()
			}
			// Only the type and code, never text or data from the server.
			code := 0
			if e, ok := proto.AsError(s.Err); ok {
				code = e.Code
			}
			a.logf("channel B state %d (%T, code=%d)", s.Kind, s.Err, code)
			a.o.Platform.Post(func() {
				if !live() {
					return
				}
				if s.Kind != chanb.Ready {
					c.launchReady = false
					c.launchEpoch++
					c.launchApplied = nil
					a.m.CoordinatorSynced = false
					c.modelsReady = false
					// A serve started again knows nothing of the old one's jobs.
					a.gitJobsLost(c)
					a.fsJobsLost(c)
					c.shell.lose()
					if a.current == c {
						a.resetWorktreeQueue()
					}
					a.chatsNotReady(c)
					a.tunnelsUnavailable(c)
					c.routesReady.Store(false)
					a.invalidatePermissionRoutes()
					if s.Kind == chanb.Failed {
						a.serveFailed(c, s.Err)
					}
					return
				}
				// Calls wait for Ready, which comes after OnHello and the
				// first snapshot; a serve started again lists again.
				a.loadHistory(c)
				a.worktreesReady(c)
				a.usageReady(c)
				a.loadSecrets()
				a.watchesReady(c)
				a.endLeftSearch(c)
				a.chatsReady(c, s.Chat)
				// An editor open since the hello asks for its models again.
				c.modelsReady = true
				a.AfterFrame()
			})
		},
	})
	c.mu.Lock()
	c.serve = serve
	c.mu.Unlock()
}

// serveFailed retires a failed client before redeployment can start another.
// Close waits for callbacks, so it must run off the UI thread. UI thread.
func (a *App) serveFailed(c *connection, err error) {
	e, ok := proto.AsError(err)
	redeploy := ok && e.Code == proto.CodeProtocolMismatch && !c.helperRedeployed
	if redeploy {
		c.helperRedeployed = true
	}
	serve := c.serveClient()
	c.serveGeneration++
	generation := c.serveGeneration
	c.serveClosing = true
	a.m.Helper = view.Helper{State: view.HelperPending}
	a.worker(func() {
		if serve != nil {
			_ = serve.Close()
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || c.serveGeneration != generation {
				return
			}
			c.mu.Lock()
			c.serve = nil
			c.mu.Unlock()
			c.serveClosing = false
			a.watchesRetired(c)
			// A busy deployment or setup must not silently eat the retry.
			// Leave the existing manual redeploy action available instead.
			if !redeploy || !a.deployHelper(c) {
				a.m.Helper = view.Helper{State: view.HelperFailed}
			}
		})
	})
}

// sameTmuxIdentity fails closed when either snapshot lacks a stable ID. A
// creation timestamp, when present on either side, must also agree.
func sameTmuxIdentity(a, b proto.TmuxSession) bool {
	return a.ID != "" && a.ID == b.ID && a.Created == b.Created
}

// renameStop is where applyTmux keeps a session's view between its two passes: no
// session can have it as a name, and no frame is built with it.
const renameStop = "\x00rename:"

// applyTmux shows a tmux snapshot in the left column. UI thread.
func (a *App) applyTmux(s proto.TmuxSnapshot) {
	a.invalidatePermissionRoutes()
	a.endSpawnRounds(s)
	changes := map[string]string{}
	if a.tmux != nil {
		for _, old := range a.tmux.Sessions {
			destination := ""
			if a.tmux.Socket == s.Socket && old.ID != "" {
				matches := 0
				for _, next := range s.Sessions {
					if sameTmuxIdentity(old, next) {
						destination = next.Name
						matches++
					}
				}
				if matches != 1 {
					destination = ""
				}
			}
			if destination != old.Name {
				changes[old.Name] = destination
			}
		}
	}
	vanished := a.vanished(s, changes)
	a.noteVanished(s, changes)
	a.reconcilePermissions(changes)
	// Not vanished alone: a session deleted and made again under its name, between two
	// snapshots, is another conversation altogether.
	for old, name := range changes {
		if name == "" {
			a.chatDrop(old)
		}
	}
	// Rename view ownership in two passes, so swaps and reused names cannot
	// overwrite another surviving session's state. These names are never drawn.
	for old, name := range changes {
		if name != "" {
			// Nobody's doing here, and an agent can do it at will (invariant 4).
			a.m.KeepKeyboard = true
			a.renameView(old, renameStop+old)
		}
	}
	for old, name := range changes {
		if name != "" {
			a.renameView(renameStop+old, name)
		}
	}
	if a.sessionDirs == nil {
		a.sessionDirs = map[string]string{}
	}
	for _, ts := range s.Sessions {
		if path.IsAbs(ts.Path) {
			a.sessionDirs[ts.Name] = path.Clean(ts.Path)
		}
	}
	a.tmux = &s
	a.m.SessionRoles = nil
	for _, ts := range s.Sessions {
		if ts.Role == proto.RoleCoordinator {
			if a.m.SessionRoles == nil {
				a.m.SessionRoles = map[string]string{}
			}
			a.m.SessionRoles[ts.Name] = ts.Role
		}
	}
	a.spawnState.Update(s)
	// A session gone takes its browser endpoint along (§5.5).
	if c := a.current; c != nil && c.browser != nil {
		c.browser.retain(s)
	}
	a.mu.Lock()
	a.tmuxStale = false
	a.mu.Unlock()
	for _, ts := range s.Sessions {
		delete(a.creating, ts.Name)
	}
	a.applySelfSnapshot(s)
	a.regroup()
	a.closeEndedChildren(vanished)
	a.notifySpawnNoSignal()
	a.syncSpawnExpiry()
	a.AfterFrame()
}

// regroup builds the left column from the last snapshot. UI thread.
func (a *App) regroup() {
	a.migrateProjects()
	a.importStarted()
	a.m.Groups = groupSessionsWithIndex(*a.tmux, a.serverHome, a.m.Groups, a.m.Host.State != view.ConnConnected,
		func(name string) bool { return a.terminals[name] != nil || a.creating[name] }, a.projects, a.sessionDirs, a.matchProjectIndex)
	a.quietChildren()
	a.m.Groups = a.withResumable(a.m.Groups)
	a.m.Groups = a.attachHistory(a.m.Groups, a.history)
	a.m.Groups = a.decorateGroups(a.m.Groups)
	a.projectCandidates()
	// A child that finished in front of the user is no news (DESIGN §9.2).
	a.seeShown()
	a.showStatuses()
	a.markPending()
	a.syncIcon()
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
	a.makeSession(act, input, true)
}

// resume makes a session in act's project resuming its agent's conversation.
// The ID came from the server and is checked again (protocol §6.7).
// UI thread.
func (a *App) resume(act view.Action) {
	coordinator := a.resumeRole(act) == proto.RoleCoordinator
	if !coordinator && act.Session != "" {
		a.forgetResumable(act.Session)
	}
	ag := a.agent(act.Agent)
	if ag == nil || act.Dir == "" || !proto.ValidAgentSessionID(act.ID) {
		a.logf("resume: no such agent, or the conversation's ID is not valid")
		a.notify(view.NoticeError, view.NoticeResumeInvalid)
		return
	}
	if coordinator {
		a.makeCoordinatorSession(act, act.ID)
		return
	}
	input := strings.ReplaceAll(ag.ResumeCommand(), "{id}", act.ID)
	if input == "" || !proto.ValidInputLine(input) {
		a.logf("resume: no usable resume command for %s", act.Agent)
		a.notify(view.NoticeError, view.NoticeResumeCommand)
		return
	}
	if name := a.makeSession(act, input, false); name != "" {
		a.noteResumed(name, act.Agent, act.ID)
	}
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
// once it starts, and shows it once it is made. It returns the name asked for,
// "" when it asked for none. UI thread.
func (a *App) makeSession(act view.Action, input string, userProject bool) string {
	return a.prepareSession(act, userProject, func(c *connection, serve *chanb.Client, project, dir string, persistProject bool) string {
		return a.startTmuxNewSession(c, serve, act, project, dir, input, persistProject)
	})
}

// prepareSession resolves the folder and project shared by both session starts.
func (a *App) prepareSession(act view.Action, userProject bool, start func(*connection, *chanb.Client, string, string, bool) string) string {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil || !a.tmuxAvailable {
		a.logf("new session: channel B or tmux is not available")
		a.notify(view.NoticeError, view.NoticeNewUnavailable)
		return ""
	}
	serve := c.serveClient()
	project, dir := act.Project, act.Dir
	if dir == "" {
		project, dir = a.projectDirOf(a.m.Shown)
	}
	if dir == "" {
		project, dir = "~", "~"
	}
	needWorktreeCheck := false
	if expanded := a.projectPath(dir); expanded != "" {
		dir = expanded
		owner := a.managedWorktreeOwnerProject(dir)
		if owner == "" {
			owner = a.worktreeOwnerProject(dir)
		}
		if owner != "" {
			project = owner
		} else {
			if project == "" || !strings.Contains(dir, "/.phroura/worktrees/") {
				project = proto.SessionFolder(dir, a.serverHome)
			}
			root, known := a.cachedWorktreePath(dir)
			confirmedNonGit := known && root == ""
			if userProject && a.matchProjectIndex(a.projects.List, dir) < 0 && a.repoContainingDir(dir) == nil && !confirmedNonGit {
				if hello, ok := serve.Hello(); ok && hello.Git.Available {
					needWorktreeCheck = true
				}
			}
		}
	}
	if !needWorktreeCheck {
		return start(c, serve, project, dir, userProject)
	}
	a.worker(func() {
		wtCtx, wtCancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		wtRes, wtErr := serve.GitWorktrees(wtCtx, proto.GitWorktreesParams{Repo: dir})
		wtCancel()
		a.o.Platform.Post(func() {
			if !a.live(c) || c.serveClient() != serve || !a.tmuxAvailable {
				return
			}
			persistProject := userProject
			if wtErr == nil {
				a.noteRepoWorktrees(c, dir, cleanWorktrees(wtRes))
				if owner := a.worktreeOwnerProject(dir); owner != "" {
					project = owner
				}
			} else if isNotFound(wtErr) {
				a.noteNonGitDir(c, dir)
			} else {
				// Do not persist an unconfirmed directory as an independent
				// project while git worktree ownership could not be resolved.
				persistProject = false
			}
			start(c, serve, project, dir, persistProject)
		})
	})
	return ""
}

func (a *App) startTmuxNewSession(c *connection, serve *chanb.Client, act view.Action, project, dir, input string, persistProject bool) string {
	name := proto.SessionName(project, a.sessionTaken)
	a.creating[name] = true
	p := proto.TmuxNewSessionParams{Name: name, CWD: dir, Input: input, Options: map[string]string{"status": "off"}}
	p.Cols, p.Rows = a.sessionStartGrid(name)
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
				delete(a.resumed, name)
				if a.live(c) {
					a.notify(view.NoticeError, view.NoticeNewFailed)
				}
				return
			}
			if a.live(c) {
				a.showMadeSession(project, dir, name, act.Agent, persistProject, false)
			}
		})
	})
	return name
}

// sessionStartGrid uses the size the new terminal will have on its first frame.
// A name of "" is a new member whose name will be assigned by serve.
func (a *App) sessionStartGrid(name string) (cols, rows int) {
	if cols, rows, ok := a.m.GridOf(name); ok {
		return cols, rows
	}
	cols, rows = a.m.TermSize.Cols, a.m.TermSize.Rows
	if a.m.Layout != nil && (cols <= 0 || rows <= 0) {
		return 120, 36
	}
	return cols, rows
}

func (a *App) showMadeSession(project, dir, name, agent string, persistProject, attachOnly bool) {
	if persistProject {
		a.editProject(view.Action{Kind: view.DoNewSession, Dir: dir})
	}
	a.placeSession(project, dir, name, agent)
	a.openSessionMode(name, attachOnly)
	a.chatOpenDefault(name)
	a.m.ForUser(name)
}

// sessionCallTimeout bounds tmux.killSession and tmux.renameSession.
const sessionCallTimeout = 10 * time.Second

// tmuxIdentity binds an in-flight RPC to the same server and session instance.
type tmuxIdentity struct{ socket, id, created string }

func (a *App) sessionIdentity(name string) (tmuxIdentity, bool) {
	if a.tmux != nil {
		for _, session := range a.tmux.Sessions {
			if session.Name == name && session.ID != "" {
				return tmuxIdentity{a.tmux.Socket, session.ID, session.Created}, true
			}
		}
	}
	return tmuxIdentity{}, false
}

// replacedSession reports whether the session named name is now another
// instance than the one an RPC was sent for: the snapshot shows the name
// with a different identity. A name the snapshot no longer has, or an RPC
// sent before the session's first snapshot, is not a replacement, so the
// response still applies to it. UI thread.
func (a *App) replacedSession(name string, sent tmuxIdentity, known bool) bool {
	current, ok := a.sessionIdentity(name)
	return known && ok && current != sent
}

// markClosing and closed count the closes on their way, as the reply of one from
// an earlier connection must not take the mark of one the user has made since.
// UI thread.
func (a *App) markClosing(name string) {
	if a.closing == nil {
		a.closing = map[string]int{}
	}
	a.closing[name]++
}

func (a *App) closed(name string) {
	if a.closing[name] > 1 {
		a.closing[name]--
	} else {
		delete(a.closing, name)
	}
}

// closeSession ends the session named name, which the user confirmed
// (DESIGN §9.13), and takes it out of the window once it is gone. UI
// thread.
func (a *App) closeSession(name string) {
	if !a.unsavedAsk(func(tab *fileTab) bool { return tab.owner == name }, func() { a.closeSession(name) }) {
		return
	}
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil || !a.tmuxAvailable {
		a.logf("close session: channel B or tmux is not available")
		a.notify(view.NoticeError, view.NoticeCloseUnavailable)
		return
	}
	identity, known := a.sessionIdentity(name)
	serve := c.serveClient()
	// The snapshot without it may come before the reply: closed on
	// purpose, it is not resumable (DESIGN §9.2).
	a.markClosing(name)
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
			// Either way the snapshot no longer needs telling: a session
			// gone is out of a.tmux after dropSession.
			a.closed(name)
			switch {
			case !a.live(c):
			case !gone:
				a.notify(view.NoticeError, view.NoticeCloseFailed)
			case !a.replacedSession(name, identity, known):
				// A late reply must not take out a new session with the
				// same name; the snapshot may also have dropped it first.
				a.dropSession(name)
			}
		})
	})
}

// dropSession takes the session named name out of the window, as it no
// longer exists: its row, its terminal tab and its right island. UI
// thread.
func (a *App) dropSession(name string) {
	a.invalidatePermissionRoutes()
	a.forgetPermissions(name)
	if a.tmux != nil {
		snapshot := *a.tmux
		snapshot.Sessions = slices.DeleteFunc(slices.Clone(snapshot.Sessions), func(s proto.TmuxSession) bool { return s.Name == name })
		a.tmux = &snapshot
	}
	a.discardTerminal(name)
	delete(a.sessionDirs, name)
	delete(a.m.SessionRoles, name)
	// A session made under the name later is not one the user saw (ADR-0123).
	delete(a.focusSeenAt, name)
	a.chatDrop(name)
	a.m.CloseTab(name)
	a.clearSessionRightTabs(name)
	delete(a.m.Ended, name)
	delete(a.m.NoSlot, name)
	for i := range a.m.Groups {
		a.m.Groups[i].Sessions = slices.DeleteFunc(a.m.Groups[i].Sessions, func(s widget.Session) bool { return s.Name == name })
	}
	// Maintained projects stay even after their last session closes.
	a.rebuildGroups(a.m.Groups)
	a.mu.Lock()
	a.tmuxStale = false
	a.mu.Unlock()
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
	if name == newName || !proto.ValidNewSessionName(newName) || a.sessionTaken(newName) {
		a.logf("rename session: the name is invalid or taken")
		a.notify(view.NoticeError, view.NoticeRenameName)
		return
	}
	identity, known := a.sessionIdentity(name)
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, sessionCallTimeout)
		defer cancel()
		err := serve.RenameSession(ctx, name, newName)
		if err != nil {
			a.logf("rename session failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			switch {
			case !a.live(c):
			case err != nil:
				a.notify(view.NoticeError, view.NoticeRenameFailed)
			case !a.replacedSession(name, identity, known):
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
	if old == name {
		return
	}
	if a.tmux != nil {
		found := false
		for _, s := range a.tmux.Sessions {
			if s.Name == name {
				return
			}
			if s.Name == old {
				found = true
			}
		}
		if !found {
			return
		}
	}
	a.invalidatePermissionRoutes()
	a.reconcilePermissions(map[string]string{old: name})
	a.renameView(old, name)
	if a.tmux != nil {
		snapshot := *a.tmux
		snapshot.Sessions = slices.Clone(snapshot.Sessions)
		for i := range snapshot.Sessions {
			if snapshot.Sessions[i].Name == old {
				snapshot.Sessions[i].Name = name
			}
		}
		a.tmux = &snapshot
	}
	a.mu.Lock()
	a.tmuxStale = false
	a.mu.Unlock()
	a.AfterFrame()
}

func (a *App) renameView(old, name string) {
	if old == name {
		return
	}
	attachOnly := a.restoreOnly[old]
	delete(a.restoreOnly, old)
	delete(a.restoreOnly, name)
	if attachOnly {
		a.restoreOnly[name] = true
	}
	// The destination may be a deleted session's name reused between
	// snapshots. Save the source pane before releasing the old destination.
	right := *a.rightPane(old)
	a.clearSessionRightTabs(name)
	if dir, ok := a.sessionDirs[old]; ok {
		delete(a.sessionDirs, old)
		a.sessionDirs[name] = dir
	}
	if role, ok := a.m.SessionRoles[old]; ok {
		delete(a.m.SessionRoles, old)
		a.m.SessionRoles[name] = role
	}
	a.chatRename(old, name)
	a.focusRename(old, name)
	if st, ok := a.statuses[old]; ok {
		delete(a.statuses, old)
		a.statuses[name] = st
	}
	if lc, ok := a.liveContexts[old]; ok {
		delete(a.liveContexts, old)
		a.liveContexts[name] = lc
	}
	if lm, ok := a.liveModels[old]; ok {
		delete(a.liveModels, old)
		a.liveModels[name] = lm
	}
	if tab := a.terminals[old]; tab != nil {
		delete(a.terminals, old)
		if kept := a.terminals[name]; kept != nil && kept.close != nil {
			go kept.close()
		}
		a.terminals[name] = tab
		// A job in the queue reads this as it runs. A stop on the way is no name:
		// until the second pass it reads the one before, as a moment sooner.
		if !strings.HasPrefix(name, renameStop) {
			tab.session.Store(&name)
		}
		// The tab this takes the place of, if any, said these of itself.
		delete(a.m.Ended, name)
		delete(a.m.NoSlot, name)
	}
	a.m.RenameTab(old, name)
	if a.m.Search.Session == old {
		a.m.Search.Session = name
	}
	if a.rightSession == old {
		a.rightSession = name
	}
	a.renameAuto(old, name)
	delete(a.rights, old)
	a.rights[name] = &right
	if a.rightSession == name {
		a.m.Right = right
	}
	if a.m.Ended[old] {
		delete(a.m.Ended, old)
		a.m.Ended[name] = true
	}
	if a.m.NoSlot[old] {
		delete(a.m.NoSlot, old)
		a.m.NoSlot[name] = true
	}
	for _, p := range a.rightTabs {
		if p.tabState().owner == centerOwner && p.tabState().session == old {
			p.tabState().session = name
		}
		if p.tabState().owner == old {
			p.tabState().owner = name
			switch t := p.(type) {
			case *agentsTab:
				t.model.Session = name
			case *statsTab:
				t.model.Session = name
			}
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
}

// usePlainShell turns the window to a server without tmux (DESIGN
// §9.13): its terminals run the login shell, opened again as such, since
// the tmux they ran is not there. UI thread.
func (a *App) usePlainShell() {
	a.plainShell = true
	a.m.NoTmux = true
	a.m.RestoreTabs(nil, a.m.Mounted, a.m.Shown)
	for _, name := range slices.Clone(a.m.Mounted) {
		if tab := a.terminals[name]; tab != nil {
			delete(a.terminals, name)
			if tab.close != nil {
				go tab.close()
			}
			a.restoreSession(name, false)
		}
	}
	a.AfterFrame()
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

// placeSession remembers a new session's directory and assigns its project
// before the snapshot that tells of it.
func (a *App) placeSession(project, dir, name, agent string) {
	if dir = a.projectPath(dir); dir != "" {
		if a.sessionDirs == nil {
			a.sessionDirs = map[string]string{}
		}
		a.sessionDirs[name] = dir
	}
	if a.hasRow(name) {
		a.refreshProjects()
		return
	}
	s := widget.Session{Name: name, Icon: icons.SquareTerminal, State: widget.SessionShell,
		Offline: a.m.Host.State != view.ConnConnected}
	if agent != "" {
		s.Icon, s.State, s.Status = agentIcon(agent), widget.SessionIdle, agentName(agent)
	}
	a.m.Groups = append(a.m.Groups, view.Group{Other: true, Sessions: []widget.Session{s}})
	a.rebuildGroups(a.m.Groups)
}
