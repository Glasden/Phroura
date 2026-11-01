// Package widget holds glaterm's base components (docs/DESIGN.md §9):
// controls drawn on mygo's *Base parts with the theme's tokens only, and
// Frame, which every root view runs through.
package widget

import (
	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/theme"
)

// Frame runs one frame of a window's root view (docs/DESIGN.md §4.2): it
// sets the frame's theme from the settings, builds body with the frame's
// tokens, and builds the toast layer. Every root view goes through it, the
// app's and the tests' alike.
//
// The toast layer is built in every frame, with no toast to show too. It
// keeps mygo's overlay root alive from frame to frame; without it,
// popovers, menus and dialogs would neither enter nor leave with their
// transitions (§7.3).
func Frame(c *ui.Context, s theme.Settings, body func(t *theme.Tokens)) {
	t := theme.Apply(c, s)
	body(t)
	toastLayer(c, t)
}

// toastLayer is the toasts' viewport at the bottom right of the window.
// ToastViewportBase builds it even with no toast; its viewport lets the
// pointer through to what is under it, the web view included.
func toastLayer(c *ui.Context, t *theme.Tokens) {
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(t.Layout.Gap * 2).AlignItems(ui.End).Gap(t.Layout.Gap)
		for _, ts := range toasts {
			toast(c, t, ts)
		}
	})
}
