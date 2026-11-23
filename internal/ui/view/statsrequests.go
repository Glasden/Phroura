package view

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The requests page (DESIGN §9.11.10 请求): which requests, a waterfall of them, the
// table, and the chosen one's detail.

const (
	statsWhoAll = iota
	statsWhoMain
	statsWhoSide
)

const (
	statsWhenRecent = iota // the last two minutes
	statsWhenTurn          // the latest message's
	statsWhenAll
)

// statsWaterfallRows is how many requests the waterfall shows at most, the latest.
const statsWaterfallRows = 12

// statsTableStep is how many more rows the table shows each time it is asked.
const statsTableStep = 60

// statsSide says that request r is a side request: neither the main thread's nor a
// subagent's.
func statsSide(r *proto.StatsRequest) bool {
	return r.Source != "" && r.Source != "main" && r.Source != "subagent"
}

// filtered are the requests the page's choices keep, oldest first.
func (d *StatsData) filtered(who, when int, now time.Time) []*proto.StatsRequest {
	var latest int64
	if n := len(d.turns); n > 0 {
		latest = d.turns[n-1].N
	}
	edge := now
	if d.current == nil || !d.live {
		if n := len(d.requests); n > 0 {
			edge = statsTime(d.requests[n-1].End)
		}
	}
	var out []*proto.StatsRequest
	for i := range d.requests {
		r := &d.requests[i]
		switch {
		case who == statsWhoMain && r.Source != "main" && r.Source != "",
			who == statsWhoSide && !statsSide(r),
			when == statsWhenTurn && r.Turn != latest,
			when == statsWhenRecent && edge.Sub(statsTime(r.End)) > 2*time.Minute:
			continue
		}
		out = append(out, r)
	}
	return out
}

func statsRequestsView(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	d := &s.Data
	var mains, sides int
	for i := range d.requests {
		r := &d.requests[i]
		if r.Source == "main" || r.Source == "" {
			mains++
		} else if statsSide(r) {
			sides++
		}
	}
	ui.Row(c.Key("filters")).AlignItems(ui.Center).Justify(ui.SpaceBetween).GapX(theme.Space(2)).Wrap().GapY(theme.Space(1.5)).Children(func() {
		widget.Segmented(c.Key("who"), &s.who, []string{
			tx.StatsWhoAll(itoa(len(d.requests))), tx.StatsWhoMain(itoa(mains)), tx.StatsWhoSide(itoa(sides)),
		}, widget.Compact()).Label(tx.StatsWhoLabel())
		widget.Segmented(c.Key("when"), &s.when, []string{tx.StatsWhenRecent(), tx.StatsWhenTurn(), tx.StatsWhenAll()}, widget.Compact()).Label(tx.StatsWhenLabel())
	})
	rows := d.filtered(s.who, s.when, c.Now())
	live := d.current != nil && (s.who != statsWhoSide || statsSide(&proto.StatsRequest{StatsRequestData: proto.StatsRequestData{Source: d.current.Source}}))
	if len(rows) == 0 && !live {
		text(c, tx.StatsNoRequestsHere(), t.Type.Small, t.Color.TextMuted).Padding(theme.Space(2), 0)
		return
	}
	// The one chosen: the user's, else the latest.
	var chosen *proto.StatsRequest
	for _, r := range rows {
		if r.ID == s.selected {
			chosen = r
		}
	}
	if chosen == nil && len(rows) > 0 {
		chosen = rows[len(rows)-1]
	}
	statsWaterfall(c.Key("waterfall"), t, s, rows, live, chosen)
	statsRequestTable(c.Key("table"), t, s, rows, live, chosen)
	if chosen != nil {
		statsRequestDetail(c.Key("detail-"+chosen.ID), t, s, chosen)
	}
}

