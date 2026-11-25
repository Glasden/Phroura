package view

import (
	"math"
	"slices"
	"strconv"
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

// UsagePage is the usage group of the settings (§11.7, ADR-0096): a
// section for each agent with limits to tell, in the protocol's order.
type UsagePage struct {
	Sections []UsageSection
}

// UsageSource is where a section's numbers come from (§11.7).
type UsageSource int

const (
	UsageFromStatusline UsageSource = iota // the agent's status line input (Claude Code)
	UsageFromRecords                       // its conversation records (Codex)
	UsageFromProbe                         // its own command, asked as the page opens (agy)
)

// UsageSection is an agent's part of the usage page.
type UsageSection struct {
	Agent  string // the protocol's agent kind
	Source UsageSource
	// Accounts are its accounts with usage, by their first folder.
	Accounts []AgentUsage
	// Asking is set while the agent is asked (UsageFromProbe).
	Asking bool
	// Reason is why the last ask told nothing (UsageFromProbe): one of the
	// protocol's usage.probe reasons, or UsageOffline; "" once it told, or
	// before any ask.
	Reason string
	// Statusline says that its status line input tells its limits too
	// (UsageFromProbe, agy): an account shows those until asking answers.
	Statusline bool
}

// UsageOffline is a section's Reason while there is no server to ask.
const UsageOffline = "offline"

// usageSettings is the usage group (§11.7, ADR-0114): a table of each
// agent's accounts, a row each and a column each window, then which of the
// windows the status bar shows.
func usageSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	now := c.Now()
	// Resets, how long ago and the ticks move with time alone.
	c.After(time.Minute)
	server := tx.UsagePageNoServer()
	if m.Host.Alias != "" {
		server = textsafe.Line(m.Host.Alias, 64)
	}
	pageTitle(c, t, tx.SettingsUsage(), server, nil)
	cols := usageColumnsOf(m.UsagePage)
	ui.Column(c).MaxWidth(880).Gap(theme.Space(6)).Children(func() {
		for _, sec := range m.UsagePage.Sections {
			usageSection(c.Key("usage/"+sec.Agent), t, m, sec, cols, now)
		}
		usageStatusSettings(c.Key("usage/status"), t, m, now)
	})
}

// usageColumns are the page's columns (§11.7): every window length an
// account has, the shortest first, and whether one has credits. Every
// section's table has them all, so that the sections line up.
type usageColumns struct {
	Windows []time.Duration
	Credits bool
}

func usageColumnsOf(p UsagePage) usageColumns {
	var cols usageColumns
	for _, sec := range p.Sections {
		for _, u := range sec.Accounts {
			cols.Credits = cols.Credits || u.Credits != nil
			for _, g := range usageGroupsOf(u) {
				for _, l := range g.Limits {
					if l.Window > 0 && !slices.Contains(cols.Windows, l.Window) {
						cols.Windows = append(cols.Windows, l.Window)
					}
				}
			}
		}
	}
	slices.Sort(cols.Windows)
	return cols
}

// usageGroupsOf are an account's groups of models, the account itself where
// it tells none.
func usageGroupsOf(u AgentUsage) []UsageGroup {
	if len(u.Groups) == 0 {
		return []UsageGroup{{Limits: u.Limits}}
	}
	return u.Groups
}

// The table's widths (§11.7): a row's head holds "~/.claude-profiles/work"
// in the mono font; a window's cell is at least as wide as most of its short
// notes in Chinese, the cells going below the head where the row has no room
// for them beside it; the credits' cell holds "9,999,999.99".
var (
	usageHeadWidth    = theme.Space(50)
	usageCellMin      = theme.Space(44)
	usageCreditsWidth = theme.Space(25)
	usageCellGap      = theme.Space(5)
	// usageLine is the height of a cell's first line, the bar's and the
	// head's, so that they line up.
	usageLine = theme.Space(5)
)

// usageSection is an agent's section: its mark, name and where the numbers
// come from, then a table of its accounts, or a line saying why there is none.
func usageSection(c *ui.Context, t *theme.Tokens, m *Model, sec UsageSection, cols usageColumns, now time.Time) {
	tx := locales.In(c.Locale())
	name := AgentInfoOf(sec.Agent).Name
	ui.Column(c).Gap(theme.Space(2.5)).Children(func() {
		ui.Row(c).MinHeight(t.Height.Compact).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			icon(c, AgentInfoOf(sec.Agent).Icon, t.Icon.Medium, t.Color.TextSecondary)
			text(c, name, t.Type.Heading, t.Color.Text).Shrink(0)
			text(c, usageSourceText(tx, sec, name), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
			grow(c)
			if sec.Source == UsageFromProbe {
				usageProbeControl(c, t, m, sec)
			}
		})
		if len(sec.Accounts) == 0 {
			usageNone(c, t, m, sec)
			return
		}
		if sec.Source == UsageFromProbe && !sec.Asking && sec.Reason != "" {
			para(c, usageReasonText(tx, sec.Reason, name), t.Type.Small, t.Color.TextMuted)
		}
		ui.Column(c).Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip().Children(func() {
			for i, u := range sec.Accounts {
				if i > 0 {
					ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
				}
				usageAccount(c.Key(i), t, u, cols, now)
			}
		})
	})
}

