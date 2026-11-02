package view

import (
	"image"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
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
		{tx.SetupTmuxWrite(), DoSetupTmux},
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
		_ = tt.Click(tx.SetupTmuxWrite())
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
	checking := SetupAgent{SetupItem: SetupItem{State: SetupChecking}, Dirs: []SetupDir{{AgentClaude, "/a"}, {AgentClaude, "/b"}, {AgentCodex, "/c"}}}
	want = []setupDir{{AgentClaude, "/a", SetupChecking}, {AgentClaude, "/b", SetupChecking}, {AgentCodex, "/c", SetupChecking}}
	if got := setupDirs(checking); !slices.Equal(got, want) {
		t.Errorf("dirs while checking %v, want %v", got, want)
	}
}

func TestSetupDirUnknownAgentIcon(t *testing.T) {
	render := func(kind string) image.Image {
		tt := uitest.New(t, uitest.Env{Locale: "en"}, 320, 48, func(c *ui.Context, tok *theme.Tokens) {
			setupDirRow(c, tok, setupDir{agent: kind, dir: "/config", state: SetupChecking})
		})
		return tt.Image()
	}
	unknown, bot, claude := render("unknown"), render(proto.AgentGemini), render(AgentClaude)
	if !reflect.DeepEqual(unknown, bot) || reflect.DeepEqual(unknown, claude) {
		t.Fatal("unknown setup directory must render the Bot mark")
	}
}

// TestSetupTmuxItem checks the tmux item in each state (DESIGN §9.13,
// ADR-0007): "Write" only while settings are not in effect, the lines
// labeled with their state once the server answered, a conflict naming
// the options it left alone and offering no "Write", copying kept.
func TestSetupTmuxItem(t *testing.T) {
	tx := locales.In("en")
	const clip = "set -g set-clipboard on"
	for _, tc := range []struct {
		name      string
		tmux      SetupTmux
		has, lack []string
	}{
		{"pending", SetupTmux{SetupItem: SetupItem{State: SetupPending}, Path: "~/.tmux.conf", Options: []string{"set-clipboard"}},
			[]string{tx.SetupTmuxWrite(), tx.SetupTmuxPending("~/.tmux.conf"), tx.SetupTmuxLine(clip, tx.SetupTmuxNotYet()),
				tx.SetupTmuxLine("set -g focus-events on", tx.SetupTmuxDone())},
			[]string{tx.SetupTmuxConflict()}},
		{"conflict", SetupTmux{SetupItem: SetupItem{State: SetupConflict, Failure: SetupFailureConflict}, Path: "~/.config/tmux/tmux.conf",
			Options: []string{"set-clipboard", "focus-events"}},
			[]string{tx.SetupTmuxConflict(), tx.SetupTmuxConflictNote("set-clipboard, focus-events"), tx.SetupCopy(),
				tx.SetupTmuxLine(clip, tx.SetupTmuxConflict()), "set -g allow-passthrough on"},
			[]string{tx.SetupTmuxWrite(), tx.SetupFailConflict(), tx.SetupTmuxLine("set -g allow-passthrough on", tx.SetupTmuxConflict())}},
		{"complete", SetupTmux{SetupItem: SetupItem{State: SetupComplete}, Path: "~/.tmux.conf"},
			[]string{tx.SetupTmuxDone(), tx.SetupTmuxConfigured("~/.tmux.conf"), clip},
			[]string{tx.SetupTmuxWrite(), tx.SetupTmuxLine(clip, tx.SetupTmuxDone())}},
		{"written", SetupTmux{SetupItem: SetupItem{State: SetupComplete}, Path: "~/.tmux.conf", Written: true},
			[]string{tx.SetupTmuxDone(), tx.SetupTmuxReopen()},
			[]string{tx.SetupTmuxWrite(), tx.SetupTmuxConfigured("~/.tmux.conf")}},
		{"failed", SetupTmux{SetupItem: SetupItem{State: SetupFailed, Failure: SetupFailureConfiguration}},
			[]string{tx.SetupFailConfiguration(), tx.SetupRecheck()},
			[]string{tx.SetupTmuxWrite(), tx.SetupTmuxDone()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []Action
			tt, _, _ := run(t, func(now time.Time) *Model {
				m := setupModel(t, "en", now)
				m.Setup.Path.SetupItem = SetupItem{State: SetupComplete}
				m.Setup.Agent = SetupAgent{SetupItem: SetupItem{State: SetupComplete}}
				m.Setup.Tmux = tc.tmux
				m.Do = func(a Action) { got = append(got, a) }
				return m
			})
			tt.Frame()
			uitest.Save(t, tt, "setup-tmux-"+tc.name)
			for _, s := range tc.has {
				if _, ok := tt.Find(s); !ok {
					t.Errorf("no %q in %q", s, tt.Texts())
				}
			}
			for _, s := range tc.lack {
				if _, ok := tt.Find(s); ok {
					t.Errorf("shows %q", s)
				}
			}
			if tc.name == "pending" {
				if err := tt.Click(tx.SetupTmuxWrite()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !slices.Equal(got, []Action{{Kind: DoSetupTmux}}) {
					t.Errorf("actions %v", got)
				}
			}
		})
	}
	if got := tmuxLineOption("set -as terminal-features 'xterm*:extkeys'"); got != "terminal-features" {
		t.Errorf("option %q", got)
	}
}