// statsWaterfall is the latest requests on a time axis, a row each, the user's
// messages among them: waiting striped, generating solid, side requests dashed,
// the tools' time between the main thread's requests dotted, now a dashed line.
func statsWaterfall(c *ui.Context, t *theme.Tokens, s *StatsTab, rows []*proto.StatsRequest, live bool, chosen *proto.StatsRequest) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	k := t.Stats
	if len(rows) > statsWaterfallRows {
		rows = rows[len(rows)-statsWaterfallRows:]
	}
	now := c.Now()
	var from, to time.Time
	take := func(at time.Time) {
		if at.IsZero() {
			return
		}
		if from.IsZero() || at.Before(from) {
			from = at
		}
		if at.After(to) {
			to = at
		}
	}
	for _, r := range rows {
		take(statsStart(r))
		take(statsTime(r.End))
	}
	if live && d.live {
		take(statsTime(d.current.Start))
		take(now)
	}
	if from.IsZero() {
		return
	}
	span := max(to.Sub(from), time.Second)
	from, to = from.Add(-span/40), to.Add(span/40)
	span = to.Sub(from)
	label := theme.Space(13)
	rowH := theme.Space(6)
	step := statsAxisStep(span)
	type item struct {
		r    *proto.StatsRequest
		turn *proto.StatsTurn
		at   time.Time
	}
	var items []item
	for _, r := range rows {
		at := statsStart(r)
		if at.IsZero() {
			at = statsTime(r.End)
		}
		items = append(items, item{r: r, at: at})
	}
	for i := range d.turns {
		tn := &d.turns[i]
		if at := statsTime(tn.At); !at.Before(from) && !at.After(to) {
			pos := len(items)
			for j, it := range items {
				if it.at.After(at) {
					pos = j
					break
				}
			}
			items = append(items[:pos], append([]item{{turn: tn, at: at}}, items[pos:]...)...)
		}
	}
	// lane maps a time onto a lane of width w.
	lane := func(b ui.Rect, at time.Time) float32 {
		return b.X + b.W*float32(at.Sub(from))/float32(span)
	}
	grid := func(p *ui.Painter, b ui.Rect) {
		first := from.Local().Truncate(step)
		for at := first; !at.After(to); at = at.Add(step) {
			if at.Before(from) {
				continue
			}
			p.Fill(ui.Rect{X: lane(b, at), Y: b.Y, W: 1, H: b.H}, t.Color.Hairline, 0)
		}
		if live && d.live {
			statsDashedLine(p, t, lane(b, now), b.Y, b.Y+b.H)
		}
	}
	var lastMain time.Time
	ui.Column(c).Children(func() {
		// The axis.
		ui.Row(c).Height(t.Type.Caption.Size + theme.Space(2)).Children(func() {
			ui.Box(c).Width(label).Shrink(0)
			ui.Box(c).Grow(1).Basis(0).Draw(func(p *ui.Painter, b ui.Rect) {
				first := from.Local().Truncate(step)
				for at := first; !at.After(to); at = at.Add(step) {
					if at.Before(from) {
						continue
					}
					s := statsClock(loc, at)
					w, _ := p.MeasureText(0, ui.Span{Text: s, Size: t.Type.Caption.Size})
					x := lane(b, at) - w/2
					if x < b.X || x+w > b.X+b.W {
						continue
					}
					p.Text(x, b.Y, s, t.Type.Caption.Size, t.Color.TextMuted)
				}
			})
		})
		for i, it := range items {
			if it.turn != nil {
				tn := it.turn
				ui.Row(c.Key("turn-" + itoa(int(tn.N)))).Height(rowH).AlignItems(ui.Center).Children(func() {
					text(c, statsClock(loc, it.at), t.Type.Caption, t.Color.TextMuted).Width(label).Shrink(0).FontFeatures(t.Type.Tabular...)
					ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space(1)).Draw(func(p *ui.Painter, b ui.Rect) { grid(p, b) }).Children(func() {
						text(c, tx.StatsYou(), t.Type.Small, t.Color.TextMuted).Shrink(0)
						text(c, textsafe.Line(tn.Text, 200), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
					})
				})
				continue
			}
			r := it.r
			gap := time.Duration(0)
			start := statsStart(r)
			if r.Source == "main" && !lastMain.IsZero() && !start.IsZero() && start.After(lastMain) {
				gap = start.Sub(lastMain)
			}
			gapFrom := lastMain
			if r.Source == "main" {
				lastMain = statsTime(r.End)
			}
			b := ui.ButtonBase(c.Key("w-" + r.ID)).Label(statsClock(loc, it.at)).Height(rowH).AlignItems(ui.Center).Radius(t.Radius.Sm)
			if r == chosen {
				b.Background(t.Color.StateActive)
			} else if b.Hovered() || b.Focused() {
				b.Background(t.Color.StateHover)
			}
			b.Children(func() {
				name := statsClock(loc, it.at)
				if statsSide(r) {
					name = statsSourceName(tx, r.Source)
				}
				text(c, name, t.Type.Caption, t.Color.TextSecondary).Width(label).Shrink(0).Padding(0, 0, 0, theme.Space(1)).FontFeatures(t.Type.Tabular...)
				ui.Box(c).Grow(1).Basis(0).Height(rowH).Draw(func(p *ui.Painter, bx ui.Rect) {
					grid(p, bx)
					statsWaterfallBar(p, t, tx, loc, bx, r, gap, gapFrom, func(at time.Time) float32 { return lane(bx, at) })
				})
			})
			if b.Clicked() {
				s.selected = r.ID
			}
			_ = i
		}
		if live && d.current != nil {
			cur := d.current
			ui.Row(c.Key("w-live")).Height(rowH).AlignItems(ui.Center).Children(func() {
				text(c, statsClock(loc, statsTime(cur.Start)), t.Type.Caption, t.Color.Text).Width(label).Shrink(0).Padding(0, 0, 0, theme.Space(1)).FontFeatures(t.Type.Tabular...)
				ui.Box(c).Grow(1).Basis(0).Height(rowH).Draw(func(p *ui.Painter, bx ui.Rect) {
					grid(p, bx)
					x0 := lane(bx, statsTime(cur.Start))
					x1 := lane(bx, now)
					if !d.live {
						x1 = x0 + 2
					}
					bar := ui.Rect{X: x0, Y: bx.Y + (bx.H-k.Bar)/2, W: max(x1-x0, 2), H: k.Bar}
					p.Clip(bar, 2, func() {
						for x := bar.X - bar.H; x < bar.X+bar.W; x += k.StripePitch {
							p.StrokePolyline([][2]float32{{x, bar.Y + bar.H}, {x + bar.H, bar.Y}}, k.Stripe, k.Ink3)
						}
					})
					p.Stroke(bar, t.Color.TextSecondary, 2, 1)
					secs := int(math.Max(0, now.Sub(statsTime(cur.Start)).Seconds()))
					words := tx.StatsInFlight(tx.StatsSpanSeconds(secs))
					w, _ := p.MeasureText(0, ui.Span{Text: words, Size: t.Type.Caption.Size})
					lx := bar.X + bar.W + theme.Space(1.5)
					if lx+w > bx.X+bx.W {
						lx = bar.X - theme.Space(1.5) - w
					}
					p.Text(lx, bx.Y+(bx.H-t.Type.Caption.Size*1.3)/2, words, t.Type.Caption.Size, t.Color.Text)
				})
			})
		}
		// The legend.
		ui.Row(c).Wrap().GapX(theme.Space(3.5)).GapY(theme.Space(1)).Padding(theme.Space(3), 0, 0, 0).Children(func() {
			item := func(swatch func() ui.Element, name string) {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(1.25)).Children(func() {
					swatch()
					text(c, name, t.Type.Caption, t.Color.TextMuted)
				})
			}
			item(func() ui.Element { return statsSwatch(c, t, k.Ink3, true) }, tx.StatsWaiting())
			item(func() ui.Element { return statsSwatch(c, t, k.Ink3, false) }, tx.StatsGenerating())
			item(func() ui.Element { return statsSwatch(c, t, k.Ink2, false) }, tx.StatsNoFirstToken())
			item(func() ui.Element {
				return ui.Box(c).Size(k.Swatch, k.Swatch).Draw(func(p *ui.Painter, b ui.Rect) { p.StrokeDashed(b, t.Color.TextSecondary, 2, 1) })
			}, tx.StatsSideRequest())
			item(func() ui.Element {
				return ui.Box(c).Size(theme.Space(2.5), k.Swatch).Draw(func(p *ui.Painter, b ui.Rect) {
					var o ui.Path
					o.MoveTo(b.X, b.Y+b.H/2).LineTo(b.X+b.W, b.Y+b.H/2).Dash(0, 1, 2)
					p.StrokePath(&o, 1, t.Color.TextMuted)
				})
			}, tx.StatsTools())
		})
	})
}

