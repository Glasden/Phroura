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
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// AgentUsage is how much of an agent's account's limits is used (§9.21,
// ADR-0043), as the server last told it.
type AgentUsage struct {
	Agent string // the protocol's agent kind
	// Home is the account's configuration directory, "~" standing for the
	// server's home; "" while the agent has no other account with usage.
	// The server's text: untrusted.
	Home string
	// Homes are all the configuration directories found to be the account
	// (ADR-0095), as Home is written, for the usage page (§11.7).
	Homes []string
	// At is when the numbers were last seen.
	At time.Time
	// Limits are its windows, the shortest first.
	Limits []UsageLimit
	// Groups are the groups of models with limits of their own, where the
	// agent tells such (agy); Limits are then the first's. Their names are
	// the agent's: untrusted.
	Groups []UsageGroup
	// Credits are what the account has to spend beyond its limits; nil
	// where it tells none (ADR-0096).
	Credits *UsageCredits
	// Account is the digest of the account, as the ledger's rows write it
	// (protocol §6.19, §6.35); "" where the agent tells none. The analytics
	// page's This cycle shows the account's requests by it (ADR-0111).
	Account string
}

// UsageGroup is a group of models sharing limits.
type UsageGroup struct {
	Name   string
	Limits []UsageLimit
}

// UsageCredits is a balance of credits, or none needed.
type UsageCredits struct {
	Balance   float64
	Unlimited bool
}

// UsageLimit is one window of an account's limits.
type UsageLimit struct {
	Window   time.Duration
	Used     float64 // percent, 0–100
	ResetsAt time.Time
}

const (
	// usageNear is the percentage from which a window shows Warning (§9.21).
	usageNear = 90
	// usageStale is how old numbers are when the tooltip says how old.
	usageStale = 10 * time.Minute
	// usageProject is how much of a window's time must have gone before the
	// tooltip says when it runs out at the rate so far: earlier, the rate is
	// noise.
	usageProject = .1
)

// usageWindows are the windows the status bar offers of each agent
// (ADR-0114): every account's limits so far are 5 hours, 7 days, or both.
var usageWindows = []time.Duration{5 * time.Hour, 7 * 24 * time.Hour}

// usageItem is a window of an agent as the status bar's choice names it in
// settings.json: "claude.5h", "codex.7d".
type usageItem struct {
	Agent  string
	Window time.Duration
}

func (i usageItem) id() string {
	w := strconv.Itoa(int(i.Window/time.Hour)) + "h"
	if i.Window%(24*time.Hour) == 0 {
		w = strconv.Itoa(int(i.Window/(24*time.Hour))) + "d"
	}
	return i.Agent + "." + w
}

// StatusUsageItems are every window the status bar can show (§9.21,
// ADR-0114): each of every agent telling its usage, in the protocol's
// order, the shorter first. It is the default choice, and the order the
// settings' tray lists them in.
var StatusUsageItems = func() []string {
	var out []string
	for _, a := range proto.Agents {
		if a.Usage {
			for _, w := range usageWindows {
				out = append(out, usageItem{a.Kind, w}.id())
			}
		}
	}
	return out
}()

// usageItemOf reads an item's ID, false for one StatusUsageItems has not.
func usageItemOf(id string) (usageItem, bool) {
	for _, a := range proto.Agents {
		for _, w := range usageWindows {
			if it := (usageItem{a.Kind, w}); a.Usage && it.id() == id {
				return it, true
			}
		}
	}
	return usageItem{}, false
}

// DefaultStatusUsage is the choice of settings that never changed it: every
// item.
func DefaultStatusUsage() []string { return slices.Clone(StatusUsageItems) }

// UsageItems are the windows the status bar shows, in order: the settings'
// own choice, else every one.
func (s *Settings) UsageItems() []string {
	if s.StatusUsage == nil {
		return StatusUsageItems
	}
	return s.StatusUsage
}

// UsageOn says that the status bar shows any usage: with none chosen nothing
// reads it but the pages that show it (ADR-0114).
func (s *Settings) UsageOn() bool { return len(s.UsageItems()) > 0 }

