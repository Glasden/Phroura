package view

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/textsafe"
	"glaterm/internal/textsafe/urltext"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/widget"
)

// right builds the right island (§2.1, §9.11): the shown session's tabs,
// the chosen one's content and the activity drawer over it (§3). With no
// tab chosen, the activity fills the island under the tabs: tabs agents
// open then wait on the tab bar (§3.2 rule 4).
func right(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	isl := t.Elevation.Island.Apply(slot.Background(t.Color.Raised).Radius(t.Radius.Lg)).Clip()
	rp := &m.Right
	isl.Column().Children(func() {
		if len(rp.Tabs) > 0 {
			tabs := make([]widget.Tab, len(rp.Tabs))
			for i, tb := range rp.Tabs {
				tabs[i] = widget.Tab{Icon: tabIcon(tb.Kind), Title: tabTitle(tx, tb), Agent: tb.Agent, Pinned: tb.Pinned, Closable: true}
			}
			ui.Row(c).Height(t.Height.TabBar).Shrink(0).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
				bar, closed := widget.TabBar(c, &rp.Chosen, tabs)
				bar.Grow(1).Shrink(1).MinWidth(0)
				if closed >= 0 {
					id := rp.Tabs[closed].ID
					rp.close(closed)
					m.do(Action{Kind: DoCloseTab, Tab: id})
				}
			})
		}
		// The island is built while hidden too (widget.ThreePane keeps its
		// state), so what it shows goes by the tab chosen, not the drawer.
		if rp.Chosen < 0 || rp.Chosen >= len(rp.Tabs) {
			activityPane(c, t, m, true)
			return
		}
		mode := m.drawerMode()
		// The activity bar lies over the content's bottom; the content
		// leaves it room, so that it hides nothing (§3.1). It keeps its
		// state by the tab's ID, as tabs before it close.
		tb := rp.Tabs[rp.Chosen]
		ui.Column(c.Key("tab-"+tb.ID)).Grow(1).Shrink(1).MinHeight(0).Padding(0, 0, t.Drawer.BarHeight, 0).Children(func() {
			switch {
			case tb.Kind == TabPreview && tb.Preview != nil:
				preview(c, t, m, tb.ID, tb.Preview)
			case tb.Kind == TabDiff && tb.Diff != nil:
				diffView(c, t, tb.Diff)
			}
		})
		if mode == drawerDocked {
			return
		}
		// The scrim and the drawer lie over the island, out of its flow.
		if mode == drawerExpanded {
			scrim := ui.ButtonBase(c.Key("scrim")).Absolute().Top(t.Height.TabBar).Left(0).Right(0).Bottom(0).
				Background(t.Drawer.Scrim).Label(tx.DrawerCollapse()).Transition(t.Motion.Fade())
			if scrim.Clicked() {
				m.collapseDrawer(c)
			}
		}
		drawer(c, t, m, mode)
	})
}

// close takes tab i away. The chosen tab stays chosen; closing it chooses
// the one after it, or before it at the end, and closing the last leaves
// none chosen.
func (rp *RightPane) close(i int) {
	rp.Tabs = append(rp.Tabs[:i:i], rp.Tabs[i+1:]...)
	switch {
	case len(rp.Tabs) == 0:
		rp.Chosen = -1
	case i < rp.Chosen:
		rp.Chosen--
	case i == rp.Chosen:
		rp.Chosen = min(rp.Chosen, len(rp.Tabs)-1)
	}
}

func tabIcon(k TabKind) icons.Name {
	switch k {
	case TabFile:
		return icons.FileCode
	case TabImage:
		return icons.Image
	case TabDiff:
		return icons.GitCompare
	case TabBrowse:
		return icons.Folder
	}
	return icons.Globe
}

// tabTitle is a right tab's title (§9.11.1): previews' at most 24 runes,
// file names elided in their middle, keeping the extension (§3.2 rule 7).
func tabTitle(tx locales.Messages, tb RightTab) string {
	switch tb.Kind {
	case TabPreview:
		return textsafe.Line(tb.Title, 24)
	case TabDiff:
		return tx.TabDiffTitle(textsafe.Line(tb.Title, 48))
	}
	return textsafe.MiddlePath(tb.Title, 40)
}

