package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// Tab is one tab of a tab bar (docs/DESIGN.md §9.11.1, §9.12).
type Tab struct {
	Icon icons.Name // 0 for none
	// Title is shown as it is: make text from an agent safe and short
	// first (textsafe.Line, 24 runes for a preview, §9.11.1).
	Title string
	// Pending marks a terminal tab whose session waits for you with an
	// AccentDot before the title (§5.3).
	Pending bool
	// Agent marks a tab an agent opened with a TextMuted dot after the
	// title (§8 rule 7).
	Agent bool
	// Pinned shows a pin after the title: agents replace no pinned tab.
	Pinned bool
	// Closable gives the tab a × button, which shows while the tab is
	// hovered or chosen, and lets a middle click close it.
	Closable bool
	// Menu is the tab's context menu (§9.16), nil for none.
	Menu []MenuItem
}

// TabBar builds a tab bar Height.TabBar high choosing *selected among
// tabs, scrolling sideways when they do not fit, and returns it with the
// index of a tab the user closed in this frame, or -1. Changed on the bar
// reports a new choice. The chosen tab lies on StateActive in weight 500,
// never the accent (§9). The arrows, Home and End move the choice while a
// tab has the focus. With *selected out of range, as -1, no tab is chosen
// until the user chooses one: the right island shows its activity then
// (§3.2 rule 4).
func TabBar(c *ui.Context, selected *int, tabs []Tab) (ui.Element, int) {
	bar, closed, _, _ := TabBarMenus(c, selected, tabs)
	return bar, closed
}

// TabBarMenus is TabBar with the tabs' context menus: it also returns the
// tab whose menu item was chosen in this frame and the item, or -1, -1.
func TabBarMenus(c *ui.Context, selected *int, tabs []Tab) (bar ui.Element, closed, menuTab, menuItem int) {
	t := theme.Of(c)
	closed, menuTab, menuItem = -1, -1, -1
	// TabsBase keeps its choice in range; *selected changes only when the
	// user chooses.
	sel := *selected
	bar = ui.ScrollHorizontal(c).Height(t.Height.TabBar).Shrink(0).AlignItems(ui.Center)
	// TabsBase makes its list where it is called: inside the scroll, or
	// the list sits beside an empty scroll and pushes what follows the
	// bar out of the window.
	var p ui.TabsParts
	// shown is the tab last brought into view, and the bar's width then:
	// a tab chosen since, as one just opened past the bar's end, scrolls
	// into view, and again as the bar narrows or widens. A bar with no
	// width yet, as in a hidden island, waits until it has one.
	shown := ui.Local(bar, "shown", func() tabShown { return tabShown{tab: -1} })
	width := bar.Bounds().W
	bar.Children(func() {
		p = ui.TabsBase(c, &sel, len(tabs))
		p.List.Height(t.Height.TabBar).Padding(0, theme.Space(1.5)).Gap(theme.Space(.5)).AlignItems(ui.Center).
			Children(func() {
				for i, tb := range tabs {
					tab := p.Tab(i)
					if i == *selected && width > 0 && *shown != (tabShown{i, width}) {
						tab.ScrollIntoView()
						*shown = tabShown{i, width}
					}
					if tabItem(c, t, tab, tb, i == *selected) {
						closed = i
					}
					if len(tb.Menu) > 0 {
						if k := ContextMenu(c, tab, tb.Menu); k >= 0 {
							menuTab, menuItem = i, k
						}
					}
				}
			})
	})
	if p.List.Changed() {
		*selected = sel
		bar.SetChanged()
	}
	return bar, closed, menuTab, menuItem
}

// tabShown is the tab a tab bar last brought into view, at its width.
type tabShown struct {
	tab   int
	width float32
}

// tabItem draws one tab and reports whether the user closed it.
func tabItem(c *ui.Context, t *theme.Tokens, tab ui.Element, tb Tab, on bool) bool {
	closed := false
	hovered := tab.Hovered()
	bg, fg, weight := ui.Transparent, t.Color.TextSecondary, t.Type.Body.Weight
	switch {
	case on:
		bg, fg, weight = t.Color.StateActive, t.Color.Text, t.Type.Label.Weight
	case hovered:
		bg, fg = t.Color.StateHover, t.Color.Text
	}
	right := theme.Space(2.5)
	if tb.Closable {
		right = theme.Space(1)
		// The middle button comes as input between frames, which the
		// frame after it reads.
		middle := ui.Local(tab, "middle", func() bool { return false })
		if *middle {
			closed, *middle = true, false
		}
		tab.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 2 {
				*middle = true
				return true
			}
			return false
		})
	}
	tab.Height(t.Height.Control).Padding(0, right, 0, theme.Space(2.5)).Gap(theme.Space(1.5)).
		Radius(t.Radius.Md).AlignItems(ui.Center).Background(bg).TextColor(fg).Transition(t.Motion.Colors())
	tab.Children(func() {
		if tb.Pending {
			dot(c, 6, t.Color.AccentDot)
		}
		if tb.Icon != 0 {
			icons.Icon(c, tb.Icon, t.Icon.Small)
		}
		ui.Text(c, tb.Title).SingleLine().FontSize(t.Type.Label.Size).FontWeight(weight)
		if tb.Agent {
			dot(c, 4, t.Color.TextMuted)
		}
		if tb.Pinned {
			ui.Box(c).TextColor(t.Color.TextMuted).Children(func() { icons.Icon(c, icons.Pin, t.Icon.Small) })
		}
		if tb.Closable && tabClose(c, t, on || hovered).Clicked() {
			closed = true
		}
	})
	return closed
}

// tabClose is a tab's × button, kept in its place while hidden so that
// the tab keeps its width as the pointer comes and goes.
func tabClose(c *ui.Context, t *theme.Tokens, shown bool) ui.Element {
	label := locales.In(c.Locale()).TabClose()
	size := t.Height.Control - 2*theme.Space(1.25)
	b := ui.ButtonBase(c).Size(size, size).Radius(t.Radius.Sm).Label(label).Tooltip(label)
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if !shown {
		b.Opacity(0).IgnoreInput(true)
	}
	return b.Children(func() { icons.Icon(c, icons.X, t.Icon.Small) })
}

// dot is a status dot d DIPs across.
func dot(c *ui.Context, d float32, col ui.Color) {
	ui.Box(c).Size(d, d).Shrink(0).Radius(d / 2).Background(col)
}
