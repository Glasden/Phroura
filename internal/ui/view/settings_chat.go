package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatRingSample is the conversation the Chat group's samples show: a 1M model
// window, a 400K compaction window set in Claude's settings, and its threshold,
// 400K less Claude's output reserve and buffer (ADR-0038).
var chatRingSample = ChatPane{
	Agent:      chatPluginAgent(),
	AgentModel: ChatModelState{Window: 1000000},
	Context:    ChatContext{Used: 184000, UsedKnown: true},
	Compaction: ChatCompaction{Known: true, Window: 1000000, CompactWindow: 400000, AutoCompact: true, Threshold: 367000},
}

// chatRingSampleWhere is the directory and branch the sample line shows:
// what an agent's record says, the same in every language.
var chatRingSampleWhere = [...]struct {
	ic    icons.Name
	words string
}{{icons.Folder, "~/atlas/web"}, {icons.GitBranch, "feat/paging"}}

// chatSettings is the "Chat" group (§11.6): settings of the Chat view's own
// parts, this computer's. Its font and zoom stay with the others' in
// Appearance (§11.1); the plugin the ring's tick needs is a server's, in
// Agents (§11.4).
func chatSettings(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := &m.Settings
	ui.Column(c).Gap(theme.Space(1)).Children(func() {
		text(c, tx.SettingsChat(), t.Type.Display, t.Color.Text)
		text(c, tx.SettingsAutoSave(), t.Type.Small, t.Color.TextMuted)
	})
	ui.Column(c).MaxWidth(880).Gap(theme.Space(5)).Children(func() {
		// Which of the two a session the user opens shows (ADR-0054).
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsChatOpenTitle(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsChatOpen(), tx.SettingsChatOpenNote(), func() {
					widget.Switch(c, &s.ChatOpen, "").Label(tx.SettingsChatOpen())
				})
			})
		})
		ui.Column(c).Gap(theme.Space(2)).Children(func() {
			text(c, tx.SettingsContextRing(), t.Type.Heading, t.Color.Text)
			para(c, tx.SettingsContextRingAbout(), t.Type.Small, t.Color.TextMuted)
		})
		r := chatRingOf(&chatRingSample, s.ChatRing)
		ui.Row(c).Gap(theme.Space(7)).AlignItems(ui.Center).Children(func() {
			chatRingHero(c, t, r)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				note := tx.SettingsContextRingModelNote()
				if s.ChatRing == ChatRingCompact {
					note = tx.SettingsContextRingCompactNote()
				}
				field(c, t, tx.SettingsContextRingWhole(), note, nil, func() {
					widget.Segmented(c, &s.ChatRing, []string{tx.SettingsContextRingModel(), tx.SettingsContextRingCompact()}).
						AlignSelf(ui.Start).Label(tx.SettingsContextRingWhole())
				})
			})
		})
		chatRingLine(c, t, m, r)
		if widget.Button(c, widget.Secondary, tx.SettingsContextRingPlugin(), widget.Compact()).AlignSelf(ui.Start).Clicked() {
			m.openAgentTab(chatPluginAgent())
		}
		// The cards in the conversation (ADR-0039).
		ui.Column(c).Gap(theme.Space(3)).Children(func() {
			sectionTitle(c, t, tx.SettingsChatCards(), "", nil)
			settingsList(c, t, func() {
				settingsItem(c, t, true, tx.SettingsChatChanges(), tx.SettingsChatChangesNote(), func() {
					widget.Switch(c, &s.ChatChanges, "").Label(tx.SettingsChatChanges())
				})
				settingsItem(c, t, false, tx.SettingsChatImages(), tx.SettingsChatImagesNote(), func() {
					widget.Switch(c, &s.ChatImages, "").Label(tx.SettingsChatImages())
				})
			})
		})
	})
}

// chatRingHero is the ring large, as an illustration of the choice: the same
// drawing, its outline and inset half as much larger as the ring, as much
// larger made it a tyre.
func chatRingHero(c *ui.Context, t *theme.Tokens, r chatRing) {
	k := t.Chat
	size := theme.Space(18)
	f := size / k.Ring / 2
	k.Ring, k.RingLine, k.RingInset = size, k.RingLine*f, k.RingInset*f
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, b ui.Rect) {
		drawChatRing(p, b, k, r)
	})
}

// chatRingLine is the line under a Chat's box as it shows the sample, in the
// Chat's own tokens and ground, and beside it what hovering the ring says.
func chatRingLine(c *ui.Context, t *theme.Tokens, m *Model, r chatRing) {
	tx := locales.In(c.Locale())
	ct := m.chatTokens(t)
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		ui.Themed(c, &ct.UI).Radius(t.Radius.Lg).Background(ct.TerminalIsland.Background).Border(1, t.Color.Hairline).
			Padding(theme.Space(2), theme.Space(3)).Children(func() {
			ui.Row(c).Height(ct.Height.Compact).AlignItems(ui.Center).Gap(ct.Space(3)).Children(func() {
				for _, w := range chatRingSampleWhere {
					ui.Row(c).AlignItems(ui.Center).Gap(ct.Space(1.5)).Shrink(0).Children(func() {
						icon(c, w.ic, ct.Icon.Small, ct.Color.TextMuted)
						text(c, w.words, ct.Type.Small, ct.Color.TextMuted)
					})
				}
				grow(c)
				ui.Box(c).Padding(0, ct.Space(1.5)).Height(ct.Chip.Height).AlignItems(ui.Center).
					Radius(ct.Chip.Radius).Background(ct.Color.StateHover).Children(func() {
					chatRingGlyph(c, ct, r)
				})
			})
		})
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Baseline).Wrap().Children(func() {
			text(c, tx.SettingsContextRingSample(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
			for _, l := range chatRingWords(tx, c.Locale(), r, chatPluginAgent()) {
				text(c, l, t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
			}
		})
	})
}
