package app

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// groupSessions builds the left column from a tmux snapshot (DESIGN §9.2,
// ADR-0032): sessions belong to the deepest containing project. home names
// the server's home directory, "~" as a project. What the snapshot does not say is carried over from prev, the
// groups shown so far: a row's title and what happened in it unseen. A
// session the snapshot lacks stays where keep says so (a session with a
// tab, whose terminal tells what became of it).
func groupSessions(snap proto.TmuxSnapshot, home string, prev []view.Group, offline bool, keep func(name string) bool, projects localstate.Projects, dirs map[string]string) []view.Group {
	before := map[string]widget.Session{}
	for _, g := range prev {
		for _, s := range g.Sessions {
			before[s.Name] = s
		}
	}
	// Keep a temporary directory per row; projectGroups does the final grouping.
	var groups []view.Group
	add := func(dir string, row widget.Session) {
		groups = append(groups, view.Group{Dir: dir, Sessions: []widget.Session{row}})
	}
	byID := map[string]proto.TmuxSession{}
	// Delegations whose result nobody picked up, by their parent (ADR-0027).
	unclaimed := map[string]int{}
	for _, ts := range snap.Sessions {
		if ts.ID != "" {
			byID[ts.ID] = ts
		}
		if ts.Spawn != nil && ts.Spawn.Round > 0 && ts.Spawn.Unread && ts.Spawn.Parent != ts.ID {
			unclaimed[ts.Spawn.Parent]++
		}
	}
	seen := map[string]bool{}
	for _, ts := range snap.Sessions {
		if seen[ts.Name] {
			continue
		}
		seen[ts.Name] = true
		s := sessionRow(ts)
		if ts.ID != "" {
			s.Unclaimed = unclaimed[ts.ID]
		}
		if old, ok := before[ts.Name]; ok {
			s.Title, s.Unread = old.Title, old.Unread
			if ts.Spawn == nil || old.Child != "" && old.State == s.State {
				s.Updated = old.Updated
			} else {
				s.Updated = s.Updated || old.Updated
			}
		}
		s.Offline = offline
		dir := cleanServerPath(ts.Path)
		if ts.Spawn != nil {
			if parent, ok := byID[ts.Spawn.Parent]; ok && parent.ID != ts.ID {
				s.Parent = parent.Name
				dir = cleanServerPath(parent.Path)
			}
		}
		add(dir, s)
	}
	for name, s := range before {
		if !seen[name] && keep != nil && keep(name) {
			s.Offline = offline
			// Only a snapshot could end what the row last said of its session, and none
			// will mention it again: what stays is its tab's, not work going on.
			if s.State == widget.SessionRunning || s.State == widget.SessionWaiting {
				s.State, s.Note, s.Status = widget.SessionIdle, widget.SessionNoteNone, ""
			}
			dir := dirs[name]
			if s.Parent != "" {
				dir = dirs[s.Parent]
			}
			add(dir, s)
		}
	}
	out := projectGroups(groups, projects, home, func(_ widget.Session, g view.Group) string { return g.Dir })
	fillOtherFolders(out, home, func(name string) string {
		for _, ts := range snap.Sessions {
			if ts.Name == name {
				return cleanServerPath(ts.Path)
			}
		}
		return dirs[name]
	})
	return out
}

// sessionRow is what a session's row shows of it, as tmux tells it: the
// agent in it, if any, found in its active pane first.
func sessionRow(ts proto.TmuxSession) widget.Session {
	s := widget.Session{
		Name: ts.Name, Icon: icons.SquareTerminal, State: widget.SessionShell,
		External: !strings.HasPrefix(ts.Name, proto.SessionPrefix), Clients: ts.Attached,
	}
	pane, agent := sessionPanes(ts)
	if pane != nil {
		s.Status = pane.Command
	}
	if agent != nil {
		// Until hooks report its state (protocol §5.5 session.status), an
		// agent shows as idle.
		s.Icon, s.State, s.Status = agentIcon(agent.Kind), widget.SessionIdle, agentName(agent.Kind)
	}
	if ts.Spawn != nil {
		s.Child, s.Preset, s.Created = ts.Spawn.Name, ts.Spawn.Preset, ts.Created
		switch ts.Spawn.State {
		case proto.SpawnStateStarting, proto.SpawnStateRunning:
			s.State = widget.SessionRunning
		case proto.SpawnStateWaiting:
			// A status while waiting is the agent's own words, and a child sends none.
			s.State, s.Status = widget.SessionWaiting, ""
		// idle is a tui child's turn over with its process still there, news as
		// an exec child's exit is. groupSessions keeps this to the change itself.
		case proto.SpawnStateExited, proto.SpawnStateIdle:
			s.State, s.Updated = widget.SessionIdle, true
		case proto.SpawnStateFailed:
			s.State = widget.SessionError
		default:
			s.State = widget.SessionIdle
		}
		switch ts.Spawn.Reason {
		case proto.SpawnReasonChildError:
			s.State, s.Note = widget.SessionError, widget.SessionNoteChildError
		case proto.SpawnReasonTurnFailed:
			s.State, s.Note = widget.SessionError, widget.SessionNoteTurnFailed
		case proto.SpawnReasonLaunchFailed:
			s.Note = widget.SessionNoteLaunchFailed
		case proto.SpawnReasonNoSignal:
			s.State, s.Note = widget.SessionWaiting, widget.SessionNoteNoSignal
		}
		if ts.Spawn.Round > 0 {
			s.Round, s.Verdict = ts.Spawn.Round, sessionVerdicts[ts.Spawn.Verdict]
		}
	}
	return s
}

