package view

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The data tab's detail pages (DESIGN §9.11.10): each takes the overview's place,
// under a head that goes back to it.

// statsPageName is what a page is called in its head.
func statsPageName(tx locales.Messages, pg statsPage) string {
	switch pg {
	case statsBillPage:
		return tx.StatsPageBill()
	case statsTTFTPage:
		return tx.StatsPageTTFT()
	case statsSpeedPage:
		return tx.StatsPageSpeed()
	case statsContextPage:
		return tx.StatsPageContext()
	case statsRequestsPage:
		return tx.StatsPageRequests()
	}
	return ""
}

// statsDetail builds a detail page: the head, and the page under it.
func statsDetail(c *ui.Context, t *theme.Tokens, m *Model, id string, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	ui.Row(c).Shrink(0).Height(theme.Space(11)).Padding(0, theme.Space(2.5), 0, theme.Space(2)).Gap(theme.Space(1.5)).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
		b := ui.ButtonBase(c.Key("stats-back")).Label(tx.StatsBack()).Height(theme.Space(7)).Padding(0, theme.Space(2), 0, theme.Space(1)).
			Gap(theme.Space(.5)).AlignItems(ui.Center).Radius(t.Radius.Md).Shrink(0)
		col := t.Color.TextSecondary
		if b.Hovered() || b.Focused() {
			b.Background(t.Color.StateHover)
			col = t.Color.Text
		}
		b.Children(func() {
			icon(c, icons.ChevronLeft, t.Icon.Medium, col)
			text(c, tx.TabStats(), theme.TextStyle{Size: t.Type.Small.Size, Weight: theme.Medium}, col)
		})
		if b.Clicked() {
			s.page = statsOverviewPage
		}
		text(c, "/", t.Type.Small, t.Color.TextMuted).Shrink(0)
		text(c, statsPageName(tx, s.page), theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text).Shrink(1).MinWidth(0)
		grow(c)
		statsSourceChip(c, t, m, p.Agent, s.Data.otel)
	})
	ui.Scroll(c.Key("stats-page-" + id)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(theme.Space(4)).Gap(t.Stats.Section).Children(func() {
			switch s.page {
			case statsBillPage:
				statsBillView(c, t, s, p)
			case statsTTFTPage:
				statsSpreadView(c, t, s, p, true)
			case statsSpeedPage:
				statsSpreadView(c, t, s, p, false)
			case statsContextPage:
				statsContextView(c, t, m, s, p)
			case statsRequestsPage:
				statsRequestsView(c, t, s, p)
			}
		})
	})
}

// statsHero is a page's first block: what it is, the big number, and what is
// beside it.
func statsHero(c *ui.Context, t *theme.Tokens, label, value, beside string) {
	ui.Column(c).Gap(theme.Space(.5)).Children(func() {
		text(c, label, t.Type.Small, t.Color.TextMuted)
		ui.Row(c).AlignItems(ui.Baseline).Wrap().GapX(theme.Space(2.5)).Children(func() {
			text(c, value, t.Stats.Hero, t.Color.Text).FontFeatures(t.Type.Tabular...)
			if beside != "" {
				text(c, beside, t.Type.Small, t.Color.TextMuted)
			}
		})
	})
}

// statsReceiptRow is a line of a receipt: a swatch (none when transparent), the
// name or a dashed chip, a detail, a dotted leader, and the amount.
type statsReceiptRow struct {
	swatch       ui.Color
	name, detail string
	amount       string
	chip, strong bool
}

