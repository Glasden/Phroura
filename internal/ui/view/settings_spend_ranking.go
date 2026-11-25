package view

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The ranking's columns, but the session's, which takes the rest.
var (
	spendColRank     = theme.Space(7)
	spendColRequests = theme.Space(16)
	spendColTokens   = theme.Space(17)
	spendColCost     = theme.Space(22)
	spendColShare    = theme.Space(32)
)

// spendRanking is the sessions by what the chart counts, the subagents in
// the session that started them (§11.9).
func spendRanking(c *ui.Context, t *theme.Tokens, p *SpendPage, now time.Time) {
	tx := locales.In(c.Locale())
	tokens := p.byTokens()
	sub := tx.SpendRankingByCost()
	if tokens {
		sub = tx.SpendRankingByTokens()
	}
	var top int64
	if len(p.Ranking) > 0 {
		top = spendRankValue(p.Ranking[0].Totals, tokens)
	}
	whole := spendCostOf(p.Totals)
	if tokens {
		whole = spendTokensOf(p.Totals.StatsTokenCounts)
	}
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		// A wrapping row's line is as tall as its tallest item: centered
		// in the minimum height, the title stays put as the focus chip
		// comes and goes.
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(2.5)).Wrap().GapY(theme.Space(1)).MinHeight(t.Height.Compact).AlignContent(ui.Center).Children(func() {
			text(c, tx.SpendRanking(), theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text).Shrink(0)
			text(c, sub, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			grow(c)
			if p.Focusing {
				spendFocusChip(c.Key("focus"), t, p)
			}
		})
		ui.Row(c).Padding(0, theme.Space(2)).Gap(theme.Space(3)).Children(func() {
			head := func(s string, w float32, end bool) {
				e := text(c, s, t.Type.Caption, t.Color.TextMuted).Width(w).Shrink(0)
				if end {
					e.TextAlign(ui.End)
				}
			}
			head("#", spendColRank, false)
			text(c, tx.SpendColSession(), t.Type.Caption, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
			head(tx.SpendRequests(), spendColRequests, true)
			head(tx.SpendTokens(), spendColTokens, true)
			head(tx.SpendCost(), spendColCost, true)
			head(tx.SpendColShare(), spendColShare, true)
		})
		ui.Box(c).Height(1).Background(t.Color.Hairline)
		if p.waiting() {
			for i := range 3 {
				ui.Box(c.Key(i)).Height(theme.Space(11)).Radius(t.Radius.Md).Background(t.Stats.Track).Margin(theme.Space(1), 0)
			}
			return
		}
		for i, s := range p.Ranking {
			spendRow(c.Key(s.Key), t, p, i, s, top, whole, now)
		}
		if len(p.Ranking) < p.RankTotal && len(p.Ranking) < SpendMostRows && len(p.Ranking) >= max(p.Pages, 1)*SpendPageSize {
			ui.Row(c.Key("more")).Padding(theme.Space(2), 0, 0, 0).Children(func() {
				if widget.Button(c, widget.Secondary, tx.SpendMore()).Clicked() {
					p.Pages = max(p.Pages, 1) + 1
				}
			})
		}
	})
}

// spendRankValue is a row's number the ranking is ordered by.
func spendRankValue(tot proto.StatsTotals, tokens bool) int64 {
	if tokens {
		return spendTokensOf(tot.StatsTokenCounts)
	}
	return spendCostOf(tot)
}

// spendFocusChip says the ranking shows one series; its × shows them all.
func spendFocusChip(c *ui.Context, t *theme.Tokens, p *SpendPage) {
	tx := locales.In(c.Locale())
	var name string
	for _, s := range p.Series {
		if !s.Other && s.Key == p.Focus {
			name = spendSeriesName(tx, p.Dim, s)
		}
	}
	ui.Row(c).Height(t.Height.Compact).Padding(0, theme.Space(1), 0, theme.Space(2.5)).Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Radius.Md).Background(t.Color.StateActive).Children(func() {
		text(c, tx.SpendFocus(name), t.Type.Small, t.Color.Text).SingleLine().Shrink(1).MinWidth(0)
		if widget.IconButton(c, icons.X, tx.SpendFocusClear(), widget.Compact()).Clicked() {
			p.Focusing = false
		}
	})
}

