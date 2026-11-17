package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// Option is one choice of a Select. Detail, when set, follows the label in
// TextSecondary, as a model's ID after its name.
type Option[T comparable] struct {
	Value  T
	Label  string
	Detail string
}

// Select builds a dropdown (docs/DESIGN.md §9) choosing *selected among
// options and returns its trigger; Changed reports a new choice. It is for
// a few options, as a duration or a line height: every option is built
// while the list shows, as SelectBase's arrows move only among the
// options of the frame. The trigger is Height.Field high, outlined, the
// choice's label and a chevron; the list is a popover entering with
// Motion.Pop, its highlighted option on StateHover, the chosen one
// checked. Name it for assistive technology with Label. It reads the
// option Disabled.
func Select[T comparable](c *ui.Context, selected *T, options []Option[T], o ...Opt) ui.Element {
	t := theme.Of(c)
	cfg := collect(o)
	sel := ui.SelectBase(c, selected)
	trigger := fieldTrigger(t, cfg.faded(sel.Trigger.Disabled(cfg.disabled)), sel.Open())
	var shown Option[T]
	for _, op := range options {
		if op.Value == *selected {
			shown = op
		}
	}
	trigger.Children(func() {
		optionText(c, t, shown)
		chevron(c, t)
	})
	keyOverlay(c, sel.Open(), selected)
	sel.Popup(func(panel ui.Element) {
		popoverPanel(t, panel)
		panel.Padding(t.Space(1))
		for _, op := range options {
			item := sel.Item(op.Value).Height(t.Height.MenuRow).Padding(0, t.Space(2.5)).Gap(t.Space(2.5)).
				Radius(t.Radius.Md).AlignItems(ui.Center)
			if item.Highlighted() {
				item.Background(t.Color.StateHover)
			}
			item.Children(func() {
				optionText(c, t, op)
				check := ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).TextColor(t.Color.TextSecondary)
				if op.Value == *selected {
					check.Children(func() { icons.Icon(c, icons.Check, t.Icon.Medium) })
				}
			})
		}
	})
	return trigger
}

// optionText is an option's label, and its detail after it, taking the row's
// width; the label keeps its room, the detail gives way first.
func optionText[T comparable](c *ui.Context, t *theme.Tokens, op Option[T]) {
	if op.Detail == "" {
		ui.Text(c, op.Label).SingleLine().Grow(1).FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
		return
	}
	ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		ui.Text(c, op.Label).SingleLine().Shrink(0).FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
		ui.Text(c, op.Detail).SingleLine().Grow(1).Shrink(1).MinWidth(0).FontSize(t.Type.Small.Size).TextColor(t.Color.TextSecondary)
	})
}

// fieldTrigger styles the trigger of a dropdown: Height.Field high,
// outlined, on StateHover while hovered or open.
func fieldTrigger(t *theme.Tokens, e ui.Element, open bool) ui.Element {
	e = e.Height(t.Height.Field).Padding(0, t.Space(2), 0, t.Space(3)).Gap(t.Space(2)).
		Radius(t.Radius.Md).Border(1, t.Color.Border).AlignItems(ui.Center).Transition(t.Motion.Colors())
	if !e.IsDisabled() && (e.Hovered() || open) {
		e.Background(t.Color.StateHover)
	}
	return e
}

// chevron is the arrow at the end of a dropdown's trigger.
func chevron(c *ui.Context, t *theme.Tokens) {
	ui.Box(c).TextColor(t.Color.TextSecondary).Children(func() { icons.Icon(c, icons.ChevronDown, t.Icon.Small) })
}