func statsReceipt(c *ui.Context, t *theme.Tokens, r statsReceiptRow) {
	style := t.Type.Small
	if r.strong {
		style = theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}
	}
	row := ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space(2)).MinWidth(0)
	if r.strong {
		row.Padding(theme.Space(2), 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline)
	}
	row.Children(func() {
		if r.swatch != ui.Transparent {
			statsSwatch(c, t, r.swatch, false).AlignSelf(ui.Center)
		}
		switch {
		case r.chip:
			ui.Row(c).Height(theme.Space(4.25)).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).Radius(t.Radius.Sm).Shrink(0).
				Draw(func(p *ui.Painter, b ui.Rect) { p.StrokeDashed(b, t.Color.Border, t.Radius.Sm, 1) }).
				Children(func() { text(c, r.name, t.Type.Caption, t.Color.TextSecondary) })
		case r.strong:
			text(c, r.name, style, t.Color.Text).Shrink(0)
		default:
			text(c, r.name, style, t.Color.TextSecondary).Shrink(0)
		}
		if r.detail != "" {
			text(c, r.detail, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		ui.Box(c).Grow(1).MinWidth(theme.Space(3)).Height(1).AlignSelf(ui.Center).Margin(theme.Space(1), 0, 0, 0).
			Draw(func(p *ui.Painter, b ui.Rect) {
				var o ui.Path
				o.MoveTo(b.X, b.Y+b.H/2).LineTo(b.X+b.W, b.Y+b.H/2).Dash(0, 1, 2)
				p.StrokePath(&o, 1, t.Color.Border)
			})
		text(c, r.amount, style, t.Color.Text).Shrink(0).FontFeatures(t.Type.Tabular...)
	})
}

// statsNote is a quiet line under a section: a muted sentence, an info icon before
// it when it reads something out.
func statsNote(c *ui.Context, t *theme.Tokens, s string, info bool) {
	ui.Row(c).Gap(theme.Space(2)).MinWidth(0).Children(func() {
		if info {
			icon(c, icons.Info, t.Icon.Small, t.Color.TextMuted).Margin(theme.Space(.5), 0, 0, 0)
		}
		para(c, s, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
	})
}

// statsBillView is the bill: what the conversation would cost at API prices, by
// kind of token, by request over time, by the user's messages and by source.
func statsBillView(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	tot := d.totals
	k := t.Stats
	if tot.Cost == nil {
		statsHero(c, t, tx.StatsAtAPIPrices(), "—", tx.StatsUnpriced(textsafe.Line(d.unpricedModel(), 32)))
		return
	}
	statsHero(c, t, tx.StatsAtAPIPrices(), statsCost(loc, *tot.Cost), tx.StatsNoCacheCost(statsCost(loc, *tot.NoCacheCost)))
	b := d.bill()
	type line struct {
		part   statsBillPart
		col    ui.Color
		name   string
		detail string
	}
	qty := func(pt statsBillPart, prefix string) string {
		s := prefix + statsTokens(pt.tokens)
		if pt.rates == 1 {
			s += " × " + statsRateWords(pt.rate) + "/M"
		}
		return s
	}
	writeDetail := qty(b.write, "")
	switch {
	case b.write5m > 0 && b.write1h > 0:
		writeDetail = tx.StatsWrite5m() + " " + statsTokens(b.write5m) + " · " + tx.StatsWrite1h() + " " + statsTokens(b.write1h)
	case b.write1h > 0:
		writeDetail = qty(b.write, tx.StatsWrite1h()+" · ")
	case b.write5m > 0:
		writeDetail = qty(b.write, tx.StatsWrite5m()+" · ")
	}
	outDetail := qty(b.output, "")
	if b.reasoning > 0 {
		outDetail += " · " + tx.StatsReasoningOf(statsTokens(b.reasoning))
	}
	lines := []line{
		{b.read, k.Ink1, tx.StatsTokCacheRead(), qty(b.read, "")},
		{b.write, k.Ink2, tx.StatsTokCacheWrite(), writeDetail},
		{b.input, k.Ink3, tx.StatsTokInput(), qty(b.input, "")},
		{b.output, k.Ink4, tx.StatsTokOutput(), outDetail},
	}
	ui.Column(c.Key("receipt")).Gap(theme.Space(1.75)).Children(func() {
		var sum float64
		for _, l := range lines {
			sum += l.part.cost
		}
		ui.Box(c).Height(theme.Space(2)).Radius(2).Clip().Margin(0, 0, theme.Space(.5), 0).Draw(func(pt *ui.Painter, r ui.Rect) {
			if sum <= 0 {
				pt.Fill(r, k.Track, 0)
				return
			}
			x := r.X
			for i, l := range lines {
				w := r.W * float32(l.part.cost/sum)
				if i < len(lines)-1 && w > 0 {
					w = max(w-k.BarGap, 1)
				}
				pt.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, l.col, 0)
				if w > 0 {
					x += w + k.BarGap
				}
			}
		})
		for i, l := range lines {
			if l.part.tokens == 0 && i != 3 {
				continue
			}
			statsReceipt(c.Key(i), t, statsReceiptRow{swatch: l.col, name: l.name, detail: l.detail,
				amount: statsCost(loc, int64(math.Round(l.part.cost)))})
		}
		if b.search.tokens > 0 {
			detail := tx.StatsSearchCount(int(b.search.tokens))
			if b.search.rates == 1 {
				detail += " × " + statsRateWords(b.search.rate) + "/" + tx.StatsPerThousand()
			}
			statsReceipt(c.Key("search"), t, statsReceiptRow{name: tx.StatsTokSearch(), detail: detail,
				amount: statsCost(loc, int64(math.Round(b.search.cost)))})
		}
		statsReceipt(c.Key("total"), t, statsReceiptRow{name: tx.StatsTotal(), detail: tx.StatsDarkerDearer(),
			amount: statsCost(loc, *tot.Cost), strong: true})
		host, copied := d.statsPriceSource()
		note := tx.StatsSubscriptionNote()
		if host != "" && copied != "" {
			note += " " + tx.StatsPriceSource(host, copied)
		}
		if d.priceFileError {
			note += " " + tx.StatsPriceFileError()
		}
		if tot.Unpriced > 0 {
			note += " " + tx.StatsUnpricedTokens(statsTokens(tot.Unpriced))
		}
		para(c, note, t.Type.Caption, t.Color.TextMuted)
	})
	statsCostChart(c.Key("per-request"), t, s)
	statsTurnSection(c.Key("turns"), t, s)
	statsSourceSection(c.Key("sources"), t, s, p)
}

