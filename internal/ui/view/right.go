package view

import (
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/textsafe/urltext"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// right builds the right island (§2.1, §9.11): the shown session's tabs,
// the chosen one's content and the activity drawer over it (§3). With no
// tab chosen, the activity fills the island under the tabs: tabs agents
// open then wait on the tab bar (§3.2 rule 4).
func right(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	isl := t.Elevation.Island.Apply(slot.Background(t.Color.Raised).Radius(t.Radius.Lg)).Clip()
	m.RightFocused, m.RightHovered = isl.FocusWithin(), isl.Hovered()
	rp := &m.Right
	if !rp.Inbox {
		rp.noteChosen()
	}
	// The Unassigned tab is there while something is (§9.11.7).
	inbox := len(m.Unowned) > 0
	rp.Inbox = rp.Inbox && inbox
	isl.Column().Children(func() {
		// The tab bar is there while a session shows, for its "+" (§9.11.1),
		// or while something is unassigned.
		if m.Shown != "" || len(rp.Tabs) > 0 || inbox {
			tabs := make([]widget.Tab, len(rp.Tabs), len(rp.Tabs)+1)
			for i, tb := range rp.Tabs {
				tabs[i] = widget.Tab{Icon: tabIcon(tb), Title: tabTitle(tx, tb), Agent: tb.Agent, Pinned: tb.Pinned, Closable: true,
					Movable: true, Menu: tabMenu(tx, tb), ID: tb.ID, Unsaved: tb.File.Dirty()}
			}
			if inbox {
				tabs = append(tabs, widget.Tab{Icon: icons.Inbox, Title: tx.TabUnowned(len(m.Unowned))})
			}
			// The bar chooses among the session's tabs and the Unassigned
			// one after them; only the user's choice changes either.
			chosen := rp.Chosen
			if rp.Inbox {
				chosen = len(rp.Tabs)
			}
			before := chosen
			ui.Row(c).Height(t.Height.TabBar).Shrink(0).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
				r := widget.TabStrip(c, &chosen, tabs)
				r.Bar.Grow(1).Shrink(1).MinWidth(0)
				closed, menuTab, item := r.Closed, r.MenuTab, r.MenuItem
				if chosen != before {
					rp.ForgetOpeners()
					rp.Inbox = inbox && chosen == len(rp.Tabs)
					if !rp.Inbox {
						rp.Chosen = chosen
						m.PickedTab(rp.Tabs[chosen])
					}
				}
				// The Unassigned tab is not movable, and stays last.
				if r.MoveFrom >= 0 && r.MoveFrom < len(rp.Tabs) && r.MoveTo <= len(rp.Tabs) {
					rp.move(r.MoveFrom, r.MoveTo)
					closed, menuTab = -1, -1
				}
				if menuTab >= 0 && menuTab < len(rp.Tabs) {
					closed = rp.tabMenuChosen(m, menuTab, item, closed)
				}
				if closed >= 0 && closed < len(rp.Tabs) {
					id := rp.Tabs[closed].ID
					if rp.Tabs[closed].File.Dirty() {
						// Its changes are lost only by the user's choice
						// (ADR-0059): ask, the tab staying.
						rp.askLeave(id, leaveClose)
					} else {
						rp.Close(closed)
						m.do(Action{Kind: DoCloseTab, Tab: id})
					}
				}
				if m.Shown != "" {
					opener(c, t, m)
				}
			})
		}
		// The island is built while hidden too (widget.ThreePane keeps its
		// state), so what it shows goes by the tab chosen, not the drawer.
		if !rp.Inbox && (rp.Chosen < 0 || rp.Chosen >= len(rp.Tabs)) {
			activityPane(c, t, m, true)
			return
		}
		mode := m.drawerMode()
		// The activity bar lies over the content's bottom; the content
		// leaves it room, so that it hides nothing (§3.1). It keeps its
		// state by the tab's ID, as tabs before it close.
		key := "inbox"
		if !rp.Inbox {
			key = "tab-" + rp.Tabs[rp.Chosen].ID
		}
		ui.Column(c.Key(key)).Grow(1).Shrink(1).MinHeight(0).Padding(0, 0, t.Drawer.BarHeight, 0).Children(func() {
			if rp.Inbox {
				unowned(c, t, m)
				return
			}
			switch tb := rp.Tabs[rp.Chosen]; {
			case tb.Kind == TabPreview && tb.Preview != nil:
				preview(c, t, m, tb.ID, tb.Preview)
			case tb.Kind == TabDiff && tb.Diff != nil:
				diffView(c, t, m, tb.ID, tb.Diff)
			case tb.Kind == TabFile && tb.File != nil:
				fileView(c, t, m, tb.ID, tb.File)
			case tb.Kind == TabImage && tb.Image != nil:
				imageView(c, t, m, tb.ID, tb.Image)
			case tb.Kind == TabBrowse && tb.Browse != nil:
				browseView(c, t, m, tb.ID, tb.Browse)
			case tb.Kind == TabAgents && tb.Agents != nil:
				agentsView(c, t, m, tb.ID, tb.Agents)
			case tb.Kind == TabStats && tb.Stats != nil:
				statsView(c, t, m, tb.ID, tb.Stats)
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

// unowned lists what agents opened for no session the window could tell
// (§9.11.7): where each came from, what it is and when, to open in the
// shown session or to clear.
func unowned(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2.5), 0, theme.Space(4)).Gap(theme.Space(2.5)).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
		text(c, tx.UnownedTitle(), t.Type.Title, t.Color.Text).Shrink(0)
		grow(c)
		if widget.Button(c, widget.Ghost, tx.UnownedClearAll()).Clicked() {
			m.Unowned = nil
			m.Right.Inbox = false
			m.do(Action{Kind: DoClearUnowned})
		}
	})
	ui.Scroll(c.Key("unowned")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(theme.Space(2)).Gap(theme.Space(.5)).Children(func() {
			text(c, tx.UnownedHint(), t.Type.Caption, t.Color.TextMuted).Padding(theme.Space(1), theme.Space(2.5), theme.Space(2), theme.Space(2.5))
			for _, u := range slices.Clone(m.Unowned) {
				unownedRow(c.Key(u.ID), t, m, u)
			}
		})
	})
}

