package view

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatAttachNameMost is the most runes a card shows of a file's name.
const chatAttachNameMost = 64

// chatAttachKey is an attachment's card's identity: it keeps its state as others come
// and go before it.
type chatAttachKey struct{ id int }

// chatAttachFailed says that an attachment in the box failed to upload: nothing goes
// till the user takes it out (ADR-0025).
func chatAttachFailed(p *ChatPane) bool {
	return slices.ContainsFunc(p.Attachments, func(a ChatAttachment) bool { return a.State == ChatAttachFailed })
}

// chatAttachments builds the cards of the files that go with the next send, above the
// box's text (ADR-0025): an image as itself, any other file by its name. Each can be
// taken out; one that failed to upload says so.
func chatAttachments(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) {
	if len(p.Attachments) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	ui.Row(c.Key("chat-attach")).Wrap().Gap(t.Space(2)).Margin(0, t.Space(1.5), t.Space(1), 0).
		Label(tx.ChatAttachments()).Children(func() {
		for _, a := range p.Attachments {
			if a.Image && a.Thumb != nil {
				chatAttachImage(c.Key(chatAttachKey{a.ID}), t, m, p, name, a)
			} else {
				chatAttachFile(c.Key(chatAttachKey{a.ID}), t, m, name, a)
			}
		}
	})
}

// chatAttachDone is how much of an attachment has reached the server, from 0 to 1.
func chatAttachDone(a ChatAttachment) float64 {
	if a.Size <= 0 {
		return 0
	}
	return float64(a.Done) / float64(a.Size)
}

// chatAttachImage is an image's card: the picture, cropped to a square, a button
// that shows it filling the window (ADR-0041). Its upload shows as a bar along the
// bottom, a failed one as the border and a mark, over the picture and letting the
// pointer through to it. The button to take it out shows as the pointer or the
// keyboard is on the card, and always once it failed: it is there all along, for Tab
// to reach, beside the picture's button, not in it.
func chatAttachImage(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, a ChatAttachment) {
	tx := locales.In(c.Locale())
	side := t.Chat.Attach
	failed := a.State == ChatAttachFailed
	label := textsafe.Line(a.Name, chatAttachNameMost)
	tip := label + " · " + size(c.Locale(), a.Size)
	if failed {
		tip = label + " · " + tx.ChatAttachFailed()
	}
	card := ui.Box(c).Size(side, side).Shrink(0).Radius(t.Radius.Lg).Clip().Background(t.Color.Base)
	shown := float32(0)
	if failed || card.Hovered() || card.FocusWithin() {
		shown = 1
	}
	card.Children(func() {
		open := ui.ButtonBase(c).Size(side, side).Label(label).Tooltip(tip)
		if open.Clicked() {
			m.openAttachZoom(name, p, a.ID)
		}
		open.Children(func() { ui.Image(c, a.Thumb).Size(side, side).Fit(ui.Cover) })
		inset := t.Space(1.5)
		switch a.State {
		case ChatAttachUploading:
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(t.Color.Scrim).PassThrough()
			ui.Box(c).Absolute().Left(inset).Bottom(inset).PassThrough().Children(func() {
				widget.Progress(c, side-2*inset, chatAttachDone(a))
			})
		case ChatAttachFailed:
			ui.Box(c).Absolute().Left(t.Space(1)).Bottom(t.Space(1)).Size(t.Icon.Medium, t.Icon.Medium).
				Radius(t.Radius.Pill).Background(t.Color.Overlay).Center().PassThrough().Children(func() {
				icon(c, icons.CircleX, t.Icon.Small, t.Color.Danger)
			})
		}
		// The border over the picture, which would cover it at the corners otherwise:
		// Border as the pointer or the keyboard is on the picture, as a Chat's tiles
		// have it, and Danger all along once the upload failed.
		border := t.Color.Hairline
		switch {
		case failed:
			border = t.Color.Danger
		case open.Hovered() || open.Focused():
			border = t.Color.Border
		}
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(t.Radius.Lg).Border(1, border).PassThrough()
		ui.Box(c).Absolute().Top(t.Space(1)).Right(t.Space(1)).Opacity(shown).Children(func() {
			chatAttachRemove(c, t, m, name, a, true)
		})
	})
}

