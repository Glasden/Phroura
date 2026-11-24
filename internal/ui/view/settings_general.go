package view

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// groupTitle is the title of one of this computer's groups: the navigation's
// heading says where it applies (ADR-0105).
func groupTitle(c *ui.Context, t *theme.Tokens, title string) {
	pageTitle(c, t, title, "", nil)
}

// serverTitle is the title of one of the current server's pages, its name
// after it in small print: the one place a server's page says whose it is
// (ADR-0105). right goes at the row's end.
func serverTitle(c *ui.Context, t *theme.Tokens, m *Model, title string, right func()) {
	pageTitle(c, t, title, currentServerName(locales.In(c.Locale()), m), right)
}

// pageTitle is a page's title, server after it in small print, and right at
// the row's end.
func pageTitle(c *ui.Context, t *theme.Tokens, title, server string, right func()) {
	ui.Row(c).MaxWidth(880).MinHeight(t.Height.Field).Gap(theme.Space(4)).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(3)).AlignItems(ui.Baseline).Children(func() {
			text(c, title, t.Type.Display, t.Color.Text).Shrink(0)
			if server != "" {
				text(c, server, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			}
		})
		if right != nil {
			right()
		}
	})
}

// currentServerName names the server the server's pages show (ADR-0086,
// ADR-0105): the one whose layer the settings edit, the one connected, or
// the first to be connected while there has been none.
func currentServerName(tx locales.Messages, m *Model) string {
	switch {
	case m.Settings.Server != "":
		return textsafe.Line(m.Settings.Server, 64)
	case m.Host.Alias != "":
		return textsafe.Line(m.Host.Alias, 64)
	}
	return tx.SettingsFirstServer()
}

// sectionTitle is a heading in a group, with where it applies after it in
// small print: "This computer · every server".
func sectionTitle(c *ui.Context, t *theme.Tokens, title, scope string, right func()) {
	ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Wrap().Children(func() {
		text(c, title, t.Type.Heading, t.Color.Text)
		if scope != "" {
			text(c, scope, t.Type.Caption, t.Color.TextMuted)
		}
		if right != nil {
			grow(c)
			right()
		}
	})
}

// settingsList is a list of settings in a block (the Terminal group's
// look): fn builds its rows with settingsItem, which a hairline parts.
func settingsList(c *ui.Context, t *theme.Tokens, fn func()) ui.Element {
	return ui.Column(c).Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip().Children(fn)
}

// settingsItem is a row of a settingsList: its name and what it does on
// the left, its control on the right. first leaves out the hairline above
// it.
func settingsItem(c *ui.Context, t *theme.Tokens, first bool, name, note string, control func()) {
	if !first {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	}
	ui.Row(c).Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(6)).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
			text(c, name, t.Type.BodyStrong, t.Color.Text)
			if note != "" {
				para(c, note, t.Type.Small, t.Color.TextMuted)
			}
		})
		if control != nil {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(control)
		}
	})
}

// generalSettings is the General group (§11.2): what the window does as it
// opens and closes, the panes (§2.3), and reconnecting (ADR-0005).
func generalSettings(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	groupTitle(c, t, tx.SettingsGeneral())
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsWindowTitle(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsConnectLast(), tx.SettingsConnectLastNote(), func() {
					widget.Switch(c, &s.ConnectLast, "").Label(tx.SettingsConnectLast())
				})
				settingsItem(c, t, false, tx.SettingsCloseAction(), tx.SettingsCloseActionNote(), func() {
					widget.Segmented(c, &s.CloseAction, []string{
						CloseAsk: tx.SettingsCloseAsk(), CloseQuit: tx.CloseWindowQuit(), CloseToTray: tx.CloseWindowTray(),
					}).Label(tx.SettingsCloseAction())
				})
			})
		})
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsLayoutTitle(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsAutoCollapseRight(), tx.SettingsAutoCollapseRightNote(autoCollapseCols), func() {
					widget.Switch(c, &s.AutoCollapseRight, "").Label(tx.SettingsAutoCollapseRight())
				})
			})
		})
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsReconnectTitle(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsAutoReconnect(), tx.SettingsAutoReconnectNote(), func() {
					widget.Switch(c, &s.AutoReconnect, "").Label(tx.SettingsAutoReconnect())
				})
				off := !s.AutoReconnect
				settingsItem(c, t, false, tx.SettingsMaxRetry(), tx.SettingsMaxRetryNote(), func() {
					widget.Select(c, &s.MaxRetry, retryChoices(tx, s.MaxRetry), widget.Disabled(off)).Width(120).
						Label(tx.SettingsMaxRetry())
				})
				settingsItem(c, t, false, tx.SettingsGiveUp(), "", func() {
					widget.Segmented(c, &s.GiveUp, []string{
						tx.SettingsGiveUpMinutes(5), tx.SettingsGiveUpMinutes(30), tx.SettingsGiveUpHours(2), tx.SettingsGiveUpNever(),
					}, widget.Disabled(off)).Label(tx.SettingsGiveUp())
				})
				ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
				retryTimeline(c, t, s)
			})
		})
	})
}

