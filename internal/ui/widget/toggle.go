package widget

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
)

// segmentMatch identifies a segmented control's indicator from frame to
// frame, by the choice it shows, so that it slides between segments.
type segmentMatch struct{ selected *int }

// Segmented builds a segmented control (docs/DESIGN.md §9) choosing
// *selected among labels, and returns its track; Changed reports a new
// choice. The chosen segment lies on an Overlay block with a fine shadow,
// which slides to the segment chosen next (Match, Motion.Base). Name the
// control for assistive technology with Label. It reads the options
// Disabled and Locked.
func Segmented(c *ui.Context, selected *int, labels []string, o ...Opt) ui.Element {
	t := theme.Of(c)
	s := t.Segmented
	cfg := collect(o)
	p := ui.SegmentedBase(c, selected, len(labels))
	track := cfg.faded(p.Track.Disabled(cfg.disabled)).Padding(s.Padding).Radius(s.ItemRadius + s.Padding).
		Background(s.Track)
	slide := ui.ElementTransition{Match: segmentMatch{selected}, Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}
	track.Children(func() {
		for i, label := range labels {
			seg := p.Segment(i).Height(s.ItemHeight).Padding(0, theme.Space(3)).Radius(s.ItemRadius)
			tip, locked := cfg.locked[i]
			if locked {
				seg.Disabled(true).Tooltip(tip)
			}
			on := i == *selected
			fg := s.Text
			if on || seg.Hovered() && !locked {
				fg = s.SelectedText
			}
			text := func() ui.Element {
				return ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
					if locked {
						icons.Icon(c, icons.Lock, t.Icon.Small)
					}
					ui.Text(c, label).SingleLine().FontSize(t.Type.Label.Size).FontWeight(t.Type.Label.Weight)
				})
			}
			// mygo paints a parent's Absolute children after the others,
			// so the indicator would cover a label in the flow: an
			// invisible copy sizes the segment, and the label shown is
			// placed over the indicator.
			seg.TextColor(fg).Children(func() {
				text().Invisible()
				if on {
					sh := s.SelectedShadow
					ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Radius(s.ItemRadius).
						Background(s.Selected).Shadow(sh.X, sh.Y, sh.Blur, sh.Spread, sh.Color).Transition(slide)
				}
				ui.Row(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Center().Children(func() { text() })
			})
		}
	})
	return track
}

// Switch builds a switch (§9) toggling *on, label before it, and returns
// the row; Changed reports a toggle. The whole row toggles, label too.
// Off, the track is outlined and the knob smaller; on, the track is
// Inverse. The knob moves and grows with AnimatePose, which works in
// popovers as well (§7.3). With an empty label, name the switch with
// Label. It reads the option Disabled.
func Switch(c *ui.Context, on *bool, label string, o ...Opt) ui.Element {
	t := theme.Of(c)
	s := t.Switch
	cfg := collect(o)
	row := cfg.faded(ui.SwitchBase(c, on).Disabled(cfg.disabled)).Gap(theme.Space(3)).AlignItems(ui.Center)
	inset := (s.Height - s.Knob) / 2
	fill, outline, knob, pose := ui.Transparent, s.OffBorder, s.KnobOff, ui.Pose{Scale: s.KnobOffScale}
	if *on {
		fill, outline, knob, pose = s.On, s.On, s.KnobOn, ui.Pose{X: s.Width - s.Knob - 2*inset}
	}
	move := ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}
	return row.Children(func() {
		if label != "" {
			ui.Text(c, label).Grow(1).FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
		}
		ui.Box(c).Size(s.Width, s.Height).Shrink(0).Radius(t.Radius.Pill).Background(fill).Border(1, outline).
			Transition(t.Motion.Colors()).Children(func() {
			// Absolute places it from inside the outline.
			ui.Box(c).Absolute().Left(inset-1).Top(inset-1).Size(s.Knob, s.Knob).Radius(t.Radius.Pill).
				Background(knob).Transition(t.Motion.Colors()).AnimatePose(pose, move)
		})
	})
}