// statsCostChart is each request's cost over time: a thin bar each, the dearest one
// marked, auto-compactions dashed, and a sentence reading out why the dear ones are.
func statsCostChart(c *ui.Context, t *theme.Tokens, s *StatsTab) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	pts := d.costPoints()
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		sub := ""
		if len(d.compactions) > 0 {
			sub = tx.StatsDashedCompaction()
		}
		statsSectionHead(c, t, tx.StatsPerRequestCost(), sub, t.Color.TextMuted, "")
		if len(pts) == 0 {
			return
		}
		from, to := d.begun(), pts[len(pts)-1].at
		if d.current != nil && d.live {
			to = c.Now()
		}
		dearest := 0
		for i, pt := range pts {
			if pt.cost > pts[dearest].cost {
				dearest = i
			}
		}
		top := max(pts[dearest].cost, 1)
		mark := statsCost(loc, top)
		if d.afterCompaction(pts[dearest].request) {
			mark += " " + tx.StatsRewriteMark()
		}
		statsTimeChart(c, t, from, to, theme.Space(22), func(p *ui.Painter, plot ui.Rect, x func(time.Time) float32) {
			k := t.Stats
			y := func(v int64) float32 { return plot.Y + plot.H - plot.H*float32(v)/float32(top) }
			if tick := statsNiceBelow(float64(top) * .8); tick > 0 {
				ty := y(int64(tick))
				p.Fill(ui.Rect{X: plot.X, Y: ty, W: plot.W, H: 1}, t.Color.Hairline, 0)
				p.Text(plot.X, ty-t.Type.Caption.Size-theme.Space(1), statsCost(loc, int64(tick)), t.Type.Caption.Size, t.Color.TextMuted)
			}
			for _, cp := range d.compactions {
				statsDashedLine(p, t, x(statsTime(cp.At)), plot.Y, plot.Y+plot.H)
			}
			bw := 1.2 * t.Scale
			for i, pt := range pts {
				col := k.Ink3
				if i == dearest {
					col = t.Color.TextSecondary
				}
				h := max(plot.Y+plot.H-y(pt.cost), 1)
				p.Fill(ui.Rect{X: x(pt.at), Y: plot.Y + plot.H - h, W: bw, H: h}, col, 0)
			}
			mx := x(pts[dearest].at)
			w, _ := p.MeasureText(0, ui.Span{Text: mark, Size: t.Type.Caption.Size})
			lx := mx + theme.Space(1.5)
			if lx+w > plot.X+plot.W {
				lx = max(mx-theme.Space(1.5)-w, plot.X)
			}
			p.Text(lx, plot.Y-theme.Space(1), mark, t.Type.Caption.Size, t.Color.TextSecondary)
		})
		var says []string
		if cost, ctx, ok := d.cacheReadNow(); ok && cost > 0 {
			says = append(says, tx.StatsCacheReadNow(statsTokens(ctx), statsCostFine(loc, cost)))
		}
		if tokens, cost, ok := d.rewriteAfterCompaction(); ok && tokens > 0 {
			says = append(says, tx.StatsRewriteAfter(statsTokens(tokens), statsCostFine(loc, cost)))
		}
		if len(says) > 0 {
			statsNote(c, t, chatJoinSentences(says), true)
		}
	})
}

