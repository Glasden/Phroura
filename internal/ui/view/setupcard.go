package view

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// setupCard is the first setup card at the top of the activity stream
// (§9.13): neutral, not the accent, for it is no agent's request. It
// belongs to the host, so it shows in every session's stream.
func setupCard(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Setup
	ui.Column(c.Key("setup-card")).Padding(theme.Space(3)).Gap(theme.Space(3)).Radius(t.Card.Radius).
		Background(t.Card.Background).Border(1, t.Color.Hairline).Children(func() {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			icon(c, icons.Settings, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.SetupTitle(), t.Type.BodyStrong, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
			if widget.Button(c, widget.Ghost, tx.SetupDismiss(), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoSetupDismiss})
			}
		})
		setupItems(c, t, m, s)
	})
}

// setupItems are the three items, a hairline between them: the card's,
// and the settings' Terminal group's (§11.2).
func setupItems(c *ui.Context, t *theme.Tokens, m *Model, s *Setup) {
	first := true
	sep := func() {
		if !first {
			ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		}
		first = false
	}
	sep()
	setupPathItem(c.Key("setup-path"), t, m, s)
	sep()
	setupAgentItem(c.Key("setup-agent"), t, m, s)
	if s.Tmux.State != SetupUnavailable {
		sep()
		setupTmuxItem(c.Key("setup-tmux"), t, m, s)
	}
}

// setupItem lays out an item: its state's mark, its name and what it does
// under it, the button or the result at the right, and more below.
func setupItem(c *ui.Context, t *theme.Tokens, state SetupState, name string, desc func(), right func(), more func()) {
	ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Height(t.Type.BodyStrong.Size * 1.5).Shrink(0).Center().Children(func() { setupMark(c, t, state) })
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				text(c, name, t.Type.BodyStrong, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
				right()
			})
			desc()
			if more != nil {
				more()
			}
		})
	})
}

// setupMark is an item's state at its left: a spinner while it works, a
// Success dot when done, Danger when it failed, Warning for a conflict,
// a hollow ring while it waits for the user, here or in an agent, or does
// not apply.
func setupMark(c *ui.Context, t *theme.Tokens, state SetupState) {
	switch state {
	case SetupChecking, SetupApplying:
		widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
	case SetupComplete:
		dot(c, 7, t.Color.Success)
	case SetupFailed:
		dot(c, 7, t.Color.Danger)
	case SetupConflict:
		dot(c, 7, t.Color.Warning)
	default:
		ringDot(c, 7, t.Color.TextMuted)
	}
}

// setupResult is the result at an item's right, in words.
func setupResult(c *ui.Context, t *theme.Tokens, s string) {
	text(c, s, t.Type.Small, t.Color.TextSecondary).Shrink(0)
}

// setupNote is a line under an item's name.
func setupNote(c *ui.Context, t *theme.Tokens, s string) {
	para(c, s, t.Type.Small, t.Color.TextMuted)
}

// setupFailure says why an item failed, from a fixed set: never the
// server's words (AGENTS.md invariant 3).
func setupFailure(tx locales.Messages, f SetupFailure) string {
	switch f {
	case SetupFailureRetryable:
		return tx.SetupFailRetryable()
	case SetupFailureTimeout:
		return tx.SetupFailTimeout()
	case SetupFailureIO:
		return tx.SetupFailIO()
	case SetupFailureReport:
		return tx.SetupFailReport()
	case SetupFailureDirectories:
		return tx.SetupFailDirectories()
	case SetupFailureConflict:
		return tx.SetupFailConflict()
	}
	return tx.SetupFailConfiguration()
}

// setupWorking is the result while an item works.
func setupWorking(tx locales.Messages, state SetupState) string {
	if state == SetupApplying {
		return tx.SetupApplying()
	}
	return tx.SetupChecking()
}

// setupRecheck is the "Check again" button after a failure.
func setupRecheck(c *ui.Context, m *Model, s *Setup) {
	tx := locales.In(c.Locale())
	if widget.Button(c, widget.Ghost, tx.SetupRecheck(), widget.Compact(), widget.Disabled(s.Busy)).Shrink(0).Clicked() {
		m.do(Action{Kind: DoSetupRecheck})
	}
}