// spendRow is a session of the ranking, and what it shows open.
func spendRow(c *ui.Context, t *theme.Tokens, p *SpendPage, i int, s SpendSession, top, whole int64, now time.Time) {
	tx := locales.In(c.Locale())
	locale := c.Locale()
	tokens := p.byTokens()
	open := p.Open == s.Key
	title := textsafe.Line(s.Title, 200)
	if title == "" {
		id := s.Key
		if len(id) > 8 {
			id = id[:8]
		}
		title = tx.SpendNoTitle(textsafe.Line(id, 8))
	}
	mono := func(e ui.Element) ui.Element { return e.Font(t.Font.Mono).FontFeatures(t.Type.Tabular...) }
	ui.Column(c).Children(func() {
		b := ui.ButtonBase(c.Key("row")).Label(title).Padding(theme.Space(2)).Gap(theme.Space(3)).AlignItems(ui.Center).Radius(t.Radius.Md)
		switch {
		case open:
			b.Background(t.Color.StateActive)
		case b.Hovered() || b.Focused():
			b.Background(t.Color.StateHover)
		}
		b.Children(func() {
			mono(text(c, spendCount(locale, int64(i+1)), t.Type.Small, t.Color.TextMuted)).Width(spendColRank).Shrink(0)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
				text(c, title, t.Type.Body, t.Color.Text).SingleLine()
				ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).MinWidth(0).Children(func() {
					var line []string
					if s.Project != "" {
						line = append(line, textsafe.Line(s.Project, 64))
					}
					if !s.Last.IsZero() {
						line = append(line, spendWhen(tx, s.Last, now))
					}
					text(c, chatJoinAll(line), t.Type.Small, t.Color.TextMuted).SingleLine().Shrink(1).MinWidth(0)
					if s.DelegatedBy != "" {
						ui.Box(c).Padding(0, theme.Space(1.5)).Radius(t.Radius.Sm).Background(t.Color.StateActive).Shrink(0).Children(func() {
							text(c, tx.SpendDelegatedTag(), t.Type.Caption, t.Color.TextSecondary)
						})
						text(c, tx.SpendDelegatedBy(textsafe.Line(s.DelegatedBy, 64)), t.Type.Small, t.Color.TextMuted).SingleLine().Shrink(1).MinWidth(0)
					}
				})
			})
			mono(text(c, spendCount(locale, s.Totals.Requests+s.Totals.Failed), t.Type.Small, t.Color.TextSecondary)).Width(spendColRequests).Shrink(0).TextAlign(ui.End)
			mono(text(c, spendTokens(spendTokensOf(s.Totals.StatsTokenCounts)), t.Type.Small, t.Color.TextSecondary)).Width(spendColTokens).Shrink(0).TextAlign(ui.End)
			cost := "—"
			if s.Totals.Cost != nil {
				cost = statsCost(locale, *s.Totals.Cost)
			}
			mono(text(c, cost, t.Type.BodyStrong, t.Color.Text)).Width(spendColCost).Shrink(0).TextAlign(ui.End)
			v := spendRankValue(s.Totals, tokens)
			ui.Row(c).Width(spendColShare).Shrink(0).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				frac := float32(0)
				if top > 0 {
					frac = float32(v) / float32(top)
				}
				ui.Box(c).Grow(1).Height(t.Stats.Bar).Draw(func(pt *ui.Painter, r ui.Rect) {
					pt.Fill(r, t.Stats.Track, t.Stats.BarRadius)
					if frac > 0 {
						pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.W*min(frac, 1), 2), H: r.H}, t.Stats.Ink3, t.Stats.BarRadius)
					}
				})
				share := ""
				if whole > 0 {
					share = spendShare(locale, float64(v)/float64(whole))
				}
				mono(text(c, share, t.Type.Small, t.Color.TextMuted)).Width(theme.Space(10)).Shrink(0).TextAlign(ui.End)
			})
		})
		if b.Clicked() {
			if open {
				p.Open = ""
			} else {
				p.Open = s.Key
			}
		}
		if open {
			spendRowDetail(c.Key("detail"), t, p, s, now)
		}
	})
}

