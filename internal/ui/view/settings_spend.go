package view

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/widget"
)

// SpendPage is the settings' analytics group (§11.9, ADR-0111): what one
// harness spent over a time, from the server's ledger. The view writes the
// choices (Agent, Range, Dim, Tokens, Focus, Open, Pages); the controller
// reads them every frame, asks stats.summary again when they change, and
// fills the rest. Every text in it from the server is untrusted.
type SpendPage struct {
	State SpendState
	// Busy is set while the controller asks: a spinner by the title, the
	// numbers before it staying.
	Busy bool
	// Err is why the last ask failed, "" when it went; the numbers before
	// it stay.
	Err string
	// Loaded is set once numbers have come for these choices; till then
	// skeletons stand in for them.
	Loaded bool
	// Stale says the numbers are another harness's, range's or account's
	// than the choices: skeletons stand in for them till the new ones come.
	// ChartStale says the chart's series are of another dimension or
	// bucket than the choices. The controller sets both every frame.
	Stale, ChartStale bool

	// Agent is the harness shown, one of Agents.
	Agent string
	Range SpendRange
	// Dim is what the chart's series and an open row's parts are of:
	// SpendByModel, SpendByOrigin or SpendByProject.
	Dim int
	// Tokens has the chart and the ranking count tokens; else they count
	// the cost, while the harness has prices.
	Tokens bool
	// Focusing has the ranking show only the series whose key is Focus.
	Focusing bool
	Focus    string
	// Open is the ranking's row expanded, by its session; "" for none.
	Open string
	// Pages is how many pages of the ranking to show, 0 standing for 1.
	Pages int

	// Agents are the harnesses with records, in proto.Agents' order.
	Agents []string
	// Cycles are the accounts of Agent with a weekly window.
	Cycles []SpendCycle
	// From and To are the range asked, To not in it.
	From, To time.Time
	// Monthly has the chart a bar a month: the range is over 92 days.
	Monthly bool
	// Totals are Agent's over the range; Sessions how many sessions it had,
	// Delegated how many of them another session sent work to.
	Totals              proto.StatsTotals
	Sessions, Delegated int
	// Series are the chart's, the biggest first, the rest folded last.
	Series []SpendSeries
	// Buckets are the chart's bars, a day or a month each, in order.
	Buckets []SpendBucket
	// Ranking is the ranking's rows, RankTotal how many sessions there are.
	Ranking   []SpendSession
	RankTotal int
	// Parts are the open row's, by Dim, the biggest first; PartsOf is the
	// session they are of.
	Parts   []SpendSeries
	PartsOf string
	// Roots are the record folders the ledger reads, "~" for the server's
	// home.
	Roots []string
	// ScannedAt is when the records were last read; zero for never.
	ScannedAt time.Time
	// NoOTel says OTel did not listen through the whole range; GapEnd,
	// when it is zero, is where the latest stretch it did not ended.
	NoOTel         bool
	GapEnd         time.Time
	PriceFileError bool

	cycleOpen, customOpen bool
	customFrom, customTo  string
	hover                 int // the bar under the pointer, -1 for none
	chart                 spendChartGeom
}

// SpendState is what the analytics page can show.
type SpendState int

const (
	SpendReady   SpendState = iota
	SpendOffline            // no server connected
	SpendTooOld             // the helper has no stats.summary
	SpendEmpty              // no ledger: no records, nothing received
)

// SpendRange is the time the page shows.
type SpendRange struct {
	Kind SpendRangeKind
	// Home is the This cycle account's first folder, as Cycles write it.
	Home string
	// From and To are a custom range's days in this computer's zone, both
	// in it, as 2026-11-24.
	From, To string
}

// SpendRangeKind is a kind of SpendRange.
type SpendRangeKind int

const (
	SpendLast30 SpendRangeKind = iota // the default
	SpendLast7
	SpendThisCycle
	SpendCustom
)