// chatAttachFile is the card of a file shown by its name: an image not decoded, as one
// too large for that, or any other file, which goes to the agent as its path on the
// server. The second line says its size, how far its upload is, or that it failed.
func chatAttachFile(c *ui.Context, t *theme.Tokens, m *Model, name string, a ChatAttachment) {
	tx := locales.In(c.Locale())
	failed := a.State == ChatAttachFailed
	border := t.Color.Hairline
	if failed {
		border = t.Color.Danger
	}
	glyph := icons.FileText
	if a.Image {
		glyph = icons.Image
	}
	shown := textsafe.Line(a.Name, chatAttachNameMost)
	ui.Row(c).Height(t.Chat.Attach).Shrink(0).MaxWidth(t.Chat.AttachName+t.Chat.Attach).
		Padding(0, t.Space(1), 0, t.Space(1.5)).Gap(t.Space(2)).AlignItems(ui.Center).
		Radius(t.Radius.Lg).Background(t.Color.Base).Border(1, border).Label(shown).Tooltip(shown).Children(func() {
		ui.Box(c).Size(t.Space(9), t.Space(9)).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
			Center().Children(func() {
			icon(c, glyph, t.Icon.Medium, t.Color.TextMuted)
		})
		ui.Column(c).Shrink(1).MinWidth(0).Gap(t.Space(0.5)).Children(func() {
			text(c, shown, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
			switch a.State {
			case ChatAttachUploading:
				text(c, tx.ChatAttachUploading(int(chatAttachDone(a)*100)), t.Type.Caption, t.Color.TextMuted).
					FontFeatures(t.Type.Tabular...)
			case ChatAttachFailed:
				text(c, tx.ChatAttachFailed(), t.Type.Caption, t.Color.Danger)
			default:
				text(c, size(c.Locale(), a.Size), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
			}
		})
		chatAttachRemove(c, t, m, name, a, false)
	})
}

// chatAttachRemove is the button that takes an attachment out of the box: an upload on
// its way stops, and what reached the server is deleted. Over a picture it is round,
// on a surface of its own, to show on any picture.
func chatAttachRemove(c *ui.Context, t *theme.Tokens, m *Model, name string, a ChatAttachment, over bool) {
	tx := locales.In(c.Locale())
	var b ui.Element
	if over {
		d := t.Icon.Medium + t.Space(1)
		b = ui.ButtonBase(c).Size(d, d).Radius(t.Radius.Pill).Background(t.Color.Overlay).Border(1, t.Color.Border).
			Center().Label(tx.ChatAttachRemove()).Tooltip(tx.ChatAttachRemove())
		b.Children(func() { icon(c, icons.X, t.Icon.Small, t.Color.TextSecondary) })
	} else {
		b = widget.IconButton(c, icons.X, tx.ChatAttachRemove(), widget.Compact()).Shrink(0)
	}
	if b.Clicked() {
		m.do(Action{Kind: DoChatAttachRemove, Session: name, Item: a.ID})
	}
}

// chatAttachDropLayer lies over a Chat while files are dragged over it, and takes them
// as attachments (ADR-0025): root, the Chat's, shows the drag first, so that it stays
// out of the way till then; the frame after a drop still builds it, as dragging kept
// it, and it reads the files.
func chatAttachDropLayer(c *ui.Context, t *theme.Tokens, m *Model, root ui.Element, name string) {
	over := root.FileDragOver()
	dropping := ui.Local(root, "dropping", func() bool { return false })
	if !over && !*dropping {
		return
	}
	tx := locales.In(c.Locale())
	layer := ui.Column(c.Key("chat-drop")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().
		Background(t.Color.Scrim).Transition(t.Motion.Fade())
	if files := layer.DroppedFiles(); len(files) > 0 {
		m.do(Action{Kind: DoChatAttachFiles, Session: name, Files: &files})
	}
	*dropping = over || layer.FileDragOver()
	layer.Children(func() {
		ui.Row(c).Height(t.Height.Control).Padding(0, t.Space(3)).Gap(t.Space(2)).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Raised).Border(1, t.Color.Hairline).Shrink(1).MinWidth(0).
			Children(func() {
				icon(c, icons.Paperclip, t.Icon.Small, t.Color.TextSecondary)
				text(c, tx.ChatAttachDrop(), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
			})
	})
}
