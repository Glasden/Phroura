package view

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// A session's data tab (ADR-0101, DESIGN §9.11.10) shows its agent conversation's
// technical data: each request's time to first token, its speed, the context and
// what it is made of, the cost at API prices and the cache rate. Its data is the
// snapshot of a stats subscription of its own (protocol §6.36), which stands while
// the tab shows; only the user opens it (AGENTS.md invariant 4).

// statsPage is a page of the tab: the overview, or one of its detail pages, which
// takes the overview's place.
type statsPage int

const (
	statsOverviewPage statsPage = iota
	statsBillPage
	statsTTFTPage
	statsSpeedPage
	statsContextPage
	statsRequestsPage
)

// StatsTab is a session's data tab: whose, what its subscription told, and what the
// user chose in it.
type StatsTab struct {
	Session string
	Data    StatsData
	page    statsPage
	// selected is the request the requests page shows the detail of, by ID.
	selected string
	// ring is the context ring's legend item the pointer or the keyboard is at.
	ring statsRingFocus
	// who and when are the requests page's choices (statsWho*, statsWhen*); limit
	// how many rows its table shows, at least statsTableStep.
	who, when, limit int
}

// statsRingFocus is which category the ring singles out, its index plus one (0 for
// none), and how it got there: from which, since when.
type statsRingFocus struct {
	at, was int
	since   time.Time
}

// statsEntry says that name's session has an agent conversation whose records the
// data tab reads: the palette and the "+" menu offer the tab for it.
func (m *Model) statsEntry(name string) bool {
	return m.chatEntry(name) && proto.SupportsStats(m.Chats[name].Agent)
}

// statsView builds the tab.
func statsView(c *ui.Context, t *theme.Tokens, m *Model, id string, s *StatsTab) {
	tx := locales.In(c.Locale())
	p := m.Chats[s.Session]
	switch {
	case p == nil:
		empty(c, t, icons.Activity, tx.StatsNoAgentTitle(), tx.StatsNoAgentDesc(), "", nil)
	case s.Data.gone || !proto.SupportsStats(p.Agent):
		empty(c, t, icons.Activity, tx.StatsNoRecordTitle(), tx.StatsNoRecordDesc(), "", nil)
	case !s.Data.got:
		ui.Column(c).Fill().Center().Children(func() { text(c, tx.StatsLoading(), t.Type.Small, t.Color.TextMuted) })
	case s.page != statsOverviewPage:
		statsDetail(c, t, m, id, s, p)
	default:
		statsHeader(c, t, m, s, p)
		ui.Scroll(c.Key("stats-" + id)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(0, theme.Space(4), theme.Space(4), theme.Space(4)).Gap(t.Stats.Section).Children(func() {
				statsOverview(c, t, m, s, p)
			})
		})
	}
}

// statsHeader is the tab's head: the agent, its model and effort, where the data
// comes from, and a line of what the conversation is.
func statsHeader(c *ui.Context, t *theme.Tokens, m *Model, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	d := &s.Data
	info := AgentInfoOf(p.Agent)
	ui.Column(c).Shrink(0).Padding(theme.Space(3.5), theme.Space(4), theme.Space(3), theme.Space(4)).Gap(theme.Space(1)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space(2)).MinWidth(0).Children(func() {
			icon(c, info.Icon, t.Icon.Medium, t.Color.Text)
			text(c, info.Name, theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text).Shrink(0)
			model, effort := d.model()
			if model == "" {
				model, effort = p.AgentModel.ID, p.AgentModel.Effort
			}
			if model != "" {
				w := textsafe.Line(model, 48)
				if effort != "" {
					w += " · " + chatEffortWord(tx, effort)
				}
				text(c, w, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			}
			grow(c)
			statsSourceChip(c, t, m, p.Agent, d.otel)
		})
		// The title gives way; the numbers after it stay whole.
		title, rest := statsAbout(c, m, s)
		ui.Row(c).MinWidth(0).Children(func() {
			if title != "" {
				text(c, title, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				rest = " · " + rest
			}
			text(c, rest, t.Type.Caption, t.Color.TextMuted).Shrink(0)
		})
	})
}