// usageProbeControl is the right end of an asked agent's heading: Refresh,
// or a spinner while it is asked.
func usageProbeControl(c *ui.Context, t *theme.Tokens, m *Model, sec UsageSection) {
	tx := locales.In(c.Locale())
	if sec.Asking {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Shrink(0).Children(func() {
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, false)
			text(c, tx.UsagePageAsking(AgentInfoOf(sec.Agent).Name), t.Type.Small, t.Color.TextMuted)
		})
		return
	}
	if sec.Reason == UsageOffline {
		return
	}
	if widget.Button(c, widget.Ghost, tx.UsagePageRefresh(), widget.Compact()).Shrink(0).Clicked() {
		m.do(Action{Kind: DoUsageProbe, Agent: sec.Agent})
	}
}

// usageNone says why an agent's section has no account (§11.7): where its
// numbers come from and what makes them come.
func usageNone(c *ui.Context, t *theme.Tokens, m *Model, sec UsageSection) {
	tx := locales.In(c.Locale())
	name := AgentInfoOf(sec.Agent).Name
	var note string
	switch sec.Source {
	case UsageFromStatusline:
		note = tx.UsagePageNoStatusline(name)
	case UsageFromRecords:
		note = tx.UsagePageNoRecords(name)
	default:
		if sec.Asking {
			return
		}
		note = usageReasonText(tx, sec.Reason, name)
	}
	ui.Row(c).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
		para(c, note, t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
		if sec.Source == UsageFromStatusline &&
			widget.Button(c, widget.Ghost, tx.UsagePageEnableStatusline(), widget.Compact()).Shrink(0).Clicked() {
			// The status line item is among the agent's setup (§11.4).
			m.openAgent(sec.Agent)
			m.Settings.Reveal = revealStatusline
		}
	})
}

func usageSourceText(tx locales.Messages, sec UsageSection, name string) string {
	switch {
	case sec.Source == UsageFromStatusline:
		return tx.UsagePageFromStatusline()
	case sec.Source == UsageFromRecords:
		return tx.UsagePageFromRecords()
	case sec.Statusline:
		return tx.UsagePageFromProbeStatusline(name)
	}
	return tx.UsagePageFromProbe(name)
}

// usageReasonText says why asking the agent told nothing.
func usageReasonText(tx locales.Messages, reason, name string) string {
	switch reason {
	case "missing":
		return tx.UsagePageProbeMissing(name)
	case "apikey":
		return tx.UsagePageProbeAPIKey(name)
	case "unsupported":
		return tx.UsagePageProbeOld(name)
	case UsageOffline, "":
		return tx.UsagePageProbeOffline()
	}
	return tx.UsagePageProbeFailed(name)
}

// usageCellsMin is how wide a row's cells need to be beside its head: below
// it, they go under the head.
func usageCellsMin(cols usageColumns) float32 {
	w := float32(len(cols.Windows))*usageCellMin + float32(max(len(cols.Windows)-1, 0))*usageCellGap
	if cols.Credits {
		w += usageCreditsWidth + usageCellGap
	}
	return w
}

// usageAccount is an account's rows (§11.7): one, or one for each of its
// groups of models, its folders and how old its numbers are in the first.
// Every row's cells are as wide, beside the head or under it, so that the
// rows line up.
func usageAccount(c *ui.Context, t *theme.Tokens, u AgentUsage, cols usageColumns, now time.Time) {
	groups := usageGroupsOf(u)
	ui.Column(c).Padding(theme.Space(1), 0).Children(func() {
		for i, g := range groups {
			ui.Row(c.Key(i)).Padding(theme.Space(2.5), theme.Space(4)).GapX(usageCellGap).GapY(theme.Space(2)).
				Wrap().AlignItems(ui.Start).Children(func() {
				usageHead(c, t, u, g, i == 0, now)
				ui.Row(c).Grow(1).Basis(0).MinWidth(usageCellsMin(cols)).Gap(usageCellGap).AlignItems(ui.Start).Children(func() {
					for _, w := range cols.Windows {
						if j := slices.IndexFunc(g.Limits, func(l UsageLimit) bool { return l.Window == w }); j >= 0 {
							usageCell(c.Key(w), t, g.Limits[j], now)
						} else {
							ui.Box(c.Key(w)).Grow(1).Basis(0).MinWidth(0)
						}
					}
					if cols.Credits {
						var cr *UsageCredits
						if i == 0 {
							cr = u.Credits
						}
						usageCreditsCell(c.Key("credits"), t, cr)
					}
				})
			})
		}
	})
}

