package view

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// The data tab's context ring (DESIGN §9.11.10): the context by category, clockwise
// from twelve o'clock, on a track, with a tick where auto-compaction stands. Pointing
// at a category in the legend, or reaching it with the keyboard, fades the others and
// turns it to start at twelve, the middle saying its share.

// statsCategory is a part of the ring: what it is called, how many tokens, its color,
// and whether it takes room on the ring.
type statsCategory struct {
	name   string
	tokens int
	col    ui.Color
	hollow bool // in the legend only, as an outline: tokens not loaded yet
}

// statsRing is what the ring shows, worked out apart from drawing it.
type statsRing struct {
	ring  chatRing
	cats  []statsCategory
	known bool // the window is known: else no ring
}

// statsRingOf takes the Chat's ring, its window and threshold, and the plugin's
// categories: Claude's. Without them, used and free alone (Codex), whose window the
// snapshot may tell.
func statsRingOf(tx locales.Messages, t *theme.Tokens, m *Model, d *StatsData, p *ChatPane) statsRing {
	r := chatRingOf(p, m.Settings.ChatRing)
	if r.whole <= 0 && d.window > 0 {
		r.whole, r.window = d.window, d.window
	}
	sr := statsRing{ring: r, known: r.whole > 0}
	k := t.Stats
	if cats := p.Compaction.Categories; len(cats) > 0 && p.Compaction.Known {
		// The plugin lists the fixed costs first and the conversation last among
		// what is used (protocol §5.5): the last used one is the darker.
		last := -1
		for i, c := range cats {
			if c.Kind == proto.ContextCategoryUsed {
				last = i
			}
		}
		for i, c := range cats {
			sc := statsCategory{name: statsCategoryName(tx, c.Name), tokens: c.Tokens}
			switch c.Kind {
			case proto.ContextCategoryUsed:
				sc.col = k.Ink2
				if i == last {
					sc.col = k.Ink3
				}
			case proto.ContextCategoryFree:
				sc.col = k.Free
			case proto.ContextCategoryBuffer:
				sc.col = k.Ink1
			default:
				sc.col, sc.hollow = k.Ink2, true
			}
			sr.cats = append(sr.cats, sc)
		}
		return sr
	}
	if r.usedKnown {
		sr.cats = append(sr.cats, statsCategory{name: tx.StatsCategoryUsed(), tokens: r.used, col: k.Ink3})
		if r.whole > r.used {
			sr.cats = append(sr.cats, statsCategory{name: tx.StatsCategoryFree(), tokens: r.whole - r.used, col: k.Free})
		}
	}
	return sr
}

// statsCategoryName is a category's name: Claude's words, which the terminal
// knows, in the interface's language; others as they came.
func statsCategoryName(tx locales.Messages, name string) string {
	switch name {
	case "System prompt":
		return tx.StatsCategorySystem()
	case "System tools":
		return tx.StatsCategoryTools()
	case "MCP tools":
		return tx.StatsCategoryMCP()
	case "Custom agents":
		return tx.StatsCategoryAgents()
	case "Memory files":
		return tx.StatsCategoryMemory()
	case "Skills":
		return tx.StatsCategorySkills()
	case "Messages":
		return tx.StatsCategoryMessages()
	case "Free space":
		return tx.StatsCategoryFree()
	case "Autocompact buffer":
		return tx.StatsCategoryBuffer()
	}
	return textsafe.Line(name, 32)
}