// statsAbout is the head's second line: the conversation's title, and when it
// began, how long it went on, how many requests and compactions.
func statsAbout(c *ui.Context, m *Model, s *StatsTab) (title, rest string) {
	tx := locales.In(c.Locale())
	d := &s.Data
	if row, ok := m.session(s.Session); ok && row.Title != "" {
		title = textsafe.Line(row.Title, 80)
	}
	var parts []string
	if begun := d.begun(); !begun.IsZero() {
		parts = append(parts, tx.StatsBegan(clock(c.Locale(), begun.Local())), statsSpan(tx, d.lasted(c.Now())))
	}
	if n := d.requestCount(); n > 0 {
		parts = append(parts, tx.StatsRequestCount(int(n)))
	} else {
		parts = append(parts, tx.StatsNoRequests())
	}
	if n := len(d.compactions); n > 0 {
		parts = append(parts, tx.StatsCompactionCount(n))
	}
	if n := d.modelChanges(); n > 0 {
		parts = append(parts, tx.StatsModelChanges(n))
	}
	return title, chatJoinAll(parts)
}

// chatJoinAll joins the parts with the middle dot.
func chatJoinAll(parts []string) string {
	out := ""
	for i, s := range parts {
		if i > 0 {
			out += " · "
		}
		out += s
	}
	return out
}

// statsSourceChip says where the data comes from: OTel as well, or the records
// alone, which opens the agent's OTel block in the settings (§11.4). Nothing while
// it can't tell yet.
func statsSourceChip(c *ui.Context, t *theme.Tokens, m *Model, agent, otel string) {
	tx := locales.In(c.Locale())
	ch := t.Chip
	var b ui.Element
	switch otel {
	case proto.StatsOTelOn:
		b = ui.Row(c.Key("stats-otel")).Tooltip(tx.StatsOTelOnTip())
	case proto.StatsOTelOff:
		b = ui.ButtonBase(c.Key("stats-otel-off")).Tooltip(tx.StatsOTelOffTip(AgentInfoOf(agent).Name))
	case proto.StatsOTelNone:
		b = ui.Row(c.Key("stats-otel-none")).Tooltip(tx.StatsOTelNoneTip(AgentInfoOf(agent).Name))
	default:
		return
	}
	b.Height(ch.Height).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
		Radius(ch.Height/2).Border(1, t.Color.Border)
	if otel == proto.StatsOTelOff && (b.Hovered() || b.Focused()) {
		b.Background(t.Color.StateHover)
	}
	b.Children(func() {
		d := theme.Space(1.5)
		if otel == proto.StatsOTelOn {
			dot(c, d, t.Color.Success)
			text(c, tx.StatsOTelOn(), t.Type.Caption, t.Color.TextSecondary)
			return
		}
		ringDot(c, d, t.Color.TextMuted)
		text(c, tx.StatsOTelOff(), t.Type.Caption, t.Color.TextSecondary)
	})
	if otel == proto.StatsOTelOff && b.Clicked() {
		openSettings(m, setAgents, revealOTel)
		m.Settings.AgentOpen = agent
	}
}

// statsOverview builds the overview: the four numbers, the context ring, where the
// time went, and the latest requests.
func statsOverview(c *ui.Context, t *theme.Tokens, m *Model, s *StatsTab, p *ChatPane) {
	statsTiles(c, t, s, p)
	statsContextSection(c, t, m, s, p)
	statsTimeSection(c, t, s, p)
	statsRecentSection(c, t, s, p)
}

// statsTile is one of the four numbers: its name, the number and its unit, what is
// under it, and the page it opens; none with no number.
type statsTile struct {
	key, name, value, unit, sub string
	page                        statsPage
	none                        bool
}

