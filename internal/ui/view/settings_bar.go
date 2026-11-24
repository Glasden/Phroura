package view

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// barItem is an item of the Chat's info bar as the settings show it (§11.8): its
// name and mark.
type barItem struct {
	ID   string
	Name string
	Icon icons.Name
}

func barItemOf(tx locales.Messages, id string) barItem {
	switch id {
	case ChatBarTurn:
		return barItem{id, tx.SettingsBarItemTurn(), icons.MessagesSquare}
	case ChatBarState:
		return barItem{id, tx.SettingsBarItemState(), icons.Activity}
	case ChatBarRing:
		return barItem{id, tx.SettingsContextRing(), icons.ChartPie}
	case ChatBarCost:
		return barItem{id, tx.SettingsBarItemCost(), icons.Receipt}
	case ChatBarCache:
		return barItem{id, tx.SettingsBarItemCache(), icons.Database}
	case ChatBarRequests:
		return barItem{id, tx.SettingsBarItemRequests(), icons.ArrowLeftRight}
	case ChatBarCompactions:
		return barItem{id, tx.SettingsBarItemCompactions(), icons.FoldVertical}
	case ChatBarTTFT:
		return barItem{id, tx.SettingsBarItemTTFT(), icons.Timer}
	case ChatBarSpeed:
		return barItem{id, tx.SettingsBarItemSpeed(), icons.Gauge}
	}
	return barItem{id, id, icons.Circle}
}

// The halves of the bar, as barPlace takes them.
const (
	barLeft = iota
	barRight
)

// barHalfOf is the half of b at half.
func barHalfOf(b ChatBar, half int) []string {
	if half == barRight {
		return b.Right
	}
	return b.Left
}

// barPlace puts item at place i of half (barLeft, barRight), taking it from
// wherever it was, so that it takes the place of the item that was there. The bar
// it makes is the settings' own, never the default.
func barPlace(b ChatBar, item string, half, i int) ChatBar {
	out := barRemove(b, item)
	at := barHalfOf(out, half)
	at = slices.Insert(at, max(0, min(i, len(at))), item)
	if half == barRight {
		out.Right = at
	} else {
		out.Left = at
	}
	return out
}

// barRemove takes item off the bar.
func barRemove(b ChatBar, item string) ChatBar {
	not := func(s string) bool { return s == item }
	return ChatBar{Left: slices.DeleteFunc(append([]string{}, b.Left...), not),
		Right: slices.DeleteFunc(append([]string{}, b.Right...), not)}
}

// barPool are the items not on b, in ChatBarItems' order.
func barPool(b ChatBar) []string {
	var out []string
	for _, it := range ChatBarItems {
		if !b.Has(it) {
			out = append(out, it)
		}
	}
	return out
}

// barDrag is an item dragged in the editor.
type barDrag struct{ Item string }

// The items of an item's menu (§11.8), in this order.
const (
	barMenuLeft = iota
	barMenuRight
	barMenuRemove
	_ // the separator
	barMenuEarlier
	barMenuLater
)

// barSettings is the "Info bar" group (§11.8, ADR-0104): which items the Chat's
// bar shows, a drawing of it, and what the context ring's full circle stands for.
// All of it this computer's.
func barSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		text(c, tx.SettingsBar(), t.Type.Display, t.Color.Text)
		text(c, tx.SettingsAutoSave(), t.Type.Small, t.Color.TextMuted)
	})
	ui.Column(c).MaxWidth(880).Gap(theme.Space(7)).Children(func() {
		ui.Column(c).Gap(theme.Space(4)).Children(func() {
			ui.Row(c).Gap(theme.Space(6)).AlignItems(ui.Start).Children(func() {
				para(c, tx.SettingsBarAbout(), t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
				if widget.Button(c, widget.Ghost, tx.SettingsReset(), widget.Compact(),
					widget.Disabled(s.Bar().Equal(DefaultChatBar()))).Shrink(0).Clicked() {
					s.ChatBar = ChatBar{}
				}
			})
			barEditor(c, t, m)
			barPreview(c.Key("bar-preview"), t, m)
		})
		chatRingSettings(c, t, m)
	})
}

