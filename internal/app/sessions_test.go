package app

import (
	"fmt"
	"strings"
	"testing"

	"glaterm/internal/proto"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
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
		tmuxSession("gt-web-10", "/home/u/web", 0, window(true, pane("%1", "zsh", "", true))),
		tmuxSession("gt-web-2", "/home/u/web/", 1, window(true, pane("%2", "node", proto.AgentClaude, true))),
		tmuxSession("gt-api-1", "/home/u/api", 2,
			window(false, pane("%3", "codex", proto.AgentCodex, true)),
			window(true, pane("%4", "vim", "", true))),
		tmuxSession("scratch", "/home/u", 0, window(true, pane("%5", "bash", "", false), pane("%6", "htop", proto.AgentGemini, true))),
	}}
	got := groupSessions(snap, "/home/u", nil, false, nil)
	var shape []string
	for _, g := range got {
		names := []string{}
		for _, s := range g.Sessions {
			names = append(names, s.Name)
		}
		shape = append(shape, g.Project+"@"+g.Dir+":"+strings.Join(names, ","))
	}
	want := "api@/home/u/api:gt-api-1 | web@/home/u/web:gt-web-2,gt-web-10 | ~@/home/u:scratch"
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
		"gt-web-10": {Icon: icons.SquareTerminal, State: widget.SessionShell, Status: "zsh"},
		"gt-web-2":  {Icon: icons.Claude, State: widget.SessionIdle, Status: "Claude Code", Clients: 1},
		// The active window has no agent; another window's counts.
		"gt-api-1": {Icon: icons.OpenAI, State: widget.SessionIdle, Status: "Codex", Clients: 2},
		"scratch":  {Icon: icons.Bot, State: widget.SessionIdle, Status: "Gemini CLI", External: true},
	} {
		r := rows[name]
		w.Name = name
		if r != w {
			t.Errorf("%s: %+v, want %+v", name, r, w)
		}
	}
}

// What the snapshot does not tell is kept from the rows shown so far, and
// a session it lacks stays only where keep says so.
func TestGroupSessionsCarryOver(t *testing.T) {
	prev := []view.Group{
		{Project: "web", Dir: "/home/u/web", Sessions: []widget.Session{
			{Name: "gt-web-1", Title: "Fix the login redirect", Updated: true, Unread: 2},
			{Name: "gt-web-2"},
		}},
		{Project: "atlas", Sessions: []widget.Session{{Name: "gt-atlas-1"}}},
	}
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("gt-web-1", "/home/u/web", 1, window(true, pane("%1", "claude", proto.AgentClaude, true))),
	}}
	kept := map[string]bool{"gt-atlas-1": true}
	got := groupSessions(snap, "/home/u", prev, true, func(n string) bool { return kept[n] })
	if len(got) != 2 || got[0].Project != "atlas" || got[0].Dir != "" || got[1].Project != "web" {
		t.Fatalf("groups %+v", got)
	}
	if len(got[1].Sessions) != 1 {
		t.Fatalf("gt-web-2, gone and without a tab, still shows: %+v", got[1].Sessions)
	}
	s := got[1].Sessions[0]
	if s.Title != "Fix the login redirect" || !s.Updated || s.Unread != 2 || !s.Offline || s.Icon != icons.Claude {
		t.Errorf("carried over %+v", s)
	}
	if !got[0].Sessions[0].Offline {
		t.Error("a kept session is not offline with the others")
	}
}

// TestRoutes checks how a channel A call finds its session (protocol §5.6
// rule 1): by its pane through the snapshot, a mounted session's tab and
// visibility with it; by its tab without tmux; none for a pane the
// snapshot lacks.
func TestRoutes(t *testing.T) {
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("gt-web-1", "/w", 1, window(true, pane("%1", "zsh", "", false), pane("%2", "claude", proto.AgentClaude, true))),
		tmuxSession("gt-web-2", "/w", 0, window(true, pane("%3", "zsh", "", true))),
		tmuxSession("gt-api-1", "/a", 1, window(true, pane("%4", "zsh", "", true))),
	}}
	r := newRoutes(snap, map[string]string{"gt-web-1": "t_1", "gt-api-1": "t_2", "plain": "t_3"}, "gt-api-1")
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
		{pane("%2"), "gt-web-1/t_1/false"},
		{pane("%3"), "gt-web-2/-/false"},
		{pane("%4"), "gt-api-1/t_2/true"},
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
	if got := str(r.resolve(pane("%2"))); got != "gt-web-1/t_1/false" {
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
		{in("%2", "/tmp/tmux-1000/default"), "gt-web-1/-/false"},
		{in("%2", "/tmp/tmux-1000/other"), "nil"},
		{in("%2", ""), "gt-web-1/-/false"},
	} {
		if got := str(r.resolve(tc.o)); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.o.Tmux, got, tc.want)
		}
	}
	snap.Socket = ""
	if got := str(newRoutes(snap, nil, "").resolve(in("%2", "/tmp/tmux-1000/other"))); got != "gt-web-1/-/false" {
		t.Errorf("unknown snapshot socket: %s", got)
	}
}

func TestNewSessionName(t *testing.T) {
	taken := map[string]bool{"gt-web-1": true, "gt-web-2": true, "gt-web-4": true}
	has := func(n string) bool { return taken[n] }
	for project, want := range map[string]string{
		"web":                   "gt-web-3",
		"my.app":                "gt-my_app-1",
		"a b:c":                 "gt-a_b_c-1",
		"~":                     "gt-home-1",
		"项目":                    "gt-项目-1",
		"x‮y":                   "gt-x_y-1",
		"":                      "gt-home-1",
		"..":                    "gt-home-1",
		strings.Repeat("a", 80): "gt-" + strings.Repeat("a", 59) + "-1",
	} {
		got := newSessionName(project, has)
		if got != want {
			t.Errorf("%q: %q, want %q", project, got, want)
		}
		if !proto.ValidSessionName(got) {
			t.Errorf("%q: %q is not a valid session name", project, got)
		}
	}
}
