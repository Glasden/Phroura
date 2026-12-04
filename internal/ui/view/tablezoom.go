package view

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// tableZoomState is the full-window table (ADR-0137): a table of a reply over the
// window, laid out to its width, as the full-window image (§9.11.4).
type tableZoomState struct {
	open, wasOpen bool
	table         *chatTableView
	link          func(string)
	fit           chatTableFit
	copiedAt      time.Time
}

// tableZoomKey keys the full-window table's overlay while it shows (AGENTS.md,
// overlays).
type tableZoomKey struct{}

// tableZoom shows the full-window table while it is open: in a panel filling the
// window under the title bar, over the Scrim, on DialogBase, which gives the focus
// back as it closes. The rules are the full-window image's (§9.11.4): only the
// user opens it, and a request that comes leaves it where it is.
func tableZoom(c *ui.Context, t *theme.Tokens, m *Model) {
	st := &m.tableZoom
	if st.open && st.table == nil {
		st.open = false
	}
	opening := st.open && !st.wasOpen
	dc := c
	if st.open {
		dc = c.Key(tableZoomKey{})
	}
	var closer ui.Element
	ui.DialogBase(dc, &st.open, func(backdrop, panel ui.Element) {
		if st.table == nil {
			return
		}
		backdrop.Background(t.Color.Scrim).Transition(t.Motion.Fade()).
			Padding(t.Layout.TitleBar, theme.Space(4), theme.Space(4), theme.Space(4))
		t.Elevation.Pop.Apply(panel.Fill().Radius(t.Radius.Xl).Background(t.Color.Overlay)).Clip().
			Label(locales.In(c.Locale()).ChatTableZoom())
		width := panel.Bounds().W
		panel.Children(func() { closer = tableZoomBody(c, t, m, st, width) })
	})
	if opening && st.open && closer.Valid() {
		// After DialogBase noted the focus it came with, to give it back (§8 rule 6).
		closer.Focus()
	}
	st.wasOpen = st.open
}

// tableZoomBody builds the full-window table in a panel width wide as of the last
// frame, in the Chat's own font and size, and returns its close button.
func tableZoomBody(c *ui.Context, t *theme.Tokens, m *Model, st *tableZoomState, width float32) ui.Element {
	tx := locales.In(c.Locale())
	tv := st.table
	ct := m.chatTokens(t)
	k := ct.Chat.Markdown
	var closer ui.Element
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(4)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			chatTableHead(c, t, tv, true, false, chatTableButtons{
				copied: chatCopiedFor - c.Now().Sub(st.copiedAt),
				copy: func() {
					st.copiedAt = c.Now()
					m.do(Action{Kind: DoChatTableCopy, Table: tv.payload(nil)})
				},
				picture: func() {
					m.do(Action{Kind: DoChatTableImage, Table: tv.payload(chatTablePicture(ct, tv.src, tv.measure(c, k)))})
				},
				save: func() { m.do(Action{Kind: DoChatTableCSV, Table: tv.payload(nil)}) },
			})
		})
		// In a row of its own, always there: the button after it keeps its identity,
		// the focus with it, as a request comes (AGENTS.md).
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() { zoomPending(c, t, m, &st.open) })
		closer = widget.IconButton(c, icons.X, tx.ChatTableZoomClose())
		if closer.Clicked() {
			st.open = false
		}
	})
	pad := theme.Space(4)
	widths := tv.measure(c, k)
	most := chatTableMost(widths, k, ct.Chat.TableLeast, width-2*pad)
	// Centered in the scroll's width as the last frame laid it out.
	sc := ui.ScrollBoth(c).Grow(1).Shrink(1).MinHeight(0)
	view := sc.LayoutBounds().W
	sc.Children(func() {
		ui.Column(c).MinWidth(view).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Padding(pad).Children(func() {
				markdown.View(c, tv.src, st.fit.opts(k, most, st.link))
			})
		})
	})
	return closer
}
