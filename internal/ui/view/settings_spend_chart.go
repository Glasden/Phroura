package view

import (
	"math"
	"path"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/widget"
)

// spendChartGeom is where the last paint put the bars, relative to the
// plot: the pointer is read against it in the next frame.
type spendChartGeom struct {
	plotX, colW, width float32
	n                  int
}

// spendChart is the card of the bars a day (or a month) with its controls
// and legend (§11.9).
func spendChart(c *ui.Context, t *theme.Tokens, p *SpendPage, now time.Time) {
	tx := locales.In(c.Locale())
	tokens := p.byTokens()
	title := tx.SpendChartCost()
	switch {
	case tokens && p.Monthly:
		title = tx.SpendChartTokensMonth()
	case tokens:
		title = tx.SpendChartTokens()
	case p.Monthly:
		title = tx.SpendChartCostMonth()
	}
	ui.Column(c).Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).
		Padding(theme.Space(4), theme.Space(5)).Gap(theme.Space(4)).Children(func() {
		ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Wrap().GapY(theme.Space(2)).Children(func() {
			text(c, title, theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text)
			grow(c)
			text(c, tx.SpendBy(), t.Type.Small, t.Color.TextMuted)
			dim := p.Dim
			widget.Segmented(c.Key("dim"), &dim, []string{tx.SpendDimModel(), tx.SpendDimOrigin(), tx.SpendDimProject()}, widget.Compact()).Label(tx.SpendBy())
			if dim != p.Dim {
				p.Dim, p.Focusing = dim, false
			}
			metric := 0
			if tokens {
				metric = 1
			}
			opts := []widget.Opt{widget.Compact()}
			if !p.priced() {
				opts = append(opts, widget.Locked(0, tx.SpendNoPrice()))
			}
			was := metric
			widget.Segmented(c.Key("metric"), &metric, []string{tx.SpendMetricCost(), tx.SpendMetricTokens()}, opts...)
			if metric != was {
				p.Tokens, p.Pages = metric == 1, 0
			}
		})
		spendPlot(c.Key("plot"), t, p)
		spendLegend(c.Key("legend"), t, p)
	})
}

// chartWaiting says the chart's series are not yet the choices': the
// page's numbers are, or the series are of another dimension or bucket.
func (p *SpendPage) chartWaiting() bool { return p.waiting() || p.ChartStale }

// spendValues are a bar's series by what the chart counts.
func (p *SpendPage) spendValues(b SpendBucket) []int64 {
	if p.byTokens() {
		return b.Tokens
	}
	return b.Cost
}

// spendSeriesValue is a series' total by what the chart counts.
func (p *SpendPage) spendSeriesValue(s SpendSeries) int64 {
	if p.byTokens() {
		return s.Tokens
	}
	return s.Cost
}

// spendColor is a series' color: its slot of the categorical colors
// (§5.6), the sessions in no project and the rest grey.
func spendColor(t *theme.Tokens, s SpendSeries) ui.Color {
	switch {
	case s.Other:
		return t.Stats.Ink3
	case s.Slot >= 0 && s.Slot < theme.SeriesCount:
		return t.Series[s.Slot]
	}
	return t.Stats.Ink2
}

// spendSeriesName is what a series is called.
func spendSeriesName(tx locales.Messages, dim int, s SpendSeries) string {
	if s.Other {
		return tx.SpendOther()
	}
	switch dim {
	case SpendByOrigin:
		switch s.Key {
		case proto.StatsOriginDirect:
			return tx.SpendOriginDirect()
		case proto.StatsOriginSubagent:
			return tx.SpendOriginSubagent()
		case proto.StatsOriginDelegated:
			return tx.SpendOriginDelegated()
		case proto.StatsOriginSide:
			return tx.SpendOriginSide()
		}
	case SpendByProject:
		if s.Key == "" {
			return tx.SpendOtherDirs()
		}
		if s.Name != "" {
			return textsafe.Line(s.Name, 64)
		}
		return textsafe.Line(path.Base(s.Key), 64)
	}
	if s.Key == "" {
		return "—"
	}
	return chatModelName(ChatModelState{ID: s.Key})
}

// spendNiceStep is a tick step for four of them to reach most: 1, 2, 2.5
// or 5 times a power of ten, a cent at least for costs.
func spendNiceStep(most int64, tokens bool) int64 {
	least := int64(10_000)
	if tokens {
		least = 1
	}
	if most <= 0 {
		return max(least, 1)
	}
	raw := float64(most) / 4
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := 10 * mag
	for _, f := range []float64{1, 2, 2.5, 5} {
		if f*mag >= raw {
			step = f * mag
			break
		}
	}
	return max(int64(math.Ceil(step)), least)
}