// StatusUsageOf cleans a choice read from the settings: items it does not know
// go, and an item twice stays where it first is. It is never nil, so never
// the default.
func StatusUsageOf(items []string) []string {
	out := []string{}
	for _, id := range items {
		if _, ok := usageItemOf(id); ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// usagePlace puts id at place i of items, taking it from where it was. The
// choice it makes is the settings' own, never the default.
func usagePlace(items []string, id string, i int) []string {
	out := usageRemove(items, id)
	return slices.Insert(out, max(0, min(i, len(out))), id)
}

// usageRemove takes id out of items, leaving the settings' own choice.
func usageRemove(items []string, id string) []string {
	return slices.DeleteFunc(append([]string{}, items...), func(s string) bool { return s == id })
}

// usagePool are the items not in items, in StatusUsageItems' order.
func usagePool(items []string) []string {
	var out []string
	for _, id := range StatusUsageItems {
		if !slices.Contains(items, id) {
			out = append(out, id)
		}
	}
	return out
}

// usageRun is a segment of the status bar's usage: an agent's account, and
// the windows of it chosen next to one another.
type usageRun struct {
	Usage  AgentUsage
	Limits []UsageLimit
}

// usageRuns lays items out over usage, the account the status bar shows of
// each agent: an item whose agent or window has no numbers takes no room, and
// items of one agent next to one another make one segment.
func usageRuns(usage []AgentUsage, items []string) []usageRun {
	var runs []usageRun
	for _, id := range items {
		it, ok := usageItemOf(id)
		if !ok {
			continue
		}
		u := slices.IndexFunc(usage, func(u AgentUsage) bool { return u.Agent == it.Agent })
		if u < 0 {
			continue
		}
		l := slices.IndexFunc(usage[u].Limits, func(l UsageLimit) bool { return l.Window == it.Window })
		if l < 0 {
			continue
		}
		if n := len(runs); n > 0 && runs[n-1].Usage.Agent == it.Agent {
			runs[n-1].Limits = append(runs[n-1].Limits, usage[u].Limits[l])
			continue
		}
		runs = append(runs, usageRun{Usage: usage[u], Limits: []UsageLimit{usage[u].Limits[l]}})
	}
	return runs
}

// usageShown is what the bar and the tooltip work out of a window at now.
type usageShown struct {
	reset   bool    // its reset time passed: the next window starts with the next use
	used    float64 // of the window, 0–1
	elapsed float64 // of its time, 0–1
	percent int     // as written: rounded, 100 only once used up
	near    bool
}

func usageOf(l UsageLimit, now time.Time) usageShown {
	if l.Window <= 0 || !now.Before(l.ResetsAt) {
		return usageShown{reset: true}
	}
	used := min(max(l.Used, 0), 100)
	s := usageShown{used: used / 100, near: used >= usageNear, percent: int(math.Round(used))}
	if s.percent == 100 && used < 100 {
		s.percent = 99
	}
	s.elapsed = min(max(1-float64(l.ResetsAt.Sub(now))/float64(l.Window), 0), 1)
	return s
}

// statusUsage builds the agents' usage at the right of the status bar
// (§9.21): the windows the settings choose (ADR-0114), each agent's next to
// one another in a segment of its mark, then each window's label, bar and
// percentage, the details in a tooltip.
func statusUsage(c *ui.Context, t *theme.Tokens, m *Model) {
	runs := usageRuns(m.Usage, m.Settings.UsageItems())
	if len(runs) == 0 {
		return
	}
	now := c.Now()
	// The tick, a reset and the tooltip move with time alone.
	c.After(time.Minute)
	usageSegments(c, t, m, runs, now)
}

// usageSegments are the status bar's segments of runs, a rule between each
// two.
func usageSegments(c *ui.Context, t *theme.Tokens, m *Model, runs []usageRun, now time.Time) {
	ui.Row(c).Gap(theme.Space(3.5)).AlignItems(ui.Center).Shrink(0).Children(func() {
		seen := map[string]int{}
		for i, r := range runs {
			if i > 0 {
				rule(c, t, 12)
			}
			// An agent apart from itself has a segment for each run.
			key := "usage/" + r.Usage.Agent
			if n := seen[r.Usage.Agent]; n > 0 {
				key += "/" + strconv.Itoa(n)
			}
			seen[r.Usage.Agent]++
			usageAgent(c.Key(key), t, m, r, now)
		}
	})
}

// usageAgent is a segment of an agent, a quiet button opening the usage
// page (§9.21, §11.7): at rest it has no face; its face hangs out over the
// row's gap, so what it holds stays where it was. Its tooltip tells all the
// account's windows.
func usageAgent(c *ui.Context, t *theme.Tokens, m *Model, r usageRun, now time.Time) {
	tx := locales.In(c.Locale())
	u := r.Usage
	b := ui.ButtonBase(c).Height(t.Height.Compact).Shrink(0).Margin(0, -theme.Space(1.5)).Padding(0, theme.Space(1.5)).
		Gap(theme.Space(1.5)).AlignItems(ui.Center).Radius(t.Radius.Md).
		Label(tx.UsageOpenPage(AgentInfoOf(u.Agent).Name)).Tooltip(usageTip(tx, c.Locale(), u, now))
	switch {
	case b.Pressed():
		b.Background(t.Color.StateActive)
	case b.Hovered():
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		m.Page = PageSettings
		m.openGroup(setUsage)
	}
	b.Children(func() {
		icon(c, AgentInfoOf(u.Agent).Icon, t.Icon.Small, t.Color.TextMuted)
		ui.Row(c).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			for i, l := range r.Limits {
				usageLimit(c.Key(i), t, tx, l, now)
			}
		})
	})
}

