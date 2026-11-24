package widget

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// Popover shows a popover (docs/DESIGN.md §9) below anchor while *open is
// true, or above it where the window has no room: an Overlay panel with
// Radius.Lg and the Pop elevation, which enters and leaves with
// Motion.Pop. fn builds its content and may style the panel further. A
// press outside or Escape closes it. It returns the panel, or an empty
// element while closed.
func Popover(c *ui.Context, anchor ui.Element, open *bool, fn func(panel ui.Element)) ui.Element {
	t := theme.Of(c)
	return ui.PopoverBase(keyOverlay(c, *open, open), anchor, open, func(panel ui.Element) {
		popoverPanel(t, panel)
		fn(panel)
	})
}

// overlayKey is the key keyOverlay gives an overlay.
type overlayKey struct{ id any }

// keyOverlay gives the overlay built next with c a key of its own, id,
// while it shows, and returns c. mygo tells the elements of overlays apart
// by their place among all the overlays of the frame: without a key, an
// overlay before it showing or going, as a menu closing as a dialog opens
// from its item, would build it anew, losing its state and the focus in
// it. id is unique to the widget, as a pointer to its state. Only while
// open: closed, PopoverBase and DialogBase build nothing, and the key
// would go to the element built next.
func keyOverlay(c *ui.Context, open bool, id any) *ui.Context {
	if open {
		return c.Key(overlayKey{id})
	}
	return c
}

func popoverPanel(t *theme.Tokens, panel ui.Element) {
	t.Elevation.Pop.Apply(panel.Margin(t.Space(1), 0, 0, 0).Radius(t.Radius.Lg).Background(t.Color.Overlay)).
		Transition(t.Motion.Pop())
}

// MenuItem is one item of a menu (§9, §9.16).
type MenuItem struct {
	Icon  icons.Name // 0 for none
	Label string
	// Shortcut is the item's shortcut as text, as "Ctrl+Shift+C", shown
	// at the right.
	Shortcut string
	// Danger marks a destructive item, put last after a separator: Danger
	// text, highlighted as a danger button is hovered (§9.16).
	Danger   bool
	Disabled bool
	// Separator makes the item a line between groups; its other fields
	// are unused.
	Separator bool
}

// menuState is a menu's state from frame to frame: whether it was open,
// the item highlighted (-1 for none), the item the pointer was last over,
// and whether the keyboard opened it, which highlights its first item.
type menuState struct {
	wasOpen bool
	hi      int
	hover   int
	keys    bool
}

type menuKey struct{}

// Menu shows a menu of items below anchor while *open is true, and
// returns the index of the item chosen in this frame, or -1; choosing one
// closes the menu. It takes the keyboard focus as it opens, and mygo gives
// it back to the element that had it as it closes (§8 rule 6). Up and
// Down move the highlight past separators and disabled items, as do Home
// and End and typing an item's first letter; Enter and Space choose the
// item highlighted, Escape and a press outside close the menu.
//
// Rows are Height.MenuRow high: icon, label, shortcut. The highlighted row
// lies on StateHover and keeps to Text and TextSecondary (§5.2), but for a
// danger item, which lies on Danger 12%.
func Menu(c *ui.Context, anchor ui.Element, open *bool, items []MenuItem) int {
	return MenuWith(c, anchor, open, items, MenuOptions{})
}

// MenuOptions add to a menu what Menu's has not.
type MenuOptions struct {
	// Label names the menu for assistive technology.
	Label string
	// Head is a line above the items, in Caption and TextMuted: what the
	// menu is about, as the file a choice opens.
	Head string
	// Foot builds controls below the items, after a line, as a checkbox
	// that goes with the choice.
	Foot func()
	// First highlights the first item as the menu opens, from the pointer
	// too, for Enter to take it.
	First bool
}

// MenuWith is Menu with opts.
func MenuWith(c *ui.Context, anchor ui.Element, open *bool, items []MenuItem, opts MenuOptions) int {
	st := ui.Local(anchor, menuKey{}, func() menuState { return menuState{hi: -1, hover: -1} })
	if opts.First && *open && !st.wasOpen {
		st.keys = true
	}
	return menu(c, anchor, open, items, st, opts)
}