// statsWaterfallBar paints request r's bar on its lane b, with the tools' gap
// before it and its label.
func statsWaterfallBar(p *ui.Painter, t *theme.Tokens, tx locales.Messages, loc string, b ui.Rect, r *proto.StatsRequest, gap time.Duration, gapFrom time.Time, x func(time.Time) float32) {
	k := t.Stats
	start, end := statsStart(r), statsTime(r.End)
	y := b.Y + (b.H-k.Bar)/2
	gx0, gx1 := x(gapFrom), x(start)
	if gap > 0 {
		var o ui.Path
		o.MoveTo(gx0, b.Y+b.H/2).LineTo(gx1, b.Y+b.H/2).Dash(0, 1, 2)
		p.StrokePath(&o, 1, t.Color.TextMuted)
	}
	if start.IsZero() {
		start = end
	}
	x0, x1 := x(start), max(x(end), x(start)+2)
	bar := ui.Rect{X: x0, Y: y, W: x1 - x0, H: k.Bar}
	ttft := statsTTFT(r)
	switch {
	case r.Error != nil:
		p.Stroke(bar, t.Color.Danger, 2, 1)
	case statsSide(r) && r.From == proto.StatsFromOTel:
		p.StrokeDashed(bar, t.Color.TextSecondary, 2, 1)
	case ttft > 0:
		xm := min(x(start.Add(ttft)), x1)
		wait := ui.Rect{X: x0, Y: y, W: max(xm-x0, 1), H: k.Bar}
		statsStripes(p, wait, t, 2)
		p.Fill(ui.Rect{X: xm, Y: y, W: max(x1-xm, 1), H: k.Bar}, k.Ink3, 2)
	default:
		p.Fill(bar, k.Ink2, 2)
	}
	words := tx.StatsTokOut(itoa(int(r.Output)))
	switch {
	case r.Error != nil:
		words = statsFailureWords(tx, r)
	case ttft > 0:
		if v, ok := statsSpeed(r); ok {
			words += " · " + statsRate(loc, v) + "/s"
		}
	case !statsSide(r):
		words += " · " + tx.StatsNoTTFTShort()
	}
	if statsSide(r) && r.Model != "" {
		words = textsafe.Line(statsShortModel(r.Model), 24) + " · " + words
	}
	w, _ := p.MeasureText(0, ui.Span{Text: words, Size: t.Type.Caption.Size})
	lx := x1 + theme.Space(1.5)
	if lx+w > b.X+b.W {
		lx = max(x0-theme.Space(1.5)-w, b.X)
	}
	// The tools' time is named over its dots only where the bar's label leaves
	// room for it.
	if gap >= 10*time.Second {
		gs := t.Type.Caption.Size * .95
		gw, _ := p.MeasureText(0, ui.Span{Text: tx.StatsToolGap(tx.StatsSpanSeconds(int(gap / time.Second))), Size: gs})
		right := gx1
		if lx < x0 {
			right = min(right, lx)
		}
		if right-gx0 > gw+theme.Space(4) {
			p.Text((gx0+right-gw)/2, b.Y+b.H/2-gs*1.3, tx.StatsToolGap(tx.StatsSpanSeconds(int(gap/time.Second))), gs, t.Color.TextMuted)
		}
	}
	p.Text(lx, b.Y+(b.H-t.Type.Caption.Size*1.3)/2, words, t.Type.Caption.Size, t.Color.TextSecondary)
}

