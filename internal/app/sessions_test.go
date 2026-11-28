package app

import (
	"fmt"
	"strings"
	"testing"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func pane(id, command string, agent string, active bool) proto.TmuxPane {
	p := proto.TmuxPane{ID: id, PID: 100, CWD: "/home/u", Command: command, Active: active}
	if agent != "" {
		p.Agent = &proto.PaneAgent{Kind: agent, PID: 200}
	}
	return p
}

func tmuxSession(name, dir string, attached int, windows ...proto.TmuxWindow) proto.TmuxSession {
	return proto.TmuxSession{Name: name, ID: "$" + name, Path: dir, Attached: attached, Windows: windows}
}

func window(active bool, panes ...proto.TmuxPane) proto.TmuxWindow {
	return proto.TmuxWindow{ID: "@1", Name: "w", Active: active, Panes: panes}
}

// TestGroupSessions checks the left column a snapshot makes (DESIGN §9.2,
// §9.13): groups by start directory, sorted, sessions in numeric order,
// each row's mark and state from the agent in its panes.
func TestGroupSessions(t *testing.T) {
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-10", "/home/u/web", 0, window(true, pane("%1", "zsh", "", true))),
		tmuxSession("ph-web-2", "/home/u/web/", 1, window(true, pane("%2", "node", proto.AgentClaude, true))),
		tmuxSession("ph-api-1", "/home/u/api", 2,
			window(false, pane("%3", "codex", proto.AgentCodex, true)),
			window(true, pane("%4", "vim", "", true))),
		tmuxSession("scratch", "/home/u", 0, window(true, pane("%5", "bash", "", false), pane("%6", "htop", proto.AgentGemini, true))),
	}}
	got := groupSessions(snap, "/home/u", nil, false, nil, localstate.Projects{List: []localstate.Project{{Dir: "/home/u"}, {Dir: "/home/u/api"}, {Dir: "/home/u/web"}}}, nil)
	var shape []string
	for _, g := range got {
		names := []string{}
		for _, s := range g.Sessions {
			names = append(names, s.Name)
		}
		shape = append(shape, g.Project+"@"+g.Dir+":"+strings.Join(names, ","))
	}
	want := "api@/home/u/api:ph-api-1 | web@/home/u/web:ph-web-2,ph-web-10 | ~@/home/u:scratch"
	if s := strings.Join(shape, " | "); s != want {
		t.Fatalf("groups %s\nwant %s", s, want)
	}
	rows := map[string]widget.Session{}
	for _, g := range got {
		for _, s := range g.Sessions {
			rows[s.Name] = s
		}
	}
	for name, w := range map[string]widget.Session{
		"ph-web-10": {Icon: icons.SquareTerminal, State: widget.SessionShell, Status: "zsh"},
		"ph-web-2":  {Icon: icons.Claude, State: widget.SessionIdle, Status: "Claude Code", Clients: 1},
		// The active window has no agent; another window's counts.
		"ph-api-1": {Icon: icons.OpenAI, State: widget.SessionIdle, Status: "Codex", Clients: 2},
		"scratch":  {Icon: icons.Bot, State: widget.SessionIdle, Status: "Gemini CLI", External: true},
	} {
		r := rows[name]
		w.Name = name
		if r != w {
			t.Errorf("%s: %+v, want %+v", name, r, w)
		}
	}
}

func TestSessionPanesNormalizeAgentKind(t *testing.T) {
	for _, kind := range []string{proto.AgentClaude, proto.AgentCodex, proto.AgentGemini, "unregistered"} {
		snapshot := tmuxSession("ph-app-1", "/srv/app", 0, window(true, pane("%1", "agent", kind, true)))
		_, agent := sessionPanes(snapshot)
		if agent == nil || agent.Kind != proto.ShownAgentKind(kind) || agent.PID != 200 {
			t.Fatalf("normalized agent = %+v", agent)
		}
		if snapshot.Windows[0].Panes[0].Agent.Kind != kind {
			t.Fatal("display normalization changed the original snapshot")
		}
		if kind == "unregistered" {
			if row := sessionRow(snapshot); row.Icon != icons.Bot || row.Status != "Agent" || row.State != widget.SessionIdle {
				t.Fatalf("unknown kind row = %+v", row)
			}
		}
	}
}

func TestGroupSessionsAddsClosedDelegations(t *testing.T) {
	parent := tmuxSession("ph-parent", "/home/u/work", 0)
	parent.Unclaimed = 2
	child := tmuxSession("ph-child", "/home/u/work", 0)
	child.Spawn = &proto.TmuxSpawn{Parent: parent.ID, Round: 1, Unread: true}
	groups := groupSessions(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{parent, child}}, "/home/u", nil, false, nil, localstate.Projects{}, nil)
	for _, g := range groups {
		for _, row := range g.Sessions {
			if row.Name == parent.Name {
				if row.Unclaimed != 3 {
					t.Fatalf("parent unclaimed = %d, want 3", row.Unclaimed)
				}
				return
			}
		}
	}
	t.Fatal("parent session missing")
}

