package app

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const (
	// historyWindow is how far back sessions.list looks: a project's
	// history lists the conversations updated since.
	historyWindow = 30 * 24 * time.Hour
	// historyRecent bounds recent folder candidates and first-run migration.
	historyRecent = 14 * 24 * time.Hour
	historyLimit  = 500
	// historyTimeout bounds sessions.list, which reads the agents' files.
	historyTimeout = 20 * time.Second
	// listHoldLimit bounds how long the left column waits for the first
	// list: past it, say while the helper uploads, what is known shows.
	listHoldLimit = 5 * time.Second
)

// holdList keeps the left column back after the window's first connection,
// until the first list (DESIGN §9.13). UI thread.
func (a *App) holdList() {
	a.m.ListHeld = true
	a.listHoldTimer = a.after(listHoldLimit, a.releaseList)
}

// releaseList shows the left column. UI thread.
func (a *App) releaseList() {
	a.m.ListHeld = false
	if a.listHoldTimer != nil {
		a.listHoldTimer()
		a.listHoldTimer = nil
	}
	a.refreshProjects()
}

// loadHistory lists the agents' conversations on c's server (protocol
// §6.7) and shows them in the left column, each in its project's history.
// One list at a time; a failed list leaves the last one shown. UI thread.
func (a *App) loadHistory(c *connection) {
	a.listHistory(c, false)
}

// listHistory reports a failure only for a list started by the user. An
// expansion while another list is busy leaves that request's origin alone.
func (a *App) listHistory(c *connection, user bool) {
	if c == nil || !a.live(c) || a.historyBusy || c.serveClient() == nil {
		return
	}
	p, ok := historyParams(a.m.Settings.Agents, a.hookRoots, a.now())
	if !ok {
		a.releaseList()
		return
	}
	serve := c.serveClient()
	a.historyBusy = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, historyTimeout)
		defer cancel()
		list, err := serve.SessionsList(ctx, p)
		if err != nil {
			a.logf("sessions.list failed (%s)", codeReason(err))
		}
		a.o.Platform.Post(func() {
			a.historyBusy = false
			if !a.live(c) {
				return
			}
			if err != nil {
				a.releaseList()
				if user {
					a.notify(view.NoticeError, view.NoticeHistoryFailed)
				}
				return
			}
			a.history = list
			a.releaseList()
			a.showStatuses()
			a.usageNewRecords()
			a.AfterFrame()
		})
	})
}

// historyParams asks for the conversations of the agents in the settings
// that keep them where sessions.list reads, from their roots as the user
// wrote them, one per line, and the roots hooks told of (ADR-0006); lines
// no root could be are left out. ok is false when there is no such agent:
// params naming none would list them all.
func historyParams(agents []view.Agent, hooks map[string][]string, now time.Time) (p proto.SessionsListParams, ok bool) {
	p = proto.SessionsListParams{Since: now.Add(-historyWindow).UTC().Format(time.RFC3339),
		Limit: historyLimit, Roots: map[string][]string{}}
	for _, ag := range agents {
		if !proto.SessionAgent(ag.Kind) || slices.Contains(p.Agents, ag.Kind) {
			continue
		}
		roots := sessionRoots(ag.Roots, hooks[ag.Kind])
		p.Agents = append(p.Agents, ag.Kind)
		p.Roots[ag.Kind] = roots
	}
	return p, len(p.Agents) > 0
}

// sessionRoots normalizes settings roots with optional roots learned from hooks.
func sessionRoots(setting string, extra []string) []string {
	roots := []string{}
	for _, line := range append(strings.Split(setting, "\n"), extra...) {
		line = strings.TrimSpace(line)
		if line != "" && proto.ValidSessionRoot(line) && !slices.Contains(roots, line) && len(roots) < proto.MaxSessionRoots {
			roots = append(roots, line)
		}
	}
	return roots
}

// attachHistory only attaches conversations to user-maintained projects. A
// directory with history alone is offered as a candidate, never made a group.
func attachHistory(groups []view.Group, list []proto.AgentSession) []view.Group {
	return attachHistoryWithIndex(groups, list, projectIndex)
}

func (a *App) attachHistory(groups []view.Group, list []proto.AgentSession) []view.Group {
	return attachHistoryWithIndex(groups, list, a.matchProjectIndex)
}

func attachHistoryWithIndex(groups []view.Group, list []proto.AgentSession, indexOf func([]localstate.Project, string) int) []view.Group {
	if indexOf == nil {
		indexOf = projectIndex
	}
	projects := make([]localstate.Project, len(groups))
	out := slices.Clone(groups)
	for i, g := range out {
		projects[i].Dir = g.Dir
		out[i].History = nil
	}
	for _, s := range list {
		if !proto.SessionAgent(s.Agent) || !path.IsAbs(s.CWD) || !proto.ValidAgentSessionID(s.ID) {
			continue
		}
		updated, err := time.Parse(time.RFC3339, s.UpdatedAt)
		if err != nil {
			continue
		}
		cwd := path.Clean(s.CWD)
		i := indexOf(projects, cwd)
		if i < 0 || out[i].Other {
			continue
		}
		out[i].History = append(out[i].History, view.Conversation{Agent: s.Agent, Mark: view.AgentInfoOf(s.Agent).Icon, ID: s.ID, Role: coordinatorRole(s.Role), Title: s.Title, CWD: cwd, Updated: updated})
	}
	for i := range out {
		slices.SortStableFunc(out[i].History, func(a, b view.Conversation) int { return b.Updated.Compare(a.Updated) })
	}
	return out
}
