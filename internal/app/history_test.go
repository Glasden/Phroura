package app

import (
	"reflect"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
)

func (f *fakeServe) lists() []proto.SessionsListParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.SessionsListParams(nil), f.listed...)
}

func conversation(agent, id, cwd, title string, updated time.Time) proto.AgentSession {
	return proto.AgentSession{Agent: agent, ID: id, CWD: cwd, Title: title,
		StartedAt: updated.Add(-time.Hour).Format(time.RFC3339), UpdatedAt: updated.Format(time.RFC3339)}
}

// TestHistory checks the projects' histories (DESIGN §9.13, protocol
// §6.7): listed once channel B is ready and again when the user opens one,
// from the roots in the settings; each conversation in the group of its
// directory, newest first; a directory without sessions a group of its
// own while its last conversation is recent; and Resume making a session
// in the project that types the agent's resume command with the ID.
func TestHistory(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	f := &fakeServe{
		snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
			tmuxSession("ph-web-1", "/home/u/web", 0, window(true, pane("%1", "zsh", "", true))),
		}},
		sessions: []proto.AgentSession{
			conversation("claude", "c-old", "/home/u/web", "older", now.Add(-10*24*time.Hour)),
			conversation("claude", "c-new", "/home/u/web/", "newer", now.Add(-time.Hour)),
			conversation("codex", "x-api", "/home/u/api", "", now.Add(-2*24*time.Hour)),
			conversation("codex", "x-stale", "/home/u/stale", "stale", now.Add(-20*24*time.Hour)),
			conversation("claude", "bad id;rm", "/home/u/web", "bad", now),
			conversation("claude", "c-rel", "relative", "relative", now),
		},
	}
	a, p := serveApp(t, f)
	a.now = func() time.Time { return now }
	a.m.Settings.Agents[0].Roots = "~/.claude\n\n  ~/.claude-profiles/*  \nnot a root\n~/.claude"
	until(t, p.drain, func() bool { return len(a.m.Groups) == 2 && a.hasRow("ph-web-1") })

	want := proto.SessionsListParams{Agents: []string{"claude", "codex", "pi"}, Since: "2026-10-01T12:00:00Z", Limit: historyLimit,
		Roots: map[string][]string{"claude": {"~/.claude", "~/.claude-profiles/*"}, "codex": {"~/.codex"}, "pi": {"~/.pi/agent"}}}
	if got := f.lists(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
	api, web := a.m.Groups[0], a.m.Groups[1]
	if api.Project != "api" || api.Dir != "/home/u/api" || len(api.Sessions) != 0 || len(api.History) != 1 ||
		api.History[0] != (view.Conversation{Agent: "codex", Mark: icons.OpenAI, ID: "x-api", Updated: now.Add(-2 * 24 * time.Hour)}) {
		t.Errorf("api group %+v", api)
	}
	if web.Dir != "/home/u/web" || len(web.Sessions) != 1 || len(web.History) != 2 ||
		web.History[0].ID != "c-new" || web.History[1].ID != "c-old" || web.History[0].Title != "newer" {
		t.Errorf("web group %+v", web)
	}

	// A snapshot keeps the history; opening one lists again.
	a.applyTmux(f.snapshot)
	if len(a.m.Groups) != 2 || len(a.m.Groups[1].History) != 2 {
		t.Fatalf("after a snapshot %+v", a.m.Groups)
	}
	a.do(view.Action{Kind: view.DoHistory, Project: "web", Dir: "/home/u/web"})
	until(t, p.drain, func() bool { return len(f.lists()) == 2 && !a.historyBusy })

	a.do(view.Action{Kind: view.DoResume, Project: "web", Dir: "/home/u/web", Agent: "claude", ID: "c-new"})
	until(t, p.drain, func() bool { return a.hasRow("ph-web-2") })
	a.m.Settings.Agents[1].Resume = "command codex resume --last-of {id}"
	a.do(view.Action{Kind: view.DoResume, Project: "api", Dir: "/home/u/api", Agent: "codex", ID: "x-api"})
	until(t, p.drain, func() bool { return a.hasRow("ph-api-1") })
	// Not resumed: an ID that is not one, an agent not in the settings.
	a.do(view.Action{Kind: view.DoResume, Project: "web", Dir: "/home/u/web", Agent: "claude", ID: "x; rm -rf ~"})
	a.do(view.Action{Kind: view.DoResume, Project: "web", Dir: "/home/u/web", Agent: "gemini", ID: "g-1"})
	p.drain()
	wantSent := []proto.TmuxNewSessionParams{
		{Name: "ph-web-2", CWD: "/home/u/web", Input: "claude --resume c-new", Options: map[string]string{"status": "off"}},
		{Name: "ph-api-1", CWD: "/home/u/api", Input: "command codex resume --last-of x-api", Options: map[string]string{"status": "off"}},
	}
	if got := f.sent(); !reflect.DeepEqual(got, wantSent) {
		t.Errorf("sent %+v, want %+v", got, wantSent)
	}
	if _, dir := a.groupOf("ph-api-1"); dir != "/home/u/api" {
		t.Errorf("ph-api-1 shows in %q, not its project's group", dir)
	}
}

// TestHistoryParams checks that settings without an agent sessions.list
// reads ask for nothing: params naming no agent would list them all.
func TestHistoryParams(t *testing.T) {
	if _, ok := historyParams([]view.Agent{{Kind: proto.AgentGemini, Roots: "~/.gemini"}}, nil, time.Now()); ok {
		t.Error("asked for the conversations of no agent")
	}
	p, ok := historyParams([]view.Agent{{Kind: proto.AgentCodex, Roots: ""}}, nil, time.Now())
	if !ok || len(p.Roots["codex"]) != 0 || p.Roots["codex"] == nil || p.Validate() != nil {
		t.Errorf("an agent whose roots the user cleared: %+v", p)
	}
}

func TestHistoryFiltersUnsupportedAgents(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	rows := []proto.AgentSession{
		conversation(proto.AgentClaude, "valid", "/srv/a", "known", now),
		conversation("unregistered", "unknown", "/srv/a", "must not appear", now),
		conversation("unregistered", "unknown-group", "/srv/unknown", "must not create a group", now),
		conversation(proto.AgentGemini, "gemini", "/srv/gemini", "recognition only", now),
	}
	groups := attachHistory(nil, rows, "/home/u", now)
	if len(groups) != 1 || groups[0].Dir != "/srv/a" || len(groups[0].History) != 1 || groups[0].History[0].ID != "valid" {
		t.Fatalf("unsupported history survived: %+v", groups)
	}
	p, ok := historyParams([]view.Agent{
		{Kind: "unregistered", Roots: "/srv/unknown"},
		{Kind: proto.AgentGemini, Roots: "/srv/gemini"},
		{Kind: proto.AgentClaude, Roots: "~/.claude"},
	}, nil, now)
	if !ok || !reflect.DeepEqual(p.Agents, []string{proto.AgentClaude}) || len(p.Roots) != 1 || p.Validate() != nil {
		t.Fatalf("unsupported history requested: %+v", p)
	}
}

// TestAttachHistoryDropsEmpty checks that a group of history alone goes
// once its conversations do.
func TestAttachHistoryDropsEmpty(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	g := attachHistory(nil, []proto.AgentSession{conversation("codex", "x-1", "/srv/a", "", now)}, "/home/u", now)
	if len(g) != 1 || g[0].Project != "a" {
		t.Fatalf("groups %+v", g)
	}
	if g = attachHistory(g, nil, "/home/u", now); len(g) != 0 {
		t.Errorf("groups %+v", g)
	}
}
