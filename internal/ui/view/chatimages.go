package view

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// The images the agent read show under the line of the segment that read them
// (ADR-0039), each as a tile, the images as the agent got them, from its record
// (protocol §6.17). A tile asks for its image as it is built: the list builds only
// the rows on the screen, so only what scrolls into view comes from the server.

// chatShotLabelMost is the most runes a tile's name shows of a path.
const chatShotLabelMost = 400

// chatShots builds the tiles of the images refs under the line of the segment or the
// work that read them, indent in, as far as its text: at most ShotMost, the last
// saying how many more there are.
func chatShots(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, refs []chatImageRef, indent float32) {
	most := max(t.Chat.ShotMost, 1)
	ui.Row(c.Key("chat-shots")).Shrink(0).Wrap().Gap(t.Space(2)).Padding(t.Space(1.5), 0, t.Space(1.5), indent).Children(func() {
		for i, r := range refs {
			if i == most-1 && len(refs) > most {
				chatShotMore(c.Key("more"), t, m, name, refs, i)
				return
			}
			chatShot(c.Key(r.key), t, m, p, name, refs, i)
		}
	})
}

// chatShotName is what an image is called: the path that read it, from where the
// agent works, or what any image the agent read is.
func chatShotName(tx locales.Messages, p *ChatPane, r chatImageRef) string {
	if r.label == "" {
		return tx.ChatShotLabel()
	}
	return textsafe.Line(chatShortPath(r.label, p.Dir, p.Home), chatShotLabelMost)
}

// chatShotSize is how wide a tile Shot tall shows an image of w×h: as it is, but
// never narrower than three quarters of its height nor wider than twice it, which
// the image is cropped to, about its middle. 4:3 while the image isn't known.
func chatShotSize(shot float32, w, h int) float32 {
	if w <= 0 || h <= 0 {
		return shot * 4 / 3
	}
	return min(max(shot*float32(w)/float32(h), shot*3/4), shot*2)
}

// chatShot builds image i of refs' tile: the image made small, cropped to the tile,
// on Raised while it comes, or a word that it can't show. A click or Enter shows it
// filling the window, where the segment's other images are a key away.
func chatShot(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, refs []chatImageRef, i int) {
	tx := locales.In(c.Locale())
	r := refs[i]
	im := p.Images[r.key]
	if im == nil {
		k := r.key
		m.do(Action{Kind: DoChatImage, Session: name, Image: &k})
	}
	h := t.Chat.Shot
	w := chatShotSize(h, 0, 0)
	if im != nil && im.State == ChatImageReady {
		w = chatShotSize(h, im.Width, im.Height)
	}
	label := chatShotName(tx, p, r)
	tile := ui.ButtonBase(c).Size(w, h).Shrink(0).Radius(t.Radius.Lg).Clip().Background(t.Color.Raised).
		Label(label).Tooltip(label)
	near := tile.Hovered() || tile.Focused()
	if tile.Clicked() {
		m.openChatZoom(name, refs, i)
	}
	tile.Children(func() {
		switch {
		case im != nil && im.State == ChatImageReady && im.Thumb != nil:
			ui.Image(c, im.Thumb).Size(w, h).Fit(ui.Cover)
		case im != nil && im.State == ChatImageFailed:
			ui.Column(c).Size(w, h).AlignItems(ui.Center).Justify(ui.Center).Gap(t.Space(1)).Children(func() {
				icon(c, icons.Image, t.Icon.Small, t.Color.TextMuted)
				text(c, tx.ChatShotFailed(), t.Type.Caption, t.Color.TextMuted)
			})
		}
		// The ring over the image, as the attachments' cards have it.
		ring := t.Color.Hairline
		if near {
			ring = t.Color.Border
		}
		ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Radius(t.Radius.Lg).Border(1, ring).PassThrough()
	})
}

// chatShotMore builds the last tile of a segment with more images than tiles: how
// many more, opening the full-window view at the first of them.
func chatShotMore(c *ui.Context, t *theme.Tokens, m *Model, name string, refs []chatImageRef, i int) {
	tx := locales.In(c.Locale())
	more := len(refs) - i
	h := t.Chat.Shot
	tile := ui.ButtonBase(c).Size(h, h).Shrink(0).Radius(t.Radius.Lg).Background(t.Color.Raised).
		Border(1, t.Color.Hairline).AlignItems(ui.Center).Justify(ui.Center).Label(tx.ChatShotMore(more)).Tooltip(tx.ChatShotMore(more))
	if tile.Hovered() || tile.Focused() {
		tile.Border(1, t.Color.Border)
	}
	if tile.Clicked() {
		m.openChatZoom(name, refs, i)
	}
	tile.Children(func() {
		text(c, "+"+strconv.Itoa(more), t.Type.BodyStrong, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
	})
}