// usageHead is a row's head: the account's folders over how old its numbers
// are; a group's name, over both in the first group's row.
func usageHead(c *ui.Context, t *theme.Tokens, u AgentUsage, g UsageGroup, first bool, now time.Time) {
	tx := locales.In(c.Locale())
	seen := ""
	if !u.At.IsZero() {
		seen = usageSeen(tx, c.Locale(), u.At, now)
	}
	folders := func(size theme.TextStyle, col ui.Color) {
		for i, h := range u.Homes {
			if i > 0 {
				text(c, "·", size, t.Color.TextMuted)
			}
			mono(c, t, textsafe.MiddlePath(h, 60), size, col).Shrink(1).MinWidth(0)
		}
	}
	ui.Column(c).Width(usageHeadWidth).Shrink(0).Gap(theme.Space(.5)).Children(func() {
		if g.Name != "" {
			ui.Row(c).MinHeight(usageLine).AlignItems(ui.Center).Children(func() {
				text(c, textsafe.Line(g.Name, 64), t.Type.Label, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			})
			if first {
				ui.Row(c).GapX(theme.Space(1.5)).AlignItems(ui.Baseline).Wrap().Children(func() {
					folders(t.Type.Caption, t.Color.TextMuted)
					if seen != "" {
						text(c, "·", t.Type.Caption, t.Color.TextMuted)
						text(c, seen, t.Type.Caption, t.Color.TextMuted)
					}
				})
			}
			return
		}
		ui.Row(c).MinHeight(usageLine).GapX(theme.Space(1.5)).AlignItems(ui.Center).Wrap().Children(func() {
			folders(t.Type.Label, t.Color.TextSecondary)
		})
		if seen != "" {
			text(c, seen, t.Type.Caption, t.Color.TextMuted)
		}
	})
}

// usageCell is a window's cell: its short label, a wide bar and how much is
// used, over a line saying when it resets and how the use keeps pace; the
// rest of the status bar's tooltip in its own.
func usageCell(c *ui.Context, t *theme.Tokens, l UsageLimit, now time.Time) {
	tx := locales.In(c.Locale())
	s := usageOf(l, now)
	unused := !s.reset && l.Used <= 0
	col := t.Color.Text
	switch {
	case s.reset || unused:
		col = t.Color.TextMuted
	case s.near:
		col = t.Usage.Near
	}
	cell := ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(theme.Space(1))
	if !unused {
		cell.Tooltip(strings.Join(usageTipLines(tx, c.Locale(), l, now), "\n"))
	}
	cell.Children(func() {
		ui.Row(c).MinHeight(usageLine).Gap(theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			mono(c, t, usageLabel(tx, l.Window), t.Type.Caption, t.Color.TextMuted).Shrink(0)
			usageWideBar(c, t, s, unused)
			mono(c, t, strconv.Itoa(s.percent)+"%", t.Type.BodyStrong, col).Width(theme.Space(10)).Shrink(0).TextAlign(ui.End)
		})
		para(c, usageNote(tx, c.Locale(), l, s, now), t.Type.Small, t.Color.TextMuted)
	})
}

// usageCreditsCell is an account's credits, the balance or unlimited over
// what it is; empty for an account with none.
func usageCreditsCell(c *ui.Context, t *theme.Tokens, cr *UsageCredits) {
	tx := locales.In(c.Locale())
	ui.Column(c).Width(usageCreditsWidth).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.End).Children(func() {
		if cr == nil {
			return
		}
		value, col := tx.UsageCreditsUnlimited(), t.Color.Text
		if !cr.Unlimited {
			value = usageAmount(cr.Balance)
			if cr.Balance <= 0 {
				col = t.Color.TextMuted
			}
		}
		ui.Row(c).MinHeight(usageLine).AlignItems(ui.Center).Children(func() {
			mono(c, t, value, t.Type.BodyStrong, col).SingleLine()
		})
		para(c, tx.UsageCredits(), t.Type.Small, t.Color.TextMuted).TextAlign(ui.End)
	})
}

