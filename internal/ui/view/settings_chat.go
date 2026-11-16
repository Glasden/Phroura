package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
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
				// How much of the cards of the agents it hands work to (ADR-0060).
				settingsItem(c, t, false, tx.SettingsChatAgentCards(), tx.SettingsChatAgentCardsNote(), func() {
					widget.Segmented(c, &s.ChatAgentCards, []string{tx.SettingsChatCardsHidden(), tx.SettingsChatCardsLine(),
						tx.SettingsChatCardsCompact(), tx.SettingsChatCardsFull()}).Label(tx.SettingsChatAgentCards())
				})
				settingsItem(c, t, false, tx.SettingsChatDelegationCards(), tx.SettingsChatDelegationCardsNote(), func() {
					widget.Segmented(c, &s.ChatDelegationCards, []string{tx.SettingsChatCardsLine(), tx.SettingsChatCardsCompact(),
						tx.SettingsChatCardsFull()}).Label(tx.SettingsChatDelegationCards())
				})
			})
			chatCardsSampleView(c, t, m)
		})
	})
}

// chatCardsSample is a conversation for the settings to show the cards' levels with:
// a native subagent's result and a delegation's, each where its notice is, and a
// model of its own, whose buttons do nothing.
type chatCardsSample struct {
	pane  *ChatPane
	model Model
	// of is the language it was made in.
	of string
}

// chatCardsSampleData are the texts of the sample that are an agent's own, the same
// in every language.
var chatCardsSampleData = []string{"search-tags", "STATUS: done", "go test ./internal/search", "go vet ./internal/...",
	"internal/search/", "query.go", "query_test.go"}

// chatSampleKind is the agent the sample's round runs: the first Phroura knows, as
// it names none itself.
func chatSampleKind() string {
	if len(proto.Agents) == 0 {
		return ""
	}
	return proto.Agents[0].Kind
}

func newChatCardsSample(tx locales.Messages) *chatCardsSample {
	n := func(i int) *int { return &i }
	agent := tx.SettingsChatCardsSampleAgent()
	p := &ChatPane{Available: true, On: true}
	p.Reset([]proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, ToolID: "t1", Ref: "a1", Text: "Agent \"" + agent + "\" completed",
			Task: &proto.ChatTask{Status: "completed", Tokens: 18400, ToolUses: 12, DurationMs: 41000, Result: tx.SettingsChatCardsSampleResult()}},
		{Offset: 200, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, ToolID: "t2", Ref: "bq1",
			Text: "Background command \"phroura delegate search-tags.md\" completed (exit code 0)", Task: &proto.ChatTask{Status: "completed"}},
	})
	p.SetAgents(&proto.ChatAgents{Subagents: []proto.ChatSubagent{
		{ID: "a1", ToolID: "t1", Type: "Explore", Label: agent, Model: "haiku", State: proto.ChatAgentDone}}})
	p.SetDelegations(&proto.ChatDelegations{Rounds: []proto.ChatDelegation{{
		ID: "sp_1", Name: "search-tags", Round: 1, Reported: "bq1", Verdict: proto.VerdictDone, Seconds: 655,
		Kind: chatSampleKind(), Preset: "impl", Model: "sonnet",
		Claim:        &proto.ChatDelegationClaim{Status: "done", Summary: tx.SettingsChatCardsSampleClaim()},
		Checks:       []string{"go test ./internal/search", "go vet ./internal/..."},
		CheckResults: []proto.CheckResult{{Cmd: "go test ./internal/search", Seconds: 4.2}, {Cmd: "go vet ./internal/...", Seconds: 2.6}},
		Changes: &proto.ChatDelegationChanges{Files: []proto.DelegationChange{
			{Path: "internal/search/query.go", Status: "M", Added: n(64), Deleted: n(8)},
			{Path: "internal/search/query_test.go", Status: "A", Added: n(112), Deleted: n(0)}}},
	}}})
	return &chatCardsSample{pane: p, of: agent}
}

// chatCardsSampleView builds the sample of the cards at the levels chosen, in the
// Chat's own tokens and ground: the sample's cards and lines open and fold, as the
// Chat's do, from the levels' defaults.
func chatCardsSampleView(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	s := m.cardsSample
	if s == nil || s.of != tx.SettingsChatCardsSampleAgent() {
		s = newChatCardsSample(tx)
		m.cardsSample = s
	}
	s.pane.SetCardLevels(m.Settings.AgentCards(), m.Settings.DelegationCards())
	ct := m.chatTokens(t)
	ui.Column(c).Gap(theme.Space(2)).Children(func() {
		text(c, tx.SettingsChatCardsSample(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Semibold).LetterSpacing(.2)
		ui.Themed(c, &ct.UI).Radius(t.Radius.Lg).Background(ct.TerminalIsland.Background).Border(1, t.Color.Hairline).
			Padding(ct.Space(4), ct.Space(5)).Children(func() {
			ui.Column(c).Shrink(0).Gap(ct.Space(3)).Children(func() {
				for i := range s.pane.items {
					it := &s.pane.items[i]
					if it.Kind == proto.ChatKindNotice {
						ui.Column(c.Key(it.Offset)).Shrink(0).Children(func() { chatNotice(c, ct, &s.model, s.pane, "", it) })
					}
				}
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