// spendAxis writes a tick's value: tokens short, dollars whole unless the
// step is under one.
func spendAxis(locale string, v, step int64, tokens bool) string {
	if tokens {
		return spendTokens(v)
	}
	digits := 0
	if step < 1_000_000 {
		digits = 2
	}
	return "$" + i18n.FormatNumber(locale, float64(v)/1e6, i18n.NumberOptions{MinFractionDigits: digits, MaxFractionDigits: digits})
}

// spendPlot draws the stacked bars, their axes and the column under the
// pointer, and the tooltip of that column.
func spendPlot(c *ui.Context, t *theme.Tokens, p *SpendPage) {
	k := t.Stats
	var most int64
	for _, b := range p.Buckets {
		var sum int64
		for _, v := range p.spendValues(b) {
			sum += v
		}
		most = max(most, sum)
	}
	tokens := p.byTokens()
	step := spendNiceStep(most, tokens)
	top := step * 4
	plot := ui.Box(c).Height(theme.Space(52)).Shrink(0)
	p.hover = -1
	if x, _, over := plot.PointerPosition(); over && !p.chartWaiting() && p.chart.n == len(p.Buckets) && p.chart.colW > 0 && x >= p.chart.plotX {
		if i := int((x - p.chart.plotX) / p.chart.colW); i < len(p.Buckets) {
			p.hover = i
		}
	}
	hi := p.hover
	locale := c.Locale()
	plot.Draw(func(pt *ui.Painter, r ui.Rect) {
		if p.chartWaiting() {
			pt.Fill(r, k.Track, t.Radius.Md)
			return
		}
		span := func(s string) ui.Span {
			return ui.Span{Text: s, Font: t.Font.Mono, Size: t.Type.Caption.Size, Color: t.Color.TextMuted}
		}
		var labels [5]string
		var widths [5]float32
		var gutter, lineH float32
		for i := range labels {
			labels[i] = spendAxis(locale, step*int64(i), step, tokens)
			w, h := pt.MeasureText(0, span(labels[i]))
			widths[i] = w
			gutter, lineH = max(gutter, w), max(lineH, h)
		}
		pad := theme.Space(2.5)
		gutter += pad
		plotTop, plotBottom := r.Y+lineH/2, r.Y+r.H-lineH-theme.Space(2)
		plotH := plotBottom - plotTop
		x0, w := r.X+gutter, r.W-gutter
		n := len(p.Buckets)
		colW := w / float32(max(n, 1))
		p.chart = spendChartGeom{plotX: gutter, colW: colW, width: r.W, n: n}
		if hi >= 0 && hi < n {
			pt.Fill(ui.Rect{X: x0 + colW*float32(hi), Y: plotTop, W: colW, H: plotH}, t.Color.StateHover, t.Radius.Sm)
		}
		for i := range labels {
			y := float32(math.Round(float64(plotBottom - plotH*float32(i)/4)))
			pt.Fill(ui.Rect{X: x0, Y: y, W: w, H: 1}, t.Color.Hairline, 0)
			pt.RichText(x0-pad-widths[i], y-lineH/2, 0, span(labels[i]))
		}
		barW := max(min(colW*.64, theme.Space(9)), 1)
		gap, radius := 2*t.Scale, 3*t.Scale
		for i, b := range p.Buckets {
			vals := p.spendValues(b)
			last := -1
			for j, v := range vals {
				if v > 0 {
					last = j
				}
			}
			bx := x0 + colW*float32(i) + (colW-barW)/2
			y := plotBottom
			for j, v := range vals {
				if v <= 0 || j >= len(p.Series) {
					continue
				}
				h := plotH * float32(v) / float32(top)
				col := spendColor(t, p.Series[j])
				if p.Focusing && (p.Series[j].Other || p.Series[j].Key != p.Focus) {
					col = colorx.Over(colorx.WithAlpha(col, .2), t.Color.Stage)
				}
				seg := ui.Rect{X: bx, Y: y - h, W: barW, H: h}
				if j != last {
					seg.Y, seg.H = seg.Y+gap, seg.H-gap
					if seg.H > .5 {
						pt.Fill(seg, col, 0)
					}
				} else if seg.H >= 2*radius {
					pt.Fill(seg, col, radius)
					pt.Fill(ui.Rect{X: seg.X, Y: seg.Y + radius, W: seg.W, H: seg.H - radius}, col, 0)
				} else if seg.H > .5 {
					pt.Fill(seg, col, seg.H/2)
				}
				y -= h
			}
		}
		// Every seventh bar named, counted back from the last.
		for i := n - 1; i >= 0; i -= 7 {
			s := spendBucketLabel(p.Buckets[i].Start, p.Monthly)
			lw, _ := pt.MeasureText(0, span(s))
			lx := min(max(x0+colW*(float32(i)+.5)-lw/2, x0), r.X+r.W-lw)
			pt.RichText(lx, plotBottom+theme.Space(2), 0, span(s))
		}
	})
	if hi >= 0 && hi < len(p.Buckets) {
		spendTip(c, t, p, plot, hi)
	}
}

