package view

import (
	"image"
	"reflect"
	"slices"
	"strings"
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
		{AgentCodex, "/home/dev/.codex", SetupUntrusted},
		{proto.AgentPi, "/home/dev/.pi/agent", SetupConflict},
	}
	if !slices.Equal(got, want) {
		t.Errorf("dirs %v, want %v", got, want)
	}
	// Approval waits behind anything left to write in the same directory.
	pendingCodex := SetupAgent{Targets: []SetupTarget{
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "hooks", SetupItem: SetupItem{State: SetupUntrusted}}, Directory: "/c"},
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "docs", SetupItem: SetupItem{State: SetupPending}}, Directory: "/c"},
	}}
	if got := setupDirs(pendingCodex); len(got) != 1 || got[0].state != SetupPending {
		t.Errorf("dirs %v, want the pending one", got)
	}
	checking := SetupAgent{SetupItem: SetupItem{State: SetupChecking}, Dirs: []SetupDir{{AgentClaude, "/a"}, {AgentClaude, "/b"}, {AgentCodex, "/c"}}}
	want = []setupDir{{AgentClaude, "/a", SetupChecking}, {AgentClaude, "/b", SetupChecking}, {AgentCodex, "/c", SetupChecking}}
	if got := setupDirs(checking); !slices.Equal(got, want) {
		t.Errorf("dirs while checking %v, want %v", got, want)
	}
}

// TestSetupAgentItem checks what the agent item asks of the user (DESIGN
// §9.13): each conflict says what holds the file, once, by agent and file;
// an approval left to Codex says where to give it, and with nothing left to
// write the item offers to check again rather than to enable.
func TestSetupAgentItem(t *testing.T) {
	tx := locales.In("en")
	untrusted, complete := SetupItem{State: SetupUntrusted}, SetupItem{State: SetupComplete}
	conflict := SetupItem{State: SetupConflict, Failure: SetupFailureConflict}
	approval := SetupAgent{SetupItem: untrusted, Targets: []SetupTarget{
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "hooks", SetupItem: untrusted}, Directory: "/home/dev/.codex"},
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "notify", SetupItem: complete}, Directory: "/home/dev/.codex"},
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "docs", SetupItem: complete}, Directory: "/home/dev/.codex"},
	}}
	conflicts := SetupAgent{SetupItem: conflict, Targets: []SetupTarget{
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "hooks", SetupItem: conflict}, Directory: "/c"},
		{SetupFile: SetupFile{Agent: AgentCodex, Kind: "notify", SetupItem: conflict}, Directory: "/c"},
		{SetupFile: SetupFile{Agent: "aider", Kind: "hooks", SetupItem: conflict}, Directory: "/a"},
		{SetupFile: SetupFile{Agent: "aider", Kind: "docs", SetupItem: conflict}, Directory: "/a"},
	}}
	for _, tc := range []struct {
		name      string
		agent     SetupAgent
		notes     []string
		has, lack []string
	}{
		{"first setup", firstSetup().Agent,
			[]string{tx.SetupConflictPiExtension(), tx.SetupApproveCodex()},
			[]string{tx.SetupAgentEnable(), tx.SetupDirApprove(), tx.SetupDirConflict()},
			[]string{tx.SetupRecheck(), tx.SetupConflictCodexNotify(), tx.SetupFailConflict()}},
		{"approval only", approval,
			[]string{tx.SetupApproveCodex()},
			[]string{tx.SetupRecheck(), tx.SetupDirApprove()},
			[]string{tx.SetupAgentEnable(), tx.SetupAgentEnabled()}},
		{"conflicts", conflicts,
			[]string{tx.SetupConflictCodexHooks(), tx.SetupConflictCodexNotify(), tx.SetupFailConflict()},
			nil, []string{tx.SetupAgentEnable(), tx.SetupApproveCodex()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := setupAgentNotes(tx, tc.agent); !slices.Equal(got, tc.notes) {
				t.Errorf("notes %q, want %q", got, tc.notes)
			}
			var got []Action
			tt, _, _ := run(t, func(now time.Time) *Model {
				m := setupModel(t, "en", now)
				m.Setup.Agent = tc.agent
				m.Do = func(a Action) { got = append(got, a) }
				return m
			})
			tt.Frame()
			uitest.Save(t, tt, "setup-agent-"+strings.ReplaceAll(tc.name, " ", "-"))
			for _, s := range append(slices.Clone(tc.notes), tc.has...) {
				if _, ok := tt.Find(s); !ok {
					t.Errorf("no %q in %q", s, tt.Texts())
				}
			}
			for _, s := range tc.lack {
				if _, ok := tt.Find(s); ok {
					t.Errorf("shows %q", s)
				}
			}
			if tc.name == "approval only" {
				if err := tt.Click(tx.SetupRecheck()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !slices.Equal(got, []Action{{Kind: DoSetupRecheck}}) {
					t.Errorf("actions %v", got)
				}
			}
		})
	}
	s := Setup{Path: SetupPath{SetupItem: complete}, Agent: approval, Tmux: SetupTmux{SetupItem: SetupItem{State: SetupUnavailable}}}
	if n := s.setupLeft(); n != 1 {
		t.Errorf("an approval left counts %d items", n)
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
		{"pending", SetupTmux{SetupItem: SetupItem{State: SetupPending}, Files: []SetupFile{{Kind: "tmux", Path: "~/.tmux.conf", SetupItem: SetupItem{State: SetupPending}, Options: []string{"set-clipboard"}}}},
			[]string{tx.SetupTmuxWrite(), tx.SetupTmuxPending("~/.tmux.conf"), tx.SetupTmuxLine(clip, tx.SetupTmuxNotYet()),
				tx.SetupTmuxLine("set -g focus-events on", tx.SetupTmuxDone())},
			[]string{tx.SetupTmuxConflict()}},
		{"conflict", SetupTmux{SetupItem: SetupItem{State: SetupConflict, Failure: SetupFailureConflict}, Files: []SetupFile{{Kind: "tmux", Path: "~/.config/tmux/tmux.conf", SetupItem: SetupItem{State: SetupConflict, Failure: SetupFailureConflict}, Options: []string{"set-clipboard", "focus-events"}}}},
			[]string{tx.SetupTmuxConflict(), tx.SetupTmuxConflictNote("set-clipboard, focus-events"), tx.SetupCopy(),
				tx.SetupTmuxLine(clip, tx.SetupTmuxConflict()), "set -g allow-passthrough on"},
			[]string{tx.SetupTmuxWrite(), tx.SetupFailConflict(), tx.SetupTmuxLine("set -g allow-passthrough on", tx.SetupTmuxConflict())}},
		{"complete", SetupTmux{SetupItem: SetupItem{State: SetupComplete}, Files: []SetupFile{{Kind: "tmux", Path: "~/.tmux.conf", SetupItem: SetupItem{State: SetupComplete}}}},
			[]string{tx.SetupTmuxDone(), tx.SetupTmuxConfigured("~/.tmux.conf"), clip},
			[]string{tx.SetupTmuxWrite(), tx.SetupTmuxLine(clip, tx.SetupTmuxDone())}},
		{"written", SetupTmux{SetupItem: SetupItem{State: SetupComplete}, Files: []SetupFile{{Kind: "tmux", Path: "~/.tmux.conf", SetupItem: SetupItem{State: SetupComplete}}}, Written: true},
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
