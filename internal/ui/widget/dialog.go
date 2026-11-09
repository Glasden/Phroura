package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// dialogState is whether a dialog showed in the last frame.
type dialogState struct{ wasOpen bool }

// dialogKey keys a dialog's holder and, apart, its overlay.
type dialogKey struct {
	open   *bool
	holder bool
}

// Dialog shows a dialog while *open is true (docs/DESIGN.md §9): a panel
// Layout.Dialog wide in the middle of the window, over the Scrim, which
// fades in and out with Motion.Slow (§7.3). Only for what the user opened
// (§8 rule 6): a dialog takes the focus, and what is behind it is inert
// while it shows. title heads it; fn builds its content below, with
// DialogActions last, and returns the element to give the focus to as the
// dialog opens, or ui.Element{} to let mygo focus its first element.
// Escape and a click on the backdrop close it; mygo gives the focus back
// as it closes. It returns the panel, or an empty element while closed.
func Dialog(c *ui.Context, open *bool, title string, fn func() ui.Element) ui.Element {
	t := theme.Of(c)
	// Whether it showed in the last frame lives on a holder of its own, out
	// of the layout: a dialog often opens from what is gone once it shows,
	// as a menu's item.
	var st *dialogState
	ui.Overlay(c, func() {
		holder := ui.Box(c.Key(dialogKey{open, true})).Size(0, 0)
		st = ui.Local(holder, dialogKey{}, func() dialogState { return dialogState{} })
	})
	opening := *open && !st.wasOpen
	var focus ui.Element
	panel := ui.DialogBase(keyOverlay(c, *open, dialogKey{open: open}), open, func(backdrop, panel ui.Element) {
		backdrop.Background(t.Color.Scrim).Transition(t.Motion.Fade())
		t.Elevation.Pop.Apply(panel.Width(t.Layout.Dialog).MaxWidthPercent(90).Radius(t.Radius.Xl).
			Background(t.Color.Overlay)).Padding(t.Space(5)).Gap(t.Space(3))
		panel.Children(func() {
			ui.Text(c, title).FontSize(t.Type.Heading.Size).FontWeight(t.Type.Heading.Weight).TextColor(t.Color.Text)
			focus = fn()
		})
	})
	if opening && *open && focus.Valid() {
		// After DialogBase noted the focus the dialog came with, to give it
		// back (§8 rule 6).
		focus.Focus()
	}
	st.wasOpen = *open
	return panel
}

// DialogText is a dialog's message, under its title.
func DialogText(c *ui.Context, text string) ui.Element {
	t := theme.Of(c)
	return ui.Text(c, text).FontSize(t.Type.Body.Size).LineHeight(t.Type.LineHeight).TextColor(t.Color.TextSecondary)
}

// DialogActions lays out a dialog's buttons at its bottom right, as fn
// builds them: Cancel first, the main action last.
func DialogActions(c *ui.Context, fn func()) ui.Element {
	t := theme.Of(c)
	return ui.Row(c).Justify(ui.End).Gap(t.Space(2)).Margin(t.Space(2), 0, 0, 0).Children(fn)
}

// Confirm is what a confirmation dialog asks.
type Confirm struct {
	Title string
	Body  string
	// Action labels the button confirming, a verb, as "Close session".
	Action string
	// Danger marks an action that destroys: its button is filled with
	// Danger (DangerSolid), and Cancel, not it, has the focus as the dialog opens, so that Enter
	// does not destroy.
	Danger bool
}

// ConfirmDialog shows a dialog asking q while *open is true, and reports
// whether its action was chosen in this frame, which closes it; Cancel,
// Escape and a click on the backdrop close it without.
func ConfirmDialog(c *ui.Context, open *bool, q Confirm) bool {
	confirmed := false
	Dialog(c, open, q.Title, func() ui.Element {
		if q.Body != "" {
			DialogText(c, q.Body)
		}
		var cancel, action ui.Element
		DialogActions(c, func() {
			cancel = Button(c, Secondary, locales.In(c.Locale()).DialogCancel())
			kind := Primary
			if q.Danger {
				kind = DangerSolid
			}
			action = Button(c, kind, q.Action)
		})
		if cancel.Clicked() {
			*open = false
		}
		if action.Clicked() {
			*open, confirmed = false, true
		}
		if q.Danger {
			return cancel
		}
		return action
	})
	return confirmed
}