// spendSegments are the range control's segments' kinds, in order.
var spendSegments = [...]SpendRangeKind{SpendLast7, SpendLast30, SpendThisCycle, SpendCustom}

// SpendCycle is an account's weekly window.
type SpendCycle struct {
	Homes []string
	// Account is the account's digest, "" where unknown.
	Account     string
	From, Reset time.Time
}

// The dimensions of the chart.
const (
	SpendByModel = iota
	SpendByOrigin
	SpendByProject
)

const (
	// SpendPageSize is how many sessions a page of the ranking adds.
	SpendPageSize = 20
	// SpendMostRows is how many the ranking lists at most.
	SpendMostRows = 200
	// SpendMonthly is the longest range drawn a bar a day.
	SpendMonthly = 92 * 24 * time.Hour
)

// SpendSeries is one of a dimension's values, as the chart and the parts of
// a row show it.
type SpendSeries struct {
	// Key is the dimension's value: a model, a proto.StatsOrigin* or a
	// project's directory, "" for the sessions in none.
	Key string
	// Name is a project's, as the sidebar shows it.
	Name string
	// Slot is its color of theme.Series; -1 for grey.
	Slot int
	// Other is the rest, folded together.
	Other        bool
	Cost, Tokens int64
}

// SpendBucket is a bar of the chart.
type SpendBucket struct {
	Start time.Time // its first day, in this computer's zone
	// Cost and Tokens are each series', by its index in Series.
	Cost, Tokens []int64
}

// SpendSession is a row of the ranking.
type SpendSession struct {
	Key         string // the session's ID
	Title       string
	Project     string // the project's name, "" for none
	DelegatedBy string // the tmux session that sent it work
	First, Last time.Time
	Totals      proto.StatsTotals
}

// SpendPageOpen tells the controller to read the analytics while its group
// shows (ADR-0111).
func (m *Model) SpendPageOpen() bool {
	return m.Page == PageSettings && m.Settings.Group == setSpend
}

// spendTokensOf is a total's tokens, as stats.summary orders by them:
// output has the reasoning in it.
func spendTokensOf(n proto.StatsTokenCounts) int64 {
	return n.Input + n.CacheRead + n.CacheWrite5m + n.CacheWrite1h + n.CacheWrite + n.Output
}

// spendCostOf is a total's cost in micro-dollars, 0 without prices.
func spendCostOf(t proto.StatsTotals) int64 {
	if t.Cost == nil {
		return 0
	}
	return *t.Cost
}

// priced says the harness has prices for any of its requests in range;
// before the numbers come, that it has, as most do.
func (p *SpendPage) priced() bool { return p.waiting() || p.Totals.Cost != nil }

// waiting says the numbers are not yet the choices': none have come, or
// they are another harness's or range's. Skeletons stand in for them.
func (p *SpendPage) waiting() bool { return !p.Loaded || p.Stale }

// byTokens says the chart and the ranking count tokens.
func (p *SpendPage) byTokens() bool { return p.Tokens || !p.priced() }

// spendTokens is statsTokens on to billions: 14.2B (§11.9).
func spendTokens(n int64) string {
	if n < 999_500_000 {
		return statsTokens(n)
	}
	v := float64(n) / 1e9
	digits := 2
	switch {
	case v >= 99.95:
		digits = 0
	case v >= 9.995:
		digits = 1
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s + "B"
}

// spendWhole writes micro-dollars as whole dollars: what no cache costs.
func spendWhole(locale string, micro int64) string {
	return "$" + i18n.FormatNumber(locale, math.Round(float64(micro)/1e6), i18n.NumberOptions{Integer: true})
}

// spendCount writes a count with the language's grouping.
func spendCount(locale string, n int64) string {
	return i18n.FormatNumber(locale, float64(n), i18n.NumberOptions{Integer: true})
}

// spendShare writes a share as a whole percentage, "<1%" under one but not
// nothing.
func spendShare(locale string, f float64) string {
	if f > 0 && f < .01 {
		return "<1%"
	}
	return i18n.FormatNumber(locale, f, i18n.NumberOptions{Percent: true, MaxFractionDigits: 0})
}

// spendDay writes a day short: 11-24, with the year when it is not now's.
func spendDay(day, now time.Time) string {
	if day.Year() != now.Year() {
		return day.Format("2006-01-02")
	}
	return day.Format("01-02")
}

// spendWhen writes when a session was last active: today 21:40, yesterday
// 09:12, or its day.
func spendWhen(tx locales.Messages, at, now time.Time) string {
	at, now = at.Local(), now.Local()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(today):
		return tx.SpendToday(at.Format("15:04"))
	case !at.Before(today.AddDate(0, 0, -1)):
		return tx.SpendYesterday(at.Format("15:04"))
	}
	return spendDay(at, now)
}

