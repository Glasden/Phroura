package view

import (
	"net/url"
	"path"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// A turn in which agy wrote documents for the user, its plans and walkthroughs, ends
// in a card for each (ADR-0110 §8, ADR-0090 §6): which document, what the agent says
// of it, and whether it asks for the user's review. The card opens the document in
// the right pane as the user clicks it, and never by itself (invariant 4); asking for
// review isn't something that waits for the user in Phroura's sense, so no kiln red.

// chatArtifactNameMost and chatArtifactSummaryMost are the most runes a card shows of
// a document's name and summary.
const (
	chatArtifactNameMost    = 200
	chatArtifactSummaryMost = 300
)

// chatTurnCards builds the cards turn ti ends in: its documents first, a card each,
// then the card of the files it changed.
func chatTurnCards(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, ti int) {
	tr := &p.turns[ti]
	ui.Column(c).Shrink(0).Gap(t.Space(2)).Children(func() {
		for _, a := range tr.artifacts {
			chatArtifactCard(c.Key("chat-artifact:"+a.path), t, m, p, name, a)
		}
		if len(tr.changes) > 0 {
			chatChangeCard(c, t, m, p, ti)
		}
	})
}

// chatArtifactCard builds a document's card: its mark, its name with the request for
// review if there is one, the agent's summary under it, and the button that opens it
// in the right pane's file viewer, Markdown as it reads.
func chatArtifactCard(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, a chatArtifact) {
	tx := locales.In(c.Locale())
	base := textsafe.Line(path.Base(a.path), chatArtifactNameMost)
	summary := textsafe.Line(a.summary, chatArtifactSummaryMost)
	card := ui.Row(c).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Padding(t.Space(2.5), t.Space(3)).
		Gap(t.Space(3)).AlignItems(ui.Center).Label(tx.ChatArtifactLabel(base))
	card.Children(func() {
		ui.Box(c).Size(t.Chat.ChangeMark, t.Chat.ChangeMark).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
			Center().Children(func() { icon(c, icons.FileText, t.Icon.Small, t.Color.TextSecondary) })
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
			ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
				text(c, base, t.Type.BodyStrong, t.Color.Text).Shrink(1).MinWidth(0).Tooltip(textsafe.Line(a.path, 4096))
				if a.feedback {
					ui.Box(c).Shrink(0).Padding(0, t.Space(1.5)).Radius(t.Radius.Sm).Background(t.Color.Raised).Children(func() {
						text(c, tx.ChatArtifactReview(), t.Type.Caption, t.Color.TextSecondary)
					})
				}
			})
			if summary != "" {
				text(c, summary, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0).Tooltip(summary)
			}
		})
		if widget.Button(c, widget.Secondary, tx.ChatArtifactOpen(), widget.Compact()).Shrink(0).
			Tooltip(tx.ChatArtifactOpenTip()).Clicked() {
			// The app takes it as the file: link in a reply it is, a path of the
			// server's to open as the user clicked one.
			m.do(Action{Kind: DoChatLink, Session: name, Path: (&url.URL{Scheme: "file", Path: a.path}).String()})
		}
	})
}