// barEditor is the bar's two halves, each taking a dragged item, over a tray of the
// rest. Dragging, clicking and an item's menu all change Settings.ChatBar, only as
// the user lets go or chooses.
func barEditor(c *ui.Context, t *theme.Tokens, m *Model) {
	s := &m.Settings
	// The bar as the frame began: a drop or a click changes it while it is built.
	bar := s.Bar()
	bar = ChatBar{Left: slices.Clone(bar.Left), Right: slices.Clone(bar.Right)}
	ui.Column(c).Gap(theme.Space(2.5)).Children(func() {
		ui.Row(c.Key("bar-strip")).Padding(theme.Space(2.5)).Gap(theme.Space(4)).Radius(t.Radius.Xl).
			Border(1, t.Color.Border).AlignItems(ui.Stretch).Children(func() {
			barHalf(c.Key("bar-left"), t, s, bar, barLeft)
			barHalf(c.Key("bar-right"), t, s, bar, barRight)
		})
		barTray(c.Key("bar-tray"), t, s, bar)
	})
}

// barHalf is a half of the strip: its name over the items in it, the right's to
// the right. An empty half says so.
func barHalf(c *ui.Context, t *theme.Tokens, s *Settings, bar ChatBar, half int) {
	tx := locales.In(c.Locale())
	items := barHalfOf(bar, half)
	name, align := tx.SettingsBarLeft(), ui.Start
	if half == barRight {
		name, align = tx.SettingsBarRight(), ui.End
	}
	ui.Column(c).Grow(1).Shrink(1).Basis(0).MinWidth(0).Gap(theme.Space(1.5)).Children(func() {
		text(c, name, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).AlignSelf(align)
		pad := theme.Space(1)
		zone := ui.Row(c.Key("zone")).Grow(1).MinHeight(t.Height.Field+2*pad).Padding(pad).Gap(theme.Space(2)).Wrap().
			AlignItems(ui.Center).Radius(t.Radius.Lg).Border(1, t.Color.Hairline)
		if half == barRight {
			zone.Justify(ui.End)
		}
		if _, over := ui.DragOver[barDrag](zone); over {
			zone.Border(1, t.Color.Text.Alpha(.4))
		}
		if d, ok := ui.Drop[barDrag](zone); ok {
			s.ChatBar = barPlace(s.Bar(), d.Item, half, len(barHalfOf(s.Bar(), half)))
		}
		zone.Children(func() {
			if len(items) == 0 {
				text(c, tx.SettingsBarDropHere(), t.Type.Small, t.Color.TextMuted).Padding(0, theme.Space(1.5))
				return
			}
			for i, id := range items {
				chip := barChip(c.Key("chip-"+id), t, s, barItemOf(tx, id), half, i, len(items))
				if d, over := ui.DragOver[barDrag](chip); over && d.Item != id {
					chip.Border(1, t.Color.Text.Alpha(.4))
				}
				if d, ok := ui.Drop[barDrag](chip); ok {
					s.ChatBar = barPlace(s.Bar(), d.Item, half, i)
				}
			}
		})
	})
}

// barTray holds the items not on the bar, and takes one dragged off it.
func barTray(c *ui.Context, t *theme.Tokens, s *Settings, bar ChatBar) {
	tx := locales.In(c.Locale())
	pad := theme.Space(2)
	tray := ui.Row(c).MinHeight(t.Height.Field+2*pad).Padding(pad).Gap(theme.Space(2)).Wrap().AlignItems(ui.Center).
		Radius(t.Radius.Lg).Background(t.Card.Params).Border(1, t.Card.Params)
	if d, over := ui.DragOver[barDrag](tray); over && bar.Has(d.Item) {
		tray.Border(1, t.Color.Text.Alpha(.4))
	}
	if d, ok := ui.Drop[barDrag](tray); ok {
		s.ChatBar = barRemove(s.Bar(), d.Item)
	}
	tray.Children(func() {
		pool := barPool(bar)
		if len(pool) == 0 {
			text(c, tx.SettingsBarPoolEmpty(), t.Type.Small, t.Color.TextMuted).Padding(0, theme.Space(1))
			return
		}
		for _, id := range pool {
			barChip(c.Key("chip-"+id), t, s, barItemOf(tx, id), -1, -1, 0)
		}
	})
}