// chatJoinSentences joins whole sentences with a space, as both languages read.
func chatJoinSentences(says []string) string {
	out := ""
	for i, s := range says {
		if i > 0 {
			out += " "
		}
		out += s
	}
	return out
}

// statsNiceBelow is the largest of 1, 2 and 5 times a power of ten at most v.
func statsNiceBelow(v float64) float64 {
	if v <= 0 {
		return 0
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, f := range []float64{5, 2, 1} {
		if f*p <= v {
			return f * p
		}
	}
	return p
}

// statsDashedLine is an upright dashed line at x, as auto-compaction is marked.
func statsDashedLine(p *ui.Painter, t *theme.Tokens, x, y0, y1 float32) {
	var o ui.Path
	o.MoveTo(x, y0).LineTo(x, y1).Dash(0, 2*t.Scale, 3*t.Scale)
	p.StrokePath(&o, 1, t.Color.TextSecondary)
}

// statsTimeChart is a chart over time, h tall with its time axis under it: draw
// paints the plot, given x for a time. The axis marks whole hours, or minutes for
// a short span.
func statsTimeChart(c *ui.Context, t *theme.Tokens, from, to time.Time, h float32, draw func(p *ui.Painter, plot ui.Rect, x func(time.Time) float32)) {
	loc := c.Locale()
	axis := t.Type.Caption.Size + theme.Space(2.5)
	ui.Box(c).Height(h + axis).Draw(func(p *ui.Painter, r ui.Rect) {
		plot := ui.Rect{X: r.X, Y: r.Y + theme.Space(1.5), W: r.W - 2*t.Scale, H: h - theme.Space(1.5)}
		span := to.Sub(from)
		if span <= 0 {
			span = time.Minute
		}
		x := func(at time.Time) float32 {
			f := float32(at.Sub(from)) / float32(span)
			return plot.X + plot.W*min(max(f, 0), 1)
		}
		draw(p, plot, x)
		p.Fill(ui.Rect{X: r.X, Y: plot.Y + plot.H, W: r.W, H: 1}, t.Color.Hairline, 0)
		step := statsAxisStep(span)
		first := from.Local().Truncate(step)
		if first.Before(from) {
			first = first.Add(step)
		}
		for at := first; !at.After(to); at = at.Add(step) {
			s := clock(loc, at)
			w, _ := p.MeasureText(0, ui.Span{Text: s, Size: t.Type.Caption.Size})
			lx := x(at) - w/2
			if lx < r.X || lx+w > r.X+r.W {
				continue
			}
			p.Text(lx, plot.Y+plot.H+theme.Space(1.5), s, t.Type.Caption.Size, t.Color.TextMuted)
		}
	})
}

// statsAxisStep is how far apart a time axis's marks are, for two to four of them.
func statsAxisStep(span time.Duration) time.Duration {
	for _, s := range []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute,
		30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour} {
		if span/s <= 4 {
			return s
		}
	}
	return 24 * time.Hour
}

