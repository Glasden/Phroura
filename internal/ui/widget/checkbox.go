package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// Checkbox builds a check box (§9) toggling *on, label after it, and
// returns the row; Changed reports a toggle. The whole row toggles, label
// too. It takes the switch's colors: unchecked, the box is outlined, as a
// faint fill would fall short of the 3:1 a control's state needs; checked,
// it is Inverse with the mark in the knob's color. Never the accent
// (§5.3). With an empty label, name the box with Label. It reads the
// option Disabled.
func Checkbox(c *ui.Context, on *bool, label string, o ...Opt) ui.Element {
	t := theme.Of(c)
	s := t.Switch
	cfg := collect(o)
	row := cfg.faded(ui.CheckboxBase(c, on).Disabled(cfg.disabled)).Gap(t.Space(2)).AlignItems(ui.Center)
	fill, outline := ui.Transparent, s.OffBorder
	if *on {
		fill, outline = s.On, s.On
	}
	return row.Children(func() {
		ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0).Radius(t.Radius.Xs).Background(fill).Border(1, outline).
			Center().TextColor(s.KnobOn).Transition(t.Motion.Colors()).Children(func() {
			if *on {
				icons.Icon(c, icons.Check, t.Icon.Small)
			}
		})
		if label != "" {
			ui.Text(c, label).FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
		}
	})
}
