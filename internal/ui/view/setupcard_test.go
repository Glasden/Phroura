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
// the stream without taking the focus or changing the layout; it writes
// nothing, each item's "Open settings" goes to where its changes are shown,
// and the activity bar says it waits while the drawer is collapsed.
func TestSetupCard(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(setupModel(t, "en", now))
		m.Do = func(a Action) { t.Errorf("the card sent %v", a) }
		return m
	})
	tt.Frame()
	tt.Frame()
	uitest.Save(t, tt, "setup-card")
	if !tt.Focused(termLabel) || m.Right.Chosen != -1 || m.Panes.RightHidden {
		t.Fatal("the card took the focus or changed the layout")
	}
	for _, s := range []string{tx.SetupPathAdd(), tx.SetupAgentEnable(), tx.SetupTmuxWrite(), tx.SetupUndo()} {
		if _, ok := tt.Find(s); ok {
			t.Errorf("the card offers %q", s)
		}
	}
	for _, s := range []string{tx.SetupPathMissing(), tx.SetupTmuxLeft(3), "Claude Code", tx.SetupDirOff(),
		"Codex", tx.SetupDirApprove(), "pi", tx.SetupDirConflict()} {
		if _, ok := tt.Find(s); !ok {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	for i, want := range []struct {
		item  string
		group int
		see   string // what comes into view
		agent string // the agent whose page opens
	}{
		{tx.SetupPathTitle(), setEnvironment, tx.SetupPathTitle(), ""},
		{tx.SetupAgentTitle(), setAgents, tx.SettingsAgentEnable("Claude Code"), AgentClaude},
		{tx.SetupTmuxTitle(), setEnvironment, tx.SetupRunHeading(), ""},
	} {
		m.Page, m.Settings.Group, m.Settings.Reveal, m.Settings.AgentOpen = PageMain, setAppearance, "", proto.AgentPi
		tt.Frame()
		if err := tt.Click(tx.SetupButtonFor(tx.SetupGoSettings(), want.item)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if r, ok := tt.Find(want.see); !ok || r.Y < 0 || r.Y+r.H > 900 {
			t.Errorf("item %d: %q not in view at %v", i, want.see, r)
		}
		if m.Page != PageSettings || m.Settings.Group != want.group {
			t.Errorf("item %d opened page %v group %d", i, m.Page, m.Settings.Group)
		}
		if m.Settings.AgentOpen != want.agent {
			t.Errorf("item %d opened agent %q, want %q", i, m.Settings.AgentOpen, want.agent)
		}
		tt.Frame()
		if m.Settings.Reveal != "" {
			t.Errorf("item %d left Reveal %q", i, m.Settings.Reveal)
		}
	}

	t.Run("dismiss", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := setupModel(t, "en", now)
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		if err := tt.Click(tx.SetupDismiss()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !slices.Equal(got, []Action{{Kind: DoSetupDismiss}}) {
			t.Errorf("actions %v", got)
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

// TestAgentSetupOf checks an agent's part of the agent item (§11.4): its
// directories in the targets' order with their worst state, what its
// buttons do, and before the first report the directories to check.
func TestAgentSetupOf(t *testing.T) {
	a := firstSetup().Agent
	claude := agentSetupOf(a, AgentClaude)
	if claude.State != SetupPending || !claude.Pending || claude.Removable || claude.Updates || len(claude.Dirs) != 2 {
		t.Errorf("claude %+v", claude)
	}
	if d := claude.Dirs[1]; d.Dir != "~/.claude-work" || !d.Missing || d.State != SetupSkipped || len(d.Files) != 0 {
		t.Errorf("missing directory %+v", d)
	}
	codex := agentSetupOf(a, AgentCodex)
	if codex.State != SetupUntrusted || codex.Pending || !codex.Removable || !codex.Untrusted {
		t.Errorf("codex %+v", codex)
	}
	if pi := agentSetupOf(a, proto.AgentPi); pi.State != SetupConflict || !pi.Pending {
		t.Errorf("pi %+v", pi)
	}
	done := agentSetupOf(doneSetup().Agent, AgentClaude)
	if done.State != SetupComplete || done.Pending || !done.Removable {
		t.Errorf("claude set up %+v", done)
	}
	// An older block to replace: "Update".
	old := SetupAgent{Targets: []SetupTarget{fixTarget("/c", fixFile(AgentCodex, "docs", "/c/AGENTS.md", SetupPending,
		[]SetupChange{{Op: proto.SetupOpReplace, Line: 3, Lines: 4, Text: fixAgentsBlock}},
		[]SetupChange{{Op: proto.SetupOpDelete, Line: 3, Lines: 4}}))}}
	if g := agentSetupOf(old, AgentCodex); !g.Updates || !g.Removable {
		t.Errorf("an older block %+v", g)
	}
	checking := SetupAgent{SetupItem: SetupItem{State: SetupChecking}, Dirs: []SetupDir{{AgentClaude, "/a"}, {AgentClaude, "/b"}, {AgentCodex, "/c"}}}
	g := agentSetupOf(checking, AgentClaude)
	if g.State != SetupChecking || len(g.Dirs) != 2 || g.Dirs[0].Dir != "/a" || g.Dirs[1].State != SetupChecking {
		t.Errorf("while checking %+v", g)
	}
	if kinds := setupKinds(a); !slices.Equal(kinds, []string{AgentClaude, AgentCodex, proto.AgentPi}) {
		t.Errorf("kinds %v", kinds)
	}
}

// TestSetupAgentNotes checks what an agent's targets ask of the user: each
// conflict says what holds the file, once, by the helper's fixed message;
// an approval left to Codex says where to give it.
func TestSetupAgentNotes(t *testing.T) {
	tx := locales.In("en")
	conflict := SetupItem{State: SetupConflict, Failure: SetupFailureConflict}
	conflicts := SetupAgent{Targets: []SetupTarget{
		fixTarget("/c", SetupFile{Agent: AgentCodex, Kind: "hooks", SetupItem: conflict, Note: SetupNoteCodexHooksOff}),
		fixTarget("/c", SetupFile{Agent: AgentCodex, Kind: "notify", SetupItem: conflict, Note: SetupNoteCodexNotify}),
		fixTarget("/d", SetupFile{Agent: AgentCodex, Kind: "hooks", SetupItem: conflict, Note: SetupNoteCodexHooksUnknown}),
		fixTarget("/d", SetupFile{Agent: AgentCodex, Kind: "docs", SetupItem: conflict}),
		fixTarget("/e", SetupFile{Agent: AgentCodex, Kind: "hooks", SetupItem: SetupItem{State: SetupUntrusted}, Note: SetupNoteTurnedOffCodex}),
	}}
	for _, tc := range []struct {
		agent SetupAgent
		kind  string
		want  []string
	}{
		{firstSetup().Agent, AgentCodex, []string{tx.SetupApproveCodex()}},
		{firstSetup().Agent, proto.AgentPi, []string{tx.SetupConflictPiExtension()}},
		{firstSetup().Agent, AgentClaude, nil},
		{conflicts, AgentCodex, []string{tx.SetupConflictCodexHooks(), tx.SetupConflictCodexNotify(), tx.SetupFailConflict(), tx.SetupTurnedOffCodex()}},
	} {
		if got := setupAgentNotes(tx, tc.agent, tc.kind); !slices.Equal(got, tc.want) {
			t.Errorf("%s notes %q, want %q", tc.kind, got, tc.want)
		}
	}
	s := Setup{Path: SetupPath{SetupItem: SetupItem{State: SetupComplete}}, Agent: SetupAgent{SetupItem: SetupItem{State: SetupUntrusted}},
		Tmux: SetupTmux{SetupItem: SetupItem{State: SetupUnavailable}}}
	if n := s.setupLeft(); n != 1 {
		t.Errorf("an approval left counts %d items", n)
	}
}

func TestCardAgentUnknownIcon(t *testing.T) {
	render := func(kind string) image.Image {
		tt := uitest.New(t, uitest.Env{Locale: "en"}, 320, 48, func(c *ui.Context, tok *theme.Tokens) {
			cardAgentRow(c, tok, kind, agentSetup{SetupItem: SetupItem{State: SetupChecking}})
		})
		return tt.Image()
	}
	unknown, bot, claude := render("unknown"), render(proto.AgentGemini), render(AgentClaude)
	if reflect.DeepEqual(unknown, claude) {
		t.Fatal("an unknown agent drew Claude's mark")
	}
	_ = bot // the names differ, so only the marks compare: Bot is not Claude's.
}

// TestSetupParts checks how a file's changes group (§11.4): the same value
// at the end of several events reads as one part naming the events; other
// changes stand alone.
func TestSetupParts(t *testing.T) {
	parts := setupParts(fixClaudeAdd())
	if len(parts) != 2 || !slices.Equal(parts[0].events, []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "Notification", "Stop"}) ||
		parts[1].Pointer != "/hooks/SessionEnd" || parts[1].events != nil {
		t.Errorf("parts %+v", parts)
	}
	if ev := hooksEvent("/hooks/a~1b~0c/0"); ev != "a/b~c" {
		t.Errorf("event %q", ev)
	}
	tx := locales.In("en")
	f := fixFile(AgentClaude, "hooks", "/s.json", SetupPending, fixClaudeAdd(), nil)
	if got := setupWhere(tx, f, changesOf(f)); got != tx.SetupWhereMany(6) {
		t.Errorf("where %q", got)
	}
	f = fixFile("", "path", "~/.bashrc", SetupComplete, nil, []SetupChange{{Op: proto.SetupOpDelete, Line: 213, Lines: 3, Text: fixPathBlock}})
	if got := setupWhere(tx, f, changesOf(f)); got != tx.SetupWhereDeleteLines(213, 215) {
		t.Errorf("where %q", got)
	}
}

// TestTerminalSetup checks the Environment page's PATH and tmux blocks (§11.3):
// the changes shown, writing and undoing only on their buttons, disabled
// while anything runs, working in place of the buttons while their own
// runs, and a conflict offering no "Write".
func TestTerminalSetup(t *testing.T) {
	tx := locales.In("en")
	t.Run("pending", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := environmentModel(t, "en", now)
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		uitest.Save(t, tt, "terminal-pending")
		for _, s := range []string{tx.SetupWhereInsert(213, 3), tx.SetupWhereMissing(), "export PATH=\"$HOME/.phroura/bin:$PATH\"",
			tx.SetupRunHeading(), "tmux set-option -g focus-events on", tx.SetupPathNotAdded(), tx.SetupTmuxNotYet()} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("no %q in %q", s, tt.Texts())
			}
		}
		if _, ok := tt.Find(tx.SettingsHoverHintsSwitch()); ok {
			t.Error("hover hints offered before the terminal can show them (DESIGN §13)")
		}
		if _, ok := tt.Find(tx.SetupUndo()); ok {
			t.Error("undo offered with nothing written")
		}
		for _, b := range []string{tx.SetupPathAdd(), tx.SetupTmuxWrite()} {
			if err := tt.Click(b); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if !slices.Equal(got, []Action{{Kind: DoSetupPath}, {Kind: DoSetupTmux}}) {
			t.Errorf("actions %v", got)
		}
	})
	t.Run("done", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := environmentDoneModel(t, "en", now)
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		uitest.Save(t, tt, "terminal-done")
		for _, s := range []string{tx.SetupWhereDeleteLines(213, 215), tx.SetupWhereDeleteLines(69, 76), tx.SetupTmuxUndoRunning(),
			tx.SettingsSetupDismissed(), tx.SettingsSetupRestore()} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("no %q in %q", s, tt.Texts())
			}
		}
		if _, ok := tt.Find(tx.SetupPathAdd()); ok {
			t.Error("adding offered once added")
		}
		for _, item := range []string{tx.SetupPathTitle(), tx.SetupTmuxTitle()} {
			if err := tt.Click(tx.SetupButtonFor(tx.SetupUndo(), item)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if !slices.Equal(got, []Action{{Kind: DoSetupPathRemove}, {Kind: DoSetupTmuxRemove}}) {
			t.Errorf("actions %v", got)
		}
	})
	// Another group opens at its top, not at the offset this one was
	// scrolled to (seen on Windows: Agents opened with its heading cut off).
	t.Run("group opens at top", func(t *testing.T) {
		fresh, _, _ := run(t, func(now time.Time) *Model { return agentListModel(t, "en", now) })
		fresh.Frame()
		want, ok := fresh.Find(tx.SettingsQuickTitle())
		if !ok {
			t.Fatal("no Agents page")
		}
		tt, _, _ := run(t, func(now time.Time) *Model { return environmentModel(t, "en", now) })
		tt.Frame()
		top, ok := tt.Find(tx.SettingsEnvConfig())
		if !ok {
			t.Fatal("no Environment page")
		}
		tt.Scroll(top.X+top.W/2, 500, 0, 400)
		tt.Frame()
		if moved, ok := tt.Find(tx.SettingsEnvConfig()); ok && moved.Y == top.Y {
			t.Fatal("the Environment page did not scroll")
		}
		if err := tt.Click(tx.SettingsAgents()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got, ok := tt.Find(tx.SettingsQuickTitle()); !ok || got.Y != want.Y {
			t.Errorf("Agents opened at %v, want its top at %v", got, want)
		}
	})
	t.Run("running", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := environmentModel(t, "en", now)
			m.Setup.Busy, m.Setup.Run = true, SetupRun{Kind: DoSetupPath}
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		if _, ok := tt.Find(tx.SetupWriting()); !ok {
			t.Errorf("no %q in %q", tx.SetupWriting(), tt.Texts())
		}
		_ = tt.Click(tx.SetupTmuxWrite())
		_ = tt.Click(tx.SetupRecheck())
		tt.Frame()
		if len(got) != 0 {
			t.Errorf("a busy setup took %v", got)
		}
	})
	t.Run("conflict", func(t *testing.T) {
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := environmentModel(t, "en", now)
			c := SetupItem{State: SetupConflict, Failure: SetupFailureConflict}
			m.Setup.Tmux = SetupTmux{SetupItem: c, Files: []SetupFile{{Kind: "tmux", Path: "~/.config/tmux/tmux.conf", SetupItem: c,
				Note: SetupNoteTmuxConflict, Options: []string{"set-clipboard", "focus-events"}, Add: []SetupChange{}, Remove: []SetupChange{}}}}
			return m
		})
		tt.Frame()
		uitest.Save(t, tt, "terminal-tmux-conflict")
		for _, s := range []string{tx.SetupTmuxConflictNote("set-clipboard, focus-events"), tx.SetupCopy(),
			tx.SetupTmuxLine("set -g set-clipboard on", tx.SetupTmuxConflict()), "set -g allow-passthrough on"} {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("no %q in %q", s, tt.Texts())
			}
		}
		if _, ok := tt.Find(tx.SetupTmuxWrite()); ok {
			t.Error("a conflict offers Write")
		}
	})
	t.Run("no tmux", func(t *testing.T) {
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := environmentModel(t, "en", now)
			m.Setup.Tmux = SetupTmux{SetupItem: SetupItem{State: SetupUnavailable}}
			return m
		})
		tt.Frame()
		if _, ok := tt.Find(tx.SetupTmuxMissing()); !ok {
			t.Errorf("no %q in %q", tx.SetupTmuxMissing(), tt.Texts())
		}
		if _, ok := tt.Find(tx.SetupTmuxWrite()); ok {
			t.Error("Write offered without tmux")
		}
	})
	t.Run("offline", func(t *testing.T) {
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := environmentModel(t, "en", now)
			m.Setup = Setup{Path: SetupPath{SetupItem: SetupItem{State: SetupUnavailable}},
				Agent: SetupAgent{SetupItem: SetupItem{State: SetupUnavailable}}, Tmux: SetupTmux{SetupItem: SetupItem{State: SetupUnavailable}}}
			return m
		})
		tt.Frame()
		if _, ok := tt.Find(tx.SettingsSetupOffline()); !ok {
			t.Errorf("no %q in %q", tx.SettingsSetupOffline(), tt.Texts())
		}
	})
	if got := tmuxLineOption("set -as terminal-features 'xterm*:extkeys'"); got != "terminal-features" {
		t.Errorf("option %q", got)
	}
}