// spendHome is a folder as the server wrote it, made safe.
func spendHome(s string) string { return textsafe.Line(s, 64) }

// spendRangeLabel is what the range control's This cycle and Custom
// segments say.
func spendRangeLabels(tx locales.Messages, r SpendRange, now time.Time) []string {
	cycle, custom := tx.SpendRangeCycle(), tx.SpendRangeCustom()
	switch r.Kind {
	case SpendThisCycle:
		if r.Home != "" {
			cycle = tx.SpendRangeCycleOf(spendHome(r.Home))
		}
	case SpendCustom:
		if from, to, ok := spendCustomDays(r.From, r.To, now); ok {
			custom = tx.SpendRangeDates(spendDay(from, now), spendDay(to, now))
		}
	}
	return []string{tx.SpendRange7(), tx.SpendRange30(), cycle, custom}
}

// spendRangeText is the range the totals are of, after their label.
func spendRangeText(tx locales.Messages, r SpendRange, now time.Time) string {
	switch r.Kind {
	case SpendLast7:
		return tx.SpendLast7()
	case SpendThisCycle, SpendCustom:
		return spendRangeLabels(tx, r, now)[slices.Index(spendSegments[:], r.Kind)]
	}
	return tx.SpendLast30()
}

// spendMostDays is the longest custom range stats.summary takes.
const spendMostDays = 400

// spendCustomDays reads a custom range's days in this computer's zone: ok
// when both read, from is not after to, to is not after now's day and the
// range is at most spendMostDays.
func spendCustomDays(fromText, toText string, now time.Time) (from, to time.Time, ok bool) {
	from, err1 := time.ParseInLocation(time.DateOnly, strings.TrimSpace(fromText), time.Local)
	to, err2 := time.ParseInLocation(time.DateOnly, strings.TrimSpace(toText), time.Local)
	if err1 != nil || err2 != nil || to.Before(from) {
		return from, to, false
	}
	y, m, d := now.Local().Date()
	if to.After(time.Date(y, m, d, 0, 0, 0, 0, time.Local)) || spendDaysIn(from, to) > spendMostDays {
		return from, to, false
	}
	return from, to, true
}

// spendDaysIn is how many days from to to are, both counted.
func spendDaysIn(from, to time.Time) int {
	return int(math.Round(to.Sub(from).Hours()/24)) + 1
}