// unownedRow is one unassigned tab: its kind, its title, the agent and the
// directory it came from, its time, Open and Clear.
func unownedRow(c *ui.Context, t *theme.Tokens, m *Model, u Unowned) {
	tx := locales.In(c.Locale())
	row := ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).Gap(theme.Space(2.5)).AlignItems(ui.Center).Radius(t.Radius.Md)
	if row.Hovered() {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		ui.Box(c).Size(26, 26).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Stage).Border(1, t.Color.Hairline).
			Center().Children(func() { icon(c, tabIcon(RightTab{Kind: u.Kind, Title: u.Title}), t.Icon.Small, t.Color.TextMuted) })
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
			text(c, tabTitle(tx, RightTab{Kind: u.Kind, Title: u.Title}), t.Type.BodyStrong, t.Color.Text)
			ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).MinWidth(0).Children(func() {
				agent := u.Agent
				if agent == "" {
					agent = tx.UnownedUnknownAgent()
				}
				if u.Mark != 0 {
					icon(c, u.Mark, t.Icon.Small, t.Color.TextMuted).Shrink(0)
				}
				text(c, agent, t.Type.Caption, t.Color.TextMuted).Shrink(0)
				if u.Dir != "" {
					mono(c, t, textsafe.MiddlePath(u.Dir, 48), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				}
			})
		})
		mono(c, t, clock(c.Locale(), u.Time), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		if widget.Button(c, widget.Secondary, tx.UnownedOpen()).Clicked() {
			m.takeUnowned(u.ID)
			m.do(Action{Kind: DoOpenUnowned, Tab: u.ID})
		}
		if widget.IconButton(c, icons.X, tx.UnownedClear()).Clicked() {
			m.takeUnowned(u.ID)
			m.do(Action{Kind: DoClearUnowned, Tab: u.ID})
		}
	})
}

// takeUnowned takes the unassigned tab id out of the list; the island
// leaves the Unassigned tab with the last.
func (m *Model) takeUnowned(id string) {
	m.Unowned = slices.DeleteFunc(m.Unowned, func(u Unowned) bool { return u.ID == id })
	if len(m.Unowned) == 0 {
		m.Right.Inbox = false
	}
}

// move moves tab from before tab to, len for the end, at the user's
// doing (§9.12); the tab chosen stays chosen. The app keeps the order
// the tabs came in apart from it, for an agent's sixth tab to replace the
// oldest (§3.2 rule 4).
func (rp *RightPane) move(from, to int) {
	chosen := ""
	if rp.Chosen >= 0 && rp.Chosen < len(rp.Tabs) {
		chosen = rp.Tabs[rp.Chosen].ID
	}
	rp.Tabs = widget.Moved(rp.Tabs, from, to)
	if chosen != "" {
		rp.Chosen = slices.IndexFunc(rp.Tabs, func(tb RightTab) bool { return tb.ID == chosen })
	}
}