func statsTiles(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	loc := c.Locale()
	d := &s.Data
	tot := d.totals
	var tiles [4]statsTile
	cost := statsTile{key: "cost", name: tx.StatsTileCost(), page: statsBillPage}
	switch {
	case tot.Cost != nil:
		cost.value = statsCost(loc, *tot.Cost)
		cost.sub = tx.StatsCacheSaved(statsCost(loc, max(*tot.NoCacheCost-*tot.Cost, 0)))
	case d.requestCount() == 0:
		cost.value, cost.sub = statsCost(loc, 0), tx.StatsNoRequests()
	default:
		cost.value, cost.none = "—", true
		cost.sub = tx.StatsUnpriced(textsafe.Line(d.unpricedModel(), 32))
	}
	tiles[0] = cost
	cache := statsTile{key: "cache", name: tx.StatsTileCache(), page: statsBillPage}
	if in := statsInput(tot.StatsTokenCounts); in > 0 {
		cache.value = statsPercent(loc, float64(tot.CacheRead)/float64(in))
		cache.sub = tx.StatsInputTokens(statsTokens(in))
	} else {
		cache.value, cache.none, cache.sub = "—", true, tx.StatsNoRequests()
	}
	tiles[1] = cache
	ttft, _ := d.ttfts()
	first := statsTile{key: "ttft", name: tx.StatsTileTTFT(), page: statsTTFTPage}
	if ttft.n > 0 {
		first.value = statsSeconds(loc, ttft.median)
		first.sub = tx.StatsMedianP90(statsSeconds(loc, ttft.p90))
	} else if turn := d.turnTTFTs(); turn.n > 0 {
		// Codex's record times only whole turns: the first token of each.
		first.value, first.sub = statsSeconds(loc, turn.median), tx.StatsTTFTTurnOnly(turn.n)
	} else {
		first.value, first.none, first.sub = "—", true, statsNoTTFT(tx, p.Agent, d)
	}
	tiles[2] = first
	sp := d.speeds()
	speed := statsTile{key: "speed", name: tx.StatsTileSpeed(), page: statsSpeedPage}
	if sp.n > 0 {
		speed.value, speed.unit = statsRate(loc, sp.median), " tok/s"
		speed.sub = tx.StatsMedianP10(statsRate(loc, sp.p10))
	} else {
		speed.value, speed.none, speed.sub = "—", true, statsNoSpeed(tx, p.Agent, d)
	}
	tiles[3] = speed
	ui.Row(c).Gap(theme.Space(1)).Padding(theme.Space(1), 0).Margin(0, -theme.Space(1.5)).
		BorderWidth(1, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
		for _, tl := range tiles {
			if statsTileView(c.Key("tile-"+tl.key), t, tl) {
				s.page = tl.page
			}
		}
	})
}

// statsNoTTFT says why there is no time to first token: no requests yet, the
// agent keeps it where Phroura does not read, or OTel is not on.
func statsNoTTFT(tx locales.Messages, agent string, d *StatsData) string {
	spec, _ := proto.LookupAgent(agent)
	switch {
	case d.requestCount() == 0:
		return tx.StatsNoRequests()
	case !spec.StatsOTel:
		return tx.StatsTTFTInDB()
	}
	return tx.StatsNeedsOTel()
}

// statsNoSpeed says why there is no speed: as statsNoTTFT, but where no OTel can
// tell the first token, that the speed needs it.
func statsNoSpeed(tx locales.Messages, agent string, d *StatsData) string {
	if spec, _ := proto.LookupAgent(agent); d.requestCount() > 0 && !spec.StatsOTel {
		return tx.StatsSpeedNeedsTTFT()
	}
	return statsNoTTFT(tx, agent, d)
}

