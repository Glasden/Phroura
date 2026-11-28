package app

import (
	"cmp"
	"path"
	"slices"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// resumableSession is a session gone from tmux whose agent conversation
// is remembered (DESIGN §9.2): its row stays in its project, dimmed, to
// resume the conversation in a new session. Remembered for the App's
// connection to its host, like the statuses it comes from.
type resumableSession struct {
	project, dir string
	conversation view.Conversation
	title        string // the row's title as the session went, "" for its name
}

// noteVanished remembers as resumable the sessions of the last snapshot
// that next lacks, by name, whose agent's conversation a status named,
// unless the user closed them (DESIGN §9.2): a session closed on purpose
// leaves its conversation to the history. A parent agent's child leaves none:
// its conversation is the parent's to continue. changes maps the sessions of
// the last snapshot that next renamed or lacks, as applyTmux finds them.
// A session of next takes its name back from a resumable row. UI thread.
func (a *App) noteVanished(next proto.TmuxSnapshot, changes map[string]string) {
	present := func(name string) bool {
		return slices.ContainsFunc(next.Sessions, func(s proto.TmuxSession) bool { return s.Name == name })
	}
	for name := range a.resumable {
		if present(name) {
			delete(a.resumable, name)
		}
	}
	for _, old := range a.vanished(next, changes) {
		name := old.Name
		// Nothing reports on a session gone from tmux, so its last state would stand for
		// good on the row its tab keeps.
		st, ok := a.statuses[name]
		delete(a.statuses, name)
		delete(a.liveModels, name)
		delete(a.liveContexts, name)
		if a.closing[name] > 0 {
			delete(a.closing, name)
			continue
		}
		if !ok || st.id == "" || !proto.ValidAgentSessionID(st.id) || old.Spawn != nil {
			continue
		}
		ag := a.agent(st.kind)
		if ag == nil || ag.ResumeCommand() == "" {
			continue
		}
		dir := path.Clean(cmp.Or(old.Path, "/"))
		cwd := cmp.Or(cleanServerPath(st.cwd), cleanServerPath(a.sessionWorkDir(name)), dir)
		r := resumableSession{project: proto.SessionFolder(dir, a.serverHome), dir: dir, title: a.conversationTitle(st)}
		a.editSession(name, func(row *widget.Session) {
			if row.Title != "" {
				r.title = row.Title
			}
		})
		r.conversation = view.Conversation{Agent: st.kind, Mark: view.AgentInfoOf(st.kind).Icon, ID: st.id,
			Role: resumableCoordinatorRole(old, st.kind, st.id), Title: r.title, CWD: cwd}
		if a.resumable == nil {
			a.resumable = map[string]resumableSession{}
		}
		a.resumable[name] = r
	}
}

// vanished is the sessions of the last snapshot that next lacks, by name: not renamed
// (changes, as applyTmux finds them), and with no new session under the name.
func (a *App) vanished(next proto.TmuxSnapshot, changes map[string]string) []proto.TmuxSession {
	if a.tmux == nil {
		return nil
	}
	var gone []proto.TmuxSession
	for _, old := range a.tmux.Sessions {
		destination, ok := changes[old.Name]
		if !ok || destination != "" || slices.ContainsFunc(next.Sessions, func(s proto.TmuxSession) bool { return s.Name == old.Name }) {
			continue
		}
		gone = append(gone, old)
	}
	return gone
}

// withResumable puts the resumable sessions into groups: a row of its
// own in its project's group, made when it has none, dimmed and with
// Resume (widget.SessionResumable), and the conversation in the group's
// Resumes. A row no longer remembered goes; maintained projects remain.
// UI thread.
func (a *App) withResumable(groups []view.Group) []view.Group {
	out := make([]view.Group, 0, len(groups)+len(a.resumable))
	for _, g := range groups {
		g.Resumes = nil
		g.Sessions = slices.DeleteFunc(slices.Clone(g.Sessions), func(s widget.Session) bool {
			_, ok := a.resumable[s.Name]
			return s.State == widget.SessionResumable && !ok
		})
		out = append(out, g)
	}
	names := make([]string, 0, len(a.resumable))
	for name := range a.resumable {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		r := a.resumable[name]
		conversation := r.conversation
		if role, listed := a.historyRole(conversation.Agent, conversation.ID); listed {
			conversation.Role = role
		}
		row := widget.Session{Name: name, Title: r.title, Icon: r.conversation.Mark, State: widget.SessionResumable}
		// A row kept for the session's tab (groupSessions' keep) turns
		// resumable in place, in the group it sits in.
		gi, si := -1, -1
		for i := range out {
			if j := slices.IndexFunc(out[i].Sessions, func(s widget.Session) bool { return s.Name == name }); j >= 0 {
				gi, si = i, j
			}
		}
		if gi >= 0 {
			out[gi].Sessions[si] = row
		} else {
			gi = slices.IndexFunc(out, func(g view.Group) bool { return g.Dir == r.dir })
			if gi < 0 {
				if pi := a.matchProjectIndex(a.projects.List, r.dir); pi >= 0 {
					pdir := a.projects.List[pi].Dir
					gi = slices.IndexFunc(out, func(g view.Group) bool { return g.Dir == pdir })
				}
			}
			if gi < 0 {
				out = append(out, view.Group{Project: r.project, Dir: r.dir})
				gi = len(out) - 1
			}
			out[gi].Sessions = append(out[gi].Sessions, row)
			slices.SortFunc(out[gi].Sessions, compareSessionRows)
		}
		g := &out[gi]
		if g.Resumes == nil {
			g.Resumes = map[string]view.Conversation{}
		}
		g.Resumes[name] = conversation
	}
	return a.reorderProjects(out)
}

// forgetResumable takes name's resumable row out of the left column: the
// user resumed its conversation or removed the row (DESIGN §9.2). UI
// thread.
func (a *App) forgetResumable(name string) {
	if _, ok := a.resumable[name]; !ok {
		return
	}
	delete(a.resumable, name)
	a.rebuildGroups(a.m.Groups)
	a.AfterFrame()
}