// Close takes tab i away (§9.11.1). The chosen tab stays chosen; closing it
// goes back to the tab it was opened from, while that is open, or else to the
// tab chosen before it, or else chooses the one after it, or before it at the
// end. Closing the last leaves none chosen.
func (rp *RightPane) Close(i int) {
	opener := rp.Tabs[i].Opener
	rp.Tabs = append(rp.Tabs[:i:i], rp.Tabs[i+1:]...)
	switch {
	case len(rp.Tabs) == 0:
		rp.Chosen = -1
	case i < rp.Chosen:
		rp.Chosen--
	case i == rp.Chosen:
		rp.Chosen = min(rp.Chosen, len(rp.Tabs)-1)
		last := -1
		for j, tb := range rp.Tabs {
			if tb.ChosenAt > 0 && (last < 0 || tb.ChosenAt > rp.Tabs[last].ChosenAt) {
				last = j
			}
		}
		if back := slices.IndexFunc(rp.Tabs, func(tb RightTab) bool { return tb.ID == opener }); opener != "" && back >= 0 {
			rp.Chosen = back
		} else if last >= 0 {
			rp.Chosen = last
		}
	}
}

// noteChosen counts the chosen tab as the one chosen last (ChosenAt), as the
// island shows it: a tab chosen and left again before it showed does not
// count.
func (rp *RightPane) noteChosen() {
	if rp.Chosen < 0 || rp.Chosen >= len(rp.Tabs) {
		return
	}
	top := uint64(0)
	for i, tb := range rp.Tabs {
		if i != rp.Chosen {
			top = max(top, tb.ChosenAt)
		}
	}
	if rp.Tabs[rp.Chosen].ChosenAt <= top {
		rp.Tabs[rp.Chosen].ChosenAt = top + 1
	}
}

// ForgetOpeners drops where all the tabs go back to: the user chose a tab
// themselves, so closing one goes by its place from now on (§9.11.1). Opening
// a tab from another, and going back as one closes, leave them be.
func (rp *RightPane) ForgetOpeners() {
	for i := range rp.Tabs {
		rp.Tabs[i].Opener = ""
	}
}

// tabIcon is a right tab's icon (§9.11.1): a file's goes by its
// extension.
func tabIcon(tb RightTab) icons.Name {
	switch tb.Kind {
	case TabFile:
		return fileIcon(tb.Title)
	case TabImage:
		return icons.Image
	case TabDiff, TabChange:
		return icons.GitCompare
	case TabBrowse:
		return icons.Folder
	case TabAgents:
		return icons.Bot
	case TabStats:
		return icons.Activity
	}
	return icons.Globe
}

// fileIcon is the icon of a file named name, by its extension.
func fileIcon(name string) icons.Name {
	switch strings.ToLower(path.Ext(name)) {
	case ".json", ".jsonc", ".json5":
		return icons.FileJson
	case ".md", ".mdx", ".txt", ".log", ".rst", ".csv":
		return icons.FileText
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico":
		return icons.Image
	case "":
		return icons.File
	}
	return icons.FileCode
}

// tabMenu is a right tab's context menu (§9.11.1, §9.16): pin or unpin,
// close it, close the others.
func tabMenu(tx locales.Messages, tb RightTab) []widget.MenuItem {
	pin := widget.MenuItem{Icon: icons.Pin, Label: tx.TabPin()}
	if tb.Pinned {
		pin = widget.MenuItem{Icon: icons.PinOff, Label: tx.TabUnpin()}
	}
	items := []widget.MenuItem{
		pin,
		{Separator: true},
		{Icon: icons.X, Label: tx.TabClose()},
		{Label: tx.TabCloseOthers()},
	}
	// Files and images can go to the center (ADR-0108 §4); Git tabs stay
	// (ADR-0120 §1).
	if tb.Kind == TabFile || tb.Kind == TabImage {
		items = append(items, widget.MenuItem{Separator: true}, widget.MenuItem{Icon: icons.PanelTop, Label: tx.TabToCenter()})
	}
	return items
}

