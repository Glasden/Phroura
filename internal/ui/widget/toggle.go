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
// Disabled, Locked and Compact, which narrows the items to fit two
// controls on a row of a side island.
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
			pad := t.Space(3)
			if cfg.compact {
				pad = t.Space(2)
			}
			seg := p.Segment(i).Height(s.ItemHeight).Padding(0, pad).Radius(s.ItemRadius)
			tip, locked := cfg.locked[i]
			if locked {
				seg.Disabled(true).Tooltip(tip)
			}
			if cfg.clicked != nil && !locked && seg.Clicked() {
				*cfg.clicked = i
			}
			on := i == *selected
			fg := s.Text
			if on || seg.Hovered() && !locked {
				fg = s.SelectedText
			}
			text := func() ui.Element {
				return ui.Row(c).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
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

// IconSegment is a segment of an IconSegmented.
type IconSegment struct {
	Icon icons.Name
	// Label names the segment and is its tooltip.
	Label string
	// Why says why it cannot be chosen now, as its tooltip; "" for it can.
	Why string
}

// IconSegmentedWidth is how wide an IconSegmented of n segments is.
func IconSegmentedWidth(t *theme.Tokens, n int) float32 {
	s := t.Segmented
	return float32(n)*s.ItemHeight + 2*s.Padding
}

// IconSegmented is Segmented with an icon for each segment, squares that keep its
// width known beforehand. *selected has to stay at one address from frame to frame
// for the indicator to slide. mygo shows no tip for a disabled element: a box around
// the segment says why.
func IconSegmented(c *ui.Context, selected *int, segs []IconSegment) ui.Element {
	t := theme.Of(c)
	s := t.Segmented
	p := ui.SegmentedBase(c, selected, len(segs))
	track := p.Track.Padding(s.Padding).Radius(s.ItemRadius + s.Padding).Background(s.Track)
	slide := ui.ElementTransition{Match: segmentMatch{selected}, Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}
	track.Children(func() {
		for i, sg := range segs {
			box := ui.Box(c.Key(i)).Shrink(0)
			if sg.Why != "" {
				box.Tooltip(sg.Why)
			}
			box.Children(func() {
				seg := p.Segment(i).Size(s.ItemHeight, s.ItemHeight).Radius(s.ItemRadius).Label(sg.Label)
				if sg.Why != "" {
					seg.Disabled(true)
				} else {
					seg.Tooltip(sg.Label)
				}
				on := i == *selected
				fg := s.Text
				if on || seg.Hovered() && sg.Why == "" {
					fg = s.SelectedText
				}
				seg.TextColor(fg).Children(func() {
					if on {
						sh := s.SelectedShadow
						ui.Box(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Radius(s.ItemRadius).
							Background(s.Selected).Shadow(sh.X, sh.Y, sh.Blur, sh.Spread, sh.Color).Transition(slide)
					}
					// Over the indicator: mygo paints a parent's Absolute children last.
					ui.Row(c).Absolute().Left(0).Right(0).Top(0).Bottom(0).Center().Children(func() {
						icons.Icon(c, sg.Icon, t.Icon.Small)
					})
				})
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
	row := cfg.faded(ui.SwitchBase(c, on).Disabled(cfg.disabled)).Gap(t.Space(3)).AlignItems(ui.Center)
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