// spendBucketLabel names a bar under the axis.
func spendBucketLabel(start time.Time, monthly bool) string {
	if monthly {
		return start.Format("2006-01")
	}
	return start.Format("01-02")
}

// spendTip is the tooltip of bar i: its day, total and each part, from the
// top down as the bar stacks them.
func spendTip(c *ui.Context, t *theme.Tokens, p *SpendPage, plot ui.Element, i int) {
	tx := locales.In(c.Locale())
	locale := c.Locale()
	b := p.Buckets[i]
	vals := p.spendValues(b)
	value := func(v int64) string {
		if p.byTokens() {
			return spendTokens(v)
		}
		return statsCost(locale, v)
	}
	var total int64
	for _, v := range vals {
		total += v
	}
	g := p.chart
	width := theme.Space(60)
	left := g.plotX + g.colW*float32(i+1) + theme.Space(2)
	if left+width > g.width {
		left = max(g.plotX+g.colW*float32(i)-theme.Space(2)-width, 0)
	}
	day := i18n.FormatDate(locale, b.Start, i18n.DateOptions{Skeleton: "MMMEd"})
	if p.Monthly {
		day = i18n.FormatDate(locale, b.Start, i18n.DateOptions{Skeleton: "yMMM"})
	}
	ui.Overlay(c.Key("spend-tip"), func() {
		tip := ui.Column(c.Key("tip")).AttachTo(plot, ui.AnchorTopLeft, ui.AnchorTopLeft).Margin(0, 0, 0, left).Width(width).
			Padding(theme.Space(2.5), theme.Space(3)).Gap(theme.Space(1.5)).Radius(t.Radius.Md).Background(t.Color.Overlay)
		t.Elevation.Pop.Apply(tip).Children(func() {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Baseline).Children(func() {
				text(c, day, theme.TextStyle{Size: t.Type.Small.Size, Weight: theme.Semibold}, t.Color.Text)
				grow(c)
				text(c, tx.SpendTipTotal(value(total)), t.Type.Caption, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
			})
			for j := len(vals) - 1; j >= 0; j-- {
				if vals[j] <= 0 || j >= len(p.Series) {
					continue
				}
				s := p.Series[j]
				ui.Row(c.Key(j)).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
					statsSwatch(c, t, spendColor(t, s), false)
					text(c, spendSeriesName(tx, p.Dim, s), t.Type.Caption, t.Color.TextSecondary).SingleLine().Shrink(1).MinWidth(0)
					grow(c)
					text(c, value(vals[j]), t.Type.Caption, t.Color.Text).Font(t.Font.Mono).FontFeatures(t.Type.Tabular...).Shrink(0)
				})
			}
		})
	})
}

// spendLegend is a button for each series but the rest: clicking one has
// the ranking show only it, and fades the others in the chart.
func spendLegend(c *ui.Context, t *theme.Tokens, p *SpendPage) {
	tx := locales.In(c.Locale())
	locale := c.Locale()
	var total int64
	for _, s := range p.Series {
		total += p.spendSeriesValue(s)
	}
	ui.Row(c).Wrap().GapX(theme.Space(1)).GapY(theme.Space(.5)).Margin(0, 0, 0, -theme.Space(2)).Children(func() {
		if p.chartWaiting() {
			// The series are another dimension's: their names would read
			// as this one's. Pills hold the line's place.
			for i := range 3 {
				ui.Row(c.Key(i)).Height(t.Height.Compact).Padding(0, theme.Space(2)).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(theme.Space(18), t.Type.Small.Size).Radius(t.Radius.Sm).Background(t.Stats.Track)
				})
			}
			return
		}
		for i, s := range p.Series {
			name := spendSeriesName(tx, p.Dim, s)
			share := ""
			if total > 0 {
				share = spendShare(locale, float64(p.spendSeriesValue(s))/float64(total))
			}
			on := p.Focusing && !s.Other && p.Focus == s.Key
			content := func(col ui.Color) {
				statsSwatch(c, t, spendColor(t, s), false)
				text(c, name, t.Type.Small, col)
				text(c, share, t.Type.Small, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
			}
			if s.Other {
				ui.Row(c.Key(i)).Height(t.Height.Compact).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
					Children(func() { content(t.Color.TextSecondary) })
				continue
			}
			b := ui.ButtonBase(c.Key(i)).Label(name).Height(t.Height.Compact).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).
				AlignItems(ui.Center).Radius(t.Radius.Md)
			col := t.Color.TextSecondary
			switch {
			case on:
				b.Background(t.Color.StateActive)
				col = t.Color.Text
			case b.Hovered() || b.Focused():
				b.Background(t.Color.StateHover)
			}
			b.Children(func() { content(col) })
			if b.Clicked() {
				if on {
					p.Focusing = false
				} else {
					p.Focusing, p.Focus = true, s.Key
				}
				p.Open, p.Pages = "", 0
			}
		}
	})
}