func menu(c *ui.Context, anchor ui.Element, open *bool, items []MenuItem, st *menuState, opts MenuOptions) int {
	t := theme.Of(c)
	opening := *open && !st.wasOpen
	if opening {
		st.hi, st.hover = -1, -1
		// Opened from the keyboard, as Enter on its focused button, it
		// highlights its first item; from the pointer, none.
		if st.keys || anchor.FocusVisible() {
			st.hi = nextItem(items, -1, 1)
		}
	}
	chosen := -1
	panel := ui.PopoverBase(keyOverlay(c, *open, st), anchor, open, func(panel ui.Element) {
		popoverPanel(t, panel)
		panel.Role(ui.RoleMenu).FocusRing(false).MinWidth(t.Layout.MenuMin).Padding(t.Space(1))
		if opts.Label != "" {
			panel.Label(opts.Label)
		}
		menuKeys(panel, items, st, &chosen)
		// A row without an icon keeps the icons' room while others have
		// one, so the labels line up.
		iconRoom := slices.ContainsFunc(items, func(it MenuItem) bool { return it.Icon != 0 })
		panel.Children(func() {
			if opts.Head != "" {
				ui.Text(c, opts.Head).SingleLine().MaxWidth(t.Layout.MenuMin*1.5).FontSize(t.Type.Caption.Size).
					TextColor(t.Color.TextMuted).Padding(t.Space(1), t.Space(2.5), t.Space(1.5), t.Space(2.5))
			}
			for i, it := range items {
				if it.Separator {
					menuLine(c, t)
					continue
				}
				if menuRow(c, t, it, i, st, iconRoom) {
					chosen = i
				}
			}
			if opts.Foot != nil {
				menuLine(c, t)
				ui.Row(c).Padding(t.Space(1), t.Space(2.5)).AlignItems(ui.Center).Children(opts.Foot)
			}
		})
	})
	if opening && *open {
		// After PopoverBase noted the focus the menu came with, to give it
		// back (§8 rule 6).
		panel.Focus()
	}
	if chosen >= 0 {
		*open = false
	}
	st.wasOpen = *open
	if !*open {
		st.keys = false
	}
	return chosen
}

// menuLine is the line between a menu's groups.
func menuLine(c *ui.Context, t *theme.Tokens) {
	ui.Box(c).Height(1).Shrink(0).Margin(t.Space(1), t.Space(1)).Background(t.Color.Hairline)
}

// menuKeys gives the panel the menu's keys.
func menuKeys(panel ui.Element, items []MenuItem, st *menuState, chosen *int) {
	switch {
	case panel.Shortcut(0, ui.KeyDown):
		st.hi = nextItem(items, st.hi, 1)
	case panel.Shortcut(0, ui.KeyUp):
		st.hi = nextItem(items, st.hi, -1)
	case panel.Shortcut(0, ui.KeyHome):
		st.hi = nextItem(items, -1, 1)
	case panel.Shortcut(0, ui.KeyEnd):
		st.hi = nextItem(items, len(items), -1)
	case panel.Shortcut(0, ui.KeyEnter), panel.Shortcut(0, ui.KeySpace):
		if st.hi >= 0 && choosable(items, st.hi) {
			*chosen = st.hi
		}
	}
	panel.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputText {
			return false
		}
		r, _ := utf8.DecodeRuneInString(ev.Text)
		if r == utf8.RuneError || unicode.IsSpace(r) {
			return false
		}
		if i := typedItem(items, st.hi, r); i >= 0 {
			st.hi = i
		}
		return true
	})
}

// menuRow draws item i, in iconRoom an icon's room before its label
// even without one, and reports whether it was clicked.
func menuRow(c *ui.Context, t *theme.Tokens, it MenuItem, i int, st *menuState, iconRoom bool) bool {
	row := ui.Row(c).Role(ui.RoleMenuItem).Label(it.Label).Disabled(it.Disabled).
		Height(t.Height.MenuRow).Shrink(0).Padding(0, t.Space(2.5)).Gap(t.Space(2.5)).
		Radius(t.Radius.Md).AlignItems(ui.Center)
	if row.Hovered() {
		// The pointer moves the highlight as it comes over a row; the keys
		// move it away without the pointer moving.
		if st.hover != i {
			st.hi = i
		}
		st.hover = i
	} else if st.hover == i {
		st.hover = -1
	}
	clicked := row.Clicked()
	fg, glyph, bg := t.Color.Text, t.Color.TextSecondary, ui.Transparent
	if it.Danger {
		fg, glyph = t.Button.Danger.Text, t.Button.Danger.Text
	}
	if st.hi == i && !it.Disabled {
		bg = t.Color.StateHover
		if it.Danger {
			bg, fg, glyph = t.Button.Danger.Hover, t.Button.Danger.HoverText, t.Button.Danger.HoverText
		}
	}
	row.Background(bg).Children(func() {
		if it.Icon != 0 {
			ui.Box(c).TextColor(glyph).Children(func() { icons.Icon(c, it.Icon, t.Icon.Medium) })
		} else if iconRoom {
			ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0)
		}
		ui.Text(c, it.Label).SingleLine().Grow(1).FontSize(t.Type.Body.Size).TextColor(fg)
		if it.Shortcut != "" {
			ui.Text(c, it.Shortcut).SingleLine().FontSize(t.Type.Small.Size).TextColor(t.Color.TextSecondary)
		}
	})
	return clicked
}

