package app

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const (
	// historyWindow is how far back sessions.list looks: a project's
	// history lists the conversations updated since.
	historyWindow = 30 * 24 * time.Hour
	// historyRecent is how recent a conversation gives its directory a
	// group of its own when no session runs there, so a project stays in
	// the left column, its history resumable, after the server restarts.
	historyRecent = 14 * 24 * time.Hour
	historyLimit  = 500
	// historyTimeout bounds sessions.list, which reads the agents' files.
	historyTimeout = 20 * time.Second
)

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
				if user {
					a.notify(view.NoticeError, view.NoticeHistoryFailed)
				}
				return
			}
			a.history = list
			a.m.Groups = attachHistory(a.m.Groups, list, a.serverHome, a.now())
			a.showStatuses()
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
		roots := []string{}
		for _, line := range append(strings.Split(ag.Roots, "\n"), hooks[ag.Kind]...) {
			line = strings.TrimSpace(line)
			if line != "" && proto.ValidSessionRoot(line) && !slices.Contains(roots, line) && len(roots) < proto.MaxSessionRoots {
				roots = append(roots, line)
			}
		}
		p.Agents = append(p.Agents, ag.Kind)
		p.Roots[ag.Kind] = roots
	}
	return p, len(p.Agents) > 0
}

// attachHistory gives each group of groups the conversations held in its
// directory, newest first, and a group of its own to each directory with
// none whose last conversation is newer than historyRecent. The server's
// titles stay as they are: the view shows them as untrusted text.
func attachHistory(groups []view.Group, list []proto.AgentSession, home string, now time.Time) []view.Group {
	byDir := map[string][]view.Conversation{}
	var dirs []string
	for _, s := range list {
		if !proto.SessionAgent(s.Agent) || !strings.HasPrefix(s.CWD, "/") || !proto.ValidAgentSessionID(s.ID) {
			continue
		}
		updated, err := time.Parse(time.RFC3339, s.UpdatedAt)
		if err != nil {
			continue
		}
		dir := path.Clean(s.CWD)
		if byDir[dir] == nil {
			dirs = append(dirs, dir)
		}
		byDir[dir] = append(byDir[dir], view.Conversation{Agent: s.Agent, Mark: view.AgentInfoOf(s.Agent).Icon, ID: s.ID,
			Title: s.Title, Updated: updated})
	}
	out := make([]view.Group, 0, len(groups)+len(dirs))
	have := map[string]bool{}
	for _, g := range groups {
		if len(g.Sessions) == 0 && g.Dir != "" && len(byDir[g.Dir]) == 0 {
			// A group of history alone, whose conversations are gone.
			continue
		}
		g.History = byDir[g.Dir]
		have[g.Dir] = true
		out = append(out, g)
	}
	for _, dir := range dirs {
		h := byDir[dir]
		if have[dir] || !slices.ContainsFunc(h, func(c view.Conversation) bool { return now.Sub(c.Updated) < historyRecent }) {
			continue
		}
		out = append(out, view.Group{Project: projectName(dir, home), Dir: dir, History: h})
	}
	for i := range out {
		slices.SortStableFunc(out[i].History, func(a, b view.Conversation) int { return b.Updated.Compare(a.Updated) })
	}
	slices.SortFunc(out, func(a, b view.Group) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Dir, b.Dir))
	})
	return out
}
