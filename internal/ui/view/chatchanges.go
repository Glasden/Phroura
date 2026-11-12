package view

import (
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// A turn that changed files ends in a card of them (ADR-0039): what it changed, by
// file, with the lines added and taken away as the agent's record tells them. The
// card shows them; the right pane shows what they hold, as the working tree has it.

// chatChangePathMost is the most runes a file's row shows of its path.
const chatChangePathMost = 400

// chatChangeCard builds the card of the files turn ti changed: a head saying how
// many and how much, with the button to the right pane's changes, then a row for
// each of the first files, the rest folded under a row that shows them.
func chatChangeCard(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, ti int) {
	tx := locales.In(c.Locale())
	tr := &p.turns[ti]
	files := tr.changes
	// The latest card shows its turn's changes, the others the working tree's
	// (ADR-0040).
	latest := ti == p.lastCard()
	added, removed, counted := 0, 0, false
	for _, f := range files {
		if f.counted {
			added, removed, counted = added+f.added, removed+f.removed, true
		}
	}
	card := ui.Column(c.Key("chat-changes")).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Clip()
	card.Children(func() {
		ui.Row(c).Shrink(0).Padding(t.Space(2.5), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(t.Chat.ChangeMark, t.Chat.ChangeMark).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
				Center().Children(func() { icon(c, icons.GitCompare, t.Icon.Small, t.Color.TextSecondary) })
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				text(c, tx.ChatChangesTitle(len(files)), t.Type.BodyStrong, t.Color.Text)
				if counted {
					chatChangeCounts(c, t, added, removed)
				}
			})
			if widget.Button(c, widget.Secondary, tx.ChatChangesView(), widget.Compact()).Shrink(0).
				Tooltip(tx.ChatChangesViewTip()).Clicked() {
				m.do(Action{Kind: DoOpenChanges, Dir: p.Dir, On: latest})
			}
		})
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		ui.Column(c).Shrink(0).Padding(t.Space(1), t.Space(1.5)).Children(func() {
			shown := min(len(files), max(t.Chat.ChangeFiles, 1))
			for i := range shown {
				chatChangeFile(c.Key(files[i].path), t, m, p, files[i], latest)
			}
			if rest := files[shown:]; len(rest) > 0 {
				chatChangeRest(c, t, m, p, tr.key(p.items), card, rest, latest)
			}
		})
	})
}

// chatChangeCounts builds the lines a change added and took away, as a call's line
// ends in them.
func chatChangeCounts(c *ui.Context, t *theme.Tokens, added, removed int) {
	ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
		mono(c, t, "+"+strconv.Itoa(added), t.Type.Caption, t.Diff.AddedCount)
		mono(c, t, "−"+strconv.Itoa(removed), t.Type.Caption, t.Diff.RemovedCount)
	})
}

// chatChangeRest builds the files past the first, folded away till the user opens
// them, and the row that does.
func chatChangeRest(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key ChatKey, card ui.Element, rest []chatFileChange, latest bool) {
	tx := locales.In(c.Locale())
	if chatRest(c, t, p.more[key], card, tx.ChatChangesMore(len(rest)), tx.ChatChangesLess(), func() {
		for _, f := range rest {
			chatChangeFile(c.Key(f.path), t, m, p, f, latest)
		}
	}) {
		if p.more == nil {
			p.more = map[ChatKey]bool{}
		}
		p.more[key] = !p.more[key]
	}
}

// chatRest builds what a card's list holds past its first rows, folded away till
// the user opens it, and the row that does, saying more or, open, less: the rows
// grow into view over Motion.Base, at once where motion is reduced, and card
// scrolls into view as they do, as a fold the user opens does (ADR-0028). It
// returns whether the user opened or closed it, the caller keeping that.
func chatRest(c *ui.Context, t *theme.Tokens, open bool, card ui.Element, more, less string, body func()) (toggled bool) {
	wrap := ui.Column(c).Shrink(0)
	progress := wrap.AnimateTo("more", chatB2F(open), ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease})
	reveal := ui.Local(wrap, "reveal", func() bool { return false })
	wrap.Children(func() {
		if open || progress > 0 {
			clip := ui.Column(c).Shrink(0)
			var inner ui.Element
			clip.Children(func() {
				inner = ui.Column(c).Shrink(0)
				inner.Children(body)
			})
			if progress < 1 {
				clip.ClipY().Height(progress * inner.LayoutBounds().H)
			}
			if *reveal {
				card.ScrollIntoView()
				*reveal = progress < 1
			}
		}
		label := more
		if open {
			label = less
		}
		row := chatChangeRow(c, t).Label(label).Role(ui.RoleDisclosure).Expanded(open)
		if row.Clicked() {
			toggled = true
			*reveal = !open
			// The fold moves from the next frame, which nothing else may ask for.
			c.After(time.Millisecond)
		}
		row.Children(func() {
			text(c, label, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			ui.Box(c).Shrink(0).TextColor(t.Color.TextMuted).Children(func() {
				icons.Icon(c, icons.ChevronDown, t.Icon.Small).Rotate(180 * progress)
			})
		})
	})
	return toggled
}

// chatChangeRow is a row of the card's list, a line of the work tall, as a button:
// its hover reaches past where its text starts, as a line of the work's does.
func chatChangeRow(c *ui.Context, t *theme.Tokens) ui.Element {
	row := ui.ButtonBase(c).Height(t.Chat.Line).Shrink(0).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).
		AlignItems(ui.Center).Radius(t.Radius.Sm)
	if row.Hovered() || row.Focused() {
		row.Background(t.Color.StateHover)
	}
	return row
}

// chatChangeFile builds a file's row: its path from where the agent works, the
// directory muted and the name as the text, and the lines its changes added and
// took away; it shows the file's changes in the right pane, as a mark at its end
// says as the pointer or the keyboard comes to it: its turn's, on the latest card.
func chatChangeFile(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, f chatFileChange, latest bool) {
	tx := locales.In(c.Locale())
	shown := textsafe.Line(chatShortPath(f.path, p.Dir, p.Home), chatChangePathMost)
	dir, base := "", shown
	if i := strings.LastIndexByte(shown, '/'); i >= 0 {
		dir, base = shown[:i+1], shown[i+1:]
	}
	label := tx.ChatChangesFile(shown)
	row := chatChangeRow(c, t).Label(label).Tooltip(label)
	near := row.Hovered() || row.Focused()
	if row.Clicked() {
		// A path the record gives from where the agent works is of that directory.
		at := f.path
		if !path.IsAbs(at) && p.Dir != "" {
			at = path.Join(p.Dir, at)
		}
		m.do(Action{Kind: DoOpenChanges, Dir: p.Dir, Path: path.Clean(at), On: latest})
	}
	row.Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
			if dir != "" {
				mono(c, t, dir, t.Type.Small, t.Color.TextMuted).Shrink(100).MinWidth(0)
			}
			mono(c, t, base, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
		})
		if f.counted {
			chatChangeCounts(c, t, f.added, f.removed)
		}
		// Always there, so that nothing moves as it shows.
		ui.Box(c).Size(t.Icon.Small, t.Icon.Small).Shrink(0).TextColor(t.Color.TextMuted).Children(func() {
			if near {
				icons.Icon(c, icons.ArrowUpRight, t.Icon.Small)
			}
		})
	})
}