// usageSeen is how long ago an account's numbers came: just now within the
// minute, then as the status bar's tooltip says it.
func usageSeen(tx locales.Messages, locale string, at, now time.Time) string {
	if now.Sub(at) < time.Minute {
		return tx.AgoNow()
	}
	return usageAgo(tx, locale, at, now)
}

// usageWideBar is the page's bar of a window (§11.7): the status bar's, wider
// and taller, and without a tick while nothing is used.
func usageWideBar(c *ui.Context, t *theme.Tokens, s usageShown, unused bool) {
	u := t.Usage
	ui.Box(c).Height(u.PageTickHeight).Grow(1).Shrink(1).MinWidth(0).Draw(func(p *ui.Painter, b ui.Rect) {
		bar := ui.Rect{X: b.X, Y: b.Y + (b.H-u.PageHeight)/2, W: b.W, H: u.PageHeight}
		p.Fill(bar, u.Track, u.Radius)
		if s.reset || unused {
			return
		}
		fill := u.Fill
		if s.near {
			fill = u.Near
		}
		if w := float32(s.used) * b.W; w >= .5 {
			p.Fill(ui.Rect{X: bar.X, Y: bar.Y, W: w, H: bar.H}, fill, min(u.Radius, w/2))
		}
		x := min(max(b.X+float32(s.elapsed)*b.W-u.PageTickWidth/2, b.X), b.X+b.W-u.PageTickWidth)
		p.Fill(ui.Rect{X: x, Y: b.Y, W: u.PageTickWidth, H: b.H}, u.Tick, u.PageTickWidth/2)
	})
}

// usageNote is a window's short note (§11.7): when it resets and how far
// ahead of an even pace or behind it the use is, when it runs out at its rate
// where it is ahead; used up, reset or untouched.
func usageNote(tx locales.Messages, locale string, l UsageLimit, s usageShown, now time.Time) string {
	switch {
	case s.reset:
		return tx.UsageNoteReset()
	case l.Used <= 0:
		return tx.UsagePageUnused()
	}
	when := usageWhen(locale, l.ResetsAt, now)
	if l.Used >= 100 {
		return tx.UsageNoteSpent(when)
	}
	switch diff := int(math.Round(l.Used - s.elapsed*100)); {
	case diff >= 1:
		if out, ok := usageOut(l, s, now); ok {
			return tx.UsageNoteAheadOut(when, diff, usageWhen(locale, out, now))
		}
		return tx.UsageNoteAhead(when, diff)
	case diff <= -1:
		return tx.UsageNoteBehind(when, -diff)
	}
	return tx.UsageNoteResets(when)
}

// usageStatusEditor names the status bar's editor among those sharing the
// chips (dragchips.go).
const usageStatusEditor = "status-usage"

// The items of a status bar chip's menu (§11.7), in this order.
const (
	usageMenuAdd = iota
	usageMenuRemove
	_ // the separator
	usageMenuLeft
	usageMenuRight
)

// usageStatusSettings is which windows the status bar shows (§11.7,
// ADR-0114): a strip of the chosen over a tray of the rest, then a drawing of
// the status bar. This computer's setting, the one on a server's page.
// Dragging, clicking and a chip's menu all change Settings.StatusUsage, only
// as the user lets go or chooses.
func usageStatusSettings(c *ui.Context, t *theme.Tokens, m *Model, now time.Time) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	// The choice as the frame began: a drop or a click changes it while it
	// is built.
	items := slices.Clone(s.UsageItems())
	pool := usagePool(items)
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
		ui.Column(c).Gap(theme.Space(1)).Children(func() {
			sectionTitle(c, t, tx.UsageStatusTitle(), "", func() {
				if widget.Button(c, widget.Ghost, tx.SettingsReset(), widget.Compact(),
					widget.Disabled(slices.Equal(s.UsageItems(), StatusUsageItems))).Shrink(0).Clicked() {
					s.StatusUsage = nil
				}
			})
			para(c, tx.UsageStatusNote(), t.Type.Small, t.Color.TextMuted)
		})
		ui.Column(c).Gap(theme.Space(2.5)).Children(func() {
			chipZone(c.Key("strip"), t, usageStatusEditor, items, tx.SettingsBarDropHere(),
				func(c *ui.Context, id string, i int) ui.Element { return usageChip(c, t, m, items, id, i) },
				func(id string, i int) { s.StatusUsage = usagePlace(s.UsageItems(), id, i) })
			chipTray(c.Key("tray"), t, usageStatusEditor, func(id string) bool { return slices.Contains(items, id) },
				func(id string) { s.StatusUsage = usageRemove(s.UsageItems(), id) },
				len(pool), tx.UsageStatusPoolEmpty(), func() {
					for _, id := range pool {
						usageChip(c.Key("chip-"+id), t, m, items, id, -1)
					}
				})
		})
		usageStatusPreview(c.Key("preview"), t, m, items, now)
	})
}

