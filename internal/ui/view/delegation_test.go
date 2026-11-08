package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// delegationVerdicts are a delegation in each verdict (ADR-0027), as its row
// would have it.
var delegationVerdicts = []widget.SessionVerdict{
	widget.SessionVerdictDone, widget.SessionVerdictClaimed, widget.SessionVerdictUnmet, widget.SessionVerdictNeedsUser,
	widget.SessionVerdictPartial, widget.SessionVerdictQuestion, widget.SessionVerdictFailed, widget.SessionVerdictNoReport,
	widget.SessionVerdictNoReply, widget.SessionVerdictInterrupted, widget.SessionVerdictCrashed, widget.SessionVerdictClosed,
}

// delegationModel is the main model with a parent agent's session and its
// delegations under it: one in its third round that says it is done, one
// waiting for the user, and two results nobody picked up.
func delegationModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	g := &m.Groups[0]
	parent := g.Sessions[0].Name
	// Idle: a running parent shows its spinner, and picks its results up itself.
	g.Sessions[0].Unclaimed, g.Sessions[0].State, g.Sessions[0].Updated = 2, widget.SessionIdle, false
	g.Sessions = append(g.Sessions[:1], append([]widget.Session{
		{Name: "ph-atlas-5", Child: "auth", Preset: "impl", Parent: parent, Icon: icons.Claude, State: widget.SessionIdle, Updated: true,
			Status: "Claude Code", Round: 3, Verdict: widget.SessionVerdictClaimed},
		{Name: "ph-atlas-6", Child: "docs", Preset: "impl", Parent: parent, Icon: icons.OpenAI, State: widget.SessionWaiting,
			Round: 1, Verdict: widget.SessionVerdictNeedsUser},
	}, g.Sessions[1:]...)...)
	return m
}

// delegationSheet shows the parent's rows as the left column has them, and an
// overview card for each verdict on the terminal island's ground.
func delegationSheet(c *ui.Context, t *theme.Tokens, m *Model) {
	sc := t.SessionCard
	ui.Row(c).Fill().Background(t.Color.Base).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c.Key("rows")).Width(t.Layout.Sidebar.Default).Shrink(0).Padding(theme.Space(2)).Gap(theme.Space(.5)).Children(func() {
			for _, s := range m.Groups[0].Sessions[:3] {
				widget.SessionRow(c.Key(s.Name), s, false, nil)
			}
		})
		ui.Box(c.Key("cards")).Grow(1).Shrink(1).Background(t.TerminalIsland.Background).Padding(sc.Inset).Children(func() {
			ui.Row(c).Wrap().Gap(sc.Gap).Children(func() {
				for i, v := range delegationVerdicts {
					s := widget.Session{Name: "ph-atlas-" + itoa(10+i), Child: "auth", Icon: icons.Claude, State: widget.SessionIdle,
						Status: "Claude Code", Round: 1 + i%3, Verdict: v}
					switch v {
					case widget.SessionVerdictNeedsUser:
						s.State, s.Status = widget.SessionWaiting, ""
					case widget.SessionVerdictCrashed:
						s.State, s.Status = widget.SessionError, ""
					case widget.SessionVerdictClosed:
						s.State, s.Status = widget.SessionShell, ""
					}
					ui.Box(c.Key(s.Name)).Size(sc.MinWidth, sc.Height).Children(func() {
						widget.SessionCard(c, s, widget.SessionCardOptions{}).Fill()
					})
				}
			})
		})
	})
}
