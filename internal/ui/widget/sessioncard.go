package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// SessionCardOptions are what a card shows beyond its Session.
type SessionCardOptions struct {
	// Selected marks the member its stack would show in its tabs.
	Selected bool
	// Ended says its tmux session is gone, and NoSlot that the server refused
	// its terminal: the row of the left column cannot say either.
	Ended, NoSlot bool
	// Server names its server while the window has several (ADR-0089 §8),
	// made safe: before the title in TextMuted.
	Server string
}

// SessionCard builds a member's card in a stack's overview (docs/DESIGN.md §2.3,
// ADR-0017), a button: the agent's mark, the title, the tmux session's name when
// the title is another, and the state in a word beside the marker of its row
// (§9.2). Only a card that needs the user has anything of the accent. Build it in
// an element keyed by its session, as SessionRow.
//
// What comes from the server and the agent is made safe for display, as on the row.
func SessionCard(c *ui.Context, s Session, o SessionCardOptions) ui.Element {
	t := theme.Of(c)
	sc := t.SessionCard
	msgs := locales.In(c.Locale())
	title := textsafe.Line(s.DisplayName(), 200)
	name := textsafe.Line(s.Name, 200)
	word, tone := sessionCardWord(t, msgs, s, o)
	mark := s.Icon
	if mark == 0 {
		mark = icons.SquareTerminal
	}
	label := title + " · " + word
	if o.Server != "" {
		label = o.Server + " · " + label
	}
	card := ui.ButtonBase(c).Column().Label(label).Tooltip(sessionTip(msgs, s, c.Now())).
		Padding(sc.Padding).Gap(t.Space(2)).Radius(sc.Radius).AlignItems(ui.Stretch).Justify(ui.SpaceBetween).
		Transition(t.Motion.Colors())
	st := ui.Local(card, sessionKey{}, func() sessionRowState { return sessionRowState{} })
	if !st.seen || st.state != s.State {
		st.seen, st.state, st.since = true, s.State, c.Now()
	}
	bg, border := sc.Background, sc.Border
	if card.Hovered() {
		bg = sc.Hover
	}
	if o.Selected {
		border = sc.Selected
	}
	if !o.Ended && !o.NoSlot && (s.State == SessionPending || s.State == SessionWaiting) {
		border = sc.Pending
	}
	card.Background(bg).Border(1, border)
	content := float32(1)
	if s.Offline || o.Ended || o.NoSlot || s.State == SessionResumable {
		content = t.Opacity.Dim
	}
	card.Children(func() {
		ui.Row(c).Gap(t.Space(2.5)).AlignItems(ui.Center).Shrink(0).Opacity(content).Children(func() {
			icons.Icon(c, mark, sc.Mark).Shrink(0).TextColor(t.Color.Text)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				ui.Row(c).Gap(t.Space(1.5)).MinWidth(0).Children(func() {
					if o.Server != "" {
						ui.Text(c, o.Server).SingleLine().Shrink(0).FontSize(t.Type.Body.Size).TextColor(t.Color.TextMuted)
					}
					ui.Text(c, title).SingleLine().Shrink(1).MinWidth(0).FontSize(t.Type.Body.Size).FontWeight(theme.Medium).TextColor(t.Color.Text)
				})
				if name != title {
					ui.Text(c, name).SingleLine().MinWidth(0).Font(t.Font.Mono).FontSize(t.Type.Caption.Size).TextColor(t.Color.TextMuted)
				}
			})
		})
		ui.Row(c).Height(t.Icon.Medium).Gap(t.Space(1.5)).AlignItems(ui.Center).Shrink(0).Opacity(content).Children(func() {
			sessionCardMarker(c, t, s, o, st)
			ui.Text(c, word).SingleLine().Shrink(0).FontSize(t.Type.Small.Size).FontWeight(theme.Medium).TextColor(tone)
			if detail := sessionCardDetail(msgs, s, o); detail != "" {
				ui.Text(c, detail).SingleLine().Shrink(1).MinWidth(0).FontSize(t.Type.Small.Size).TextColor(t.Color.TextMuted)
			}
		})
	})
	return card
}

// SessionCellOptions are what a grid's cell line shows beyond its Session.
type SessionCellOptions struct {
	// Selected marks the cell with its stack's keyboard, and Inactive that the
	// keyboard is not in that stack: as a tab of a bar is (§2.3).
	Selected, Inactive bool
	// Ended, NoSlot and Server are as for a card.
	Ended, NoSlot bool
	Server        string
}

