package view

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// The pages of a spread (DESIGN §9.11.10 首字时间、生成速度): the median, how the
// requests spread, over time, by size, and the extremes.

// statsSample is one request's value on such a page.
type statsSample struct {
	r *proto.StatsRequest
	v float64
}

// statsSpread is what a spread page shows of one measure.
type statsSpread struct {
	samples []statsSample // by time
	dist    statsDist
	// low marks the slow end: p10 for speed, where less is worse; else p90.
	low bool
	// format writes a value with its unit; short writes it in a table; axis
	// writes a round value on an axis.
	format, short, axis func(float64) string
}

func (d *StatsData) ttftSpread(loc string) statsSpread {
	sp := statsSpread{
		format: func(v float64) string { return statsSeconds(loc, v) },
		short:  func(v float64) string { return statsSeconds(loc, v) },
		axis: func(v float64) string {
			if v == math.Trunc(v/1000)*1000 {
				return itoa(int(v/1000)) + " s"
			}
			return statsSeconds(loc, v)
		},
	}
	var vals []float64
	for i := range d.requests {
		r := &d.requests[i]
		if v := statsTTFT(r); v > 0 {
			sp.samples = append(sp.samples, statsSample{r, float64(v.Milliseconds())})
			vals = append(vals, float64(v.Milliseconds()))
		}
	}
	sp.dist = statsDistOf(vals)
	return sp
}

func (d *StatsData) speedSpread(loc string) statsSpread {
	sp := statsSpread{low: true,
		format: func(v float64) string { return statsRate(loc, v) + " tok/s" },
		short:  func(v float64) string { return statsRate(loc, v) },
		axis:   func(v float64) string { return statsRate(loc, v) },
	}
	var vals []float64
	for i := range d.requests {
		r := &d.requests[i]
		if v, ok := statsSpeed(r); ok {
			sp.samples = append(sp.samples, statsSample{r, v})
			vals = append(vals, v)
		}
	}
	sp.dist = statsDistOf(vals)
	return sp
}

// statsBucket is a group of requests by size: its name, their median and how many.
type statsBucket struct {
	name   string
	median float64
	n      int
}

// buckets groups the samples by size at the bounds, the last open-ended.
func (sp statsSpread) buckets(size func(*proto.StatsRequest) int64, bounds []int64, names []string) []statsBucket {
	groups := make([][]float64, len(names))
	for _, s := range sp.samples {
		n := size(s.r)
		i := 0
		for i < len(bounds) && n >= bounds[i] {
			i++
		}
		groups[i] = append(groups[i], s.v)
	}
	out := make([]statsBucket, len(names))
	for i, g := range groups {
		out[i] = statsBucket{name: names[i], n: len(g), median: statsDistOf(g).median}
	}
	return out
}