// statsShortModel is a model's family for a label: "haiku" of claude-haiku-4-5.
func statsShortModel(model string) string {
	for _, fam := range []string{"haiku", "sonnet", "opus", "fable", "mythos"} {
		if strings.Contains(model, fam) {
			return fam
		}
	}
	return model
}

// statsRequestTable is the requests in a table, the latest first: when, whose, the
// first token, the speed, the output, the context and the cost.
func statsRequestTable(c *ui.Context, t *theme.Tokens, s *StatsTab, rows []*proto.StatsRequest, live bool, chosen *proto.StatsRequest) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	limit := max(s.limit, statsTableStep)
	wTime, wNum, wOut, wCtx, wCost := theme.Space(15), theme.Space(13.5), theme.Space(11.5), theme.Space(11), theme.Space(13)
	gap := theme.Space(1.5)
	type cells struct {
		time, source, ttft, speed, out, ctx, cost string
		chip, strong, live, head                  bool
		failure                                   string
		since                                     time.Time
	}
	row := func(key string, cl cells, r *proto.StatsRequest) bool {
		var b ui.Element
		if cl.head {
			b = ui.Row(c.Key(key)).Padding(0, 0, theme.Space(1.5), 0).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline)
		} else {
			b = ui.ButtonBase(c.Key(key)).Label(cl.time+" "+cl.source).Height(theme.Space(7)).BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).
				Margin(0, -theme.Space(2)).Padding(0, theme.Space(2)).Radius(t.Radius.Sm)
			if r != nil && r == chosen {
				b.Background(t.Color.StateActive)
			} else if b.Hovered() || b.Focused() {
				b.Background(t.Color.StateHover)
			}
		}
		b.Gap(gap).AlignItems(ui.Center).Shrink(0)
		style, col, muted := t.Type.Small, t.Color.TextSecondary, t.Color.TextMuted
		if cl.head {
			style, col = t.Type.Caption, t.Color.TextMuted
		} else if cl.strong {
			col = t.Color.Text
		}
		cell := func(v string, w float32, c2 ui.Color) {
			if v == "—" {
				c2 = muted
			}
			text(c, v, style, c2).Width(w).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
		}
		b.Children(func() {
			text(c, cl.time, style, col).Width(wTime).Shrink(0).FontFeatures(t.Type.Tabular...)
			if cl.chip {
				ui.Row(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
					ui.Row(c).Height(theme.Space(4.25)).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).Shrink(1).MinWidth(0).
						Draw(func(p *ui.Painter, bx ui.Rect) { p.StrokeDashed(bx, t.Color.Border, t.Radius.Sm, 1) }).
						Children(func() { text(c, cl.source, t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0) })
				})
			} else {
				text(c, cl.source, style, col).Grow(1).Basis(0).Shrink(1).MinWidth(0)
			}
			switch {
			case cl.live:
				ui.Row(c).Width(2*wNum + gap).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(gap).Children(func() {
					widget.Spinner(c, t.Icon.Small, t.Color.TextSecondary, cl.since, !d.live)
					secs := int(math.Max(0, c.Now().Sub(cl.since).Seconds()))
					text(c, tx.StatsInFlight(tx.StatsSpanSeconds(secs)), style, t.Color.Text).FontFeatures(t.Type.Tabular...)
				})
			case cl.failure != "":
				ui.Row(c).Width(2*wNum + gap).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(gap).Children(func() {
					dot(c, theme.Space(1.5), t.Color.Danger)
					text(c, cl.failure, style, col).Shrink(1).MinWidth(0)
				})
			default:
				cell(cl.ttft, wNum, col)
				cell(cl.speed, wNum, col)
			}
			cell(cl.out, wOut, col)
			cell(cl.ctx, wCtx, col)
			costCol := t.Color.Text
			if cl.head || cl.failure != "" {
				costCol = t.Color.TextMuted
			}
			cell(cl.cost, wCost, costCol)
		})
		return !cl.head && b.Clicked()
	}
	ui.Column(c).Children(func() {
		row("head", cells{head: true, time: tx.StatsColTime(), source: tx.StatsColSource(), ttft: tx.StatsColTTFT(),
			speed: tx.StatsColSpeed(), out: tx.StatsColOutput(), ctx: tx.StatsColContext(), cost: tx.StatsColCost()}, nil)
		if live && d.current != nil {
			cur := d.current
			since := statsTime(cur.Start)
			ctx := "—"
			if n := len(d.requests); n > 0 {
				ctx = statsTokens(statsInput(d.requests[n-1].StatsTokenCounts))
			}
			row("live", cells{time: statsClock(loc, since), source: statsSourceName(tx, cur.Source), live: true, since: since,
				strong: true, out: "—", ctx: ctx, cost: "—"}, nil)
		}
		shown := 0
		for i := len(rows) - 1; i >= 0 && shown < limit; i-- {
			r := rows[i]
			shown++
			cl := cells{source: statsSourceName(tx, r.Source), ttft: "—", speed: "—", out: "—", ctx: "—", cost: "—"}
			at := statsStart(r)
			if at.IsZero() {
				at = statsTime(r.End)
			}
			cl.time = statsClock(loc, at)
			if statsSide(r) && r.Model != "" {
				cl.source += " · " + statsShortModel(r.Model)
			}
			cl.chip = statsSide(r) && r.From == proto.StatsFromOTel
			if v := statsTTFT(r); v > 0 {
				cl.ttft = statsSeconds(loc, float64(v.Milliseconds()))
				if r.TTFTKind == proto.StatsTTFTDerived {
					cl.ttft = "≈" + cl.ttft
				}
			}
			if v, ok := statsSpeed(r); ok {
				cl.speed = statsRate(loc, v) + "/s"
			}
			if r.Output > 0 {
				cl.out = statsRate(loc, float64(r.Output))
			}
			if in := statsInput(r.StatsTokenCounts); in > 0 {
				cl.ctx = statsTokens(in)
			}
			if r.Cost != nil {
				cl.cost = statsCostFine(loc, *r.Cost)
			}
			if n := len(r.Attempts); n > 0 {
				cl.source += " · " + tx.StatsRetried(n)
			}
			if r.Error != nil {
				cl.failure = statsFailureWords(tx, r)
				if st := r.Error.Status; st > 0 && !strings.Contains(cl.failure, itoa(st)) {
					cl.failure = itoa(st) + " " + cl.failure
				}
				cl.out, cl.ctx, cl.cost = "", "", tx.StatsNotBilled()
			}
			if row("r-"+r.ID, cl, r) {
				s.selected = r.ID
			}
		}
		if more := len(rows) - shown; more > 0 {
			b := ui.ButtonBase(c.Key("more")).Label(tx.StatsShowMore(itoa(min(more, statsTableStep)))).Height(theme.Space(8)).
				Justify(ui.Center).AlignItems(ui.Center).Radius(t.Radius.Sm)
			col := t.Color.TextSecondary
			if b.Hovered() || b.Focused() {
				b.Background(t.Color.StateHover)
				col = t.Color.Text
			}
			b.Children(func() {
				text(c, tx.StatsMoreRequests(itoa(more), itoa(min(more, statsTableStep))), t.Type.Small, col)
			})
			if b.Clicked() {
				s.limit = limit + statsTableStep
			}
		}
	})
}