// spendSettings builds the analytics group (§11.9).
func spendSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	p := &m.SpendPage
	server := ""
	if m.Host.Alias != "" {
		server = textsafe.Line(m.Host.Alias, 64)
	}
	pageTitle(c, t, tx.SettingsSpend(), server, func() {
		if p.Busy {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false).Label(tx.SpendLoading())
		}
	})
	switch p.State {
	case SpendOffline:
		para(c, tx.SpendOffline(), t.Type.Body, t.Color.TextSecondary).MaxWidth(880)
		return
	case SpendTooOld:
		para(c, tx.SpendTooOld(), t.Type.Body, t.Color.TextSecondary).MaxWidth(880)
		return
	case SpendEmpty:
		ui.Column(c).MaxWidth(880).MinHeight(theme.Space(90)).Children(func() {
			empty(c, t, icons.ChartPie, tx.SpendEmptyTitle(), tx.SpendEmptyBody(), tx.SpendEmptyAction(), func() { m.openGroup(setAgents) })
		})
		return
	}
	now := c.Now()
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		if p.Err != "" {
			ui.Row(c.Key("failed")).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
				para(c, tx.SpendFailed()+": "+textsafe.Line(p.Err, 200), t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
				if widget.Button(c, widget.Ghost, tx.SpendRetry(), widget.Compact()).Shrink(0).Clicked() {
					m.do(Action{Kind: DoSpendRetry})
				}
			})
		}
		spendTopBar(c.Key("top"), t, p, now)
		spendHero(c.Key("hero"), t, p, now)
		if !p.waiting() && p.Totals.Requests+p.Totals.Failed == 0 {
			para(c.Key("none"), tx.SpendNone(), t.Type.Body, t.Color.TextMuted)
		} else {
			spendChart(c.Key("chart"), t, p, now)
			spendRanking(c.Key("ranking"), t, p, now)
		}
		spendFooter(c.Key("footer"), t, p, now)
	})
}

// spendTopBar is the harness and range controls.
func spendTopBar(c *ui.Context, t *theme.Tokens, p *SpendPage, now time.Time) {
	tx := locales.In(c.Locale())
	ui.Row(c).Gap(theme.Space(4)).AlignItems(ui.Center).Wrap().GapY(theme.Space(2)).Children(func() {
		if len(p.Agents) > 0 {
			names := make([]string, len(p.Agents))
			for i, kind := range p.Agents {
				names[i] = AgentInfoOf(kind).Name
			}
			sel := slices.Index(p.Agents, p.Agent)
			was := sel
			widget.Segmented(c.Key("agent"), &sel, names).Label(tx.SettingsAgents())
			if sel != was && sel >= 0 {
				p.Agent = p.Agents[sel]
				p.Focusing, p.Open, p.Pages = false, "", 0
				if p.Range.Kind == SpendThisCycle {
					// Another harness, other accounts.
					p.Range = SpendRange{}
				}
			}
		}
		grow(c)
		spendRangeControl(c.Key("range"), t, p, now)
	})
}