// retryChoices are the longest waits offered, in seconds, and the one set
// when it is none of them (settings.json takes any from 5 to 300).
func retryChoices(tx locales.Messages, current int) []widget.Option[int] {
	values := []int{5, 10, 15, 30, 60, 120, 300}
	if current >= MinMaxRetry && current <= MaxMaxRetry && !slices.Contains(values, current) {
		values = append(values, current)
		slices.Sort(values)
	}
	out := make([]widget.Option[int], len(values))
	for i, v := range values {
		out[i] = widget.Option[int]{Value: v, Label: tx.SettingsSeconds(v)}
	}
	return out
}

// retryDelays are the waits before each retry (ADR-0005): from 1 second,
// doubling up to max, until it has been max twice.
func retryDelays(max int) []int {
	var out []int
	d := 1
	for len(out) < 12 {
		d = min(d, max)
		out = append(out, d)
		if d == max && len(out) >= 2 && out[len(out)-2] == max {
			break
		}
		d *= 2
	}
	return out
}

// retryTimeline draws when the retries come, as the settings make them: a
// dot for each, the wait before it under it, then when it gives up. Off,
// it says only that a lost connection stays lost.
func retryTimeline(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	ui.Column(c).Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(2.5)).Background(t.Card.Params).Children(func() {
		if !s.AutoReconnect {
			ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				icon(c, icons.Unplug, t.Icon.Small, t.Color.TextMuted)
				para(c, tx.SettingsRetryOff(), t.Type.Small, t.Color.TextMuted)
			})
			return
		}
		ui.Row(c).AlignItems(ui.Start).Children(func() {
			for i, d := range retryDelays(max(MinMaxRetry, min(s.MaxRetry, MaxMaxRetry))) {
				if i > 0 {
					ui.Box(c).Width(theme.Space(3)).Height(1).Shrink(1).Margin(theme.Space(1.25), 0, 0, 0).Background(t.Color.Border)
				}
				ui.Column(c).Shrink(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
					dot(c, 7, t.Color.TextSecondary)
					mono(c, t, delayLabel(d), t.Type.Caption, t.Color.TextMuted)
				})
			}
			ui.Box(c).Width(theme.Space(3)).Height(1).Shrink(1).Margin(theme.Space(1.25), 0, 0, 0).Background(t.Color.Border)
			ui.Column(c).Shrink(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
				text(c, "…", t.Type.Caption, t.Color.TextMuted).LineHeight(.6)
			})
		})
		g := GiveUps[max(0, min(s.GiveUp, len(GiveUps)-1))]
		note := tx.SettingsRetryForever()
		if g > 0 {
			note = tx.SettingsRetryGiveUp(giveUpLabel(tx, g))
		}
		para(c, note, t.Type.Small, t.Color.TextSecondary)
	})
}

// delayLabel writes a wait as the timeline shows it, "8s", "1m", "2m30s":
// short, the same in every language.
func delayLabel(sec int) string {
	switch {
	case sec < 60:
		return strconv.Itoa(sec) + "s"
	case sec%60 == 0:
		return strconv.Itoa(sec/60) + "m"
	}
	return strconv.Itoa(sec/60) + "m" + strconv.Itoa(sec%60) + "s"
}