// sessionVerdicts are protocol §7.8's verdicts as rows say them; one this build
// does not know shows none.
var sessionVerdicts = map[string]widget.SessionVerdict{
	proto.VerdictWorking:     widget.SessionVerdictWorking,
	proto.VerdictNeedsUser:   widget.SessionVerdictNeedsUser,
	proto.VerdictDone:        widget.SessionVerdictDone,
	proto.VerdictClaimed:     widget.SessionVerdictClaimed,
	proto.VerdictUnmet:       widget.SessionVerdictUnmet,
	proto.VerdictPartial:     widget.SessionVerdictPartial,
	proto.VerdictQuestion:    widget.SessionVerdictQuestion,
	proto.VerdictFailed:      widget.SessionVerdictFailed,
	proto.VerdictNoReport:    widget.SessionVerdictNoReport,
	proto.VerdictNoReply:     widget.SessionVerdictNoReply,
	proto.VerdictInterrupted: widget.SessionVerdictInterrupted,
	proto.VerdictCrashed:     widget.SessionVerdictCrashed,
	proto.VerdictClosed:      widget.SessionVerdictClosed,
}

// sessionPanes returns the active pane of the active window, and the
// agent of the session: the active pane's, or else the first found going
// through the windows and their panes in order.
func sessionPanes(ts proto.TmuxSession) (active *proto.TmuxPane, agent *proto.PaneAgent) {
	for i := range ts.Windows {
		w := &ts.Windows[i]
		for j := range w.Panes {
			p := &w.Panes[j]
			if w.Active && p.Active {
				active = p
			}
			if agent == nil && p.Agent != nil {
				agent = p.Agent
			}
		}
	}
	if active != nil && active.Agent != nil {
		agent = active.Agent
	}
	if agent != nil {
		shown := *agent
		shown.Kind = proto.ShownAgentKind(shown.Kind)
		agent = &shown
	}
	return active, agent
}

// agentIcon is the mark of an agent of kind (DESIGN §7.1).
func agentIcon(kind string) icons.Name {
	return view.AgentInfoOf(kind).Icon
}

// agentName is the name of an agent of kind, as the settings call it.
func agentName(kind string) string {
	return view.AgentInfoOf(kind).Name
}

// projectName is the name of the project at dir: its last element, "~"
// for the home directory.
func projectName(dir, home string) string {
	if home != "" && dir == path.Clean(home) {
		return "~"
	}
	return path.Base(dir)
}

// sessionRoutes resolve a channel A call's origin to its session
// (protocol §5.2, §5.6 rule 1): its tmux pane through the snapshot, else
// its tab. They are made on the UI thread and read on channel A's.
type sessionRoutes struct {
	verified map[string]bool
	socket   string                       // the tmux server's socket, "" when unknown
	panes    map[string]string            // pane ID → session name
	infos    map[string]proto.SessionInfo // session name → what hello says of it
	// ids is each verified session's identity (§5.3): its tmux ID and
	// creation time, which a rename keeps.
	ids map[string]sessionIdentity
}

// sessionIdentity is a tmux session's identity on its server (§5.3).
type sessionIdentity struct{ ID, Created string }