// statsTileView builds a number's tile, a button to its page when it has a number.
// It reports a click.
func statsTileView(c *ui.Context, t *theme.Tokens, tl statsTile) bool {
	var b ui.Element
	if tl.none {
		b = ui.Column(c)
	} else {
		b = ui.ButtonBase(c).Label(tl.name + " " + tl.value)
	}
	b.Grow(1).Basis(0).Shrink(1).MinWidth(0).Padding(theme.Space(2), theme.Space(1.5)).Radius(t.Radius.Md).
		AlignItems(ui.Stretch)
	near := !tl.none && (b.Hovered() || b.Focused())
	if near {
		b.Background(t.Color.StateHover)
	}
	b.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
			ui.Row(c).AlignItems(ui.Center).MinWidth(0).Children(func() {
				text(c, tl.name, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				grow(c)
				if !tl.none {
					icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
				}
			})
			col := t.Color.Text
			if tl.none {
				col = t.Color.TextMuted
			}
			ui.Row(c).AlignItems(ui.Baseline).MinWidth(0).Children(func() {
				text(c, tl.value, t.Type.Display, col).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
				if tl.unit != "" {
					text(c, tl.unit, t.Type.Small, t.Color.TextSecondary).Shrink(0)
				}
			})
			text(c, tl.sub, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		})
	})
	return !tl.none && b.Clicked()
}

// statsSectionHead is a section's head: its name, what is beside it in sub and its
// color, and a link to a page, "" for none. It reports a click on the link.
func statsSectionHead(c *ui.Context, t *theme.Tokens, name, sub string, subColor ui.Color, link string) bool {
	clicked := false
	ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space(2)).MinWidth(0).Children(func() {
		text(c, name, theme.TextStyle{Size: t.Type.Body.Size, Weight: theme.Semibold}, t.Color.Text).Shrink(0)
		if sub != "" {
			text(c, sub, t.Type.Small, subColor).Shrink(1).MinWidth(0)
		}
		grow(c)
		if link != "" {
			clicked = statsLink(c.Key("link"), t, link)
		}
	})
	return clicked
}

// statsLink is a section's link to a page: its words and a chevron, quiet till the
// pointer comes.
func statsLink(c *ui.Context, t *theme.Tokens, words string) bool {
	b := ui.ButtonBase(c).Label(words).Height(theme.Space(5.5)).Padding(0, theme.Space(1), 0, theme.Space(1.5)).
		Margin(-theme.Space(1), -theme.Space(1), -theme.Space(1), 0).Gap(theme.Space(.5)).AlignItems(ui.Center).Radius(t.Radius.Sm).Shrink(0)
	col := t.Color.TextSecondary
	if b.Hovered() || b.Focused() {
		b.Background(t.Color.StateHover)
		col = t.Color.Text
	}
	b.Children(func() {
		text(c, words, t.Type.Small, col)
		icon(c, icons.ChevronRight, t.Icon.Small, col)
	})
	return b.Clicked()
}

// statsSwatch is a legend's square of col; striped draws it as waiting's stripes,
// hollow as an outline.
func statsSwatch(c *ui.Context, t *theme.Tokens, col ui.Color, striped bool) ui.Element {
	k := t.Stats
	b := ui.Box(c).Size(k.Swatch, k.Swatch).Shrink(0).Radius(2)
	if striped {
		return b.Draw(func(p *ui.Painter, r ui.Rect) { statsStripes(p, r, t, 2) })
	}
	return b.Background(col)
}

// statsStripes paints r as waiting for the first token: diagonal lines of Ink3 in an
// outline of Ink2, radius round.
func statsStripes(p *ui.Painter, r ui.Rect, t *theme.Tokens, radius float32) {
	k := t.Stats
	p.Clip(r, radius, func() {
		for x := r.X - r.H; x < r.X+r.W; x += k.StripePitch {
			p.StrokePolyline([][2]float32{{x, r.Y + r.H}, {x + r.H, r.Y}}, k.Stripe, k.Ink3)
		}
	})
	p.Stroke(r, k.Ink2, radius, 1)
}

