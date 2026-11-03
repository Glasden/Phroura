package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// Capture is a preview an agent's screenshot captures (protocol §5.5
// preview.screenshot). While the preview does not show, Window mounts its
// page where no one sees it, at the size it shows at, for its web view to
// lay out and paint: a web view the frame does not build never captures
// (spikes/02-background-web).
type Capture struct {
	Tab  string                               // the preview's tab
	Page func(c *ui.Context, slot ui.Element) // its Preview.Page
	// Frames counts the frames Window built the page in since the
	// Capture was set, where it shows or mounted: the app waits for them
	// before it captures, as its own updates run outside frames too.
	Frames int
}

// previewShows reports whether the preview of tab shows this frame: its tab
// chosen in the right island, which shows, and its page there, not the
// failure in its place.
func (m *Model) previewShows(tab string) bool {
	rp := &m.Right
	if m.Page != PageMain || m.Panes.RightHidden || rp.Inbox || rp.Chosen < 0 || rp.Chosen >= len(rp.Tabs) {
		return false
	}
	tb := rp.Tabs[rp.Chosen]
	return tb.ID == tab && tb.Kind == TabPreview && tb.Preview != nil && tb.Preview.State != PreviewFailed
}

// captureMount mounts the page of the Capture that does not show in a row
// of no height under the title bar, at the right island's place: it
// overflows under the panes after it, which paint over it and take the
// pointer (spikes/02-background-web R4). The row is there in every frame,
// lest the elements after it change identity as it comes and goes.
func captureMount(c *ui.Context, t *theme.Tokens, m *Model) {
	m.captured = ""
	row := ui.Row(c.Key("capture")).Height(0).Shrink(0).Justify(ui.End).AlignItems(ui.Start)
	if m.Capture == nil || m.Capture.Page == nil {
		return
	}
	// Shown, the right island builds it this frame.
	m.Capture.Frames++
	if m.previewShows(m.Capture.Tab) {
		return
	}
	m.captured = m.Capture.Tab
	w, h := m.captureSize(c, t)
	row.Children(func() {
		// Where the page shows inside its 1 px border (right.go).
		slot := ui.Box(c.Key("capture-page")).Width(w).Height(h).Shrink(0).
			Margin(t.Height.TabBar+36+1, t.Layout.Gap+theme.Space(2.5)+1, 0, 0)
		m.Capture.Page(c, slot)
	})
}

// captureSize is the size a preview's page shows at: as it last showed, or,
// before any showed, what the right island leaves it.
func (m *Model) captureSize(c *ui.Context, t *theme.Tokens) (w, h float32) {
	if m.pageSlot.W > 0 && m.pageSlot.H > 0 {
		return m.pageSlot.W, m.pageSlot.H
	}
	ww, wh := c.Size()
	l := t.Layout
	// Less the page's margins and its 1 px border (right.go).
	w = widget.RightPaneWidth(c, m.Panes, ww) - 2*theme.Space(2.5) - 2
	h = wh - l.TitleBar - l.StatusBar - t.Height.TabBar - 36 - theme.Space(2.5) - t.Drawer.BarHeight - 2
	return max(w, 1), max(h, 1)
}