// statsContextSection is the overview's context: its head, the ring and its legend.
func statsContextSection(c *ui.Context, t *theme.Tokens, m *Model, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	d := &s.Data
	sr := statsRingOf(tx, t, m, d, p)
	r := sr.ring
	name := AgentInfoOf(p.Agent).Name
	parts := len(p.Compaction.Categories) > 0 && p.Compaction.Known
	ui.Column(c.Key("context")).Gap(theme.Space(2)).Children(func() {
		sub, subCol := "", t.Color.TextMuted
		switch {
		case d.requestCount() == 0:
			sub = tx.StatsNothingSent()
		case !sr.known:
			sub = tx.StatsNoWindowSub(name)
		case r.threshold > 0 && r.usedKnown && r.used < r.threshold:
			sub = tx.StatsToCompact(statsTokens(int64(r.threshold - r.used)))
			if r.near() {
				subCol = t.Color.Warning
			}
		case len(d.compactions) == 0:
			sub = tx.StatsNeverCompacted()
		}
		link := tx.StatsTrend()
		if len(d.compactions) > 0 || r.threshold > 0 {
			link = tx.StatsContextTrend()
		}
		if statsSectionHead(c, t, tx.StatsContextTitle(), sub, subCol, link) {
			s.page = statsContextPage
		}
		if !sr.known {
			statsContextNoWindow(c, t, s, r)
			return
		}
		ui.Column(c).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
			statsRingView(c, t, s, sr)
			words := tx.StatsRingModel(statsTokens(int64(r.whole)))
			switch {
			case r.compact && r.threshold > 0:
				words = tx.StatsRingCompactTick(statsTokens(int64(r.whole)), statsTokens(int64(r.threshold)))
			case r.compact:
				words = tx.StatsRingCompact(statsTokens(int64(r.whole)))
			case r.threshold > 0:
				words = tx.StatsRingModelTick(statsTokens(int64(r.whole)), statsTokens(int64(r.threshold)))
			}
			switch {
			case d.requestCount() == 0 && parts:
				words = tx.StatsBeforeFirst()
			case r.near() && r.usedKnown && r.used < r.threshold:
				words = tx.StatsNearNote(statsTokens(int64(r.threshold)))
			case !parts:
				words += tx.StatsNoPartsShort(name)
			}
			para(c, words, t.Type.Caption, t.Color.TextMuted).AlignSelf(ui.Stretch).TextAlign(ui.Center)
			statsLegend(c, t, s, sr)
		})
	})
}

// statsContextNoWindow stands for the ring where the window is unknown (agy): the
// last request's input, the most it reached, and how it went.
func statsContextNoWindow(c *ui.Context, t *theme.Tokens, s *StatsTab, r chatRing) {
	tx := locales.In(c.Locale())
	d := &s.Data
	k := t.Stats
	var pts []float64
	var peak int64
	for i := range d.requests {
		q := &d.requests[i]
		if q.Source != "main" && q.Source != "" || q.Error != nil {
			continue
		}
		n := statsInput(q.StatsTokenCounts)
		pts = append(pts, float64(n))
		peak = max(peak, n)
	}
	var last int64
	switch {
	case r.usedKnown:
		last = int64(r.used)
	case len(pts) > 0:
		last = int64(pts[len(pts)-1])
	}
	ui.Row(c).AlignItems(ui.Baseline).Wrap().GapX(theme.Space(2.5)).Children(func() {
		text(c, statsTokens(last), k.Hero, t.Color.Text).FontFeatures(t.Type.Tabular...)
		text(c, tx.StatsLastInputPeak(statsTokens(peak)), t.Type.Small, t.Color.TextMuted)
	})
	if len(pts) >= 2 {
		ui.Box(c).Height(theme.Space(12)).Draw(func(p *ui.Painter, b ui.Rect) {
			top := statsNiceAbove(float64(peak) * 1.05)
			step := b.W / float32(len(pts)-1)
			var area ui.Path
			line := make([][2]float32, 0, len(pts))
			area.MoveTo(b.X, b.Y+b.H)
			for i, v := range pts {
				x, y := b.X+float32(i)*step, b.Y+b.H-b.H*float32(v/top)
				area.LineTo(x, y)
				line = append(line, [2]float32{x, y})
			}
			area.LineTo(b.X+b.W, b.Y+b.H).Close()
			p.FillPath(&area, k.Ink1)
			p.StrokePolyline(line, 1.5*t.Scale, k.Ink3)
			p.Fill(ui.Rect{X: b.X, Y: b.Y + b.H, W: b.W, H: 1}, t.Color.Hairline, 0)
		})
	}
	statsNote(c, t, tx.StatsNoWindowNote(), true)
}