// statsFailureWords is why request r failed, short: its status and kind.
func statsFailureWords(tx locales.Messages, r *proto.StatsRequest) string {
	return statsStatusWords(tx, r.Error.Status, r.Error.Type)
}

// statsStatusWords names an HTTP status and an error's kind, short.
func statsStatusWords(tx locales.Messages, status int, kind string) string {
	switch {
	case status == 429 || strings.Contains(kind, "rate_limit"):
		return tx.StatsFailedRateLimit()
	case status == 529 || strings.Contains(kind, "overloaded"):
		return tx.StatsFailedOverloaded()
	case status >= 500:
		return tx.StatsFailedServer(itoa(status))
	case status > 0:
		return tx.StatsFailedStatus(itoa(status))
	}
	return tx.StatsFailed()
}

// statsModelTag is a model and effort, short, for a row: "carbon-high" of
// gemini-4-carbon at high, what follows the model's last number.
func statsModelTag(model, effort string) string {
	parts := strings.Split(model, "-")
	tag := ""
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] != "" && strings.Trim(parts[i], "0123456789") == "" {
			tag = strings.Join(parts[i+1:], "-")
			break
		}
	}
	if tag == "" {
		tag = model
	}
	if effort != "" {
		tag += "-" + effort
	}
	return textsafe.Line(tag, 32)
}