// SessionCellBar builds the title line of a member's cell in a stack's grid
// (docs/DESIGN.md §2.3, ADR-0017), a button: the agent's mark, the title and the
// marker of its row. The tab bar above keeps closing, dragging and the menu. Build
// it in an element keyed by its session, as SessionRow.
func SessionCellBar(c *ui.Context, s Session, o SessionCellOptions) ui.Element {
	t := theme.Of(c)
	msgs := locales.In(c.Locale())
	title := textsafe.Line(s.DisplayName(), 200)
	mark := s.Icon
	if mark == 0 {
		mark = icons.SquareTerminal
	}
	label := title
	if o.Server != "" {
		label = o.Server + " · " + title
	}
	bar := ui.ButtonBase(c).Label(label).Tooltip(sessionTip(msgs, s, c.Now())).Height(t.Height.Compact).Shrink(0).
		Padding(0, t.Space(2)).Gap(t.Space(1.5)).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Transition(t.Motion.Colors())
	st := ui.Local(bar, sessionKey{}, func() sessionRowState { return sessionRowState{} })
	if !st.seen || st.state != s.State {
		st.seen, st.state, st.since = true, s.State, c.Now()
	}
	bg, fg, weight := ui.Transparent, t.Color.TextSecondary, t.Type.Small.Weight
	switch {
	case o.Selected && o.Inactive:
		bg = t.Color.StateHover
	case o.Selected:
		bg, fg, weight = t.Color.StateActive, t.Color.Text, theme.Medium
	case bar.Hovered():
		bg, fg = t.Color.StateHover, t.Color.Text
	}
	content := float32(1)
	if s.Offline || o.Ended || o.NoSlot || s.State == SessionResumable {
		content = t.Opacity.Dim
	}
	bar.Background(bg).TextColor(fg).Children(func() {
		icons.Icon(c, mark, t.Icon.Small).Shrink(0).Opacity(content)
		if o.Server != "" {
			ui.Text(c, o.Server).SingleLine().Shrink(0).Opacity(content).FontSize(t.Type.Small.Size).TextColor(t.Color.TextMuted)
		}
		ui.Text(c, title).SingleLine().Grow(1).Shrink(1).MinWidth(0).Opacity(content).
			FontSize(t.Type.Small.Size).FontWeight(weight)
		if o.Ended || o.NoSlot {
			return
		}
		if m := sessionMarker(s); m != markNone {
			tr := t.SessionRow
			ui.Box(c).Size(tr.MarkerSlot, tr.MarkerSlot).Shrink(0).Center().Opacity(content).Children(func() {
				sessionMarkerView(c, t, m, s.Offline, st.since)
			})
		}
	})
	return bar
}

// sessionCardMarker is the marker of the card's row; an idle agent, which has none
// there, shows a quiet dot, so that the state is never only a word.
func sessionCardMarker(c *ui.Context, t *theme.Tokens, s Session, o SessionCardOptions, st *sessionRowState) {
	if o.Ended || o.NoSlot {
		return
	}
	m := sessionMarker(s)
	idle := m == markNone && s.State == SessionIdle
	if m == markNone && !idle {
		return
	}
	tr := t.SessionRow
	ui.Box(c).Size(tr.MarkerSlot, tr.MarkerSlot).Shrink(0).Center().Children(func() {
		if idle {
			statusDot(c, t, t.Color.Idle, s.Offline, false, st.since)
			return
		}
		sessionMarkerView(c, t, m, s.Offline, st.since)
	})
}

// sessionCardWord is the state in a word and its color (ADR-0017): only what the
// hooks can tell apart, and the accent only for what needs the user. The agent ended
// a turn, whether it finished or asks something in its reply: "replied" is true of both.
func sessionCardWord(t *theme.Tokens, msgs locales.Messages, s Session, o SessionCardOptions) (string, ui.Color) {
	switch {
	case o.Ended:
		return msgs.SessionWordEnded(), t.Color.TextMuted
	case o.NoSlot:
		return msgs.SessionWordNoSlot(), t.Color.TextMuted
	}
	// A delegation says how its round came out (ADR-0027), unless a request of
	// Phroura's own waits on it.
	if word := SessionVerdictWord(msgs, s.Verdict); word != "" && s.State != SessionPending {
		return word, SessionVerdictTone(t, s.Verdict)
	}
	switch s.State {
	case SessionRunning:
		return msgs.SessionWordRunning(), t.Color.TextSecondary
	case SessionPending, SessionWaiting:
		return msgs.SessionWordNeedsYou(), t.Color.AccentInk
	case SessionError:
		return msgs.SessionWordError(), t.Color.Danger
	case SessionIdle:
		if s.Updated {
			return msgs.SessionWordReplied(), t.Color.Text
		}
		return msgs.SessionWordIdle(), t.Color.TextMuted
	case SessionResumable:
		return msgs.SessionWordEnded(), t.Color.TextMuted
	}
	// No agent: what runs in it.
	if s.Status != "" {
		return textsafe.Line(s.Status, 64), t.Color.TextSecondary
	}
	return msgs.SessionWordShell(), t.Color.TextMuted
}

// sessionCardDetail is what goes after the word: what Phroura knows that the marker
// cannot say, or the state's text as on the row's tooltip, the agent's words quoted.
func sessionCardDetail(msgs locales.Messages, s Session, o SessionCardOptions) string {
	if o.Ended || o.NoSlot {
		return ""
	}
	detail := sessionCardState(msgs, s)
	// A delegation's round comes first: which of its rounds the word is about.
	if s.Round > 0 {
		round := msgs.DelegationRound(s.Round)
		if detail == "" {
			return round
		}
		return round + " · " + detail
	}
	return detail
}

// sessionCardState is the state's text after the word, as on the row's tooltip.
func sessionCardState(msgs locales.Messages, s Session) string {
	if note := sessionNote(msgs, s.Note); note != "" {
		return note
	}
	status := textsafe.Line(s.Status, 200)
	switch {
	case status == "", s.State == SessionShell, s.State == SessionResumable:
		return ""
	case s.State == SessionWaiting:
		return msgs.SessionQuote(status)
	}
	return status
}