// barChip is an item: its mark and name on a raised field, dragged to move it,
// clicked to move it between the bar and the tray, with a menu for the keyboard.
// half is the half it is in, -1 in the tray; i its place there, of n.
func barChip(c *ui.Context, t *theme.Tokens, s *Settings, e barItem, half, i, n int) ui.Element {
	tx := locales.In(c.Locale())
	b := ui.ButtonBase(c).Height(t.Height.Field).Shrink(0).Radius(t.Radius.Md).Border(1, t.Color.Border).
		Background(t.Color.Raised).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).AlignItems(ui.Center).
		Label(e.Name).Drag(barDrag{e.ID})
	switch {
	case b.Dragging():
		b.Opacity(.4)
	case b.Pressed():
		b.Background(t.UI.SurfacePressed)
	case b.Hovered():
		b.Background(t.UI.SurfaceHover)
	}
	b.Children(func() {
		icon(c, e.Icon, t.Icon.Medium, t.Color.Text).Shrink(0)
		text(c, e.Name, t.Type.Small, t.Color.Text).SingleLine()
	})
	if b.Clicked() {
		if half < 0 {
			s.ChatBar = barPlace(s.Bar(), e.ID, barLeft, len(s.Bar().Left))
		} else {
			s.ChatBar = barRemove(s.Bar(), e.ID)
		}
	}
	switch widget.ContextMenu(c, b, []widget.MenuItem{
		{Icon: icons.ChevronLeft, Label: tx.SettingsBarAddLeft(), Disabled: half == barLeft},
		{Icon: icons.ChevronRight, Label: tx.SettingsBarAddRight(), Disabled: half == barRight},
		{Icon: icons.X, Label: tx.SettingsBarRemove(), Disabled: half < 0},
		{Separator: true},
		{Icon: icons.ArrowLeft, Label: tx.SettingsQuickLeft(), Disabled: half < 0 || i <= 0},
		{Icon: icons.ArrowRight, Label: tx.SettingsQuickRight(), Disabled: half < 0 || i >= n-1},
	}) {
	case barMenuLeft:
		s.ChatBar = barPlace(s.Bar(), e.ID, barLeft, len(s.Bar().Left))
	case barMenuRight:
		s.ChatBar = barPlace(s.Bar(), e.ID, barRight, len(s.Bar().Right))
	case barMenuRemove:
		s.ChatBar = barRemove(s.Bar(), e.ID)
	case barMenuEarlier:
		s.ChatBar = barPlace(s.Bar(), e.ID, half, i-1)
	case barMenuLater:
		s.ChatBar = barPlace(s.Bar(), e.ID, half, i+1)
	}
	return b
}

// barSampleStart is when the preview's turn began; it has gone on barSampleFor.
var barSampleStart = time.Date(2026, 11, 24, 13, 40, 0, 0, time.UTC)

const barSampleFor = 2*time.Minute + 5*time.Second

// barSample is the conversation the preview's bar shows: the ring's sample, 19
// turns in, the latest at work.
func barSample() *ChatPane {
	p := chatRingSample
	cost, noCache := int64(45_656_480), int64(449_876_480)
	p.BarStats = &ChatBarStats{OTel: proto.StatsOTelOn,
		Totals: proto.StatsTotals{Requests: 468, StatsTokenCounts: proto.StatsTokenCounts{Input: 120_000,
			CacheRead: 35_500_000, CacheWrite1h: 3_380_000, Output: 525_000}, Cost: &cost, NoCacheCost: &noCache},
		Summary: proto.StatsSummary{Turns: 19, Compactions: 1, TTFT: 2950, Speed: 61.8}}
	p.BarTurn = &proto.Turn{StartedAt: barSampleStart.Format(time.RFC3339), Origin: "user", Steps: 18}
	return &p
}