// newRoutes makes the routes of snap, tabs giving the tab of each mounted
// session and visible the members shown across all stacks.
func newRoutes(snap proto.TmuxSnapshot, tabs map[string]string, visible ...string) *sessionRoutes {
	r := &sessionRoutes{socket: snap.Socket, panes: map[string]string{}, infos: map[string]proto.SessionInfo{}, verified: map[string]bool{}, ids: map[string]sessionIdentity{}}
	info := func(name string) proto.SessionInfo {
		i := proto.SessionInfo{Name: name}
		if id, ok := tabs[name]; ok {
			i.Tab, i.Visible = &id, slices.Contains(visible, name)
		}
		return i
	}
	for _, s := range snap.Sessions {
		r.verified[s.Name] = s.ID != ""
		r.infos[s.Name] = info(s.Name)
		if s.ID != "" && s.Created != "" {
			r.ids[s.Name] = sessionIdentity{s.ID, s.Created}
		}
		for _, w := range s.Windows {
			for _, p := range w.Panes {
				r.panes[p.ID] = s.Name
			}
		}
	}
	for name := range tabs {
		if _, ok := r.infos[name]; !ok {
			r.infos[name] = info(name)
		}
	}
	return r
}

// samePermissionRoutes ignores visible selection and other display metadata.
// Tab identity changes must invalidate resolutions already returned to channel A.
func (r *sessionRoutes) samePermissionRoutes(other *sessionRoutes) bool {
	if r == nil || other == nil {
		return r == other
	}
	if r.socket != other.socket || !maps.Equal(r.panes, other.panes) || !maps.Equal(r.verified, other.verified) || !maps.Equal(r.ids, other.ids) {
		return false
	}
	for name, verified := range r.verified {
		if !verified {
			continue
		}
		before, after := r.infos[name].Tab, other.infos[name].Tab
		if (before == nil) != (after == nil) || before != nil && *before != *after {
			return false
		}
	}
	return true
}

// resolvePermission requires a complete tmux origin on the exact snapshot socket.
// The more permissive resolve below remains for display routing only.
func (r *sessionRoutes) resolvePermission(o proto.Origin) *proto.SessionInfo {
	if o.Tmux != nil && (o.Tmux.Socket == "" || o.Tmux.Pane == "" || o.Tmux.Socket != r.socket) {
		return nil
	}
	owner := r.resolve(o)
	if owner == nil || !r.verified[owner.Name] {
		return nil
	}
	return owner
}

// resolve returns a copy of the session o comes from, nil for none.
func (r *sessionRoutes) resolve(o proto.Origin) *proto.SessionInfo {
	var found proto.SessionInfo
	var ok bool
	switch {
	case o.Tmux != nil:
		// Pane IDs are only unique within one tmux server: an agent in
		// another server's %3 is not in this one's.
		if r.socket != "" && o.Tmux.Socket != "" && o.Tmux.Socket != r.socket {
			return nil
		}
		var name string
		if name, ok = r.panes[o.Tmux.Pane]; ok {
			found = r.infos[name]
		}
	case o.Tab != nil:
		for _, i := range r.infos {
			if i.Tab != nil && *i.Tab == *o.Tab {
				found, ok = i, true
				break
			}
		}
	}
	if !ok {
		return nil
	}
	if found.Tab != nil {
		id := *found.Tab
		found.Tab = &id
	}
	return &found
}

// compareNames orders session names with their trailing numbers as numbers:
// ph-web-2 before ph-web-10. A total order whatever the names are, which a sort
// needs: only the same prefix gets to compare numbers, and only the same name
// compares equal, so ph-web-1 and ph-web-01 have their place too.
func compareNames(a, b string) int {
	sa, na := splitNumber(a)
	sb, nb := splitNumber(b)
	return cmp.Or(cmp.Compare(sa, sb), cmp.Compare(na, nb), cmp.Compare(a, b))
}

// splitNumber splits s into what precedes its trailing decimal number and the
// number, -1 for none.
func splitNumber(s string) (string, int) {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	if i == len(s) || len(s)-i > 9 {
		return s, -1
	}
	n, _ := strconv.Atoi(s[i:])
	return s[:i], n
}

// compareSessionRows keeps children immediately after their living parent,
// including when resumable rows are merged into an existing group.
func compareSessionRows(a, b widget.Session) int {
	rootA, rootB := cmp.Or(a.Parent, a.Name), cmp.Or(b.Parent, b.Name)
	if rootA != rootB {
		return compareNames(rootA, rootB)
	}
	if a.Parent == "" && b.Parent != "" {
		return -1
	}
	if a.Parent != "" && b.Parent == "" {
		return 1
	}
	// In the order they started. Those of one second, a batch, by what the row shows.
	return cmp.Or(cmp.Compare(a.Created, b.Created), compareNames(cmp.Or(a.Child, a.Name), cmp.Or(b.Child, b.Name)), compareNames(a.Name, b.Name))
}
