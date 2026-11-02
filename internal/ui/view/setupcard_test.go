package view

import (
	"slices"
	"testing"
	"time"

	"glaterm/internal/ui/locales"
)

// TestSetupCard checks the first setup card (DESIGN §9.13): it comes into
// the stream without taking the focus or changing the layout, its buttons
// send their actions, and the activity bar says it waits while the drawer
// is collapsed.
func TestSetupCard(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		button string
		want   ActionKind
	}{
		{tx.SetupPathAdd(), DoSetupPath},
		{tx.SetupAgentEnable(), DoSetupAgent},
		{tx.SetupTmuxAck(), DoSetupTmuxAck},
		{tx.SetupDismiss(), DoSetupDismiss},
		{tx.SetupCopy(), -1},
	} {
		t.Run(tc.button, func(t *testing.T) {
			var got []Action
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := labelTerminal(setupModel(t, "en", now))
				m.Do = func(a Action) { got = append(got, a) }
				return m
			})
			tt.Frame()
			tt.Frame()
			if !tt.Focused(termLabel) || m.Right.Chosen != -1 || m.Panes.RightHidden {
				t.Fatal("the card took the focus or changed the layout")
			}
			if err := tt.Click(tc.button); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if tc.want < 0 {
				if len(got) != 0 {
					t.Errorf("copying sent %v", got)
				}
				return
			}
			if !slices.Equal(got, []Action{{Kind: tc.want}}) {
				t.Errorf("actions %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("busy", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := setupModel(t, "en", now)
			m.Setup.Busy = true
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		_ = tt.Click(tx.SetupPathAdd())
		_ = tt.Click(tx.SetupAgentEnable())
		tt.Frame()
		if len(got) != 0 {
			t.Errorf("a busy setup took %v", got)
		}
	})

	t.Run("bar", func(t *testing.T) {
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := mainModel(t, "en", now, false)
			m.Setup = firstSetup()
			return m
		})
		tt.Frame()
		if !tt.HasText(tx.SetupBar(3)) {
			t.Fatalf("the bar does not say the setup waits: %v", tt.Texts())
		}
		if tt.HasText(tx.SetupDismiss()) {
			t.Error("the card shows in the collapsed drawer")
		}
	})

	t.Run("hidden", func(t *testing.T) {
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := setupModel(t, "en", now)
			m.Setup.Visible = false
			return m
		})
		tt.Frame()
		if tt.HasText(tx.SetupDismiss()) || tt.HasText(tx.SetupBar(3)) {
			t.Error("a card not visible shows")
		}
	})
}

// TestSetupDirs checks the agent item's directories: one line each, in the
// targets' order, with the worst state of its targets; before the first
// report, the directories to check.
func TestSetupDirs(t *testing.T) {
	got := setupDirs(firstSetup().Agent)
	want := []setupDir{
		{AgentClaude, "/home/dev/.claude", SetupPending},
		{AgentClaude, "/home/dev/.claude-work", SetupSkipped},
		{AgentCodex, "/home/dev/.codex", SetupConflict},
	}
	if !slices.Equal(got, want) {
		t.Errorf("dirs %v, want %v", got, want)
	}
	checking := SetupAgent{SetupItem: SetupItem{State: SetupChecking}, ClaudeDirs: []string{"/a", "/b"}, CodexDir: "/c"}
	want = []setupDir{{AgentClaude, "/a", SetupChecking}, {AgentClaude, "/b", SetupChecking}, {AgentCodex, "/c", SetupChecking}}
	if got := setupDirs(checking); !slices.Equal(got, want) {
		t.Errorf("dirs while checking %v, want %v", got, want)
	}
}