// statsRequestDetail is the chosen request: how its time split, what its input was
// made of, its output, and its cost by kind of token.
func statsRequestDetail(c *ui.Context, t *theme.Tokens, s *StatsTab, r *proto.StatsRequest) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	k := t.Stats
	at := statsStart(r)
	if at.IsZero() {
		at = statsTime(r.End)
	}
	ui.Column(c).Gap(theme.Space(3)).Padding(theme.Space(3.5), 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline).Children(func() {
		ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space(2)).MinWidth(0).Children(func() {
			head := tx.StatsRequestAt(statsClock(loc, at))
			if r.Error != nil {
				head = tx.StatsRequestFailedAt(statsClock(loc, at))
			}
			text(c, head, theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text).Shrink(0)
			parts := []string{statsSourceName(tx, r.Source)}
			if r.Model != "" {
				parts = append(parts, textsafe.Line(r.Model, 40))
			}
			if r.Effort != "" {
				parts = append(parts, chatEffortWord(tx, r.Effort))
			}
			text(c, chatJoinAll(parts), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			grow(c)
			if r.ID != "" && !strings.HasPrefix(r.ID, "otel:") {
				id := r.ID
				shown := id
				if len(shown) > 14 {
					shown = shown[:14] + "…"
				}
				b := ui.ButtonBase(c.Key("copy-id")).Label(tx.StatsCopyID()).Tooltip(tx.StatsCopyID()).Padding(0, theme.Space(1)).Radius(t.Radius.Sm).Shrink(0)
				col := t.Color.TextMuted
				if b.Hovered() || b.Focused() {
					b.Background(t.Color.StateHover)
					col = t.Color.TextSecondary
				}
				b.Children(func() { mono(c, t, shown, t.Type.Caption, col) })
				if b.Clicked() {
					c.WriteClipboard(id)
				}
			}
		})
		if r.Error != nil {
			statsFailureDetail(c, t, r)
			return
		}
		// How its time split.
		dur, ttft := statsDuration(r), statsTTFT(r)
		if dur > 0 {
			ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
				ui.Box(c).Height(theme.Space(3)).Draw(func(p *ui.Painter, b ui.Rect) {
					if ttft > 0 && ttft < dur {
						w := b.W * float32(ttft) / float32(dur)
						statsStripes(p, ui.Rect{X: b.X, Y: b.Y, W: w - k.BarGap/2, H: b.H}, t, 2)
						p.Fill(ui.Rect{X: b.X + w + k.BarGap/2, Y: b.Y, W: b.W - w - k.BarGap/2, H: b.H}, k.Ink3, 2)
						return
					}
					p.Fill(b, k.Ink2, 2)
				})
				ui.Row(c).Children(func() {
					if ttft > 0 {
						how := tx.StatsTTFTMeasured()
						if r.TTFTKind == proto.StatsTTFTDerived {
							how = tx.StatsTTFTAllDerived()
						}
						statsPair(c, t, tx.StatsColTTFT(), statsSeconds(loc, float64(ttft.Milliseconds())), how)
					} else {
						text(c, tx.StatsNoTTFTShort(), t.Type.Small, t.Color.TextMuted)
					}
					grow(c)
					extra := tx.StatsTokOut(itoa(int(r.Output)))
					if v, ok := statsSpeed(r); ok {
						extra += " · " + statsRate(loc, v) + "/s"
					}
					statsPair(c, t, tx.StatsGenerating(), statsSeconds(loc, float64((dur-ttft).Milliseconds())), extra)
				})
			})
		}
		if len(r.Attempts) > 0 {
			statsAttempts(c.Key("attempts"), t, r)
		}
		// Its input, output and cost.
		var one statsBill
		d.billAdd(&one, r)
		wName, wTotal := theme.Space(11), theme.Space(16)
		line := func(key, name string, middle func(), total string, strong bool) {
			ui.Row(c.Key(key)).Gap(theme.Space(2.5)).AlignItems(ui.Start).Children(func() {
				text(c, name, t.Type.Small, t.Color.TextMuted).Width(wName).Shrink(0)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(theme.Space(1)).Children(middle)
				style := t.Type.Small
				if strong {
					style = theme.TextStyle{Size: t.Type.Small.Size, Weight: theme.Semibold}
				}
				text(c, total, style, t.Color.Text).Width(wTotal).Shrink(0).TextAlign(ui.End).FontFeatures(t.Type.Tabular...)
			})
		}
		in := statsInput(r.StatsTokenCounts)
		ui.Column(c).Gap(theme.Space(2)).Children(func() {
			write := statsCacheWrite(r.StatsTokenCounts)
			parts := []struct {
				n   int64
				col ui.Color
			}{{r.CacheRead, k.Ink1}, {write, k.Ink2}, {r.Input, k.Ink3}}
			line("input", tx.StatsInput(), func() {
				ui.Box(c).Height(theme.Space(2)).Margin(theme.Space(.75), 0, 0, 0).Draw(func(p *ui.Painter, b ui.Rect) {
					if in <= 0 {
						p.Fill(b, k.Track, 2)
						return
					}
					x := b.X
					p.Clip(b, 2, func() {
						for _, pt := range parts {
							if pt.n == 0 {
								continue
							}
							w := max(b.W*float32(pt.n)/float32(in), 1)
							p.Fill(ui.Rect{X: x, Y: b.Y, W: max(w-k.BarGap, 1), H: b.H}, pt.col, 0)
							x += w
						}
					})
				})
				ui.Row(c).Wrap().GapX(theme.Space(3)).Children(func() {
					leg := func(col ui.Color, s string) {
						ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(1.25)).Children(func() {
							statsSwatch(c, t, col, false)
							text(c, s, t.Type.Caption, t.Color.TextMuted)
						})
					}
					leg(k.Ink1, tx.StatsTokCacheRead()+" "+statsTokens(r.CacheRead))
					w := tx.StatsTokCacheWrite() + " " + statsTokens(write)
					switch {
					case r.CacheWrite1h > 0 && r.CacheWrite5m == 0:
						w += tx.StatsLifeNote(tx.StatsWrite1h())
					case r.CacheWrite5m > 0 && r.CacheWrite1h == 0:
						w += tx.StatsLifeNote(tx.StatsWrite5m())
					}
					leg(k.Ink2, w)
					leg(k.Ink3, tx.StatsUncached()+" "+statsTokens(r.Input))
				})
			}, statsTokens(in), false)
			line("output", tx.StatsTokOutput(), func() {
				if r.Reasoning > 0 {
					text(c, tx.StatsReasoningOf(statsTokens(r.Reasoning)), t.Type.Caption, t.Color.TextMuted)
				}
			}, statsTokens(r.Output), false)
			cost := "—"
			if r.Cost != nil {
				cost = statsCostFine(loc, *r.Cost)
			}
			line("cost", tx.StatsColCost(), func() {
				if r.Cost == nil {
					text(c, tx.StatsUnpriced(textsafe.Line(r.Model, 32)), t.Type.Caption, t.Color.TextMuted)
					return
				}
				ui.Row(c).Wrap().GapX(theme.Space(3)).Children(func() {
					for _, pt := range []struct {
						name string
						b    statsBillPart
					}{{tx.StatsTokCacheRead(), one.read}, {tx.StatsTokCacheWrite(), one.write}, {tx.StatsTokInput(), one.input}, {tx.StatsTokOutput(), one.output}, {tx.StatsTokSearch(), one.search}} {
						if pt.b.tokens == 0 || pt.b.cost < 500 {
							continue
						}
						text(c, pt.name+" "+statsCostFine(loc, int64(math.Round(pt.b.cost))), t.Type.Caption, t.Color.TextSecondary)
					}
				})
			}, cost, true)
		})
	})
}

