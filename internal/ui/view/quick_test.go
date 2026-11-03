package view

import (
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

func TestQuickButtonsShellOrderAndUnknown(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Settings.Quick = []string{AgentCodex, "future-agent", QuickShell, AgentClaude}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	labels := []string{tx.SidebarNewAgentSession("Codex"), tx.SidebarNewShellSession(), tx.SidebarNewAgentSession("Claude Code")}
	last := float32(-1)
	for _, label := range labels {
		rect, ok := tt.Find(label)
		if !ok || rect.X <= last {
			t.Fatalf("quick button missing or out of order: %s", label)
		}
		last = rect.X
	}
	uitest.Save(t, tt, "settings-quick-buttons")
	if err := tt.Click(tx.SidebarNewShellSession()); err != nil {
		t.Fatal(err)
	}
	want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: "/home/dev/atlas-web"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("shell actions %v", got)
	}
	m.NoTmux = true
	tt.Frame()
	// All shortcut buttons have the same disabled explanation without tmux.
	_ = tt.Click(tx.SidebarNoTmuxDisabled())
	if len(got) != 1 {
		t.Fatal("disabled quick button dispatched an action")
	}
}

func TestQuickSetsNewFormDefault(t *testing.T) {
	for _, tc := range []struct {
		quick []string
		want  int
	}{
		{[]string{AgentCodex, AgentClaude}, 1},
		{[]string{QuickShell, AgentClaude}, 3},
		{[]string{"future", AgentClaude}, 0},
		{[]string{"future"}, 3},
		{[]string{}, 3},
	} {
		m := Model{Settings: Settings{Agents: DefaultAgents(), Quick: tc.quick}}
		toggleNew(&m, newFromSidebar)
		if m.forms.form.agent != tc.want {
			t.Fatalf("quick %v selected agent index %d, want %d", tc.quick, m.forms.form.agent, tc.want)
		}
	}
}

func TestAgentQuickSwitchLimit(t *testing.T) {
	tx := locales.In("en")
	s := Settings{Agents: DefaultAgents(), Quick: []string{AgentClaude, QuickShell, AgentCodex}}
	a := &s.Agents[2] // pi has no shortcut; all three slots are occupied.
	tt := uitest.New(t, en, 1000, 500, func(c *ui.Context, tok *theme.Tokens) { agentSection(c, tok, &s, a) })
	uitest.Save(t, tt, "settings-quick-full")
	_ = tt.Click(tx.SettingsAgentShown())
	if len(s.Quick) != MaxQuick {
		t.Fatal("disabled switch changed quick area")
	}
	s.Quick = s.Quick[:2]
	tt.Frame()
	if err := tt.Click(tx.SettingsAgentShown()); err != nil {
		t.Fatal(err)
	}
	want := []string{AgentClaude, QuickShell, a.Kind}
	if !reflect.DeepEqual(s.Quick, want) {
		t.Fatalf("switch did not append: %v", s.Quick)
	}
	// A member stays enabled even when all slots are occupied.
	if err := tt.Click(tx.SettingsAgentShown()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Quick, want[:2]) {
		t.Fatal("switch did not remove only its agent")
	}
}