// usageChip is a window: its agent's mark and short label, dragged to move
// it, clicked to move it between the strip and the tray, with a menu for the
// keyboard. i is its place in items, -1 in the tray. One with no numbers now
// is grey: chosen, it takes no room in the status bar.
func usageChip(c *ui.Context, t *theme.Tokens, m *Model, items []string, id string, i int) ui.Element {
	tx := locales.In(c.Locale())
	s := &m.Settings
	it, _ := usageItemOf(id)
	info := AgentInfoOf(it.Agent)
	label := tx.UsageItemName(info.Name, usageName(tx, it.Window))
	shows := len(usageRuns(m.Usage, []string{id})) > 0
	tip := label
	if !shows {
		tip = tx.UsageItemNone(label)
	}
	b := dragChip(c, t, usageStatusEditor, chipItem{ID: id, Name: usageLabel(tx, it.Window), Icon: info.Icon,
		Label: label, Tip: tip, Dim: !shows})
	if b.Clicked() {
		if i < 0 {
			s.StatusUsage = usagePlace(s.UsageItems(), id, len(s.UsageItems()))
		} else {
			s.StatusUsage = usageRemove(s.UsageItems(), id)
		}
	}
	switch widget.ContextMenu(c, b, []widget.MenuItem{
		{Icon: icons.Plus, Label: tx.UsageStatusAdd(), Disabled: i >= 0},
		{Icon: icons.X, Label: tx.UsageStatusRemove(), Disabled: i < 0},
		{Separator: true},
		{Icon: icons.ChevronLeft, Label: tx.SettingsQuickLeft(), Disabled: i <= 0},
		{Icon: icons.ChevronRight, Label: tx.SettingsQuickRight(), Disabled: i < 0 || i >= len(items)-1},
	}) {
	case usageMenuAdd:
		s.StatusUsage = usagePlace(s.UsageItems(), id, len(s.UsageItems()))
	case usageMenuRemove:
		s.StatusUsage = usageRemove(s.UsageItems(), id)
	case usageMenuLeft:
		s.StatusUsage = usagePlace(s.UsageItems(), id, i-1)
	case usageMenuRight:
		s.StatusUsage = usagePlace(s.UsageItems(), id, i+1)
	}
	return b
}

// usageStatusPreview draws the status bar's right end with items over the
// server's numbers, sample ones while none of items has any. It only shows;
// nothing in it takes the pointer.
func usageStatusPreview(c *ui.Context, t *theme.Tokens, m *Model, items []string, now time.Time) {
	tx := locales.In(c.Locale())
	runs := usageRuns(m.Usage, items)
	title := tx.SettingsQuickPreview()
	if len(items) > 0 && len(runs) == 0 {
		runs = usageRuns(usageSampleOf(now), items)
		title = tx.UsageStatusSample()
	}
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		text(c, title, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
		ui.Row(c).Height(t.Layout.StatusBar).Padding(0, theme.Space(3.5)).AlignItems(ui.Center).Justify(ui.End).
			Radius(t.Radius.Lg).Background(t.Color.Base).Border(1, t.Color.Hairline).IgnoreInput(true).Children(func() {
			if len(items) == 0 {
				text(c, tx.UsageStatusNone(), t.Type.Caption, t.Color.TextMuted)
				return
			}
			usageSegments(c, t, m, runs, now)
		})
	})
}

// usageSampleOf is the numbers the preview shows while the server has none
// for what is chosen: an account of every agent with usage, both windows
// part used.
func usageSampleOf(now time.Time) []AgentUsage {
	five, week := 5*time.Hour, 7*24*time.Hour
	used := [][2]float64{{29, 23}, {41, 22}, {12, 8}}
	var out []AgentUsage
	for _, a := range proto.Agents {
		if !a.Usage {
			continue
		}
		u := used[len(out)%len(used)]
		out = append(out, AgentUsage{Agent: a.Kind, At: now, Limits: []UsageLimit{
			{Window: five, Used: u[0], ResetsAt: now.Add(3 * time.Hour)},
			{Window: week, Used: u[1], ResetsAt: now.Add(5 * 24 * time.Hour)},
		}})
	}
	return out
}