// preview builds a web preview (§9.11.2), the right island's tab id: its
// toolbar, with a progress line at its bottom while the page loads, and
// its page, or why the page did not load. What lies over the page while it
// loads is out of the page's flow, so that it never resizes the web view
// (docs/DESIGN.md §3).
func preview(c *ui.Context, t *theme.Tokens, m *Model, id string, p *Preview) {
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id}) }
	ui.Row(c).Height(36).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
		if widget.IconButton(c, icons.ArrowLeft, tx.PreviewBack(), widget.Disabled(!p.CanBack)).Clicked() {
			act(DoPreviewBack)
		}
		if widget.IconButton(c, icons.ArrowRight, tx.PreviewForward(), widget.Disabled(!p.CanForward)).Clicked() {
			act(DoPreviewForward)
		}
		if widget.IconButton(c, icons.RotateCw, tx.PreviewReload()).Clicked() {
			act(DoPreviewReload)
		}
		ui.Row(c).Height(t.Height.Compact+2).Grow(1).Shrink(1).MinWidth(0).Radius(t.Radius.Md).Background(t.Color.Base).
			Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			shown := p.URL
			if p.Current != "" {
				shown = p.Current
			}
			urlText(c, t, shown, t.Type.Small, t.Color.Text)
			grow(c)
			// The tunnel's chip only while the page is on it.
			if p.Remote != 0 && sameOrigin(shown, p.URL) {
				st := t.Chip.Port
				label := ":" + strconv.Itoa(p.Remote)
				col := st.Text
				if p.Local != 0 && p.Local != p.Remote {
					label += " → " + strconv.Itoa(p.Local)
					col = t.Color.Warning
				}
				chip(c, t, st, func() {
					icon(c, icons.Cable, t.Icon.Small-2, col)
					mono(c, t, label, t.Type.Caption, col)
				})
			}
		})
		if widget.IconButton(c, icons.ExternalLink, tx.PreviewOpenBrowser()).Clicked() {
			act(DoPreviewOpenBrowser)
		}
		if p.State == PreviewLoading || p.State == PreviewSlow {
			ui.Progress(c.Key("loading"), -1).Label(tx.PreviewLoading()).Absolute().Left(0).Right(0).Bottom(0).Height(2)
		}
	})
	if p.State == PreviewFailed {
		// The web view hides, keeping its page; Retry shows it again as
		// the page loads.
		ui.Column(c.Key("failed")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			empty(c, t, icons.TriangleAlert, tx.PreviewLoadFailed(), textsafe.Line(p.Failure, 200), tx.PreviewRetry(), func() {
				act(DoPreviewReload)
			})
		})
		return
	}
	page := ui.Box(c.Key("page")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
		Radius(t.Radius.Md).Clip().Border(1, t.Color.Hairline)
	if p.Page != nil {
		p.Page(c, page)
	}
	if p.State == PreviewSlow {
		// Over the page's top, painted after the web view (§9.11.2).
		ui.Row(c.Key("slow")).Absolute().Top(36 + theme.Space(2)).Left(0).Right(0).Justify(ui.Center).PassThrough().
			Children(func() {
				ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
					Radius(t.Radius.Pill).Background(t.Color.Overlay).Border(1, t.Color.Hairline).Children(func() {
					icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning)
					text(c, tx.PreviewSlow(), t.Type.Small, t.Color.Text)
				})
			})
	}
}

// sameOrigin reports whether URLs a and b have the same scheme and host.
func sameOrigin(a, b string) bool {
	ua, err := urltext.Parse(a)
	if err != nil {
		return false
	}
	ub, err := urltext.Parse(b)
	return err == nil && ua.Scheme == ub.Scheme && ua.Host == ub.Host
}