// statsTimeSection is where the main thread's time went: a bar of waiting,
// generating and the rest, and its legend.
func statsTimeSection(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	d := &s.Data
	if d.requestCount() == 0 {
		return
	}
	if spec, _ := proto.LookupAgent(p.Agent); !spec.StatsOTel {
		statsInputMixSection(c, t, s, p)
		return
	}
	sp := d.split(c.Now())
	ui.Column(c.Key("time")).Gap(theme.Space(2)).Children(func() {
		if statsSectionHead(c, t, tx.StatsTimeTitle(), statsSpan(tx, sp.wall), t.Color.TextMuted, tx.StatsTimeline()) {
			s.page = statsRequestsPage
		}
		k := t.Stats
		parts := []struct {
			name    string
			d       time.Duration
			col     ui.Color
			striped bool
		}{
			{tx.StatsWaiting(), sp.wait, k.Ink3, true},
			{tx.StatsGenerating(), sp.gen, k.Ink3, false},
			{tx.StatsToolsAndRest(), sp.other, ui.Transparent, false},
		}
		if !sp.known {
			parts = parts[1:]
			parts[0].name = tx.StatsModelTime()
			parts[1].name = tx.StatsRest()
		}
		ui.Box(c).Height(k.Bar).Radius(k.BarRadius).Background(k.Track).Draw(func(pt *ui.Painter, r ui.Rect) {
			if sp.wall <= 0 {
				return
			}
			pt.Clip(r, k.BarRadius, func() {
				x := r.X
				for i, part := range parts {
					w := r.W * float32(part.d) / float32(sp.wall)
					if i < len(parts)-1 {
						w = max(w-k.BarGap, 0)
					}
					seg := ui.Rect{X: x, Y: r.Y, W: w, H: r.H}
					switch {
					case part.striped:
						statsStripes(pt, seg, t, 0)
					case part.col != ui.Transparent:
						pt.Fill(seg, part.col, 0)
					}
					x += w + k.BarGap
				}
			})
		})
		ui.Row(c).Wrap().GapY(theme.Space(1)).GapX(theme.Space(3.5)).Children(func() {
			for i, part := range parts {
				ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
					if part.col == ui.Transparent {
						statsSwatch(c, t, k.Track, false)
					} else {
						statsSwatch(c, t, part.col, part.striped)
					}
					text(c, part.name, t.Type.Small, t.Color.TextSecondary)
					text(c, statsSpan(tx, part.d), t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
				})
			}
		})
		if !sp.known && sp.wall > 0 {
			text(c, tx.StatsNoSplit(), t.Type.Caption, t.Color.TextMuted)
		}
	})
}

// statsInputMixSection takes the time section's place where nothing can tell the
// first token (agy): what the input was made of, and the output.
func statsInputMixSection(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	d := &s.Data
	tot := d.totals
	k := t.Stats
	in := statsInput(tot.StatsTokenCounts)
	write := statsCacheWrite(tot.StatsTokenCounts)
	ui.Column(c.Key("input-mix")).Gap(theme.Space(2)).Children(func() {
		if statsSectionHead(c, t, tx.StatsInputMix(), tx.StatsTokensOf(statsTokens(in)), t.Color.TextMuted, tx.StatsPageBill()) {
			s.page = statsBillPage
		}
		parts := []struct {
			name string
			n    int64
			col  ui.Color
		}{{tx.StatsTokCacheRead(), tot.CacheRead, k.Ink1}, {tx.StatsTokCacheWrite(), write, k.Ink2}, {tx.StatsUncached(), tot.Input, k.Ink3}}
		// No track under the parts: the cache reads' Ink1 would hardly differ from it.
		ui.Box(c).Height(k.Bar).Radius(k.BarRadius).Draw(func(pt *ui.Painter, r ui.Rect) {
			if in <= 0 {
				pt.Fill(r, k.Track, k.BarRadius)
				return
			}
			pt.Clip(r, k.BarRadius, func() {
				x := r.X
				for _, part := range parts {
					if part.n == 0 {
						continue
					}
					w := r.W * float32(part.n) / float32(in)
					pt.Fill(ui.Rect{X: x, Y: r.Y, W: max(w-k.BarGap, 1), H: r.H}, part.col, 0)
					x += w
				}
			})
		})
		ui.Row(c).Wrap().GapY(theme.Space(1)).GapX(theme.Space(3.5)).Children(func() {
			for i, part := range parts {
				if part.n == 0 && part.col == k.Ink2 {
					continue
				}
				ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
					statsSwatch(c, t, part.col, false)
					text(c, part.name, t.Type.Small, t.Color.TextSecondary)
					text(c, statsTokens(part.n), t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
				})
			}
			ui.Row(c.Key("out")).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
				text(c, tx.StatsTokOutput(), t.Type.Small, t.Color.TextSecondary)
				text(c, statsTokens(tot.Output), t.Type.Small, t.Color.Text).FontFeatures(t.Type.Tabular...)
			})
		})
		note := tx.StatsTokensInstead()
		if write == 0 {
			note = tx.StatsNoCacheWrites(AgentInfoOf(p.Agent).Name) + note
		}
		para(c, note, t.Type.Caption, t.Color.TextMuted)
	})
}