func giveUpLabel(tx locales.Messages, d time.Duration) string {
	if d >= time.Hour {
		return tx.SettingsGiveUpHours(int(d / time.Hour))
	}
	return tx.SettingsGiveUpMinutes(int(d / time.Minute))
}

// notificationSettings is the Notifications group (§9.6): which system
// notifications Phroura sends, beside one as Windows shows it, and a
// button sending it.
func notificationSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	groupTitle(c, t, tx.SettingsNotifications())
	ui.Row(c).MaxWidth(1080).Gap(theme.Space(8)).AlignItems(ui.Start).Wrap().Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(360).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsSystemNotifications(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsNotifyWaiting(), tx.SettingsNotifyWaitingNote(), func() {
					widget.Switch(c, &s.NotifyWaiting, "").Label(tx.SettingsNotifyWaiting())
				})
				settingsItem(c, t, false, tx.SettingsNotifyTurnEnd(), tx.SettingsNotifyTurnEndNote(), func() {
					widget.Switch(c, &s.NotifyTurnEnd, "").Label(tx.SettingsNotifyTurnEnd())
				})
				settingsItem(c, t, false, tx.SettingsNotifySubagents(), tx.SettingsNotifySubagentsNote(), func() {
					widget.Switch(c, &s.NotifySubagents, "").Label(tx.SettingsNotifySubagents())
				})
				settingsItem(c, t, false, tx.SettingsNotifyRequests(), tx.SettingsNotifyRequestsNote(), func() {
					widget.Switch(c, &s.NotifyRequests, "").Label(tx.SettingsNotifyRequests())
				})
				settingsItem(c, t, false, tx.SettingsNotifyMerge(), tx.SettingsNotifyMergeNote(), func() {
					widget.Switch(c, &s.NotifyMerge, "").Label(tx.SettingsNotifyMerge())
				})
			})
			para(c, tx.SettingsNotifyVisible(), t.Type.Small, t.Color.TextMuted)
		})
		ui.Column(c).Width(340).Shrink(0).Gap(theme.Space(3)).Children(func() {
			text(c, tx.SettingsNotifyPreview(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
			notificationSample(c, t, s)
			ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
				if widget.Button(c, widget.Secondary, tx.SettingsNotifyTest(), widget.Icon(icons.Bell)).Shrink(0).Clicked() {
					m.do(Action{Kind: DoTestNotification})
				}
			})
			para(c, tx.SettingsNotifyClick(), t.Type.Small, t.Color.TextMuted)
		})
	})
}

// notificationSample draws a system notification as Windows shows one of
// a session waiting: the app's name, the session's and what it waits for.
// Merged, it says how many more came.
func notificationSample(c *ui.Context, t *theme.Tokens, s *Settings) {
	// A session's name, which no language translates.
	const sampleSession = "ph-atlas-1"
	tx := locales.In(c.Locale())
	ui.Column(c).Radius(t.Radius.Lg).Background(t.Color.Overlay).Border(1, t.Color.Border).
		Padding(theme.Space(3.5), theme.Space(4)).Gap(theme.Space(2)).Children(func() {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(16, 16).Shrink(0).Radius(4).Background(t.Color.Inverse).Center().TextColor(t.Color.OnInverse).Children(func() {
				icons.Icon(c, icons.SquareTerminal, 11)
			})
			text(c, "Phroura", t.Type.Caption, t.Color.TextSecondary)
			grow(c)
			text(c, tx.SettingsNotifyNow(), t.Type.Caption, t.Color.TextMuted)
		})
		ui.Column(c).Gap(theme.Space(.5)).Children(func() {
			text(c, sampleSession, t.Type.BodyStrong, t.Color.Text)
			para(c, tx.SettingsNotifySampleBody(), t.Type.Small, t.Color.TextSecondary)
			if s.NotifyMerge {
				text(c, tx.NotifyMore(2), t.Type.Caption, t.Color.TextMuted)
			}
		})
	})
}