// statsRingView is the ring and the three lines in its middle.
func statsRingView(c *ui.Context, t *theme.Tokens, s *StatsTab, sr statsRing) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	k := t.Stats
	r := sr.ring
	f := s.ring
	top, big, sub := tx.StatsContextTitle(), "—", ""
	if r.usedKnown {
		big = statsTokens(int64(r.used))
		sub = tx.StatsOfWhole(statsPercent(loc, float64(r.used)/float64(r.whole)), statsTokens(int64(r.whole)))
		if r.near() && r.used < r.threshold {
			top, big = tx.StatsToCompactShort(), statsTokens(int64(r.threshold-r.used))
			sub = tx.StatsUsedOfWhole(statsTokens(int64(r.used)), statsTokens(int64(r.whole)))
		}
	}
	if i := f.at - 1; i >= 0 && i < len(sr.cats) {
		cat := sr.cats[i]
		top, big = cat.name, statsPercent(loc, float64(cat.tokens)/float64(r.whole))
		sub = tx.StatsTokensOf(statsTokens(int64(cat.tokens)))
	}
	ui.Box(c.Key("ring")).Size(k.Ring, k.Ring).Shrink(0).Draw(func(p *ui.Painter, b ui.Rect) {
		statsDrawRing(p, b, t, sr, f)
	}).Children(func() {
		ui.Column(c).Fill().Center().Gap(1).Children(func() {
			text(c, top, t.Type.Caption, t.Color.TextMuted).MaxWidth(k.Ring - 2*k.RingWidth - theme.Space(4))
			text(c, big, theme.TextStyle{Size: t.Type.Display.Size * 1.1, Weight: theme.Semibold}, t.Color.Text).FontFeatures(t.Type.Tabular...)
			if sub != "" {
				text(c, sub, t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
			}
		})
	})
}

// statsDrawRing paints the ring in b: the track, each category's arc, the tick, and
// the Warning line from the used end to the tick while near it. f singles out a
// category, animating from f.was since f.since.
func statsDrawRing(p *ui.Painter, b ui.Rect, t *theme.Tokens, sr statsRing, f statsRingFocus) {
	k := t.Stats
	r := sr.ring
	cx, cy := b.X+b.W/2, b.Y+b.H/2
	radius := (min(b.W, b.H)-k.RingWidth)/2 - k.RingTick
	circ := float32(2 * math.Pi * float64(radius))
	gap := k.RingGap / circ
	statsArc(p, cx, cy, radius, 0, 1, k.RingWidth, k.Track)
	// Where each category starts and how much of the circle it takes.
	type arc struct{ from, size float32 }
	arcs := make([]arc, len(sr.cats))
	var pos float32
	for i, cat := range sr.cats {
		if cat.hollow {
			continue
		}
		size := float32(float64(cat.tokens) / float64(r.whole))
		arcs[i] = arc{pos, size}
		pos += size
	}
	// The animation: from f.was to f.at over Motion.Base, the others fading over
	// Motion.Fast; at once when motion is reduced.
	progress := func(curve theme.Curve) float32 {
		if t.Motion.Reduced || curve.Duration <= 0 || f.since.IsZero() {
			return 1
		}
		x := float32(p.Now().Sub(f.since)) / float32(curve.Duration)
		if x >= 1 {
			return 1
		}
		p.AnimationFrame()
		if curve.Ease != nil {
			return curve.Ease(max(x, 0))
		}
		return max(x, 0)
	}
	turn, fade := progress(t.Motion.Base), progress(t.Motion.Fast)
	rot := func(i int) float32 {
		if i < 0 || i >= len(arcs) {
			return 0
		}
		return -arcs[i].from
	}
	at, was := f.at-1, f.was-1
	shift := rot(was) + (rot(at)-rot(was))*turn
	alpha := func(i int) float32 {
		on := func(h int) float32 {
			if h < 0 || h == i {
				return 1
			}
			return 0
		}
		return on(was) + (on(at)-on(was))*fade
	}
	for i, cat := range sr.cats {
		a := arcs[i]
		if cat.hollow || a.size <= 0 {
			continue
		}
		op := alpha(i)
		if op <= 0 {
			continue
		}
		from := a.from + shift
		to := from + max(a.size-gap, gap/2)
		col := cat.col
		col.A = uint8(float32(col.A) * op)
		statsArc(p, cx, cy, radius, from, to, k.RingWidth, col)
	}
	if at >= 0 {
		return
	}
	if tick := r.tick(); tick > 0 {
		col := t.Color.TextSecondary
		if r.near() {
			col = t.Color.Warning
			if r.usedKnown && r.used < r.threshold {
				statsArc(p, cx, cy, radius+k.RingWidth/2-k.RingNear/2, r.fill(), tick, k.RingNear, t.Color.Warning)
			}
		}
		a := 2 * math.Pi * float64(tick)
		sin, cos := float32(math.Sin(a)), float32(math.Cos(a))
		in, out := radius-k.RingWidth/2-k.RingTick, radius+k.RingWidth/2+k.RingTick
		p.StrokePolyline([][2]float32{{cx + in*sin, cy - in*cos}, {cx + out*sin, cy - out*cos}}, 1.5*t.Scale, col)
	}
}