// tabMenuChosen does item of tab i's menu, and returns the tab to close
// now, closed when it is none of the menu's.
func (rp *RightPane) tabMenuChosen(m *Model, i, item, closed int) int {
	tb := &rp.Tabs[i]
	switch item {
	case 0:
		tb.Pinned = !tb.Pinned
		k := DoPinTab
		if !tb.Pinned {
			k = DoUnpinTab
		}
		m.do(Action{Kind: k, Tab: tb.ID})
	case 2:
		return i
	case 3:
		// The app closes them, but the pinned ones, and chooses tab i.
		m.do(Action{Kind: DoCloseOtherTabs, Tab: tb.ID})
	case 5:
		m.do(Action{Kind: DoTabToCenter, Tab: tb.ID})
	}
	return closed
}

// tabTitle is a right tab's title (§9.11.1): previews' at most 24 runes,
// file names elided in their middle, keeping the extension (§3.2 rule 7).
func tabTitle(tx locales.Messages, tb RightTab) string {
	switch tb.Kind {
	case TabPreview:
		return textsafe.Line(tb.Title, 24)
	case TabDiff:
		return tx.TabDiffTitle(textsafe.Line(tb.Title, 48))
	case TabAgents:
		return tx.TabAgents()
	case TabStats:
		return tx.TabStats()
	case TabChange:
		name := textsafe.MiddlePath(tb.Title, 40)
		if s := changeSuffix(tx, tb.Change); s != "" {
			return tx.TabChangeTitle(name, s)
		}
		return name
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
		if b := p.Browser; b != nil && b.Live && b.User {
			// The user drives the agent's tab: its commands wait for this.
			if widget.Button(c, widget.Secondary, tx.BrowserHandBack(), widget.Compact()).Shrink(0).
				Tooltip(tx.BrowserTabYours()).Clicked() {
				act(DoBrowserHandBack)
			}
		}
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
	const border = 1
	// What lies over the page lies in its frame, placed against the page.
	frame := ui.Column(c.Key("page-frame")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5))
	frame.Children(func() {
		page := ui.Box(c.Key("page")).Grow(1).Shrink(1).MinHeight(0).Radius(t.Radius.Md).Clip().Border(border, t.Color.Hairline)
		// The island is built while hidden: a page a screenshot mounted
		// elsewhere is not built twice.
		if p.Page != nil && m.captured != id && !m.mounted[id] {
			p.Page(c, page)
			if m.Capture != nil && m.Capture.Tab == id && m.Capture.Page != nil {
				m.Capture.Frames++
			}
			if !m.Panes.RightHidden {
				// The page inside the border, as a capture mounts it bare.
				m.pageSlot = page.Bounds()
				m.pageSlot.W, m.pageSlot.H = m.pageSlot.W-2*border, m.pageSlot.H-2*border
			}
		}
		if b := p.Browser; b != nil && b.Live && !b.User {
			browserShield(c, t, m, id)
		}
	})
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

// browserShield lies over an agent's web tab while the agent drives it
// (protocol §5.7): it takes the user's pointer off the page, which still
// shows the agent's work, and offers to take over. CDP's input goes to the
// page under it all the same (S19). Painted after the web view, as the
// slow load's note.
func browserShield(c *ui.Context, t *theme.Tokens, m *Model, id string) {
	tx := locales.In(c.Locale())
	shield := ui.Box(c.Key("agent-shield")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(t.Radius.Md).
		Background(t.Color.StateHover)
	_ = shield.Pressed() // the press is the shield's, not the page's
	ui.Row(c.Key("agent-driving")).Absolute().Left(0).Right(0).Bottom(theme.Space(4)).Justify(ui.Center).PassThrough().
		Children(func() {
			pill := ui.Row(c).Height(t.Height.Control+theme.Space(2)).Padding(0, theme.Space(1.5), 0, theme.Space(3)).Gap(theme.Space(2.5)).
				AlignItems(ui.Center).Radius(t.Radius.Pill).Background(t.Color.Overlay).Border(1, t.Color.Hairline)
			for _, s := range t.Card.Elevation.Shadows {
				pill = pill.Shadow(s.X, s.Y, s.Blur, s.Spread, s.Color)
			}
			pill.Children(func() {
				icon(c, icons.Bot, t.Icon.Small, t.Color.TextSecondary)
				text(c, tx.BrowserAgentDriving(), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
				if widget.Button(c, widget.Secondary, tx.CardHandoffTake(), widget.Compact()).Shrink(0).Clicked() {
					m.do(Action{Kind: DoBrowserTakeOver, Tab: id})
				}
			})
		})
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
