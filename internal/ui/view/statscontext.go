package view

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// The context page (DESIGN §9.11.10 上下文): the last request's context and what it
// is made of, how it grew over time, and the compactions.

func statsContextView(c *ui.Context, t *theme.Tokens, m *Model, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	sr := statsRingOf(tx, t, m, d, p)
	r := sr.ring
	k := t.Stats
	// The big number: the last request's input, of the window.
	ui.Column(c.Key("hero")).Gap(theme.Space(.5)).Children(func() {
		text(c, tx.StatsLastInput(), t.Type.Small, t.Color.TextMuted)
		ui.Row(c).AlignItems(ui.Baseline).Wrap().GapX(theme.Space(2.5)).Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Children(func() {
				v := "—"
				if r.usedKnown {
					v = statsTokens(int64(r.used))
				}
				text(c, v, k.Hero, t.Color.Text).FontFeatures(t.Type.Tabular...)
				if r.whole > 0 {
					text(c, " / "+statsTokens(int64(r.whole)), theme.TextStyle{Size: t.Type.Body.Size * 1.25, Weight: theme.Medium}, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
				}
			})
			var beside []string
			if r.usedKnown && r.whole > 0 {
				beside = append(beside, statsPercent(loc, float64(r.used)/float64(r.whole)))
			}
			if r.threshold > 0 {
				beside = append(beside, tx.StatsCompactsAt(statsTokens(int64(r.threshold))))
			}
			text(c, chatJoinAll(beside), t.Type.Small, t.Color.TextMuted)
		})
	})
	// What it is made of: the used categories.
	var used []statsCategory
	for _, cat := range sr.cats {
		if cat.col != k.Free && cat.col != k.Ink1 && !cat.hollow {
			used = append(used, cat)
		}
	}
	if len(p.Compaction.Categories) > 0 && len(used) > 0 {
		top := 0
		total := 0
		for _, cat := range used {
			top = max(top, cat.tokens)
			total += cat.tokens
		}
		wBar, wTok, wPct := theme.Space(30), theme.Space(13), theme.Space(12)
		ui.Column(c.Key("categories")).Gap(theme.Space(1.75)).Children(func() {
			ui.Row(c).Gap(theme.Space(2.5)).Children(func() {
				text(c, tx.StatsCategory(), t.Type.Caption, t.Color.TextMuted).Grow(1)
				ui.Box(c).Width(wBar).Shrink(0)
				text(c, "token", t.Type.Caption, t.Color.TextMuted).Width(wTok).Shrink(0).TextAlign(ui.End)
				text(c, tx.StatsOfWindow(), t.Type.Caption, t.Color.TextMuted).Width(wPct).Shrink(0).TextAlign(ui.End)
			})
			for i, cat := range used {
				ui.Row(c.Key(i)).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(theme.Space(1.75)).AlignItems(ui.Center).Children(func() {
						statsSwatch(c, t, cat.col, false)
						text(c, cat.name, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
					})
					ui.Box(c).Width(wBar).Shrink(0).Height(theme.Space(1.5)).Radius(2).Background(k.Track).Draw(func(pt *ui.Painter, b ui.Rect) {
						if top > 0 {
							pt.Fill(ui.Rect{X: b.X, Y: b.Y, W: max(b.W*float32(cat.tokens)/float32(top), 1), H: b.H}, cat.col, 2)
						}
					})
					text(c, statsTokens(int64(cat.tokens)), t.Type.Small, t.Color.Text).Width(wTok).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
					pct := ""
					if r.whole > 0 {
						pct = statsPercent(loc, float64(cat.tokens)/float64(r.whole))
					}
					text(c, pct, t.Type.Small, t.Color.TextMuted).Width(wPct).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
				})
			}
			ui.Row(c.Key("total")).Gap(theme.Space(2.5)).AlignItems(ui.Center).Padding(theme.Space(1.5), 0, 0, 0).
				BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline).Children(func() {
				text(c, tx.StatsTotal(), theme.TextStyle{Size: t.Type.Small.Size, Weight: theme.Semibold}, t.Color.Text).Grow(1)
				left := ""
				if r.threshold > total {
					left = tx.StatsToCompactShortOf(statsTokens(int64(r.threshold - total)))
				}
				text(c, left, t.Type.Caption, t.Color.TextMuted).Width(wBar).Shrink(0)
				text(c, statsTokens(int64(total)), theme.TextStyle{Size: t.Type.Small.Size, Weight: theme.Semibold}, t.Color.Text).Width(wTok).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
				pct := ""
				if r.whole > 0 {
					pct = statsPercent(loc, float64(total)/float64(r.whole))
				}
				text(c, pct, t.Type.Small, t.Color.Text).Width(wPct).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
			})
		})
	}
	// How it grew.
	statsContextTrend(c.Key("trend"), t, s, r)
	// The compactions.
	statsCompactions(c.Key("compactions"), t, s)
	if len(p.Compaction.Categories) > 0 {
		statsNote(c, t, tx.StatsContextHow(AgentInfoOf(p.Agent).Name), true)
	} else if r.usedKnown {
		statsNote(c, t, tx.StatsContextNoParts(AgentInfoOf(p.Agent).Name), true)
	}
}