// diffView builds the changes of a repository (§9.8): the header, the
// changed files and the chosen file's hunks.
func diffView(c *ui.Context, t *theme.Tokens, d *Diff) {
	tx := locales.In(c.Locale())
	added, removed := 0, 0
	for _, f := range d.Files {
		added += f.Added
		removed += f.Removed
	}
	// The header (§9.8): the branch, what the changes are against, and the
	// switch to only the staged ones.
	ui.Row(c).Height(36).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(3.5)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
		mono(c, t, textsafe.Line(d.Branch, 48), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		if d.Base != "" {
			text(c, tx.DiffBase(textsafe.Line(d.Base, 32)), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		grow(c)
		counts(c, t, added, removed)
		widget.Switch(c, &d.Staged, tx.DiffStaged()).Shrink(0)
	})
	if len(d.Files) == 0 {
		ui.Column(c).Grow(1).Children(func() { empty(c, t, icons.GitCompare, tx.DiffClean(), "", "", nil) })
		return
	}
	ui.Column(c).Shrink(0).Padding(0, theme.Space(2), theme.Space(2), theme.Space(2)).Gap(theme.Space(.5)).Children(func() {
		for i, f := range d.Files {
			b := ui.ButtonBase(c.Key(i)).Height(t.Height.Control).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
				Gap(theme.Space(2)).AlignItems(ui.Center).Label(textsafe.MiddlePath(f.Path, 64))
			switch {
			case i == d.Chosen:
				b.Background(t.Color.StateActive)
			case b.Hovered():
				b.Background(t.Color.StateHover)
			}
			if b.Clicked() {
				d.Chosen = i
			}
			b.Children(func() {
				mono(c, t, string(f.Status), t.Type.Caption, statusColor(t, f.Status)).Width(theme.Space(3.5))
				path := textsafe.MiddlePath(f.Path, 64)
				if f.Old != "" {
					path = textsafe.MiddlePath(f.Old, 32) + " → " + textsafe.MiddlePath(f.Path, 32)
				}
				mono(c, t, path, t.Type.Small, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
				counts(c, t, f.Added, f.Removed)
			})
		}
	})
	ui.Column(c).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
		Radius(t.Radius.Md).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip().Children(func() {
		for _, ln := range d.Lines {
			diffLine(c, t, ln)
		}
	})
}

// diffLine is one line of a hunk, its number and sign in a gutter.
func diffLine(c *ui.Context, t *theme.Tokens, ln DiffLine) {
	tc := t.Terminal.Colors
	row := ui.Row(c).Height(20).Shrink(0).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center)
	gutter, sign, gc := "", " ", tc.BrightBlack
	if ln.Num > 0 {
		gutter = strconv.Itoa(ln.Num)
	}
	switch ln.Kind {
	case LineHunk:
		row.Background(t.Color.StateHover)
		row.Children(func() { mono(c, t, ln.Text, t.Type.Small, t.Color.TextMuted) })
		return
	case LineAdded:
		row.Background(t.Diff.Added)
		sign, gc = "+", tc.Green
	case LineRemoved:
		row.Background(t.Diff.Removed)
		sign, gc = "-", tc.Red
	}
	row.Children(func() {
		mono(c, t, gutter, t.Type.Small, gc).Width(theme.Space(6)).TextAlign(ui.End)
		mono(c, t, sign, t.Type.Small, gc)
		mono(c, t, ln.Text, t.Type.Small, tc.Foreground).Shrink(1).MinWidth(0)
	})
}

// counts shows +added -removed.
func counts(c *ui.Context, t *theme.Tokens, added, removed int) {
	ui.Row(c).Gap(theme.Space(1.5)).Shrink(0).Children(func() {
		if added > 0 {
			mono(c, t, "+"+strconv.Itoa(added), t.Type.Caption, t.Diff.AddedCount)
		}
		if removed > 0 {
			mono(c, t, "-"+strconv.Itoa(removed), t.Type.Caption, t.Diff.RemovedCount)
		}
	})
}

// statusColor is the color of a git status letter (§5.4).
func statusColor(t *theme.Tokens, s byte) ui.Color {
	switch s {
	case 'M':
		return t.Diff.Modified
	case 'A':
		return t.Diff.Addition
	case 'D':
		return t.Diff.Deletion
	case 'R':
		return t.Diff.Renamed
	}
	return t.Diff.Untracked
}
