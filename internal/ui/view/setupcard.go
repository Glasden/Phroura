package view

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// setupCard is the first setup card at the top of the activity stream
// (§9.13): neutral, not the accent, for it is no agent's request. It
// belongs to the host, so it shows in every session's stream. It only
// reminds: each item opens the settings where its changes are shown,
// written and undone (ADR-0010).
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
		sep := func() { ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline) }
		sep()
		cardPath(c.Key("setup-path"), t, m)
		sep()
		cardAgents(c.Key("setup-agent"), t, m)
		if s.Tmux.State != SetupUnavailable {
			sep()
			cardTmux(c.Key("setup-tmux"), t, m)
		}
	})
}

// cardItem lays out an item of the card: its state's mark, its name and a
// sentence under it, "Open settings" or the result at the right, and more
// below.
func cardItem(c *ui.Context, t *theme.Tokens, state SetupState, name, note string, right func(), more func()) {
	ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Height(t.Type.BodyStrong.Size * 1.5).Shrink(0).Center().Children(func() { setupMark(c, t, state) })
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				text(c, name, t.Type.BodyStrong, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
				right()
			})
			if note != "" {
				para(c, note, t.Type.Small, t.Color.TextMuted)
			}
			if more != nil {
				more()
			}
		})
	})
}

// cardRight is what an item shows at its right: working while checked,
// "Check again" after a failure, "Open settings" while it waits for the
// user, else its result.
func cardRight(c *ui.Context, t *theme.Tokens, m *Model, state SetupState, item, done string, open func()) {
	tx := locales.In(c.Locale())
	switch state {
	case SetupChecking, SetupApplying:
		setupResult(c, t, setupWorking(tx, &m.Setup, state))
	case SetupFailed:
		setupRecheck(c, m, &m.Setup)
	case SetupPending, SetupConflict, SetupUntrusted:
		if widget.Button(c, widget.Secondary, tx.SetupGoSettings(), widget.Compact()).
			Label(tx.SetupButtonFor(tx.SetupGoSettings(), item)).Shrink(0).Clicked() {
			open()
		}
	case SetupComplete:
		setupResult(c, t, done)
	}
}

// openSettings goes to a group of the settings and scrolls to what to see
// (§9.13): the user's own navigation, so it may change the page.
func openSettings(m *Model, group int, what string) {
	m.Page, m.Settings.Group, m.Settings.Reveal = PageSettings, group, what
}

// cardPath is "Add to PATH" on the card.
func cardPath(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	p := m.Setup.Path
	note := ""
	switch p.State {
	case SetupPending:
		note = tx.SetupPathMissing()
	case SetupComplete:
		if p.Added {
			note = tx.SetupPathReopen()
		}
	case SetupNoRC:
		note = tx.SetupPathNoRC()
	case SetupFailed, SetupConflict:
		note = setupFailure(tx, p.Failure)
	}
	cardItem(c, t, p.State, tx.SetupPathTitle(), note, func() {
		cardRight(c, t, m, p.State, tx.SetupPathTitle(), tx.SetupPathAdded(), func() { openSettings(m, setTerminal, revealPath) })
	}, nil)
}

// cardAgents is "Enable Phroura for agents" on the card: a line for each
// agent setup knows, with its worst state over its directories.
func cardAgents(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	a := m.Setup.Agent
	note := ""
	if a.State == SetupFailed {
		note = setupFailure(tx, a.Failure)
	}
	kinds := setupKinds(a)
	cardItem(c, t, a.State, tx.SetupAgentTitle(), note, func() {
		cardRight(c, t, m, a.State, tx.SetupAgentTitle(), tx.SetupAgentEnabled(), func() {
			openSettings(m, setAgents, revealAgent)
			for _, k := range kinds {
				if needsUser(agentSetupOf(a, k).State) {
					if i := slices.IndexFunc(m.Settings.Agents, func(x Agent) bool { return x.Kind == k }); i >= 0 {
						m.Settings.AgentTab = i
					}
					break
				}
			}
		})
	}, func() {
		if len(kinds) == 0 {
			return
		}
		ui.Column(c).Gap(theme.Space(.5)).Padding(theme.Space(1), 0, 0, 0).Children(func() {
			for _, k := range kinds {
				cardAgentRow(c.Key(k), t, k, agentSetupOf(a, k))
			}
		})
	})
}

