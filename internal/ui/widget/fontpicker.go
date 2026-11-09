package widget

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// FontChoice is one font a FontPicker offers.
type FontChoice struct {
	// Family is the family as Element.Font takes it; its row shows in it. ""
	// follows another font, as the Chat's does the interface's (ADR-0029), and
	// shows in the interface's.
	Family string
	// Label is the name shown: the family's for an installed font, with
	// "(built-in)" for one Phroura embeds.
	Label string
}

// fontRows is how many rows the list shows before it scrolls.
const fontRows = 8

// fontPickerState is a font picker's state from frame to frame. hi is the
// row highlighted among those the filter shows, -1 for none. ptr is where
// the pointer was over the list in the last frame, over whether it was,
// and seen whether there was a last frame since the popover opened: they
// tell a pointer moving from rows scrolling under it.
type fontPickerState struct {
	open, wasOpen bool
	query         string
	hi            int
	ptr           [2]float32
	over, seen    bool
	list          ui.ListState
}

type fontPickerKey struct{}

// FontPicker builds a font setting's picker (docs/DESIGN.md §9, §11.1)
// choosing *selected among fonts, and returns its trigger; Changed reports
// a new choice. fonts is nil while the list is still loading, off the main
// thread (§11.1).
//
// The trigger is a dropdown's (Select), showing the font's name in the
// font; a chosen family fonts lacks is marked not installed, never
// replaced. The popover holds a field filtering the fonts by name, which
// has the focus while it shows, and a list building only the rows in
// view, each in its own font, as DirectWrite caches only so many: so not
// SelectBase, which builds every option. Up and Down move the highlight,
// Enter chooses it, as does a click; Escape and a press outside close the
// popover. Name the trigger for assistive technology with Label.
func FontPicker(c *ui.Context, selected *string, fonts []FontChoice, o ...Opt) ui.Element {
	t := theme.Of(c)
	cfg := collect(o)
	msgs := locales.In(c.Locale())
	trigger := cfg.faded(ui.ButtonBase(c).Disabled(cfg.disabled))
	st := ui.Local(trigger, fontPickerKey{}, func() fontPickerState { return fontPickerState{hi: -1} })
	if trigger.Clicked() {
		st.open = !st.open
	}
	label, known := *selected, false
	for _, catalog := range [2][]FontChoice{fonts, cfg.installedFonts} {
		for _, f := range catalog {
			if f.Family == *selected {
				label, known = f.Label, true
				break
			}
		}
		if known {
			break
		}
	}
	fieldTrigger(t, trigger, st.open).Children(func() {
		ui.Text(c, label).SingleLine().Grow(1).Font(fontIn(*selected, t)).
			FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
		if (fonts != nil || cfg.installedFonts != nil) && !known {
			ui.Text(c, msgs.FontNotInstalled()).SingleLine().FontSize(t.Type.Small.Size).TextColor(t.Color.TextSecondary)
		}
		chevron(c, t)
	})

	opening := st.open && !st.wasOpen
	if opening {
		st.query, st.hi, st.seen = "", -1, false
		for i, f := range fonts {
			if f.Family == *selected {
				st.hi = i
				st.list.ScrollTo(i, ui.Center)
			}
		}
	}
	chosen, picked := "", false
	var field ui.Element
	ui.PopoverBase(keyOverlay(c, st.open, st), trigger, &st.open, func(panel ui.Element) {
		popoverPanel(t, panel)
		panel.Width(max(trigger.LayoutBounds().W, t.Layout.FontPicker)).Padding(t.Space(1)).Gap(t.Space(1))
		panel.Children(func() {
			ui.Row(c).Height(t.Height.Field).Padding(0, t.Space(2)).Gap(t.Space(2)).Radius(t.Radius.Md).
				Border(1, t.Color.Border).AlignItems(ui.Center).Children(func() {
				ui.Box(c).TextColor(t.Color.TextSecondary).Children(func() { icons.Icon(c, icons.Search, t.Icon.Small) })
				field = ui.TextInputBase(c, &st.query).Grow(1).Label(msgs.FontSearch()).Placeholder(msgs.FontSearch()).
					FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
			})
			shown := filterFonts(fonts, st.query)
			if field.Changed() {
				// What was typed changed the rows: the first match.
				st.hi = min(0, len(shown)-1)
				st.list.ScrollTo(0, ui.Start)
			}
			st.hi = min(st.hi, len(shown)-1)
			if f := fontKeys(field, st, len(shown)); f >= 0 {
				chosen, picked = fonts[shown[f]].Family, true
			}
			if f, ok := fontList(c, t, msgs, fonts, shown, *selected, st); ok && !picked {
				chosen, picked = f, true
			}
			ui.Text(c, msgs.FontRestartNote()).FontSize(t.Type.Small.Size).TextColor(t.Color.TextSecondary).
				Padding(t.Space(1), t.Space(2))
		})
	})
	if opening && st.open {
		// After PopoverBase noted the focus the picker came with, to give
		// it back (§8 rule 6).
		field.Focus()
	}
	if picked {
		st.open = false
		if chosen != *selected {
			*selected = chosen
			trigger.SetChanged()
		}
	}
	st.wasOpen = st.open
	return trigger
}