// spendRangeControl is the range's segments, the This cycle menu and the
// custom range's popover.
func spendRangeControl(c *ui.Context, t *theme.Tokens, p *SpendPage, now time.Time) {
	tx := locales.In(c.Locale())
	sel := slices.Index(spendSegments[:], p.Range.Kind)
	clicked := -1
	opts := []widget.Opt{widget.Clicked(&clicked)}
	if len(p.Cycles) == 0 {
		opts = append(opts, widget.Locked(2, tx.SpendCycleNone()))
	}
	seg := widget.Segmented(c.Key("segments"), &sel, spendRangeLabels(tx, p.Range, now), opts...).Shrink(0)
	switch clicked {
	case 0, 1:
		p.Range, p.Pages = SpendRange{Kind: spendSegments[clicked]}, 0
	case 2:
		p.cycleOpen = true
	case 3:
		if !p.customOpen {
			p.customFrom, p.customTo = p.From.Local().Format(time.DateOnly), p.To.Add(-time.Nanosecond).Local().Format(time.DateOnly)
			if p.From.IsZero() {
				p.customFrom, p.customTo = now.AddDate(0, 0, -29).Format(time.DateOnly), now.Format(time.DateOnly)
			}
		}
		p.customOpen = true
	}
	widget.Popover(c.Key("cycles"), seg, &p.cycleOpen, func(panel ui.Element) {
		panel.MinWidth(theme.Space(64)).MaxWidth(theme.Space(110))
		ui.Column(c).Padding(theme.Space(1.5)).Gap(theme.Space(.5)).Children(func() {
			ui.Box(c).Padding(theme.Space(1.5), theme.Space(2.5), theme.Space(1), theme.Space(2.5)).Children(func() {
				text(c, tx.SpendCycleHead(), t.Type.Caption, t.Color.TextMuted)
			})
			for i, cy := range p.Cycles {
				homes := make([]string, len(cy.Homes))
				for j, h := range cy.Homes {
					homes[j] = spendHome(h)
				}
				on := p.Range.Kind == SpendThisCycle && len(cy.Homes) > 0 && p.Range.Home == cy.Homes[0]
				b := ui.ButtonBase(c.Key(i)).Column().Gap(theme.Space(.5)).Padding(theme.Space(1.5), theme.Space(2.5)).
					Radius(t.Radius.Md).Label(strings.Join(homes, " · "))
				if on {
					b.Background(t.Color.StateActive)
				} else if b.Hovered() || b.Focused() {
					b.Background(t.Color.StateHover)
				}
				b.Children(func() {
					text(c, strings.Join(homes, " · "), t.Type.Body, t.Color.Text).SingleLine()
					text(c, tx.SpendCycleSpan(cy.From.Local().Format("01-02 15:04"), cy.Reset.Local().Format("01-02 15:04")), t.Type.Caption, t.Color.TextMuted)
				})
				if b.Clicked() && len(cy.Homes) > 0 {
					p.Range, p.Pages = SpendRange{Kind: SpendThisCycle, Home: cy.Homes[0]}, 0
					p.cycleOpen = false
				}
			}
		})
	})
	widget.Popover(c.Key("custom"), seg, &p.customOpen, func(panel ui.Element) {
		panel.Width(theme.Space(76))
		from, to, ok := spendCustomDays(p.customFrom, p.customTo, now)
		ui.Column(c).Padding(theme.Space(3.5)).Gap(theme.Space(3)).Children(func() {
			ui.Row(c).Gap(theme.Space(3)).Children(func() {
				field := func(key string, v *string, label string) {
					ui.Column(c.Key(key)).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).Children(func() {
						text(c, label, t.Type.Caption, t.Color.TextMuted)
						ui.Row(c).Height(t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
							Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
							ui.TextInputBase(c, v).Grow(1).Shrink(1).MinWidth(0).Font(t.Font.Mono).FontSize(t.Type.Small.Size).
								Label(label).Placeholder("2026-11-24")
						})
					})
				}
				field("from", &p.customFrom, tx.SpendCustomFrom())
				field("to", &p.customTo, tx.SpendCustomTo())
			})
			if ok {
				text(c, tx.SpendCustomDays(spendDaysIn(from, to)), t.Type.Caption, t.Color.TextMuted)
			} else {
				para(c, tx.SpendCustomBad(), t.Type.Caption, t.Color.TextMuted)
			}
			ui.Row(c).Gap(theme.Space(2)).Children(func() {
				grow(c)
				if widget.Button(c, widget.Ghost, tx.SpendCustomCancel()).Clicked() {
					p.customOpen = false
				}
				if widget.Button(c, widget.Primary, tx.SpendCustomApply(), widget.Disabled(!ok)).Clicked() && ok {
					p.Range, p.Pages = SpendRange{Kind: SpendCustom, From: from.Format(time.DateOnly), To: to.Format(time.DateOnly)}, 0
					p.customOpen = false
				}
			})
		})
	})
}