// setupKinds are the agents of the agent item, in setup's order.
func setupKinds(a SetupAgent) []string {
	var kinds []string
	for _, spec := range proto.SetupAgents() {
		if slices.ContainsFunc(a.Dirs, func(d SetupDir) bool { return d.Agent == spec.Kind }) ||
			slices.ContainsFunc(a.Targets, func(tg SetupTarget) bool { return tg.Agent == spec.Kind }) {
			kinds = append(kinds, spec.Kind)
		}
	}
	return kinds
}

// needsUser reports whether a state waits for the user: in the settings,
// or in an agent.
func needsUser(s SetupState) bool {
	return s == SetupPending || s == SetupFailed || s == SetupConflict || s == SetupUntrusted
}

// cardAgentRow is an agent on the card: its mark, its name, its state;
// enabled and not installed dimmed.
func cardAgentRow(c *ui.Context, t *theme.Tokens, kind string, g agentSetup) {
	tx := locales.In(c.Locale())
	info := AgentInfoOf(kind)
	label := agentStateLabel(tx, g.State, g.Updates)
	col := t.Color.TextSecondary
	if g.State == SetupComplete || g.State == SetupSkipped || g.State == SetupChecking {
		col = t.Color.TextMuted
	}
	ui.Row(c).Height(t.Height.Compact).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		icon(c, info.Icon, t.Icon.Small, t.Color.TextMuted)
		text(c, info.Name, t.Type.Small, col).Grow(1).Shrink(1).MinWidth(0)
		switch g.State {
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

// cardTmux is the recommended tmux configuration on the card.
func cardTmux(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	x := m.Setup.Tmux
	note := ""
	switch x.State {
	case SetupPending:
		note = tx.SetupTmuxLeft(max(1, len(x.options())))
	case SetupConflict:
		note = tx.SetupFailConflict()
	case SetupComplete:
		if x.Written {
			note = tx.SetupTmuxReopen()
		}
	case SetupFailed:
		note = setupFailure(tx, x.Failure)
	}
	cardItem(c, t, x.State, tx.SetupTmuxTitle(), note, func() {
		cardRight(c, t, m, x.State, tx.SetupTmuxTitle(), tx.SetupTmuxDone(), func() { openSettings(m, setTerminal, revealTmux) })
	}, nil)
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

// setupWorking is the state in words while checking, writing or undoing.
func setupWorking(tx locales.Messages, s *Setup, state SetupState) string {
	if state != SetupApplying {
		return tx.SetupChecking()
	}
	switch s.Run.Kind {
	case DoSetupPathRemove, DoSetupAgentRemove, DoSetupTmuxRemove, DoSetupStatuslineRemove:
		return tx.SetupUndoing()
	}
	return tx.SetupWriting()
}

// setupRecheck is the "Check again" button after a failure.
func setupRecheck(c *ui.Context, m *Model, s *Setup) {
	tx := locales.In(c.Locale())
	if widget.Button(c, widget.Ghost, tx.SetupRecheck(), widget.Compact(), widget.Disabled(s.Busy)).Shrink(0).Clicked() {
		m.do(Action{Kind: DoSetupRecheck})
	}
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

// setupTmuxLine is a line of the recommended tmux configuration in a
// conflict: a Warning dot on the options set otherwise and none on the
// rest, whose state the server did not say.
func setupTmuxLine(c *ui.Context, t *theme.Tokens, x SetupTmux, line string) {
	tx := locales.In(c.Locale())
	listed := slices.Contains(x.options(), tmuxLineOption(line))
	name := line
	if listed {
		name = tx.SetupTmuxLine(line, tx.SetupTmuxConflict())
	}
	ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Label(name).Children(func() {
		ui.Box(c).Size(6, 6).Shrink(0).Children(func() {
			if listed {
				dot(c, 6, t.Color.Warning)
			}
		})
		mono(c, t, line, t.Type.Caption, t.Color.TextSecondary).Grow(1).Shrink(1).MinWidth(0)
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
		if needsUser(st) {
			n++
		}
	}
	return n
}