// fontKeys gives the field the list's keys, and returns the row Enter
// chose, or -1.
func fontKeys(field ui.Element, st *fontPickerState, n int) int {
	move := func(to int) {
		if n == 0 {
			return
		}
		st.hi = max(0, min(to, n-1))
		st.list.ScrollIntoView(st.hi)
	}
	switch {
	case field.Shortcut(0, ui.KeyDown):
		move(st.hi + 1)
	case field.Shortcut(0, ui.KeyUp):
		move(st.hi - 1)
	case field.Shortcut(0, ui.KeyPageDown):
		move(st.hi + fontRows - 1)
	case field.Shortcut(0, ui.KeyPageUp):
		move(st.hi - fontRows + 1)
	}
	if field.Submitted() && st.hi >= 0 && st.hi < n {
		return st.hi
	}
	return -1
}

// fontIn is the font list a family shows in: its own, then the interface's; ""
// the interface's alone.
func fontIn(family string, t *theme.Tokens) string {
	if family == "" {
		return t.Font.UI
	}
	return family + ", " + t.Font.UI
}

// fontList builds the list of the fonts shown and returns the family clicked,
// and whether one was.
func fontList(c *ui.Context, t *theme.Tokens, msgs locales.Messages, fonts []FontChoice, shown []int, selected string, st *fontPickerState) (string, bool) {
	chosen, picked := "", false
	hover := -1
	st.list.Key = func(i int) any { return fonts[shown[i]].Family }
	list := ui.List(c, &st.list, len(shown), func(i int) {
		f := fonts[shown[i]]
		row := ui.Row(c).Label(f.Label).Height(t.Height.MenuRow).Padding(0, t.Space(2.5)).Gap(t.Space(2.5)).
			Radius(t.Radius.Md).AlignItems(ui.Center)
		if row.Hovered() {
			hover = i
		}
		if row.Clicked() {
			chosen, picked = f.Family, true
		}
		if i == st.hi {
			row.Background(t.Color.StateHover)
		}
		row.Children(func() {
			ui.Text(c, f.Label).SingleLine().Grow(1).Font(fontIn(f.Family, t)).
				FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
			check := ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).TextColor(t.Color.TextSecondary)
			if f.Family == selected {
				check.Children(func() { icons.Icon(c, icons.Check, t.Icon.Medium) })
			}
		})
	}).MaxHeight(fontRows * t.Height.MenuRow)
	list.Children(func() {
		if len(shown) > 0 {
			return
		}
		empty := msgs.FontNoMatch()
		if fonts == nil {
			empty = msgs.FontLoading()
		}
		ui.Text(c, empty).FontSize(t.Type.Body.Size).TextColor(t.Color.TextSecondary).Padding(t.Space(2), t.Space(2.5))
	})
	// The pointer moves the highlight as it moves over a row, not as rows
	// scroll under it, as the keys scroll them, nor as the list shows
	// under it.
	x, y, over := list.PointerPosition()
	ptr := [2]float32{x, y}
	moved := st.seen && (over != st.over || over && ptr != st.ptr)
	if moved && hover >= 0 && hover != st.hi {
		st.hi = hover
		c.Invalidate()
	}
	st.ptr, st.over, st.seen = ptr, over, true
	return chosen, picked
}

// filterFonts returns the indices of the fonts whose label or family
// contains query, ignoring case.
func filterFonts(fonts []FontChoice, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]int, 0, len(fonts))
	for i, f := range fonts {
		if q == "" || strings.Contains(strings.ToLower(f.Label), q) || strings.Contains(strings.ToLower(f.Family), q) {
			out = append(out, i)
		}
	}
	return out
}