// statsSpreadView is the page of a spread: ttft says which.
func statsSpreadView(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane, ttft bool) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	sp := d.speedSpread(loc)
	if ttft {
		sp = d.ttftSpread(loc)
	}
	if sp.dist.n == 0 {
		statsHero(c, t, tx.StatsMedian(), "—", statsNoTTFT(tx, p.Agent, d))
		return
	}
	// The big number and the quantiles.
	ui.Column(c.Key("hero")).Gap(theme.Space(1.5)).Children(func() {
		if ttft {
			statsHero(c, t, tx.StatsMedian(), sp.format(sp.dist.median), tx.StatsTTFTMeaning())
		} else {
			statsHero(c, t, tx.StatsMedian(), statsRate(loc, sp.dist.median)+" tok/s", tx.StatsSpeedMeaning())
		}
		ui.Row(c).Wrap().GapX(theme.Space(4)).GapY(theme.Space(1)).Children(func() {
			stat := func(name, v string) {
				ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Baseline).Children(func() {
					text(c, name, t.Type.Small, t.Color.TextMuted)
					text(c, v, t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
				})
			}
			stat("p10", sp.short(sp.dist.p10))
			stat("p90", sp.short(sp.dist.p90))
			if ttft {
				stat("p99", sp.short(sp.dist.p99))
				stat(tx.StatsWaitedTotal(), statsSpan(tx, time.Duration(sp.dist.sum)*time.Millisecond))
			} else {
				var gen time.Duration
				for _, smp := range sp.samples {
					gen += statsDuration(smp.r) - statsTTFT(smp.r)
				}
				stat(tx.StatsGeneratedTotal(), statsSpan(tx, gen))
			}
		})
	})
	// The spread.
	ui.Column(c.Key("dist")).Gap(theme.Space(2)).Children(func() {
		sub := tx.StatsRequestCount(sp.dist.n)
		if ttft {
			_, derived := d.ttfts()
			switch {
			case derived == sp.dist.n:
				sub += " · " + tx.StatsTTFTAllDerived()
			case derived > 0:
				sub += " · " + tx.StatsTTFTSomeDerived(itoa(derived))
			case d.otel == proto.StatsOTelOn:
				sub += " · " + tx.StatsTTFTMeasured()
			}
		}
		statsSectionHead(c, t, tx.StatsDistribution(), sub, t.Color.TextMuted, "")
		statsHistogram(c, t, sp, tx)
	})
	// Over time.
	ui.Column(c.Key("time")).Gap(theme.Space(2)).Children(func() {
		sub := ""
		if len(d.compactions) > 0 {
			sub = tx.StatsDashedCompaction()
		}
		statsSectionHead(c, t, tx.StatsOverTime(), sub, t.Color.TextMuted, "")
		statsScatter(c, t, s, sp, tx)
		if ttft {
			if tokens, _, ok := d.rewriteAfterCompaction(); ok && tokens > 0 {
				if r := d.firstAfterCompaction(); r != nil && statsTTFT(r) > 0 {
					statsNote(c, t, tx.StatsRewriteTTFT(statsTokens(tokens), statsSeconds(loc, float64(statsTTFT(r).Milliseconds()))), true)
				}
			}
		}
	})
	// By size.
	ui.Column(c.Key("buckets")).Gap(theme.Space(2.5)).Children(func() {
		var bs []statsBucket
		if ttft {
			statsSectionHead(c, t, tx.StatsByContext(), tx.StatsMedianCount(), t.Color.TextMuted, "")
			bs = sp.buckets(func(r *proto.StatsRequest) int64 { return statsInput(r.StatsTokenCounts) },
				[]int64{100_000, 200_000, 300_000},
				[]string{tx.StatsUnder(statsTokens(100_000)), statsTokens(100_000) + "–" + statsTokens(200_000),
					statsTokens(200_000) + "–" + statsTokens(300_000), tx.StatsAbove(statsTokens(300_000))})
		} else {
			statsSectionHead(c, t, tx.StatsByOutput(), tx.StatsMedianCount(), t.Color.TextMuted, "")
			bs = sp.buckets(func(r *proto.StatsRequest) int64 { return r.Output },
				[]int64{200, 500, 1000},
				[]string{tx.StatsUnderTok("200"), "200–500", "500–1000", tx.StatsAboveTok("1000")})
		}
		top := 0.0
		for _, b := range bs {
			top = max(top, b.median)
		}
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			for i, b := range bs {
				ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(theme.Space(2.5)).Children(func() {
					text(c, b.name, t.Type.Small, t.Color.TextSecondary).Width(theme.Space(23)).Shrink(0)
					ui.Box(c).Grow(1).Basis(0).Height(theme.Space(2)).Radius(2).Background(t.Stats.Track).Draw(func(p *ui.Painter, r ui.Rect) {
						if b.n > 0 && top > 0 {
							p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * float32(b.median/top) * .85, H: r.H}, t.Stats.Ink3, 2)
						}
					})
					ui.Row(c).Width(theme.Space(18)).Shrink(0).Justify(ui.End).AlignItems(ui.Baseline).Children(func() {
						v := "—"
						if b.n > 0 {
							v = sp.short(b.median)
							if !ttft {
								v += "/s"
							}
						}
						text(c, v, t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
						text(c, " · "+itoa(b.n), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
					})
				})
			}
		})
	})
	if !ttft {
		statsOutputMix(c.Key("mix"), t, d)
	}
	// The extremes.
	ui.Column(c.Key("slowest")).Gap(theme.Space(1.5)).Children(func() {
		statsSectionHead(c, t, tx.StatsSlowest("5"), "", t.Color.TextMuted, "")
		slow := slices.Clone(sp.samples)
		slices.SortStableFunc(slow, func(a, b statsSample) int {
			if sp.low {
				return compareFloat(a.v, b.v)
			}
			return compareFloat(b.v, a.v)
		})
		ui.Column(c).Margin(0, -theme.Space(1.5)).Children(func() {
			for i, smp := range slow {
				if i == 5 {
					break
				}
				r := smp.r
				b := ui.ButtonBase(c.Key(r.ID)).Label(statsClock(loc, statsTime(r.End))).Height(theme.Space(7)).Padding(0, theme.Space(1.5)).
					Gap(theme.Space(2)).AlignItems(ui.Center).Radius(t.Radius.Sm)
				if b.Hovered() || b.Focused() {
					b.Background(t.Color.StateHover)
				}
				b.Children(func() {
					at := statsStart(r)
					if at.IsZero() {
						at = statsTime(r.End)
					}
					text(c, statsClock(loc, at), t.Type.Small, t.Color.TextSecondary).Width(theme.Space(15.5)).Shrink(0).FontFeatures(t.Type.Tabular...)
					v := sp.short(smp.v)
					if !ttft {
						v += "/s"
					}
					text(c, v, t.Type.Small, t.Color.Text).Width(theme.Space(14)).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
					about := tx.StatsContextOutput(statsTokens(statsInput(r.StatsTokenCounts)), itoa(int(r.Output)))
					if r.TTFTKind == proto.StatsTTFTDerived {
						about += " · " + tx.StatsDerived()
					}
					text(c, about, t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
					icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
				})
				if b.Clicked() {
					s.page, s.selected = statsRequestsPage, r.ID
				}
			}
		})
	})
	if ttft {
		statsNote(c, t, tx.StatsTTFTHow(), true)
	} else {
		statsNote(c, t, tx.StatsSpeedHow(), true)
	}
}

func compareFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// firstAfterCompaction is the first main request after the latest compaction.
func (d *StatsData) firstAfterCompaction() *proto.StatsRequest {
	if len(d.compactions) == 0 {
		return nil
	}
	at := statsTime(d.compactions[len(d.compactions)-1].At)
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source == "main" && r.Error == nil && statsTime(r.End).After(at) {
			return r
		}
	}
	return nil
}

// statsHistogram is how the values spread: bars by bin, the median and the slow
// end marked, an axis of nice values under it.
func statsHistogram(c *ui.Context, t *theme.Tokens, sp statsSpread, tx locales.Messages) {
	k := t.Stats
	h := theme.Space(16)
	axis := t.Type.Caption.Size + theme.Space(2.5)
	ui.Box(c).Height(h + axis).Draw(func(p *ui.Painter, r ui.Rect) {
		plot := ui.Rect{X: r.X, Y: r.Y + theme.Space(2), W: r.W, H: h - theme.Space(2)}
		top := statsNiceAbove(sp.dist.q(.99) * 1.05)
		const bins = 32
		counts := make([]int, bins)
		for _, smp := range sp.samples {
			i := int(smp.v / top * bins)
			counts[min(max(i, 0), bins-1)]++
		}
		most := slices.Max(counts)
		bw := plot.W / bins
		for i, n := range counts {
			if n == 0 {
				continue
			}
			bh := max(plot.H*float32(n)/float32(most), 1)
			p.Fill(ui.Rect{X: plot.X + float32(i)*bw + .5, Y: plot.Y + plot.H - bh, W: bw - 1.5*t.Scale, H: bh}, k.Ink3, 1)
		}
		p.Fill(ui.Rect{X: r.X, Y: plot.Y + plot.H, W: r.W, H: 1}, t.Color.Hairline, 0)
		// The lower mark's name goes left of its line, the higher one's right,
		// so that the two never cover each other.
		mark := func(v float64, name string, solid, left bool) {
			x := plot.X + plot.W*float32(min(v/top, 1))
			col := t.Color.TextSecondary
			if solid {
				col = t.Color.Text
				p.Fill(ui.Rect{X: x, Y: plot.Y - theme.Space(1), W: 1, H: plot.H + theme.Space(1)}, col, 0)
			} else {
				statsDashedLine(p, t, x, plot.Y-theme.Space(1), plot.Y+plot.H)
			}
			w, _ := p.MeasureText(0, ui.Span{Text: name, Size: t.Type.Caption.Size})
			lx := x + theme.Space(1)
			if left {
				lx = x - theme.Space(1) - w
			}
			p.Text(min(max(lx, r.X), r.X+r.W-w), plot.Y-theme.Space(2.5), name, t.Type.Caption.Size, col)
		}
		end, endName := sp.dist.p90, "p90"
		if sp.low {
			end, endName = sp.dist.p10, "p10"
		}
		mark(sp.dist.median, tx.StatsMedian(), true, sp.dist.median < end)
		mark(end, endName, false, end <= sp.dist.median)
		step := top / 4
		for i := 0; i <= 4; i++ {
			v := step * float64(i)
			s := sp.axis(v)
			w, _ := p.MeasureText(0, ui.Span{Text: s, Size: t.Type.Caption.Size})
			x := plot.X + plot.W*float32(i)/4 - w/2
			x = min(max(x, r.X), r.X+r.W-w)
			p.Text(x, plot.Y+plot.H+theme.Space(1.5), s, t.Type.Caption.Size, t.Color.TextMuted)
		}
	})
}