// statsTurnSection is the cost by the user's messages, the latest first, the one
// still going with a spinner.
func statsTurnSection(c *ui.Context, t *theme.Tokens, s *StatsTab) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	groups := d.turnGroups()
	if len(groups) == 0 {
		return
	}
	const shown = 5
	var total int64
	if d.totals.Cost != nil {
		total = *d.totals.Cost
	}
	ui.Column(c).Children(func() {
		statsSectionHead(c, t, tx.StatsByMessage(), tx.StatsMessageCount(len(groups)), t.Color.TextMuted, "")
		ui.Box(c).Height(theme.Space(.5))
		for i, g := range groups {
			if i == shown {
				break
			}
			ui.Column(c.Key(g.turn.N)).Gap(theme.Space(1.25)).Padding(theme.Space(2.5), 0).
				BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
				ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space(2)).MinWidth(0).Children(func() {
					text(c, statsClock(loc, statsTime(g.turn.At)), t.Type.Caption, t.Color.TextMuted).Shrink(0).FontFeatures(t.Type.Tabular...)
					text(c, textsafe.Line(g.turn.Text, 200), t.Type.Body, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
					cost := "—"
					if g.priced {
						cost = statsCost(loc, g.cost)
					}
					text(c, cost, theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text).Shrink(0).FontFeatures(t.Type.Tabular...)
				})
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(2.5)).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(1.25)).Shrink(0).Children(func() {
						parts := []string{tx.StatsRequestCount(g.requests)}
						if g.live {
							widget.Spinner(c, t.Icon.Small, t.Color.TextSecondary, statsTime(d.current.Start), false)
							parts = append(parts, tx.StatsTurnLive())
						} else if g.took > 0 {
							parts = append(parts, statsSpan(tx, g.took))
						}
						if g.compactions > 0 {
							parts = append(parts, tx.StatsCompactionCount(g.compactions))
						}
						text(c, chatJoinAll(parts), t.Type.Caption, t.Color.TextMuted)
					})
					share := 0.0
					if total > 0 {
						share = float64(g.cost) / float64(total)
					}
					ui.Box(c).Grow(1).Height(theme.Space(1)).Radius(t.Radius.Pill).Background(t.Stats.Track).Draw(func(p *ui.Painter, r ui.Rect) {
						if share > 0 {
							p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.W*float32(share), r.H), H: r.H}, t.Stats.Ink3, r.H/2)
						}
					})
				})
			})
		}
		if n := len(groups) - shown; n > 0 {
			var rest int64
			for _, g := range groups[shown:] {
				rest += g.cost
			}
			text(c, tx.StatsEarlierMessages(n, statsCost(loc, rest)), t.Type.Caption, t.Color.TextMuted).Padding(theme.Space(2), 0, 0, 0)
		}
	})
}

// statsSourceSection is the cost by source: the main thread, subagents, and each
// kind of side request, those only OTel tells of in a dashed chip.
func statsSourceSection(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	groups := d.sourceGroups()
	if len(groups) == 0 {
		return
	}
	mainModel, _ := d.model()
	dashed := false
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		statsSectionHead(c, t, tx.StatsBySource(), "", t.Color.TextMuted, "")
		for _, g := range groups {
			detail := tx.StatsRequestCount(g.requests)
			if g.model != "" && g.model != mainModel {
				detail += " · " + textsafe.Line(g.model, 32)
			}
			cost := "—"
			if g.priced {
				cost = statsCost(loc, g.cost)
			}
			dashed = dashed || g.otelOnly
			statsReceipt(c.Key(g.source), t, statsReceiptRow{name: statsSourceName(tx, g.source), detail: detail, amount: cost, chip: g.otelOnly})
		}
		if dashed {
			para(c, tx.StatsOTelOnlyNote(AgentInfoOf(p.Agent).Name), t.Type.Caption, t.Color.TextMuted)
		}
	})
}