// statsContextTrend is the context of each main request over time, an area, the
// threshold dashed across it.
func statsContextTrend(c *ui.Context, t *theme.Tokens, s *StatsTab, r chatRing) {
	tx := locales.In(c.Locale())
	d := &s.Data
	type point struct {
		at time.Time
		n  int64
	}
	var pts []point
	for i := range d.requests {
		q := &d.requests[i]
		if q.Source != "main" || q.Error != nil {
			continue
		}
		if at := statsTime(q.End); !at.IsZero() {
			pts = append(pts, point{at, statsInput(q.StatsTokenCounts)})
		}
	}
	if len(pts) < 2 {
		return
	}
	k := t.Stats
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		sub := ""
		if len(d.compactions) > 0 && r.threshold > 0 {
			sub = tx.StatsCompactsAround(statsTokens(int64(r.threshold)))
		}
		statsSectionHead(c, t, tx.StatsTrend(), sub, t.Color.TextMuted, "")
		var top int64
		for _, pt := range pts {
			top = max(top, pt.n)
		}
		top = max(top, int64(r.threshold))
		ceil := statsNiceAbove(float64(top) * 1.08)
		from, to := d.begun(), pts[len(pts)-1].at
		if d.current != nil && d.live {
			to = c.Now()
		}
		statsTimeChart(c, t, from, to, theme.Space(26), func(p *ui.Painter, plot ui.Rect, x func(time.Time) float32) {
			y := func(v float64) float32 { return plot.Y + plot.H - plot.H*float32(v/ceil) }
			grid := statsNiceBelow(ceil / 2)
			gy := y(grid)
			p.Fill(ui.Rect{X: plot.X, Y: gy, W: plot.W, H: 1}, t.Color.Hairline, 0)
			var area ui.Path
			area.MoveTo(x(pts[0].at), plot.Y+plot.H)
			line := make([][2]float32, 0, len(pts))
			for _, pt := range pts {
				px, py := x(pt.at), y(float64(pt.n))
				area.LineTo(px, py)
				line = append(line, [2]float32{px, py})
			}
			area.LineTo(x(pts[len(pts)-1].at), plot.Y+plot.H).Close()
			p.FillPath(&area, k.Ink1)
			p.StrokePolyline(line, 1.5*t.Scale, k.Ink3)
			p.Text(plot.X, gy-t.Type.Caption.Size-theme.Space(1), statsTokens(int64(grid)), t.Type.Caption.Size, t.Color.TextMuted)
			if r.threshold > 0 {
				ty := y(float64(r.threshold))
				var o ui.Path
				o.MoveTo(plot.X, ty).LineTo(plot.X+plot.W, ty).Dash(0, 2*t.Scale, 3*t.Scale)
				p.StrokePath(&o, 1, t.Color.TextSecondary)
				label := tx.StatsAutoCompactAt(statsTokens(int64(r.threshold)))
				w, _ := p.MeasureText(0, ui.Span{Text: label, Size: t.Type.Caption.Size})
				p.Text(plot.X+plot.W-w, ty-t.Type.Caption.Size-theme.Space(1), label, t.Type.Caption.Size, t.Color.TextSecondary)
			}
		})
	})
}

