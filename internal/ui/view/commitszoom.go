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

const (
	// historyZoomList is the part of the full-window history's width its
	// list of commits takes, between historyZoomListMin and
	// historyZoomListMax: the graph has its room, and the changes the rest.
	historyZoomList    = .42
	historyZoomListMin = 420
	historyZoomListMax = 680
)

// historyZoomState is the full-window history (§9.8, ADR-0031): the
// commits of the Git tab tab, and the changes of the one chosen.
type historyZoomState struct {
	open, wasOpen bool
	tab           string
}

// historyZoomKey keys the full-window history's overlay while it shows
// (AGENTS.md, overlays).
type historyZoomKey struct{}

// ZoomHistory shows the history of the shown session's Git tab id over the
// window. It takes the focus (§8 rule 6): only for what the user asked
// for, never for what an agent did (AGENTS.md invariant 4).
func (m *Model) ZoomHistory(id string) {
	m.graph.open, m.graph.tab = true, id
}

// ZoomedHistory is the tab the full-window history shows, "" while it is
// closed.
func (m *Model) ZoomedHistory() string {
	if m.graph.open {
		return m.graph.tab
	}
	return ""
}

// historyZoom shows the full-window history while it is open (§9.8): the
// tab's commits with their graph at the left and the chosen commit's
// changes at the right, in a panel filling the window under the title bar,
// over the Scrim, on DialogBase, which gives the focus back as it closes.
// The rules are the full-window image's (§9.11.4): only the user opens it,
// the focus leaves the terminal as it opens, and a request that comes
// leaves it and the focus where they are. It closes with its tab, and when
// the tab has no repository to show.
func historyZoom(c *ui.Context, t *theme.Tokens, m *Model) {
	st := &m.graph
	var d *Diff
	if st.open {
		// The Git tab may be the center's (ADR-0108).
		if tb := m.tabByID(st.tab); tb != nil {
			d = tb.Diff
		}
		if d == nil || d.State != DiffReady {
			st.open = false
		}
	}
	opening := st.open && !st.wasOpen
	dc := c
	if st.open {
		dc = c.Key(historyZoomKey{})
	}
	var closer ui.Element
	ui.DialogBase(dc, &st.open, func(backdrop, panel ui.Element) {
		if d == nil {
			return
		}
		// Under the title bar, as the full-window image (§9.11.4).
		backdrop.Background(t.Color.Scrim).Transition(t.Motion.Fade()).
			Padding(t.Layout.TitleBar, theme.Space(4), theme.Space(4), theme.Space(4))
		t.Elevation.Pop.Apply(panel.Fill().Radius(t.Radius.Xl).Background(t.Color.Overlay)).Clip().
			Label(locales.In(c.Locale()).GitModeHistory())
		width := panel.Bounds().W
		panel.Children(func() { closer = historyZoomBody(c, t, m, d, width) })
		// What the focus leaves of them, wherever it is: the changes' text
		// and their list of files keep theirs.
		switch {
		case backdrop.OverlayShortcut(0, ui.KeyDown):
			historyStep(m, d, st.tab, 1)
		case backdrop.OverlayShortcut(0, ui.KeyUp):
			historyStep(m, d, st.tab, -1)
		}
	})
	if opening && st.open && closer.Valid() {
		// After DialogBase noted the focus it came with, to give it back
		// (§8 rule 6). The focus must leave the terminal.
		closer.Focus()
	}
	st.wasOpen = st.open
}

// historyStep opens the commit by rows after the one whose changes show
// in the full-window history (§9.8), the first while none does, and brings
// it into view. Past either end of the commits read it does nothing: the
// list's end reads older ones as it comes into view.
func historyStep(m *Model, d *Diff, id string, by int) {
	commits := d.History.Commits
	at := -1
	if d.Compare != nil {
		at = slices.IndexFunc(commits, func(c Commit) bool { return c.Hash == d.Compare.Head })
	}
	next := at + by
	if at < 0 {
		next = 0
	}
	if next < 0 || next >= len(commits) {
		return
	}
	d.commitList.ScrollIntoView(next)
	m.do(Action{Kind: DoHistoryOpen, Tab: id, Name: commits[next].Hash})
}

// historyZoomBody builds the full-window history's content in a panel
// width wide as of the last frame, and returns its close button.
func historyZoomBody(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, width float32) ui.Element {
	tx := locales.In(c.Locale())
	st := &m.graph
	id := st.tab
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id}) }
	open := func(hash string) { m.do(Action{Kind: DoHistoryOpen, Tab: id, Name: hash}) }
	var closer ui.Element
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(4)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Children(func() {
		if d.Branch != "" {
			icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
			mono(c, t, textsafe.Line(d.Branch, 48), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		}
		gitSync(c, t, d.GitSync)
		gitOperation(c, t, d.Operation)
		ui.Box(c).Width(theme.Space(2)).Shrink(0)
		historyScope(c, t, d, act)
		grow(c)
		// In a row of its own, always there: the button after it keeps its
		// identity, the focus with it, as a request comes (AGENTS.md).
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
			zoomPending(c, t, m, &st.open)
		})
		closer = widget.IconButton(c, icons.X, tx.HistoryZoomClose())
		if closer.Clicked() {
			st.open = false
		}
	})
	list := float32(historyZoomListMin)
	if width > 0 {
		list = min(max(width*historyZoomList, historyZoomListMin), historyZoomListMax)
	}
	chosen := ""
	if d.Compare != nil {
		chosen = d.Compare.Head
	}
	ui.Row(c).Grow(1).Shrink(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c.Key("list")).Width(list).Shrink(0).MinHeight(0).Children(func() {
			commits(c, t, m, d, id, act, open, chosen)
		})
		ui.Box(c).Width(1).Shrink(0).Background(t.Color.Hairline)
		side := ui.Column(c.Key("changes")).Grow(1).Shrink(1).MinWidth(0).MinHeight(0)
		room := side.Bounds().H
		side.Children(func() {
			if d.Compare == nil {
				empty(c, t, icons.GitCompare, tx.HistoryZoomPick(), "", "", nil)
				return
			}
			above := diffHeadHeight + compareHead(c, t, m, d, act, false, m.graph.tab)
			if len(d.Files) == 0 {
				none := tx.CompareNoFiles()
				if d.Compare.Commit != nil {
					none = tx.CommitNoFiles()
				}
				empty(c, t, icons.GitCompare, none, "", "", nil)
				return
			}
			// Its list and its body side by side, whatever the setting.
			d.listOnly = false
			diffFiles(c, t, m, d, act, id, room, above)
			diffBody(c, t, m, d, act, id)
		})
	})
	return closer
}