// barPreview draws a Chat's box with the bar as chosen, in the Chat's own tokens and
// ground. It only shows; nothing in it takes the pointer.
func barPreview(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	ct := m.chatTokens(t)
	p := barSample()
	agent := AgentInfoOf(p.Agent).Name
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		text(c, tx.SettingsQuickPreview(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
		ui.Themed(c, &ct.UI).Radius(t.Radius.Lg).Background(ct.TerminalIsland.Background).Border(1, t.Color.Hairline).
			Padding(ct.Space(5), ct.Space(6)).IgnoreInput(true).Children(func() {
			ui.Column(c).Background(ct.Color.Raised).Radius(ct.Radius.Xl).Border(1, ct.Color.Border).Children(func() {
				ui.Column(c).Padding(ct.Space(3), ct.Space(2), ct.Space(2), ct.Space(3.5)).Gap(ct.Space(1)).Children(func() {
					text(c, tx.ChatComposerPlaceholder(agent), ct.Type.Reading, ct.Color.TextMuted).
						Height(ct.Type.Reading.Size*ct.Chat.Markdown.LineHeight*chatComposerLines).Margin(0, ct.Space(1.5), 0, 0)
					ui.Row(c).Height(ct.Height.Field).AlignItems(ui.Center).Gap(ct.Space(1.5)).Children(func() {
						ui.Box(c).Size(ct.Height.Field, ct.Height.Field).Shrink(0).Center().Children(func() {
							icon(c, icons.Paperclip, ct.Icon.Medium, ct.Color.TextSecondary)
						})
						grow(c)
						ui.Row(c).Height(ct.Height.Field).Padding(0, ct.Space(2)).Gap(ct.Space(1)).AlignItems(ui.Center).Children(func() {
							text(c, "Opus 5.5 · "+chatEffortWord(tx, "high"), ct.Type.Small, ct.Color.TextSecondary)
							icon(c, icons.ChevronDown, ct.Icon.Small, ct.Color.TextMuted)
						})
						send := ct.Button.Primary
						ui.Box(c).Size(ct.Height.Field, ct.Height.Field).Shrink(0).Radius(ct.Radius.Pill).
							Background(send.Background).Center().Children(func() {
							icon(c, icons.ArrowUp, ct.Icon.Medium, send.Text)
						})
					})
				})
				chatInfoBar(c, ct, m, p, m.Settings.Bar(), false, barSampleStart.Add(barSampleFor), false, nil)
			})
		})
	})
}

// chatRingSettings is the context ring's full circle (§11.8, ADR-0038): a large
// ring drawing the choice, the choice, what hovering the ring then says, and the
// way to the plugin the compaction window needs.
func chatRingSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	ui.Column(c).Gap(theme.Space(4)).Children(func() {
		ui.Column(c).Gap(theme.Space(2)).Children(func() {
			text(c, tx.SettingsContextRing(), t.Type.Heading, t.Color.Text)
			para(c, tx.SettingsContextRingAbout(), t.Type.Small, t.Color.TextMuted)
		})
		r := chatRingOf(&chatRingSample, s.ChatRing)
		ui.Row(c).Gap(theme.Space(7)).AlignItems(ui.Center).Children(func() {
			chatRingHero(c, t, r)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(4)).Children(func() {
				note := tx.SettingsContextRingModelNote()
				if s.ChatRing == ChatRingCompact {
					note = tx.SettingsContextRingCompactNote()
				}
				field(c, t, tx.SettingsContextRingWhole(), note, nil, func() {
					widget.Segmented(c, &s.ChatRing, []string{tx.SettingsContextRingModel(), tx.SettingsContextRingCompact()}).
						AlignSelf(ui.Start).Label(tx.SettingsContextRingWhole())
				})
				ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Wrap().Children(func() {
					text(c, tx.SettingsContextRingSample(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
					for _, l := range chatRingWords(tx, c.Locale(), r, chatPluginAgent()) {
						text(c, l, t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
					}
				})
			})
		})
		if widget.Button(c, widget.Secondary, tx.SettingsContextRingPlugin(), widget.Compact()).AlignSelf(ui.Start).Clicked() {
			m.openAgentTab(chatPluginAgent())
		}
	})
}