// statsNiceAbove is the smallest of 1, 2, 2.5, 5 and 10 times a power of ten that
// is at least v, so that a quarter of it is round too.
func statsNiceAbove(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, f := range []float64{1, 2, 4, 8, 10} {
		if f*p >= v {
			return f * p
		}
	}
	return 10 * p
}

// statsScatter is each request's value over time: a dot each, the median a line,
// auto-compactions dashed.
func statsScatter(c *ui.Context, t *theme.Tokens, s *StatsTab, sp statsSpread, tx locales.Messages) {
	d := &s.Data
	k := t.Stats
	from, to := d.begun(), statsTime(sp.samples[len(sp.samples)-1].r.End)
	if d.current != nil && d.live {
		to = c.Now()
	}
	top := statsNiceAbove(sp.dist.q(.99) * 1.1)
	statsTimeChart(c, t, from, to, theme.Space(22), func(p *ui.Painter, plot ui.Rect, x func(time.Time) float32) {
		y := func(v float64) float32 { return plot.Y + plot.H - plot.H*float32(min(v/top, 1)) }
		for _, f := range []float64{.5, 1} {
			gy := y(top * f)
			p.Fill(ui.Rect{X: plot.X, Y: gy, W: plot.W, H: 1}, t.Color.Hairline, 0)
		}
		for _, cp := range d.compactions {
			statsDashedLine(p, t, x(statsTime(cp.At)), plot.Y, plot.Y+plot.H)
		}
		rad := 1.6 * t.Scale
		for _, smp := range sp.samples {
			at := statsTime(smp.r.End)
			p.Fill(ui.Rect{X: x(at) - rad, Y: y(smp.v) - rad, W: 2 * rad, H: 2 * rad}, k.Ink3, rad)
		}
		my := y(sp.dist.median)
		p.Fill(ui.Rect{X: plot.X, Y: my, W: plot.W, H: 1}, t.Color.Text, 0)
		// Labels sit on the island's ground, above the dots.
		label := func(x, y float32, s string, col ui.Color, right bool) {
			w, _ := p.MeasureText(0, ui.Span{Text: s, Size: t.Type.Caption.Size})
			if right {
				x -= w
			}
			pad := theme.Space(1)
			p.Fill(ui.Rect{X: x - pad, Y: y, W: w + 2*pad, H: t.Type.Caption.Size * 1.3}, t.Color.Raised, t.Radius.Sm)
			p.Text(x, y, s, t.Type.Caption.Size, col)
		}
		for _, f := range []float64{.5, 1} {
			label(plot.X+theme.Space(1), y(top*f)-t.Type.Caption.Size*.65, sp.axis(top*f), t.Color.TextMuted, false)
		}
		label(plot.X+plot.W-theme.Space(1), my-t.Type.Caption.Size*1.45, tx.StatsMedian()+" "+sp.short(sp.dist.median), t.Color.Text, true)
	})
}

// statsOutputMix is what the output was: thinking, and the text and tool calls.
func statsOutputMix(c *ui.Context, t *theme.Tokens, d *StatsData) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	out, think := d.totals.Output, d.totals.Reasoning
	if out <= 0 {
		return
	}
	think = min(think, out)
	k := t.Stats
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		statsSectionHead(c, t, tx.StatsOutputMix(), tx.StatsTokensOf(statsTokens(out)), t.Color.TextMuted, "")
		ui.Box(c).Height(k.Bar).Radius(k.BarRadius).Background(k.Track).Draw(func(p *ui.Painter, r ui.Rect) {
			w := r.W * float32(think) / float32(out)
			p.Clip(r, k.BarRadius, func() {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(w-k.BarGap, 0), H: r.H}, k.Ink2, 0)
				p.Fill(ui.Rect{X: r.X + w, Y: r.Y, W: r.W - w, H: r.H}, k.Ink4, 0)
			})
		})
		ui.Row(c).Wrap().GapX(theme.Space(3.5)).GapY(theme.Space(1)).Children(func() {
			item := func(col ui.Color, name, v string) {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
					statsSwatch(c, t, col, false)
					text(c, name, t.Type.Small, t.Color.TextSecondary)
					text(c, v, t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
				})
			}
			item(k.Ink2, tx.StatsThinking(), statsTokens(think)+" · "+statsPercent(loc, float64(think)/float64(out)))
			item(k.Ink4, tx.StatsTextAndTools(), statsTokens(out-think))
		})
	})
}
