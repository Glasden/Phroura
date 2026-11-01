package app

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"glaterm/internal/proto"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

// groupSessions builds the left column from a tmux snapshot (DESIGN §9.2,
// §9.13): the sessions by project, a project being the directory a
// session started in. home names the server's home directory, "~" as a
// project. What the snapshot does not say is carried over from prev, the
// groups shown so far: a row's title and what happened in it unseen. A
// session the snapshot lacks stays where keep says so (a session with a
// tab, whose terminal tells what became of it).
func groupSessions(snap proto.TmuxSnapshot, home string, prev []view.Group, offline bool, keep func(name string) bool) []view.Group {
	before := map[string]widget.Session{}
	groupOf := map[string]view.Group{}
	for _, g := range prev {
		for _, s := range g.Sessions {
			before[s.Name] = s
			groupOf[s.Name] = view.Group{Project: g.Project, Dir: g.Dir}
		}
	}
	// Groups are keyed by their directory; one not known yet (a session
	// added before any snapshot) by its name.
	byKey := map[string]*view.Group{}
	var groups []*view.Group
	add := func(at view.Group, s widget.Session) {
		key := "dir:" + at.Dir
		if at.Dir == "" {
			key = "project:" + at.Project
		}
		g := byKey[key]
		if g == nil {
			g = &at
			byKey[key] = g
			groups = append(groups, g)
		}
		g.Sessions = append(g.Sessions, s)
	}
	seen := map[string]bool{}
	for _, ts := range snap.Sessions {
		if seen[ts.Name] {
			continue
		}
		seen[ts.Name] = true
		s := sessionRow(ts)
		if old, ok := before[ts.Name]; ok {
			s.Title, s.Updated, s.Unread = old.Title, old.Updated, old.Unread
		}
		s.Offline = offline
		dir := path.Clean(cmp.Or(ts.Path, "/"))
		add(view.Group{Project: projectName(dir, home), Dir: dir}, s)
	}
	for name, s := range before {
		if !seen[name] && keep != nil && keep(name) {
			s.Offline = offline
			add(groupOf[name], s)
		}
	}
	slices.SortFunc(groups, func(a, b *view.Group) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Dir, b.Dir))
	})
	out := make([]view.Group, len(groups))
	for i, g := range groups {
		slices.SortFunc(g.Sessions, func(a, b widget.Session) int { return compareNames(a.Name, b.Name) })
		out[i] = *g
	}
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
	return s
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
	return active, agent
}

// agentIcon is the mark of an agent of kind (DESIGN §7.1).
func agentIcon(kind string) icons.Name {
	switch kind {
	case proto.AgentClaude:
		return icons.Claude
	case proto.AgentCodex:
		return icons.OpenAI
	}
	return icons.Bot
}

// agentName is the name of an agent of kind, as the settings call it.
func agentName(kind string) string {
	for _, a := range view.DefaultAgents() {
		if a.Kind == kind {
			return a.Name
		}
	}
	if kind == proto.AgentGemini {
		return "Gemini CLI"
	}
	return "Agent"
}

// projectName is the name of the project at dir: its last element, "~"
// for the home directory.
func projectName(dir, home string) string {
	if home != "" && dir == path.Clean(home) {
		return "~"
	}
	return path.Base(dir)
}

// newSessionName returns gt-<project>-<n> (ADR-0002, protocol §6.5) for a
// session in project, n the smallest from 1 that taken does not report.
// The project's characters that may not stand in a session's name become
// "_", and it is cut so that the name fits.
func newSessionName(project string, taken func(name string) bool) string {
	var b strings.Builder
	for _, r := range project {
		if r == '.' || r == ':' || r == '~' || r == '/' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			r = '_'
		}
		b.WriteRune(r)
	}
	p := strings.Trim(b.String(), "_")
	if p == "" {
		p = "home"
	}
	for n := 1; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		room := proto.MaxSessionNameLen - len([]rune(proto.SessionPrefix)) - len(suffix)
		if r := []rune(p); len(r) > room {
			p = string(r[:room])
		}
		if name := proto.SessionPrefix + p + suffix; !taken(name) {
			return name
		}
	}
}

// sessionRoutes resolve a channel A call's origin to its session
// (protocol §5.2, §5.6 rule 1): its tmux pane through the snapshot, else
// its tab. They are made on the UI thread and read on channel A's.
type sessionRoutes struct {
	socket string                       // the tmux server's socket, "" when unknown
	panes  map[string]string            // pane ID → session name
	infos  map[string]proto.SessionInfo // session name → what hello says of it
}

// newRoutes makes the routes of snap, tabs giving the tab of each mounted
// session and shown the session shown.
func newRoutes(snap proto.TmuxSnapshot, tabs map[string]string, shown string) *sessionRoutes {
	r := &sessionRoutes{socket: snap.Socket, panes: map[string]string{}, infos: map[string]proto.SessionInfo{}}
	info := func(name string) proto.SessionInfo {
		i := proto.SessionInfo{Name: name}
		if id, ok := tabs[name]; ok {
			i.Tab, i.Visible = &id, name == shown
		}
		return i
	}
	for _, s := range snap.Sessions {
		r.infos[s.Name] = info(s.Name)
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

// compareNames orders session names with their trailing numbers as
// numbers: gt-web-2 before gt-web-10.
func compareNames(a, b string) int {
	sa, na, oka := splitNumber(a)
	sb, nb, okb := splitNumber(b)
	if oka && okb && sa == sb {
		return cmp.Compare(na, nb)
	}
	return cmp.Compare(a, b)
}

// splitNumber splits s into what precedes its trailing decimal number and
// the number.
func splitNumber(s string) (string, int, bool) {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	if i == len(s) || len(s)-i > 9 {
		return s, 0, false
	}
	n, _ := strconv.Atoi(s[i:])
	return s[:i], n, true
}
