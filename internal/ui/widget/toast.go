package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// The levels of a toast, its ui.Toast Type (docs/DESIGN.md §9.6). A toast
// without one is ToastInfo.
const (
	ToastInfo    = "info"
	ToastSuccess = "success"
	ToastWarning = "warning"
	ToastError   = "error"
	// ToastSecurity is a security warning: the error level with a Danger
	// outline. Add it with a negative Timeout, so that it stays until the
	// user closes it.
	ToastSecurity = "security"
)

// toast draws one toast at the bottom right (§9.6): Overlay, Pop
// elevation, 360 wide, the level's icon on its tinted backdrop on the left,
// a compact close button on the right, and its Action, if any, as a
// compact secondary button under its text. Its title and description are
// shown as they are: text from an agent is made safe (internal/textsafe)
// before the toast is added.
func toast(c *ui.Context, t *theme.Tokens, ts ui.Toast) {
	p := ui.ToastBase(c, ts)
	n := t.Notify
	level, glyph := toastLevel(n, ts.Type)
	root := n.Elevation.Apply(p.Root.Width(n.ToastWidth).Radius(n.ToastRadius).Background(n.ToastBackground))
	if ts.Type == ToastSecurity {
		root = root.Border(1, t.Color.Danger)
	}
	root.Row().Padding(theme.Space(3)).Gap(theme.Space(3)).AlignItems(ui.Start).
		Transition(t.Motion.Pop()).Children(func() {
		ui.Box(c).Size(t.Height.Control, t.Height.Control).Radius(t.Radius.Md).
			Background(level.Background).Center().TextColor(level.Icon).Children(func() {
			icons.Icon(c, glyph, t.Icon.Medium)
		})
		ui.Column(c).Grow(1).Gap(theme.Space(.5)).Padding(theme.Space(1), 0, 0, 0).Children(func() {
			ui.Text(c, ts.Title).FontSize(t.Type.BodyStrong.Size).FontWeight(t.Type.BodyStrong.Weight).
				TextColor(t.Color.Text)
			if ts.Description != "" {
				ui.Text(c, ts.Description).FontSize(t.Type.Small.Size).FontWeight(t.Type.Small.Weight).
					TextColor(t.Color.TextSecondary)
			}
			if ts.Action != "" {
				ui.Row(c).Margin(theme.Space(2), 0, 0, 0).Children(func() {
					dressButton(c, p.ActionButton(), Secondary, ts.Action, opts{compact: true})
				})
			}
		})
		// Up and right by as much as it is smaller than the icon, to sit
		// in the corner as the icon does.
		inset := (t.Height.Control - t.Height.Compact) / 2
		dressIconButton(c, p.CloseButton(), icons.X, locales.In(c.Locale()).ToastClose(), opts{compact: true}).
			Margin(-inset, -inset, 0, 0)
	})
}

// toastLevel returns the colors and the icon of a toast's level.
func toastLevel(n theme.Notify, kind string) (theme.NotifyLevel, icons.Name) {
	switch kind {
	case ToastSuccess:
		return n.Success, icons.CircleCheck
	case ToastWarning:
		return n.Warning, icons.TriangleAlert
	case ToastError:
		return n.Error, icons.CircleX
	case ToastSecurity:
		return n.Error, icons.ShieldAlert
	}
	return n.Info, icons.Info
}