func usageLimit(c *ui.Context, t *theme.Tokens, tx locales.Messages, l UsageLimit, now time.Time) {
	s := usageOf(l, now)
	col := t.Color.TextSecondary
	switch {
	case s.reset:
		col = t.Color.TextMuted
	case s.near:
		col = t.Usage.Near
	}
	ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Shrink(0).Children(func() {
		mono(c, t, usageLabel(tx, l.Window), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		usageBar(c, t, s)
		mono(c, t, strconv.Itoa(s.percent)+"%", t.Type.Caption, col).Shrink(0)
	})
}

// usageBar draws a window's bar: the track, the part used, and a tick
// where the window's time has got to, standing out above and below the
// bar. A window past its reset shows the track alone.
func usageBar(c *ui.Context, t *theme.Tokens, s usageShown) {
	u := t.Usage
	ui.Box(c).Size(u.Width, u.TickHeight).Shrink(0).Draw(func(p *ui.Painter, b ui.Rect) {
		bar := ui.Rect{X: b.X, Y: b.Y + (b.H-u.Height)/2, W: b.W, H: u.Height}
		p.Fill(bar, u.Track, u.Radius)
		if s.reset {
			return
		}
		fill := u.Fill
		if s.near {
			fill = u.Near
		}
		// No least width: a pill for 1% would read as far more.
		if w := float32(s.used) * b.W; w >= .5 {
			p.Fill(ui.Rect{X: bar.X, Y: bar.Y, W: w, H: bar.H}, fill, min(u.Radius, w/2))
		}
		x := min(max(b.X+float32(s.elapsed)*b.W-u.TickWidth/2, b.X), b.X+b.W-u.TickWidth)
		p.Fill(ui.Rect{X: x, Y: b.Y, W: u.TickWidth, H: b.H}, u.Tick, u.TickWidth/2)
	})
}

// usageLabel is a window's short label in the status bar: "5h", "7d".
func usageLabel(tx locales.Messages, w time.Duration) string {
	switch m := int(w / time.Minute); {
	case m%(24*60) == 0:
		return tx.UsageWindowDays(m / (24 * 60))
	case m%60 == 0:
		return tx.UsageWindowHours(m / 60)
	default:
		return tx.UsageWindowMinutes(m)
	}
}

// usageName is a window's length in the tooltip: "5 hours", "7 days".
func usageName(tx locales.Messages, w time.Duration) string {
	switch m := int(w / time.Minute); {
	case m%(24*60) == 0:
		return tx.UsageDays(m / (24 * 60))
	case m%60 == 0:
		return tx.UsageHours(m / 60)
	default:
		return tx.UsageMinutes(m)
	}
}

// usageTip is the tooltip of an agent's usage at now (§9.21): the agent,
// and its account's folder where it has more than one; two lines a window;
// how old the numbers are, once they are old.
func usageTip(tx locales.Messages, locale string, u AgentUsage, now time.Time) string {
	head := AgentInfoOf(u.Agent).Name
	if u.Home != "" {
		head += " · " + textsafe.MiddlePath(u.Home, 60)
	}
	lines := []string{head}
	for _, l := range u.Limits {
		lines = append(lines, usageTipLines(tx, locale, l, now)...)
	}
	if u.Credits != nil {
		lines = append(lines, usageCreditsLine(tx, *u.Credits))
	}
	if !u.At.IsZero() && now.Sub(u.At) >= usageStale {
		lines = append(lines, tx.UsageTipAge(usageAgo(tx, locale, u.At, now)))
	}
	return strings.Join(lines, "\n")
}

// usageTipLines are the tooltip's lines of a window: its length, how much is
// used and when it resets; then how much of its time has gone, and how the
// use keeps pace.
func usageTipLines(tx locales.Messages, locale string, l UsageLimit, now time.Time) []string {
	s := usageOf(l, now)
	name := usageName(tx, l.Window)
	if s.reset {
		return []string{tx.UsageTipReset(name)}
	}
	when, left := usageWhen(locale, l.ResetsAt, now), usageLeft(tx, l.ResetsAt.Sub(now))
	if l.Used >= 100 {
		return []string{tx.UsageTipSpent(name, when, left)}
	}
	lines := []string{tx.UsageTipUsed(name, s.percent, when, left)}
	elapsed := int(math.Round(s.elapsed * 100))
	switch diff := int(math.Round(l.Used - s.elapsed*100)); {
	case diff >= 1:
		if out, ok := usageOut(l, s, now); ok {
			lines = append(lines, tx.UsageTipAheadOut(elapsed, diff, usageWhen(locale, out, now)))
		} else {
			lines = append(lines, tx.UsageTipAhead(elapsed, diff))
		}
	case diff <= -1:
		lines = append(lines, tx.UsageTipBehind(elapsed, -diff))
	default:
		lines = append(lines, tx.UsageTipEven(elapsed))
	}
	return lines
}

// usageCreditsLine is the tooltip's line of an account's credits.
func usageCreditsLine(tx locales.Messages, cr UsageCredits) string {
	if cr.Unlimited {
		return tx.UsageTipCreditsUnlimited()
	}
	return tx.UsageTipCredits(usageAmount(cr.Balance))
}

// usageAmount writes a balance with its thousands grouped and at most two
// decimals: "9,591.35", "0".
func usageAmount(v float64) string {
	v = math.Round(max(v, 0)*100) / 100
	s := strconv.FormatFloat(v, 'f', -1, 64)
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteString("." + frac)
	}
	return b.String()
}