// statsPair is a name, its value, and a remark after it: "首字 6.2 s · OTel 测得".
func statsPair(c *ui.Context, t *theme.Tokens, name, value, remark string) {
	ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space(1)).Children(func() {
		text(c, name, t.Type.Small, t.Color.TextSecondary)
		text(c, value, t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
		if remark != "" {
			text(c, "· "+remark, t.Type.Small, t.Color.TextSecondary)
		}
	})
}

// statsFailureDetail is a failed request's detail: its status and kind, the agent's
// words, whether it was retried, that it costs nothing, and where it was seen.
func statsFailureDetail(c *ui.Context, t *theme.Tokens, r *proto.StatsRequest) {
	tx := locales.In(c.Locale())
	e := r.Error
	row := func(key, name string, body func()) {
		ui.Row(c.Key(key)).Gap(theme.Space(2.5)).AlignItems(ui.Start).Children(func() {
			text(c, name, t.Type.Small, t.Color.TextMuted).Width(theme.Space(11)).Shrink(0)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(body)
		})
	}
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		row("status", tx.StatsRowStatus(), func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
				dot(c, theme.Space(1.5), t.Color.Danger)
				var parts []string
				if e.Status > 0 {
					parts = append(parts, itoa(e.Status))
				}
				if e.Type != "" {
					parts = append(parts, textsafe.Line(e.Type, 48))
				} else {
					parts = append(parts, statsFailureWords(tx, r))
				}
				text(c, chatJoinAll(parts), t.Type.Small, t.Color.Text)
			})
		})
		if e.Message != "" {
			row("words", tx.StatsRowWords(), func() {
				para(c, textsafe.Block(e.Message, 400), t.Type.Small, t.Color.TextSecondary).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
			})
		}
		row("retry", tx.StatsRowRetry(), func() {
			w := tx.StatsNoRetry()
			if n := len(r.Attempts); n > 0 {
				w = tx.StatsRetried(n)
			}
			text(c, w, t.Type.Small, t.Color.TextSecondary)
		})
		row("cost", tx.StatsColCost(), func() { para(c, tx.StatsNotBilledLong(), t.Type.Small, t.Color.TextSecondary) })
		row("from", tx.StatsRowFrom(), func() {
			w := tx.StatsFromBoth()
			switch r.From {
			case proto.StatsFromOTel:
				w = tx.StatsFromOTel()
			case proto.StatsFromRecord:
				w = tx.StatsFromRecord()
			}
			para(c, w, t.Type.Small, t.Color.TextSecondary)
		})
	})
}