// spendHero is the totals: the big number, three small ones and the token
// mix.
func spendHero(c *ui.Context, t *theme.Tokens, p *SpendPage, now time.Time) {
	tx := locales.In(c.Locale())
	locale := c.Locale()
	k := t.Stats
	tot := p.Totals
	tokens := spendTokensOf(tot.StatsTokenCounts)
	priced := p.priced()
	mono := func(e ui.Element) ui.Element { return e.Font(t.Font.Mono).FontFeatures(t.Type.Tabular...) }
	ui.Column(c).Gap(theme.Space(5)).Children(func() {
		ui.Row(c).Gap(theme.Space(8)).AlignItems(ui.End).Wrap().GapY(theme.Space(4)).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(theme.Space(60)).Gap(theme.Space(1)).Children(func() {
				label, big, sub := tx.SpendHeroCost(spendRangeText(tx, p.Range, now)), statsCost(locale, spendCostOf(tot)), ""
				if priced {
					if tot.NoCacheCost != nil {
						sub = tx.SpendNoCache(spendWhole(locale, *tot.NoCacheCost))
					}
					if tot.Unpriced > 0 {
						sub += " · " + tx.SpendUnpriced(spendTokens(tot.Unpriced))
					}
				} else {
					label, big, sub = tx.SpendHeroTokens(spendRangeText(tx, p.Range, now)), spendTokens(tokens), tx.SpendNoPrices()
				}
				text(c, label, t.Type.Caption, t.Color.TextMuted)
				if p.waiting() {
					// Placeholder text in the skeleton's color on it: the
					// lines as tall as the numbers', nothing below moves.
					mono(text(c, "$0,000.00", k.Hero, k.Track)).Background(k.Track).Radius(t.Radius.Sm).AlignSelf(ui.Start)
					spendHiddenLine(c, t)
					return
				}
				mono(text(c, big, k.Hero, t.Color.Text))
				text(c, sub, t.Type.Caption, t.Color.TextMuted)
			})
			small := func(key, name, value, sub string, muted bool) {
				if sub == "" {
					// A line all the same, for the three to line up.
					sub = " "
				}
				ui.Column(c.Key(key)).MinWidth(theme.Space(26)).Gap(theme.Space(1)).Children(func() {
					text(c, name, t.Type.Caption, t.Color.TextMuted)
					if p.waiting() {
						mono(text(c, "00,000", theme.TextStyle{Size: t.Type.Title.Size, Weight: theme.Semibold}, k.Track)).Background(k.Track).Radius(t.Radius.Sm).AlignSelf(ui.Start)
						spendHiddenLine(c, t)
						return
					}
					col := t.Color.Text
					if muted {
						col = t.Color.TextMuted
					}
					mono(text(c, value, theme.TextStyle{Size: t.Type.Title.Size, Weight: theme.Semibold}, col))
					text(c, sub, t.Type.Caption, t.Color.TextMuted)
				})
			}
			ui.Row(c).Gap(theme.Space(8)).AlignItems(ui.Start).Children(func() {
				spendSmallStats(tx, locale, p, small)
			})
		})
		spendMix(c.Key("mix"), t, p)
	})
}

// spendSmallStats builds the three small numbers by the big one: requests,
// sessions, and the tokens or, without prices, the cost.
func spendSmallStats(tx locales.Messages, locale string, p *SpendPage, small func(key, name, value, sub string, muted bool)) {
	tot := p.Totals
	failed := ""
	if tot.Failed > 0 {
		failed = tx.SpendFailedCount(spendCount(locale, tot.Failed))
	}
	small("requests", tx.SpendRequests(), spendCount(locale, tot.Requests+tot.Failed), failed, false)
	delegated := ""
	if p.Delegated > 0 {
		delegated = tx.SpendDelegatedCount(spendCount(locale, int64(p.Delegated)))
	}
	small("sessions", tx.SpendSessions(), spendCount(locale, int64(p.Sessions)), delegated, false)
	if p.priced() {
		small("tokens", tx.SpendTokens(), spendTokens(spendTokensOf(tot.StatsTokenCounts)), "", false)
	} else {
		small("cost", tx.SpendCost(), "—", tx.SpendNoPrice(), true)
	}
}

