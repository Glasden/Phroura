package view

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatRecapCard builds a recap the agent wrote of where the work stands (ADR-0119,
// §9.20): a card of hairline, as the turn's cards, for it is no message of anyone's,
// with its mark, the word and when it came, and what comes next on a line of its own.
// at is zero when nothing said when.
func chatRecapCard(c *ui.Context, t *theme.Tokens, p *ChatPane, body, next string, at time.Time) {
	tx := locales.In(c.Locale())
	card := ui.Column(c).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Padding(t.Space(2.5), t.Space(3), t.Space(3), t.Space(3)).
		Gap(t.Space(2)).Label(tx.ChatRecapLabel(AgentInfoOf(p.Agent).Name))
	card.Children(func() {
		ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(t.Chat.RecapMark, t.Chat.RecapMark).Shrink(0).Radius(t.Radius.Sm).Background(t.Color.Raised).
				Center().Children(func() { icon(c, icons.History, t.Icon.Small, t.Color.TextSecondary) })
			text(c, tx.ChatRecap(), t.Type.Label, t.Color.TextSecondary).Shrink(0)
			if !at.IsZero() {
				text(c, clock(c.Locale(), at.Local()), t.Type.Caption, t.Color.TextMuted).Shrink(0).Tooltip(dayClock(c.Locale(), at.Local()))
			}
		})
		para(c, body, t.Type.Body, t.Color.Text).Selectable()
		if next != "" {
			ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Start).Children(func() {
				text(c, tx.ChatRecapNext(), t.Type.Label, t.Color.TextMuted).Shrink(0).Margin(t.Space(.25), 0, 0, 0)
				para(c, next, t.Type.Body, t.Color.Text).Shrink(1).MinWidth(0).Selectable()
			})
		}
	})
}

// chatSuggestion is the prompt the agent suggests that the empty box offers in its
// place (ADR-0119), "" for none: only as it stands ready for the next message, with
// nothing else to say in its place.
func chatSuggestion(m *Model, p *ChatPane, name string) string {
	if p.Suggestion == "" || p.ReadOnly() || p.Sending || p.Send != ChatSendReady || len(p.Attachments) > 0 ||
		p.promptOpen() || chatWaits(m, p, name) {
		return ""
	}
	if st, _ := m.session(name); st.State == widget.SessionRunning {
		return ""
	}
	return p.Suggestion
}

// chatSuggestionFill builds the hint under the box that Tab puts the suggestion in
// it, which a click does too. back puts the keyboard in the box.
func chatSuggestionFill(c *ui.Context, t *theme.Tokens, p *ChatPane, s string, back func()) {
	tx := locales.In(c.Locale())
	hint := ui.Row(c.Key("chat-suggest-fill")).Shrink(0).Height(t.Height.Compact).Padding(0, t.Space(1.5)).Radius(t.Radius.Sm).
		Gap(t.Space(1.5)).AlignItems(ui.Center).Cursor(ui.CursorPointer).Tooltip(tx.ChatSuggestionFillTip(AgentInfoOf(p.Agent).Name)).
		Label(tx.ChatSuggestionFill())
	if hint.Hovered() {
		hint.Background(t.Color.StateHover)
	}
	hint.Children(func() {
		kbd(c, t, "Tab")
		text(c, tx.ChatSuggestionFill(), t.Type.Caption, t.Color.TextMuted)
	})
	if hint.Clicked() {
		p.Draft, p.fillEnd = s, true
		back()
	}
}