// statsRecentSection is the request in flight and the latest three, each a button to
// the requests page with it chosen.
func statsRecentSection(c *ui.Context, t *theme.Tokens, s *StatsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	d := &s.Data
	ui.Column(c.Key("recent")).Gap(theme.Space(2)).Children(func() {
		link := ""
		if n := d.requestCount(); n > 0 {
			link = tx.StatsAllRequests(int(n))
		}
		if statsSectionHead(c, t, tx.StatsRecentTitle(), "", t.Color.TextMuted, link) {
			s.page, s.selected = statsRequestsPage, ""
		}
		rows := d.recent(4)
		if d.current != nil {
			rows = d.recent(3)
		}
		if len(rows) == 0 && d.current == nil {
			ui.Column(c).Gap(theme.Space(1)).Padding(theme.Space(1), 0).Children(func() {
				text(c, tx.StatsNoRequests(), t.Type.Small, t.Color.TextSecondary)
				para(c, tx.StatsFirstRequestsDesc(), t.Type.Caption, t.Color.TextMuted)
			})
			return
		}
		// Where nothing tells the first token (agy), the row shows tokens instead.
		spec, _ := proto.LookupAgent(p.Agent)
		tokens := !spec.StatsOTel
		ui.Column(c).Margin(0, -theme.Space(1.5)).Children(func() {
			head := statsRowCells{head: true, time: tx.StatsColTime(), source: tx.StatsColSource(),
				ttft: tx.StatsColTTFT(), speed: tx.StatsColSpeed(), cost: tx.StatsColCost()}
			if tokens {
				head.source, head.ttft, head.speed, head.cost = tx.StatsColModel(), tx.StatsColContext(), tx.StatsColOutput(), tx.StatsColCache()
			}
			statsRow(c.Key("head"), t, head)
			ui.Column(c).Padding(theme.Space(.5), 0, 0, 0).Children(func() {
				if r := d.current; r != nil {
					since := statsTime(r.Start)
					cells := statsRowCells{time: statsClock(c.Locale(), since), source: statsSourceName(tx, r.Source),
						live: true, since: since, still: !d.live, cost: "—", strong: true}
					if statsRow(c.Key("live"), t, cells) {
						s.page, s.selected = statsRequestsPage, ""
					}
				}
				for _, r := range rows {
					if statsRow(c.Key("r-"+r.ID), t, statsCellsOf(c, tx, r, tokens)) {
						s.page, s.selected = statsRequestsPage, r.ID
					}
				}
			})
		})
	})
}

// statsRowCells is what a request's row shows, written out.
type statsRowCells struct {
	head, live, still, strong       bool
	since                           time.Time
	time, source, ttft, speed, cost string
	failure                         string // why it failed, in place of ttft and speed
}