// rcNames writes the files in state as "~/.bashrc, ~/.zshrc".
func rcNames(tx locales.Messages, files []SetupFile, state SetupState) string {
	var out []string
	for _, f := range files {
		if f.State == state {
			out = append(out, textsafe.MiddlePath(textsafe.Line(f.Path, 512), 44))
		}
	}
	return strings.Join(out, tx.ListSeparator())
}

// options are the tmux options its files list, once each.
func (x SetupTmux) options() []string {
	var out []string
	for _, f := range x.Files {
		for _, o := range f.Options {
			if !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
	}
	return out
}

// setupPathItem is "Add to PATH" (protocol §3 rule 5).
func setupPathItem(c *ui.Context, t *theme.Tokens, m *Model, s *Setup) {
	tx := locales.In(c.Locale())
	p := s.Path
	setupItem(c, t, p.State, tx.SetupPathTitle(), func() {
		switch p.State {
		case SetupPending:
			setupNote(c, t, tx.SetupPathPending(rcNames(tx, p.Files, SetupPending)))
		case SetupComplete:
			if p.Added {
				setupNote(c, t, tx.SetupPathReopen())
			} else {
				setupNote(c, t, tx.SetupPathDone())
			}
		case SetupNoRC:
			setupNote(c, t, tx.SetupPathNoRC())
		case SetupFailed, SetupConflict:
			setupNote(c, t, setupFailure(tx, p.Failure))
		default:
			setupNote(c, t, tx.SetupPathAbout())
		}
	}, func() {
		switch p.State {
		case SetupPending:
			if widget.Button(c, widget.Secondary, tx.SetupPathAdd(), widget.Compact(), widget.Disabled(s.Busy)).Shrink(0).Clicked() {
				m.do(Action{Kind: DoSetupPath})
			}
		case SetupChecking, SetupApplying:
			setupResult(c, t, setupWorking(tx, p.State))
		case SetupComplete:
			setupResult(c, t, tx.SetupPathAdded())
		case SetupFailed:
			setupRecheck(c, m, s)
		}
	}, nil)
}

// setupDir is one configuration directory of the agent item: an agent's
// directory and the worst state of its targets.
type setupDir struct {
	agent, dir string
	state      SetupState
}

// setupDirs groups the targets by directory, in their order, each with its
// worst state: failed, conflict, pending, awaiting approval, skipped, then
// complete. Before the first report the directories to check stand alone.
func setupDirs(a SetupAgent) []setupDir {
	rank := map[SetupState]int{SetupFailed: 0, SetupConflict: 1, SetupPending: 2, SetupUntrusted: 3, SetupSkipped: 4, SetupComplete: 5}
	var out []setupDir
	at := map[string]int{}
	for _, tg := range a.Targets {
		key := tg.Agent + "\x00" + tg.Directory
		i, ok := at[key]
		if !ok {
			at[key] = len(out)
			out = append(out, setupDir{agent: tg.Agent, dir: tg.Directory, state: tg.State})
			continue
		}
		if r, ok := rank[tg.State]; ok && r < rank[out[i].state] {
			out[i].state = tg.State
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, d := range a.Dirs {
		out = append(out, setupDir{agent: d.Agent, dir: d.Dir, state: a.State})
	}
	return out
}

// setupAgentItem is "Enable Phroura for agents" (protocol §7.6): a line
// for each configuration directory, with its result.
func setupAgentItem(c *ui.Context, t *theme.Tokens, m *Model, s *Setup) {
	tx := locales.In(c.Locale())
	a := s.Agent
	setupItem(c, t, a.State, tx.SetupAgentTitle(), func() {
		switch a.State {
		case SetupFailed:
			setupNote(c, t, setupFailure(tx, a.Failure))
		default:
			setupNote(c, t, tx.SetupAgentAbout())
		}
	}, func() {
		switch {
		case a.State == SetupChecking || a.State == SetupApplying:
			setupResult(c, t, setupWorking(tx, a.State))
		case a.NeedsAction:
			if widget.Button(c, widget.Secondary, tx.SetupAgentEnable(), widget.Compact(), widget.Disabled(s.Busy)).Shrink(0).Clicked() {
				m.do(Action{Kind: DoSetupAgent})
			}
		case a.State == SetupComplete:
			setupResult(c, t, tx.SetupAgentEnabled())
		case a.State == SetupFailed || a.State == SetupUntrusted:
			// Approval happens in the agent, out of Phroura's sight: the
			// user comes back to say it is done.
			setupRecheck(c, m, s)
		}
	}, func() {
		dirs := setupDirs(a)
		if len(dirs) == 0 {
			return
		}
		ui.Column(c).Gap(theme.Space(1)).Padding(theme.Space(1), 0, 0, 0).Children(func() {
			for i, d := range dirs {
				setupDirRow(c.Key(i), t, d)
			}
		})
		for _, note := range setupAgentNotes(tx, a) {
			setupNote(c, t, note)
		}
	})
}

// setupConflicts say what holds a file the user has to sort out, by agent
// and target kind (protocol §7.6); other conflicts get the generic note.
var setupConflicts = map[[2]string]func(locales.Messages) string{
	{proto.AgentCodex, proto.SetupNotify}: locales.Messages.SetupConflictCodexNotify,
	{proto.AgentCodex, proto.SetupHooks}:  locales.Messages.SetupConflictCodexHooks,
	{proto.AgentPi, proto.SetupHooks}:     locales.Messages.SetupConflictPiExtension,
}

// setupApprovals say where an agent approves what was written for it.
var setupApprovals = map[string]func(locales.Messages) string{
	proto.AgentCodex: locales.Messages.SetupApproveCodex,
}

// setupAgentNotes are what the agent item's targets ask of the user, once
// each, in the targets' order: conflicts first, then approvals.
func setupAgentNotes(tx locales.Messages, a SetupAgent) []string {
	var conflicts, approvals []string
	for _, tg := range a.Targets {
		switch tg.State {
		case SetupConflict:
			note := tx.SetupFailConflict()
			if f, ok := setupConflicts[[2]string{tg.Agent, tg.Kind}]; ok {
				note = f(tx)
			}
			if !slices.Contains(conflicts, note) {
				conflicts = append(conflicts, note)
			}
		case SetupUntrusted:
			note := tx.SetupApproveAgent(AgentInfoOf(tg.Agent).Name)
			if f, ok := setupApprovals[tg.Agent]; ok {
				note = f(tx)
			}
			if !slices.Contains(approvals, note) {
				approvals = append(approvals, note)
			}
		}
	}
	return append(conflicts, approvals...)
}

// setupDirRow is one directory: the agent's mark, the path, its result.
func setupDirRow(c *ui.Context, t *theme.Tokens, d setupDir) {
	tx := locales.In(c.Locale())
	glyph := AgentInfoOf(d.agent).Icon
	ui.Row(c).Height(t.Height.Compact).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		icon(c, glyph, t.Icon.Small, t.Color.TextMuted)
		mono(c, t, textsafe.MiddlePath(textsafe.Line(d.dir, 512), 44), t.Type.Caption, t.Color.TextSecondary).
			Grow(1).Shrink(1).MinWidth(0)
		label, col := "", t.Color.TextMuted
		switch d.state {
		case SetupComplete:
			label, col = tx.SetupDirEnabled(), t.Color.TextSecondary
		case SetupPending:
			label = tx.SetupDirUpdate()
		case SetupUntrusted:
			label = tx.SetupDirApprove()
		case SetupSkipped:
			label = tx.SetupDirMissing()
		case SetupConflict:
			label, col = tx.SetupDirConflict(), t.Color.TextSecondary
		case SetupFailed:
			label, col = tx.SetupDirFailed(), t.Color.TextSecondary
		}
		switch d.state {
		case SetupConflict:
			dot(c, 6, t.Color.Warning)
		case SetupFailed:
			dot(c, 6, t.Color.Danger)
		}
		if label != "" {
			text(c, label, t.Type.Caption, col).Shrink(0)
		}
	})
}

// setupTmuxItem is the recommended tmux configuration (ADR-0007): the file
// the block goes in, the five lines with a copy button, and "Write". Once
// the server has answered, a mark before each line says which are in
// effect, or which the user's configuration sets otherwise.
func setupTmuxItem(c *ui.Context, t *theme.Tokens, m *Model, s *Setup) {
	tx := locales.In(c.Locale())
	x := s.Tmux
	file := "~/.tmux.conf"
	if len(x.Files) > 0 {
		file = x.Files[0].Path
	}
	file = textsafe.MiddlePath(textsafe.Line(file, 512), 44)
	setupItem(c, t, x.State, tx.SetupTmuxTitle(), func() {
		switch x.State {
		case SetupPending:
			setupNote(c, t, tx.SetupTmuxPending(file))
		case SetupComplete:
			if x.Written {
				setupNote(c, t, tx.SetupTmuxReopen())
			} else {
				setupNote(c, t, tx.SetupTmuxConfigured(file))
			}
		case SetupConflict:
			setupNote(c, t, tx.SetupTmuxConflictNote(strings.Join(x.options(), tx.ListSeparator())))
		case SetupFailed:
			setupNote(c, t, setupFailure(tx, x.Failure))
		default:
			setupNote(c, t, tx.SetupTmuxAbout())
		}
	}, func() {
		switch x.State {
		case SetupPending:
			if widget.Button(c, widget.Secondary, tx.SetupTmuxWrite(), widget.Compact(), widget.Disabled(s.Busy)).Shrink(0).Clicked() {
				m.do(Action{Kind: DoSetupTmux})
			}
		case SetupChecking, SetupApplying:
			setupResult(c, t, setupWorking(tx, x.State))
		case SetupComplete:
			setupResult(c, t, tx.SetupTmuxDone())
		case SetupConflict:
			setupResult(c, t, tx.SetupTmuxConflict())
		case SetupFailed:
			setupRecheck(c, m, s)
		}
	}, func() {
		marked := x.State == SetupConflict || x.State == SetupPending && len(x.options()) > 0
		ui.Row(c).Padding(theme.Space(2), theme.Space(1), theme.Space(2), theme.Space(2.5)).Gap(theme.Space(2)).
			AlignItems(ui.Start).Radius(t.Radius.Md).Background(t.Card.Params).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
				for i, line := range strings.Split(s.TmuxConfig, "\n") {
					if marked {
						setupTmuxLine(c.Key(i), t, x, line)
					} else {
						mono(c.Key(i), t, line, t.Type.Caption, t.Color.TextSecondary)
					}
				}
			})
			if widget.IconButton(c, icons.Copy, tx.SetupCopy(), widget.Compact()).Shrink(0).Clicked() {
				c.WriteClipboard(s.TmuxConfig + "\n")
			}
		})
	})
}