// statsCompactions are the compactions, the latest first: when, how big before and
// after, what the first request after them rewrote, and the compaction request.
func statsCompactions(c *ui.Context, t *theme.Tokens, s *StatsTab) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	if len(d.compactions) == 0 {
		return
	}
	ui.Column(c).Children(func() {
		statsSectionHead(c, t, tx.StatsCompactionLog(), tx.StatsTimes(len(d.compactions)), t.Color.TextMuted, "")
		ui.Box(c).Height(theme.Space(1))
		for i := len(d.compactions) - 1; i >= 0; i-- {
			cp := d.compactions[i]
			at := statsTime(cp.At)
			ui.Row(c.Key(cp.At)).Gap(theme.Space(2)).AlignItems(ui.Center).MinHeight(theme.Space(7.5)).Padding(theme.Space(1), 0).
				BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
				text(c, statsClock(loc, at), t.Type.Small, t.Color.TextSecondary).Width(theme.Space(15.5)).Shrink(0).FontFeatures(t.Type.Tabular...)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Row(c).AlignItems(ui.Baseline).Children(func() {
						sizes := "—"
						if cp.Pre > 0 && cp.Post > 0 {
							sizes = statsTokens(cp.Pre) + " → " + statsTokens(cp.Post)
						}
						text(c, sizes, t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
						trigger := tx.StatsCompactAuto()
						if cp.Trigger == proto.StatsCompactManual {
							trigger = tx.StatsCompactManual()
						}
						text(c, " · "+trigger, t.Type.Small, t.Color.TextMuted)
					})
					if r := d.firstAfter(at); r != nil {
						parts := []string{tx.StatsRewroteCache(statsTokens(statsCacheWrite(r.StatsTokenCounts)))}
						if r.Cost != nil {
							parts = append(parts, statsCostFine(loc, *r.Cost))
						}
						if v := statsTTFT(r); v > 0 {
							parts = append(parts, tx.StatsFirstTokenIn(statsSeconds(loc, float64(v.Milliseconds()))))
						}
						text(c, chatJoinAll(parts), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
					}
				})
				if q := d.compactRequest(at); q != nil {
					ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
						if q.From == proto.StatsFromOTel {
							ui.Row(c).Height(theme.Space(4.25)).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).
								Draw(func(p *ui.Painter, b ui.Rect) { p.StrokeDashed(b, t.Color.Border, t.Radius.Sm, 1) }).
								Children(func() { text(c, tx.StatsCompactRequest(), t.Type.Caption, t.Color.TextSecondary) })
						} else {
							text(c, tx.StatsCompactRequest(), t.Type.Caption, t.Color.TextMuted)
						}
						cost := "—"
						if q.Cost != nil {
							cost = statsCost(loc, *q.Cost)
						}
						text(c, cost, t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
					})
				}
			})
		}
	})
}

// firstAfter is the first main request that ended after at.
func (d *StatsData) firstAfter(at time.Time) *proto.StatsRequest {
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source == "main" && r.Error == nil && statsTime(r.End).After(at) {
			return r
		}
	}
	return nil
}

// compactRequest is the compaction request that ended nearest at, within ten
// minutes before it and one after.
func (d *StatsData) compactRequest(at time.Time) *proto.StatsRequest {
	var best *proto.StatsRequest
	var gap time.Duration
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source != "compact" {
			continue
		}
		g := statsTime(r.End).Sub(at)
		if g < -10*time.Minute || g > time.Minute {
			continue
		}
		if g < 0 {
			g = -g
		}
		if best == nil || g < gap {
			best, gap = r, g
		}
	}
	return best
}