// spendMix is the token mix: a bar of the four kinds, the dearer the
// darker (§9.11.10), and its legend.
func spendMix(c *ui.Context, t *theme.Tokens, p *SpendPage) {
	tx := locales.In(c.Locale())
	k := t.Stats
	n := p.Totals.StatsTokenCounts
	parts := []struct {
		name string
		n    int64
		col  ui.Color
	}{
		{tx.SpendPartRead(), n.CacheRead, k.Ink1},
		{tx.SpendPartWrite(), statsCacheWrite(n), k.Ink2},
		{tx.SpendPartInput(), n.Input, k.Ink3},
		{tx.SpendPartOutput(), n.Output, k.Ink4},
	}
	total := spendTokensOf(n)
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		ui.Box(c).Height(k.Bar).Label(tx.SpendMix()).Draw(func(pt *ui.Painter, r ui.Rect) {
			if total <= 0 || p.waiting() {
				pt.Fill(r, k.Track, k.BarRadius)
				return
			}
			// Each part at least spendMinPart wide, the rest shared out.
			minW := spendMinPart * t.Scale
			var shown int
			for _, part := range parts {
				if part.n > 0 {
					shown++
				}
			}
			free := r.W - float32(shown-1)*k.BarGap - float32(shown)*minW
			pt.Clip(r, k.BarRadius, func() {
				x := r.X
				for _, part := range parts {
					if part.n == 0 {
						continue
					}
					w := minW + max(free, 0)*float32(part.n)/float32(total)
					pt.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, part.col, 0)
					x += w + k.BarGap
				}
			})
		})
		ui.Row(c).Wrap().GapY(theme.Space(1)).GapX(theme.Space(4)).Children(func() {
			waiting := p.waiting()
			for i, part := range parts {
				if part.n == 0 && !waiting {
					continue
				}
				ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
					statsSwatch(c, t, part.col, false)
					text(c, part.name, t.Type.Small, t.Color.TextSecondary)
					if waiting {
						// The parts' names hold the line; their numbers are
						// another harness's.
						return
					}
					text(c, spendTokens(part.n), t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
					text(c, spendShare(c.Locale(), float64(part.n)/float64(total)), t.Type.Small, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
				})
			}
		})
	})
}

// spendHiddenLine holds a caption line's place under a skeleton: text in
// the locale's script, as the line's own would be, so it is as tall.
func spendHiddenLine(c *ui.Context, t *theme.Tokens) {
	text(c, locales.In(c.Locale()).SpendRequests(), t.Type.Caption, colorx.WithAlpha(t.Color.TextMuted, 0)).AlignSelf(ui.Start)
}

// spendMinPart is how narrow a part of the token mix can be, in DIPs.
const spendMinPart = 3

// spendFooter says where the numbers come from.
func spendFooter(c *ui.Context, t *theme.Tokens, p *SpendPage, now time.Time) {
	if p.waiting() {
		// The folders and the scan are another harness's or range's.
		return
	}
	tx := locales.In(c.Locale())
	var parts []string
	if len(p.Roots) > 0 {
		dirs := make([]string, len(p.Roots))
		for i, r := range p.Roots {
			dirs[i] = spendHome(r)
		}
		parts = append(parts, tx.SpendFooterRoots(strings.Join(dirs, ", ")))
	}
	if !p.ScannedAt.IsZero() {
		parts = append(parts, tx.SpendFooterScanned(spendWhen(tx, p.ScannedAt, now)))
	}
	switch {
	case p.NoOTel:
		parts = append(parts, tx.SpendFooterNoOTel())
	case !p.GapEnd.IsZero():
		parts = append(parts, tx.SpendFooterGap(p.GapEnd.Local().Format("01-02 15:04")))
	}
	if !p.waiting() && p.priced() {
		parts = append(parts, tx.SpendFooterPrices())
	}
	if p.PriceFileError {
		parts = append(parts, tx.SpendFooterPriceFile())
	}
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
		ui.Box(c).Height(1).Background(t.Color.Hairline)
		para(c, chatJoinAll(parts), t.Type.Caption, t.Color.TextMuted)
	})
}