// spendRowDetail is an open row: its parts by the chart's dimension, its
// times and cache, and its ID to copy.
func spendRowDetail(c *ui.Context, t *theme.Tokens, p *SpendPage, s SpendSession, now time.Time) {
	tx := locales.In(c.Locale())
	locale := c.Locale()
	tokens := p.byTokens()
	k := t.Stats
	value := func(sr SpendSeries) int64 {
		if tokens {
			return sr.Tokens
		}
		return sr.Cost
	}
	ui.Column(c).Padding(theme.Space(2.5), theme.Space(2), theme.Space(3.5), theme.Space(2)+spendColRank+theme.Space(3)).Gap(theme.Space(3)).Children(func() {
		switch {
		case !tokens && s.Totals.Cost == nil:
			para(c, tx.SpendNoPriceParts(), t.Type.Small, t.Color.TextMuted)
		case p.PartsOf != s.Key:
			ui.Box(c).Height(k.Bar).Radius(k.BarRadius).Background(k.Track)
		default:
			var total int64
			for _, sr := range p.Parts {
				total += value(sr)
			}
			ui.Box(c).Height(k.Bar).Draw(func(pt *ui.Painter, r ui.Rect) {
				if total <= 0 {
					pt.Fill(r, k.Track, k.BarRadius)
					return
				}
				gap := 2 * t.Scale
				pt.Clip(r, k.BarRadius, func() {
					x := r.X
					for _, sr := range p.Parts {
						v := value(sr)
						if v <= 0 {
							continue
						}
						w := r.W * float32(v) / float32(total)
						pt.Fill(ui.Rect{X: x, Y: r.Y, W: max(w-gap, 1), H: r.H}, spendColor(t, sr), 0)
						x += w
					}
				})
			})
			half := (len(p.Parts) + 1) / 2
			ui.Row(c).Gap(theme.Space(8)).AlignItems(ui.Start).MaxWidth(theme.Space(150)).Children(func() {
				for col, parts := range [][]SpendSeries{p.Parts[:half], p.Parts[half:]} {
					ui.Column(c.Key(col)).Grow(1).Basis(0).MinWidth(0).Gap(theme.Space(1)).Children(func() {
						for j, sr := range parts {
							ui.Row(c.Key(j)).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
								statsSwatch(c, t, spendColor(t, sr), false)
								text(c, spendSeriesName(tx, p.Dim, sr), t.Type.Small, t.Color.TextSecondary).SingleLine().Shrink(1).MinWidth(0)
								grow(c)
								v := statsCost(locale, sr.Cost)
								if tokens {
									v = spendTokens(sr.Tokens)
								}
								text(c, v, t.Type.Small, t.Color.Text).Font(t.Font.Mono).FontFeatures(t.Type.Tabular...).Shrink(0)
								share := ""
								if total > 0 {
									share = spendShare(locale, float64(value(sr))/float64(total))
								}
								text(c, share, t.Type.Small, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).Width(theme.Space(10)).Shrink(0).TextAlign(ui.End)
							})
						}
					})
				}
			})
		}
		var line []string
		if !s.First.IsZero() {
			to := s.Last.Local().Format("15:04")
			if s.First.Local().Format(time.DateOnly) != s.Last.Local().Format(time.DateOnly) {
				to = s.Last.Local().Format("01-02 15:04")
			}
			line = append(line, tx.SpendDetail(s.First.Local().Format("01-02 15:04"), to, int(s.Totals.Requests+s.Totals.Failed)))
		}
		if s.Totals.Failed > 0 {
			line = append(line, tx.SpendFailedCount(spendCount(locale, s.Totals.Failed)))
		}
		n := s.Totals.StatsTokenCounts
		if in := statsInput(n); in > 0 {
			line = append(line, tx.SpendCacheHit(spendShare(locale, float64(n.CacheRead)/float64(in))))
		}
		if s.Totals.NoCacheCost != nil {
			line = append(line, tx.SpendNoCache(spendWhole(locale, *s.Totals.NoCacheCost)))
		}
		para(c, chatJoinAll(line), t.Type.Small, t.Color.TextMuted)
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			text(c, textsafe.Line(s.Key, 80), t.Type.Caption, t.Color.TextMuted).Font(t.Font.Mono).SingleLine().Shrink(1).MinWidth(0)
			if widget.Button(c, widget.Ghost, tx.SpendCopyID(), widget.Compact()).Shrink(0).Clicked() {
				c.WriteClipboard(s.Key)
			}
		})
	})
}