// statsArc paints the band of the circle of radius around (cx, cy), width wide, from
// from to to, fractions of a turn clockwise from twelve. It fills the band's outline
// rather than stroking the arc: the renderer's strokes show seams between their
// segments on a band this wide.
func statsArc(p *ui.Painter, cx, cy, radius, from, to, width float32, col ui.Color) {
	span := min(to-from, 1)
	if span <= 0 || col.A == 0 {
		return
	}
	out, in := radius+width/2, radius-width/2
	steps := max(int(math.Ceil(float64(span)*180)), 2)
	at := func(r, f float32) (float32, float32) {
		a := 2 * math.Pi * float64(f)
		return cx + r*float32(math.Sin(a)), cy - r*float32(math.Cos(a))
	}
	var o ui.Path
	o.MoveTo(at(out, from))
	for i := 1; i <= steps; i++ {
		o.LineTo(at(out, from+span*float32(i)/float32(steps)))
	}
	for i := steps; i >= 0; i-- {
		o.LineTo(at(in, from+span*float32(i)/float32(steps)))
	}
	o.Close()
	p.FillPath(&o, col)
}

// statsLegend is the ring's legend, two columns of buttons: pointing at one, or
// reaching it with the keyboard, singles its category out on the ring.
func statsLegend(c *ui.Context, t *theme.Tokens, s *StatsTab, sr statsRing) {
	f := &s.ring
	hovered := 0
	ui.Column(c.Key("legend")).AlignSelf(ui.Stretch).Gap(theme.Space(.5)).Children(func() {
		for row := 0; row < len(sr.cats); row += 2 {
			ui.Row(c.Key(row)).Gap(theme.Space(2)).Children(func() {
				for i := row; i < row+2; i++ {
					if i >= len(sr.cats) {
						ui.Box(c).Grow(1).Basis(0)
						continue
					}
					cat := sr.cats[i]
					b := ui.ButtonBase(c.Key(i)).Label(cat.name+" "+statsTokens(int64(cat.tokens))).Grow(1).Basis(0).Shrink(1).MinWidth(0).
						Height(theme.Space(6.5)).Padding(0, theme.Space(2)).Gap(theme.Space(1.75)).AlignItems(ui.Center).Radius(t.Radius.Sm)
					near := b.Hovered() || b.Focused()
					if near {
						b.Background(t.Color.StateHover)
						if !cat.hollow {
							hovered = i + 1
						}
					}
					b.Children(func() {
						if cat.hollow {
							ui.Box(c).Size(t.Stats.Swatch, t.Stats.Swatch).Shrink(0).Radius(2).Border(1, cat.col)
						} else {
							statsSwatch(c, t, cat.col, false)
						}
						col := t.Color.TextSecondary
						if near {
							col = t.Color.Text
						}
						text(c, cat.name, t.Type.Small, col).Shrink(1).MinWidth(0)
						grow(c)
						text(c, statsTokens(int64(cat.tokens)), t.Type.Small, t.Color.Text).Shrink(0).FontFeatures(t.Type.Tabular...)
					})
				}
			})
		}
	})
	if hovered != f.at {
		f.was, f.at, f.since = f.at, hovered, c.Now()
	}
}

var _ = time.Second