// filesSettings is the "Files and preview" group (ADR-0105): what the right
// island opens and how it lists files and changes, then how long an agent's
// tunnel outlives its remote port and which ports the tunnel panel leaves out
// (§9.11.6). Nothing forwards a port by itself any more (ADR-0094).
func filesSettings(c *ui.Context, t *theme.Tokens, s *Settings) {
	tx := locales.In(c.Locale())
	groupTitle(c, t, tx.SettingsFiles())
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsPreviewTitle(), "", nil)
			settingsList(c, t, func() {
				// Where the user's files and Git tabs open (ADR-0108 §2).
				settingsItem(c, t, true, tx.SettingsOpenIn(), tx.SettingsOpenInNote(), func() {
					widget.Select(c, &s.OpenIn, []widget.Option[string]{
						{Value: OpenInAsk, Label: tx.OpenInAsk()},
						{Value: OpenInRight, Label: tx.OpenInRightShort()},
						{Value: OpenInCenter, Label: tx.OpenInCenterShort()},
					}).Width(160).Label(tx.SettingsOpenIn())
				})
				settingsItem(c, t, false, tx.SettingsAutoBrowse(), tx.SettingsAutoBrowseNote(), func() {
					widget.Switch(c, &s.AutoBrowse, "").Label(tx.SettingsAutoBrowse())
				})
				settingsItem(c, t, false, tx.SettingsAutoChanges(), tx.SettingsAutoChangesNote(), func() {
					widget.Switch(c, &s.AutoChanges, "").Label(tx.SettingsAutoChanges())
				})
				settingsItem(c, t, false, tx.PreviewWrap(), tx.SettingsPreviewWrapNote(), func() {
					widget.Switch(c, &s.PreviewWrap, "").Label(tx.PreviewWrap())
				})
				settingsItem(c, t, false, tx.SettingsAutoZoomImage(), tx.SettingsAutoZoomImageNote(), func() {
					widget.Switch(c, &s.AutoZoomImage, "").Label(tx.SettingsAutoZoomImage())
				})
				settingsItem(c, t, false, tx.SettingsBrowseTree(), tx.SettingsBrowseTreeNote(), func() {
					widget.Switch(c, &s.BrowseTree, "").Label(tx.SettingsBrowseTree())
				})
				settingsItem(c, t, false, tx.SettingsDiffTree(), tx.SettingsDiffTreeNote(), func() {
					widget.Switch(c, &s.DiffTree, "").Label(tx.SettingsDiffTree())
				})
			})
		})
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsTunnels(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsAgentTunnelClose(), tx.SettingsAgentTunnelCloseNote(), func() {
					widget.Select(c, &s.AgentTunnelCloseAfter, agentTunnelChoices(tx, s.AgentTunnelCloseAfter)).Width(160).
						Label(tx.SettingsAgentTunnelClose())
				})
			})
			para(c, tx.SettingsTunnelHiddenPorts(portList(DefaultIgnoredPorts)), t.Type.Small, t.Color.TextMuted)
		})
	})
}

// agentTunnelChoices are how long after its remote port goes an agent's
// tunnel closes (protocol §5.5), never last, and the one set when it is
// none of them (settings.json takes any number of seconds).
func agentTunnelChoices(tx locales.Messages, current time.Duration) []widget.Option[time.Duration] {
	values := slices.Clone(AgentTunnelCloseOptions)
	if current > 0 && !slices.Contains(values, current) {
		values = append(values, current)
	}
	slices.SortFunc(values, func(a, b time.Duration) int {
		switch {
		case a == b:
			return 0
		case a == 0:
			return 1
		case b == 0:
			return -1
		case a < b:
			return -1
		}
		return 1
	})
	out := make([]widget.Option[time.Duration], len(values))
	for i, d := range values {
		label := tx.SettingsNeverClose()
		switch {
		case d == 0:
		case d%time.Hour == 0:
			label = tx.SettingsAfterHours(int(d / time.Hour))
		case d%time.Minute == 0:
			label = tx.SettingsAfterMinutes(int(d / time.Minute))
		default:
			label = tx.SettingsAfterSeconds(int(d / time.Second))
		}
		out[i] = widget.Option[time.Duration]{Value: d, Label: label}
	}
	return out
}

// portList writes ports as "22, 25, 53".
func portList(ports []int) string {
	out := make([]string, len(ports))
	for i, p := range ports {
		out[i] = strconv.Itoa(p)
	}
	return strings.Join(out, ", ")
}
