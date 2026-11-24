package view

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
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

// usageSettings is the usage group (§11.7): the status bar's switch, then a
// section for each agent, every account a card.
func usageSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	now := c.Now()
	// Resets, how long ago and the ticks move with time alone.
	c.After(time.Minute)
	server := tx.UsagePageNoServer()
	if m.Host.Alias != "" {
		server = textsafe.Line(m.Host.Alias, 64)
	}
	pageTitle(c, t, tx.SettingsUsage(), server, nil)
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		settingsList(c, t, func() {
			settingsItem(c, t, true, tx.SettingsStatusUsage(), tx.SettingsStatusUsageNote(), func() {
				widget.Switch(c, &s.StatusUsage, "").Label(tx.SettingsStatusUsage())
			})
		})
		for _, sec := range m.UsagePage.Sections {
			usageSection(c.Key("usage/"+sec.Agent), t, m, sec, now)
		}
	})
}

// usageSection is an agent's section: its mark, name and where the numbers
// come from, then a card for each account, or a line saying why there is none.
func usageSection(c *ui.Context, t *theme.Tokens, m *Model, sec UsageSection, now time.Time) {
	tx := locales.In(c.Locale())
	name := AgentInfoOf(sec.Agent).Name
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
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
		for i, u := range sec.Accounts {
			usageCard(c.Key(i), t, u, now)
		}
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

// usageCard is an account (§11.7): its folders and how old its numbers are,
// a row for each window, group by group, and its credits.
func usageCard(c *ui.Context, t *theme.Tokens, u AgentUsage, now time.Time) {
	tx := locales.In(c.Locale())
	locale := c.Locale()
	ui.Column(c).Padding(theme.Space(4)).Gap(theme.Space(3.5)).Radius(t.Radius.Lg).Background(t.Color.Stage).
		Border(1, t.Color.Hairline).Children(func() {
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
			ui.Row(c).GapX(theme.Space(2)).GapY(theme.Space(1)).AlignItems(ui.Center).Wrap().Grow(1).Shrink(1).MinWidth(0).Children(func() {
				for i, h := range u.Homes {
					if i > 0 {
						text(c, "·", t.Type.Label, t.Color.TextMuted)
					}
					mono(c, t, textsafe.MiddlePath(h, 60), t.Type.Label, t.Color.TextSecondary).Shrink(1).MinWidth(0)
				}
			})
			if !u.At.IsZero() {
				text(c, usageSeen(tx, locale, u.At, now), t.Type.Caption, t.Color.TextMuted).Shrink(0)
			}
		})
		groups := u.Groups
		if len(groups) == 0 {
			groups = []UsageGroup{{Limits: u.Limits}}
		}
		for i, g := range groups {
			ui.Column(c.Key(i)).Gap(theme.Space(3)).Children(func() {
				if i > 0 {
					ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
				}
				if g.Name != "" {
					text(c, textsafe.Line(g.Name, 64), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
				}
				for j, l := range g.Limits {
					usageRow(c.Key(j), t, l, now)
				}
			})
		}
		if u.Credits != nil {
			ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
			usageCreditsRow(c, t, *u.Credits)
		}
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

// usageRow is a window: its length, a wide bar and how much is used, then a
// line of small print saying when it resets and how the use keeps pace.
func usageRow(c *ui.Context, t *theme.Tokens, l UsageLimit, now time.Time) {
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
	label := theme.Space(16)
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
			name := t.Color.TextSecondary
			if s.reset {
				name = t.Color.TextMuted
			}
			text(c, usageName(tx, l.Window), t.Type.Label, name).Width(label).Shrink(0)
			usageWideBar(c, t, s, unused)
			mono(c, t, strconv.Itoa(s.percent)+"%", t.Type.BodyStrong, col).Width(theme.Space(12)).Shrink(0).TextAlign(ui.End)
		})
		text(c, usageDetail(tx, c.Locale(), l, s, now), t.Type.Small, t.Color.TextMuted).Margin(0, 0, 0, label+theme.Space(3))
	})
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

// usageDetail is a window's small print: the status bar tooltip's two lines
// of it, without its name, as one.
func usageDetail(tx locales.Messages, locale string, l UsageLimit, s usageShown, now time.Time) string {
	switch {
	case s.reset:
		return tx.UsagePageReset()
	case l.Used <= 0:
		return tx.UsagePageUnused()
	}
	when, left := usageWhen(locale, l.ResetsAt, now), usageLeft(tx, l.ResetsAt.Sub(now))
	if l.Used >= 100 {
		return tx.UsagePageSpent(when, left)
	}
	parts := []string{tx.UsagePageResets(when, left)}
	elapsed := int(math.Round(s.elapsed * 100))
	switch diff := int(math.Round(l.Used - s.elapsed*100)); {
	case diff >= 1:
		if out, ok := usageOut(l, s, now); ok {
			parts = append(parts, tx.UsageTipAheadOut(elapsed, diff, usageWhen(locale, out, now)))
		} else {
			parts = append(parts, tx.UsageTipAhead(elapsed, diff))
		}
	case diff <= -1:
		parts = append(parts, tx.UsageTipBehind(elapsed, -diff))
	default:
		parts = append(parts, tx.UsageTipEven(elapsed))
	}
	return strings.Join(parts, " · ")
}

// usageCreditsRow is an account's credits: the balance, or unlimited.
func usageCreditsRow(c *ui.Context, t *theme.Tokens, cr UsageCredits) {
	tx := locales.In(c.Locale())
	value, col := tx.UsageCreditsUnlimited(), t.Color.Text
	if !cr.Unlimited {
		value = usageAmount(cr.Balance)
		if cr.Balance <= 0 {
			col = t.Color.TextMuted
		}
	}
	ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
		text(c, tx.UsageCredits(), t.Type.Label, t.Color.TextSecondary).Grow(1).Shrink(1).MinWidth(0)
		mono(c, t, value, t.Type.BodyStrong, col).Shrink(0)
	})
}