func choosable(items []MenuItem, i int) bool {
	return i >= 0 && i < len(items) && !items[i].Separator && !items[i].Disabled
}

// nextItem returns the next item from i in direction dir (1 or -1) that
// can be chosen, wrapping around, or i when there is none.
func nextItem(items []MenuItem, i, dir int) int {
	n := len(items)
	for k := 1; k <= n+1; k++ {
		j := i + dir*k
		if j < 0 || j >= n {
			j = ((j % n) + n) % n
		}
		if choosable(items, j) {
			return j
		}
	}
	return i
}

// typedItem returns the next item after i that can be chosen and whose
// label starts with r, ignoring case, or -1.
func typedItem(items []MenuItem, i int, r rune) int {
	n := len(items)
	for k := 1; k <= n; k++ {
		j := ((i+k)%n + n) % n
		label := strings.TrimSpace(items[j].Label)
		first, _ := utf8.DecodeRuneInString(label)
		if choosable(items, j) && unicode.ToLower(first) == unicode.ToLower(r) {
			return j
		}
	}
	return -1
}

// contextY is where a menu of items opens for a click y from the target's
// top: at the click, where the menu has room below it or above it (the
// popover's own choice); higher, so that it ends at the window's bottom,
// where it has room on neither side, as in the middle of a short window.
// A menu drawn past the window's edge would have items out of reach.
func contextY(c *ui.Context, target ui.Element, y float32, items []MenuItem) float32 {
	t := theme.Of(c)
	h := 2*t.Space(1) + 2*t.Space(2)
	for _, it := range items {
		if it.Separator {
			h += 1 + 2*t.Space(1)
		} else {
			h += t.Height.MenuRow
		}
	}
	_, window := c.Size()
	at := target.Bounds().Y + y
	if window <= 0 || at+h <= window || at >= h {
		return y
	}
	return y - (at + h - window)
}

// contextState is a context menu's state: where it opens, from the
// target's top left corner, or below the target when the keyboard opened
// it.
type contextState struct {
	open  bool
	below bool
	x, y  float32
	menu  menuState
}

type contextKey struct{}

// ContextMenu gives target a menu of items (§9.16) that opens where it is
// clicked with the secondary button, or below it for the menu key or
// Shift+F10 while it has the focus, and returns the index of the item
// chosen in this frame, or -1. Build it right after target, in the same
// frame.
func ContextMenu(c *ui.Context, target ui.Element, items []MenuItem) int {
	st := ui.Local(target, contextKey{}, func() contextState {
		return contextState{menu: menuState{hi: -1, hover: -1}}
	})
	clicked := target.RightClicked()
	if clicked {
		x, y, _ := target.PointerPosition()
		st.open, st.below, st.x, st.y = true, false, x, contextY(c, target, y, items)
		st.menu.wasOpen = false // open afresh where clicked
	}
	if target.Shortcut(0, ui.KeyContextMenu) || target.Shortcut(ui.Shift, ui.KeyF10) {
		st.open, st.below = true, true
		st.menu.wasOpen, st.menu.keys = false, true
	}
	if !st.open {
		st.menu.wasOpen = false
		return -1
	}
	anchor := target
	if !st.below {
		// A point of the target: a zero-size anchor attached to its top
		// left corner, as mygo's own menus open (ui/popovermenu.go).
		ui.Overlay(c, func() {
			anchor = ui.Box(c.Key(overlayKey{st})).Size(0, 0).
				AttachTo(target, ui.AnchorTopLeft, ui.AnchorTopLeft).Margin(st.y, 0, 0, st.x)
		})
	}
	chosen := menu(c, anchor, &st.open, items, &st.menu, MenuOptions{})
	if clicked && !st.open && chosen < 0 {
		// A secondary click on the target while the menu shows, its press
		// and release in the same frame, as when the main thread was busy:
		// the press, outside the menu, closed it. Open it again where
		// clicked, in the next frame. (Pressed and released in two frames,
		// as ui.Tester sends them, the release's frame opens it.)
		st.open, st.menu.wasOpen = true, false
		c.Invalidate()
	}
	return chosen
}