// TestAgentEnable checks "Enable Phroura for <agent>" on an agent's page
// (§11.4): folded, a line of its directories and its buttons; unfolded, its
// directories and changes; its buttons acting on this agent only, and Codex's
// approval and what undoing leaves alone.
func TestAgentEnable(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		kind      string
		has, lack []string
		click     string
		want      Action
	}{
		{AgentClaude, []string{tx.SettingsAgentEnable("Claude Code"), tx.SetupWhereMany(6), tx.SetupWhereCreate(13), tx.SetupView(),
			tx.SetupMkdirs("~/.claude/skills/, ~/.claude/skills/phroura/"), "~/.claude-work", tx.SetupDirMissing()},
			[]string{tx.SetupUndo(), tx.SetupEachEvent(5), "You run in a terminal the user watches."},
			tx.SetupAgentEnable(), Action{Kind: DoSetupAgent, Agent: AgentClaude}},
		{AgentCodex, []string{tx.SetupApproveCodex(), tx.SetupKeepPosition("Stop"), tx.SetupLines(40, 48), tx.SetupCodexUndoNote(),
			tx.SetupWhereDeleteLine(1), tx.SetupRecheck()},
			[]string{tx.SetupAgentEnable()},
			tx.SetupUndo(), Action{Kind: DoSetupAgentRemove, Agent: AgentCodex}},
		{proto.AgentPi, []string{tx.SetupConflictPiExtension(), tx.SetupDirConflict()}, nil,
			tx.SetupAgentEnable(), Action{Kind: DoSetupAgent, Agent: proto.AgentPi}},
	} {
		var got []Action
		tt, m, _ := run(t, func(now time.Time) *Model {
			m := agentsModel(t, "en", now)
			m.Settings.AgentOpen = tc.kind
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		// The agent's whole page, to click its buttons at the bottom.
		tt.SetSize(1440, 2400)
		tt.Frame()
		name := m.Settings.AgentOpen
		item := tx.SettingsAgentEnable(AgentInfoOf(name).Name)
		if strings.Contains(strings.Join(tt.Texts(), "\n"), tx.SetupButtonFor(tx.SetupView(), item)) {
			t.Errorf("%s: the files show before View changes", name)
		}
		uitest.Save(t, tt, "agent-enable-"+name+"-folded")
		viewChanges(t, tt, tx, item)
		uitest.Save(t, tt, "agent-enable-"+name)
		for _, s := range tc.has {
			if _, ok := tt.Find(s); !ok {
				t.Errorf("%s: no %q in %q", name, s, tt.Texts())
			}
		}
		for _, s := range tc.lack {
			if _, ok := tt.Find(s); ok {
				t.Errorf("%s: shows %q", name, s)
			}
		}
		if err := tt.Click(tc.click); err != nil {
			t.Fatal(name, err)
		}
		tt.Frame()
		if !slices.Equal(got, []Action{tc.want}) {
			t.Errorf("%s: actions %v, want %v", name, got, tc.want)
		}
	}
}

// TestAgentChangesFold: on an agent's page the block's files fold behind
// View changes (ADR-0105), and each file's changes to its head (ADR-0064).
// View unfolds that file alone and turns into Hide; the folders made and what
// undoing keeps show folded too.
func TestAgentChangesFold(t *testing.T) {
	tx := locales.In("en")
	enable := tx.SettingsAgentEnable("Claude Code")
	hooks, skill := "~/.claude/settings.json", "~/.claude/skills/phroura/SKILL.md"
	events := "SessionStart · UserPromptSubmit · PostToolUse · Notification · Stop"
	tt, m, _ := run(t, func(now time.Time) *Model { return agentsModel(t, "en", now) })
	tt.SetSize(1440, 2400)
	tt.Frame()
	shows := func(s string) bool { _, ok := tt.Find(s); return ok }
	viewChanges(t, tt, tx, enable)
	for _, s := range []string{tx.SetupEachEvent(5), events, "You run in a terminal the user watches."} {
		if shows(s) {
			t.Errorf("folded, yet shows %q", s)
		}
	}
	if !shows(tx.SetupButtonFor(tx.SettingsHideChanges(), enable)) {
		t.Errorf("View changes did not turn into Hide changes: %q", tt.Texts())
	}
	unfold(t, tt, tx, enable, hooks)
	for _, s := range []string{tx.SetupEachEvent(5), events, tx.SetupAtLine(61), tx.SetupButtonFor(tx.SetupHide(), enable+" · "+hooks)} {
		if !shows(s) {
			t.Errorf("unfolded, no %q in %q", s, tt.Texts())
		}
	}
	if shows("You run in a terminal the user watches.") {
		t.Error("View unfolded another file too")
	}
	unfold(t, tt, tx, enable, skill)
	if !shows("You run in a terminal the user watches.") {
		t.Errorf("View did not unfold the description file: %q", tt.Texts())
	}
	if err := tt.Click(tx.SetupButtonFor(tx.SetupHide(), enable+" · "+hooks)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if shows(tx.SetupEachEvent(5)) || !shows("You run in a terminal the user watches.") {
		t.Errorf("Hide folded the wrong file: %q", tt.Texts())
	}

	// Undoing keeps one of Codex's hooks: its reason shows while folded.
	m.Settings.AgentOpen = AgentCodex
	tt.Frame()
	tt.Frame()
	viewChanges(t, tt, tx, tx.SettingsAgentEnable("Codex"))
	for _, s := range []string{tx.SetupKeepPosition("Stop"), tx.SetupLines(40, 48), tx.SetupRmdirs("~/.codex/rules/")} {
		if !shows(s) {
			t.Errorf("Codex folded: no %q in %q", s, tt.Texts())
		}
	}
	// Each page's blocks are its own: Claude's unfolded file is not Codex's.
	for _, s := range []string{"/hooks/SessionStart", strings.TrimSuffix(fixCodexNotify, "\n")} {
		if shows(s) {
			t.Errorf("Codex's page shows %q unfolded", s)
		}
	}
}

// viewChanges clicks View changes in the block named item (ADR-0105).
func viewChanges(t *testing.T, tt *ui.Tester, tx locales.Messages, item string) {
	t.Helper()
	if err := tt.Click(tx.SetupButtonFor(tx.SettingsViewChanges(), item)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

// unfold clicks View on the head of the file at path, in the block named
// item of an agent's page, its changes already shown.
func unfold(t *testing.T, tt *ui.Tester, tx locales.Messages, item, path string) {
	t.Helper()
	if err := tt.Click(tx.SetupButtonFor(tx.SetupView(), item+" · "+path)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

// TestAgentStatusline: Claude Code's status line block (ADR-0037) writes
// and undoes its own targets, apart from enabling the agent; the user's
// command is never shown, and Codex's page has no such block.
func TestAgentStatusline(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		setup  func() Setup
		button string
		want   Action
	}{
		{firstSetup, tx.SetupAgentEnable(), Action{Kind: DoSetupStatusline, Agent: AgentClaude}},
		{doneSetup, tx.SetupUndo(), Action{Kind: DoSetupStatuslineRemove, Agent: AgentClaude}},
	} {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := agentsModel(t, "en", now)
			m.Setup = tc.setup()
			m.Setup.Visible = false
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.SetSize(1440, 2400)
		tt.Frame()
		if _, ok := tt.Find(tx.SettingsStatuslineTitle()); !ok {
			t.Fatalf("no status line block: %q", tt.Texts())
		}
		if err := tt.Click(tx.SetupButtonFor(tc.button, tx.SettingsStatuslineTitle())); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !slices.Equal(got, []Action{tc.want}) {
			t.Errorf("actions %v, want %v", got, tc.want)
		}
	}
	tt, m, _ := run(t, func(now time.Time) *Model { return agentsModel(t, "en", now) })
	m.Settings.AgentOpen = AgentCodex
	tt.SetSize(1440, 2400)
	tt.Frame()
	if _, ok := tt.Find(tx.SettingsStatuslineTitle()); ok {
		t.Error("Codex shows the status line block")
	}
}

func TestSetupNewNotes(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			tx := locales.In(locale)
			for _, tc := range []struct {
				state SetupState
				note  SetupNote
				text  string
			}{
				{SetupSkipped, SetupNoteAgentNotRun, tx.SetupAgentNotRun()},
				{SetupConflict, SetupNoteNamedHooksConflict, tx.SetupConflictNamedHooks()},
			} {
				a := SetupAgent{Targets: []SetupTarget{{SetupFile: SetupFile{Agent: proto.AgentAgy, SetupItem: SetupItem{State: tc.state}, Note: tc.note}}}}
				notes := setupAgentNotes(tx, a, proto.AgentAgy)
				if !slices.Equal(notes, []string{tc.text}) {
					t.Fatalf("notes: %v", notes)
				}
			}
			tt := uitest.New(t, uitest.Env{Locale: locale}, 600, 160, func(c *ui.Context, tok *theme.Tokens) {
				ui.Column(c).Padding(theme.Space(4)).Gap(theme.Space(3)).Children(func() {
					para(c, tx.SetupAgentNotRun(), tok.Type.Small, tok.Color.TextSecondary)
					para(c, tx.SetupConflictNamedHooks(), tok.Type.Small, tok.Color.TextSecondary)
				})
			})
			uitest.Save(t, tt, "setup-new-notes-"+locale)
		})
	}
}