// usageOut is when l runs out going on at its rate so far, and whether that
// comes before it resets; not before enough of its time has gone.
func usageOut(l UsageLimit, s usageShown, now time.Time) (time.Time, bool) {
	if s.elapsed < usageProject || l.Used <= 0 {
		return time.Time{}, false
	}
	start := l.ResetsAt.Add(-l.Window)
	out := start.Add(time.Duration(float64(now.Sub(start)) * 100 / l.Used))
	return out, out.After(now) && out.Before(l.ResetsAt)
}

// usageWhen writes a time to come: its time of day on today's date, with
// the weekday within the week, with the date beyond.
func usageWhen(locale string, at, now time.Time) string {
	at = at.In(now.Location())
	y, m, d := at.Date()
	ny, nm, nd := now.Date()
	switch {
	case y == ny && m == nm && d == nd:
		return clock(locale, at)
	case at.Sub(now) < 6*24*time.Hour:
		return i18n.FormatDate(locale, at, i18n.DateOptions{Skeleton: "Ejm"})
	}
	return dayClock(locale, at)
}

// usageLeft writes how long until a window resets: minutes within the
// hour, hours and minutes within the day, then days and hours.
func usageLeft(tx locales.Messages, d time.Duration) string {
	mins := max(int((d+time.Minute-1)/time.Minute), 1)
	switch {
	case mins < 60:
		return tx.UsageMinutes(mins)
	case mins < 24*60:
		return tx.UsageLeftHours(mins/60, mins%60)
	}
	return tx.UsageLeftDays(mins/(24*60), mins%(24*60)/60)
}

// usageAgo writes how long ago the numbers came, as the file browser does.
func usageAgo(tx locales.Messages, locale string, at, now time.Time) string {
	switch d := now.Sub(at); {
	case d < time.Hour:
		return tx.AgoMinutes(max(int(d/time.Minute), 1))
	case d < 24*time.Hour:
		return tx.AgoHours(int(d / time.Hour))
	}
	return day(locale, at.In(now.Location()))
}