// setupTmuxLine is a line of the tmux configuration with its mark: a
// Success dot when in effect and a ring when "Write" will set it; in a
// conflict, a Warning dot on the options set otherwise and none on the
// rest, whose state the server did not say. The lines to act on are the
// brighter ones.
func setupTmuxLine(c *ui.Context, t *theme.Tokens, x SetupTmux, line string) {
	tx := locales.In(c.Locale())
	listed := slices.Contains(x.options(), tmuxLineOption(line))
	label, col := "", t.Color.TextSecondary
	switch {
	case x.State == SetupConflict && listed:
		label = tx.SetupTmuxConflict()
	case x.State == SetupPending && listed:
		label, col = tx.SetupTmuxNotYet(), t.Color.Text
	case x.State == SetupPending:
		label, col = tx.SetupTmuxDone(), t.Color.TextMuted
	}
	name := line
	if label != "" {
		name = tx.SetupTmuxLine(line, label)
	}
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Label(name).Children(func() {
		ui.Box(c).Size(6, 6).Shrink(0).Children(func() {
			switch {
			case x.State == SetupConflict && listed:
				dot(c, 6, t.Color.Warning)
			case x.State == SetupPending && listed:
				ringDot(c, 6, t.Color.TextMuted)
			case x.State == SetupPending:
				dot(c, 6, t.Color.Success)
			}
		})
		mono(c, t, line, t.Type.Caption, col).Grow(1).Shrink(1).MinWidth(0)
	})
}

// tmuxLineOption is the option a configuration line sets: the first word
// after "set" that is not a flag.
func tmuxLineOption(line string) string {
	f := strings.Fields(line)
	for i := 1; i < len(f); i++ {
		if !strings.HasPrefix(f[i], "-") {
			return f[i]
		}
	}
	return ""
}

// setupLeft counts the items the card still asks of the user, for the
// activity bar.
func (s *Setup) setupLeft() int {
	n := 0
	for _, st := range []SetupState{s.Path.State, s.Agent.State, s.Tmux.State} {
		if st == SetupPending || st == SetupFailed || st == SetupConflict || st == SetupUntrusted {
			n++
		}
	}
	return n
}