// What the snapshot does not tell is kept from the rows shown so far, and
// a session it lacks stays only where keep says so.
func TestGroupSessionsCarryOver(t *testing.T) {
	prev := []view.Group{
		{Project: "web", Dir: "/home/u/web", Sessions: []widget.Session{
			{Name: "ph-web-1", Title: "Fix the login redirect", Updated: true, Unread: 2},
			{Name: "ph-web-2"},
		}},
		{Project: "atlas", Sessions: []widget.Session{{Name: "ph-atlas-1", Unclaimed: 1}}},
	}
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/home/u/web", 1, window(true, pane("%1", "claude", proto.AgentClaude, true))),
	}}
	kept := map[string]bool{"ph-atlas-1": true}
	got := groupSessions(snap, "/home/u", prev, true, func(n string) bool { return kept[n] }, localstate.Projects{List: []localstate.Project{{Dir: "/home/u/web"}}}, nil)
	if len(got) != 2 || got[0].Project != "web" || !got[1].Other || got[1].Dir != "" {
		t.Fatalf("groups %+v", got)
	}
	if len(got[0].Sessions) != 1 {
		t.Fatalf("ph-web-2, gone and without a tab, still shows: %+v", got[0].Sessions)
	}
	s := got[0].Sessions[0]
	if s.Title != "Fix the login redirect" || !s.Updated || s.Unread != 2 || !s.Offline || s.Icon != icons.Claude {
		t.Errorf("carried over %+v", s)
	}
	if !got[1].Sessions[0].Offline {
		t.Error("a kept session is not offline with the others")
	}
	if got := got[1].Sessions[0].Unclaimed; got != 0 {
		t.Errorf("closed parent kept %d unclaimed results", got)
	}
	// A delegation's child kept for its tab is no longer the round's session (ADR-0077).
	prev[1].Sessions[0].Spawn = "sp_3f9a1c0d2b4e6f70"
	got = groupSessions(snap, "/home/u", prev, true, func(n string) bool { return kept[n] }, localstate.Projects{List: []localstate.Project{{Dir: "/home/u/web"}}}, nil)
	if got[1].Sessions[0].Spawn != "" {
		t.Error("a kept row still stands for its round's session")
	}
}

// TestRoutes checks how a channel A call finds its session (protocol §5.6
// rule 1): by its pane through the snapshot, a mounted session's tab and
// visibility with it; by its tab without tmux; none for a pane the
// snapshot lacks.
func TestRoutes(t *testing.T) {
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/w", 1, window(true, pane("%1", "zsh", "", false), pane("%2", "claude", proto.AgentClaude, true))),
		tmuxSession("ph-web-2", "/w", 0, window(true, pane("%3", "zsh", "", true))),
		tmuxSession("ph-api-1", "/a", 1, window(true, pane("%4", "zsh", "", true))),
	}}
	r := newRoutes(snap, map[string]string{"ph-web-1": "t_1", "ph-api-1": "t_2", "plain": "t_3"}, "ph-api-1")
	pane := func(id string) proto.Origin { return proto.Origin{Tmux: &proto.TmuxOrigin{Pane: id}} }
	tab := func(id string) proto.Origin { return proto.Origin{Tab: &id} }
	str := func(i *proto.SessionInfo) string {
		if i == nil {
			return "nil"
		}
		t := "-"
		if i.Tab != nil {
			t = *i.Tab
		}
		return fmt.Sprintf("%s/%s/%v", i.Name, t, i.Visible)
	}
	for _, tc := range []struct {
		o    proto.Origin
		want string
	}{
		{pane("%2"), "ph-web-1/t_1/false"},
		{pane("%3"), "ph-web-2/-/false"},
		{pane("%4"), "ph-api-1/t_2/true"},
		{pane("%9"), "nil"},
		{tab("t_3"), "plain/t_3/false"},
		{tab("t_9"), "nil"},
		{proto.Origin{}, "nil"},
	} {
		if got := str(r.resolve(tc.o)); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.o, got, tc.want)
		}
	}
	// A copy: the caller cannot change the routes.
	i := r.resolve(pane("%2"))
	*i.Tab = "changed"
	if got := str(r.resolve(pane("%2"))); got != "ph-web-1/t_1/false" {
		t.Errorf("the routes changed with a result: %s", got)
	}
	// Pane IDs repeat across tmux servers: the socket must match when both
	// sides know it.
	snap.Socket = "/tmp/tmux-1000/default"
	r = newRoutes(snap, nil, "")
	in := func(id, socket string) proto.Origin {
		return proto.Origin{Tmux: &proto.TmuxOrigin{Pane: id, Socket: socket}}
	}
	for _, tc := range []struct {
		o    proto.Origin
		want string
	}{
		{in("%2", "/tmp/tmux-1000/default"), "ph-web-1/-/false"},
		{in("%2", "/tmp/tmux-1000/other"), "nil"},
		{in("%2", ""), "ph-web-1/-/false"},
	} {
		if got := str(r.resolve(tc.o)); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.o.Tmux, got, tc.want)
		}
	}
	snap.Socket = ""
	if got := str(newRoutes(snap, nil, "").resolve(in("%2", "/tmp/tmux-1000/other"))); got != "ph-web-1/-/false" {
		t.Errorf("unknown snapshot socket: %s", got)
	}
}