// statsAttempts are the tries before request r succeeded, as OTel saw them: each
// try's status and how long it took, the waits between, and the last one's times.
// No Warning: it needs nothing of the user.
func statsAttempts(c *ui.Context, t *theme.Tokens, r *proto.StatsRequest) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	secs := func(d time.Duration) string { return statsSeconds(loc, float64(d.Milliseconds())) }
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		text(c, tx.StatsRetriedOK(len(r.Attempts)), t.Type.Small, t.Color.TextSecondary)
		var prev time.Time
		wait := func(key string, until time.Time) {
			if !prev.IsZero() && !until.IsZero() && until.After(prev) {
				text(c.Key(key), tx.StatsWaited(secs(until.Sub(prev))), t.Type.Caption, t.Color.TextMuted).Padding(0, 0, 0, theme.Space(3))
			}
		}
		for i, a := range r.Attempts {
			end := statsTime(a.End)
			took := time.Duration(a.DurationMs) * time.Millisecond
			wait("w"+itoa(i), end.Add(-took))
			words := []string{tx.StatsAttemptN(itoa(i + 1))}
			if a.Status > 0 {
				w := statsStatusWords(tx, a.Status, "")
				if !strings.Contains(w, itoa(a.Status)) {
					w = itoa(a.Status) + " " + w
				}
				words = append(words, w)
			}
			if took > 0 {
				words = append(words, secs(took))
			}
			text(c.Key("a"+itoa(i)), chatJoinAll(words), t.Type.Caption, t.Color.TextSecondary)
			prev = end
		}
		wait("w-last", statsStart(r))
		words := []string{tx.StatsAttemptN(itoa(len(r.Attempts) + 1))}
		if v := statsTTFT(r); v > 0 {
			words = append(words, tx.StatsFirstTokenIn(secs(v)))
			if gen := statsDuration(r) - v; gen > 0 {
				words = append(words, tx.StatsGenerating()+" "+secs(gen))
			}
		}
		text(c.Key("a-last"), chatJoinAll(words), t.Type.Caption, t.Color.TextSecondary)
		para(c, tx.StatsAttemptsOTelOnly(), t.Type.Caption, t.Color.TextMuted)
	})
}

var _ = icons.ChevronRight