func statsCellsOf(c *ui.Context, tx locales.Messages, r *proto.StatsRequest, tokens bool) statsRowCells {
	loc := c.Locale()
	cells := statsRowCells{time: statsClock(loc, statsTime(r.End)), source: statsSourceName(tx, r.Source),
		ttft: "—", speed: "—", cost: "—"}
	if start := statsStart(r); !start.IsZero() {
		cells.time = statsClock(loc, start)
	}
	if v := statsTTFT(r); v > 0 {
		cells.ttft = statsSeconds(loc, float64(v.Milliseconds()))
	}
	if v, ok := statsSpeed(r); ok {
		cells.speed = statsRate(loc, v) + "/s"
	}
	if r.Cost != nil {
		cells.cost = statsCost(loc, *r.Cost)
	}
	if tokens {
		cells.source, cells.ttft, cells.speed, cells.cost = statsModelTag(r.Model, r.Effort), "—", "—", "—"
		if in := statsInput(r.StatsTokenCounts); in > 0 {
			cells.ttft = statsTokens(in)
			cells.cost = statsPercent(loc, float64(r.CacheRead)/float64(in))
		}
		if r.Output > 0 {
			cells.speed = statsRate(loc, float64(r.Output))
		}
	}
	if n := len(r.Attempts); n > 0 {
		cells.source += " · " + tx.StatsRetried(n)
	}
	if r.Error != nil {
		cells.failure = statsFailureWords(tx, r)
	}
	return cells
}

// statsRow builds a request's row, or the head of the rows: when, whose, the first
// token, the speed and the cost. A request's is a button; it reports a click.
func statsRow(c *ui.Context, t *theme.Tokens, cells statsRowCells) bool {
	tx := locales.In(c.Locale())
	var b ui.Element
	if cells.head {
		b = ui.Row(c).Padding(0, theme.Space(1.5), theme.Space(1.5), theme.Space(1.5)).
			BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline)
	} else {
		b = ui.ButtonBase(c).Label(cells.time+" "+cells.source).Height(t.Stats.Row).Padding(0, theme.Space(1.5)).Radius(t.Radius.Sm)
		if b.Hovered() || b.Focused() {
			b.Background(t.Color.StateHover)
		}
	}
	b.Gap(theme.Space(1.5)).AlignItems(ui.Center).Shrink(0)
	style := t.Type.Small
	main, other := t.Color.TextSecondary, t.Color.TextSecondary
	if cells.head {
		style, main, other = t.Type.Caption, t.Color.TextMuted, t.Color.TextMuted
	} else if cells.strong {
		main, other = t.Color.Text, t.Color.Text
	}
	cell := func(s string, w float32, col ui.Color, right bool) {
		e := text(c, s, style, col).Width(w).Shrink(0).FontFeatures(t.Type.Tabular...)
		if right {
			e.TextAlign(ui.End)
		}
	}
	wTime, wNum, wSpeed := theme.Space(15.5), theme.Space(14), theme.Space(15)
	b.Children(func() {
		cell(cells.time, wTime, main, false)
		text(c, cells.source, style, main).Grow(1).Shrink(1).MinWidth(0)
		switch {
		case cells.live:
			ui.Row(c).Width(wNum + wSpeed + theme.Space(1.5)).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
				widget.Spinner(c, t.Icon.Small, t.Color.TextSecondary, cells.since, cells.still)
				secs := int(math.Max(0, c.Now().Sub(cells.since).Seconds()))
				text(c, tx.StatsInFlight(tx.StatsSpanSeconds(secs)), style, main).FontFeatures(t.Type.Tabular...)
			})
		case cells.failure != "":
			ui.Row(c).Width(wNum + wSpeed + theme.Space(1.5)).Shrink(0).Justify(ui.End).AlignItems(ui.Center).Gap(theme.Space(1.5)).Children(func() {
				dot(c, theme.Space(1.5), t.Color.Danger)
				text(c, cells.failure, style, main).Shrink(1).MinWidth(0)
			})
		default:
			cell(cells.ttft, wNum, other, true)
			cell(cells.speed, wSpeed, other, true)
		}
		costCol := t.Color.Text
		if cells.head {
			costCol = t.Color.TextMuted
		} else if cells.cost == "—" {
			costCol = t.Color.TextMuted
		}
		cell(cells.cost, wNum, costCol, true)
	})
	if !cells.head && cells.live && !cells.still {
		// The seconds go on once a second (§7.3 level 1).
		c.After(time.Second - c.Now().Sub(cells.since)%time.Second)
	}
	return !cells.head && b.Clicked()
}
