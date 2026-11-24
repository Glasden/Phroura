package view

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The Chat's model picker (ADR-0024) sets the model and the level of thinking the way
// the user would in the terminal, with /model and /effort, and only with the commands of
// these tables: an alias, never an id, follows the agent to the newest model of its
// kind, and nothing the user or the agent wrote goes into a command.
var (
	// chatModels are the aliases the picker offers, the agent's default first.
	chatModels = proto.ClaudeChatModelAliases()
	// chatEfforts are the levels of thinking, auto first (protocol §6.13).
	chatEfforts = proto.ClaudeChatModelEfforts()
)

const (
	chatModelCmd     = proto.ChatModelCommandPrefix
	chatEffortCmd    = proto.ChatEffortCommandPrefix
	chatUltracodeOn  = proto.ChatUltracodeOn
	chatUltracodeOff = proto.ChatUltracodeOff
	// chatModelMost is the most runes the picker's button shows of a model's name.
	chatModelMost = 32
)

// ChatCommandValid says whether text is one of the picker's commands: the app sends no
// other for it.
func ChatCommandValid(text string) bool { return proto.ChatModelCommandValid(text) }

// chatPickerCommand says whether what the box holds is one of the agent's commands the
// picker stands for. It opens the picker and goes nowhere: in the terminal it would bring
// up the agent's own picker, or a confirmation, with nothing to tell the Chat that keys
// now answer it (ADR-0024).
func chatPickerCommand(spec proto.AgentSpec, text string) bool {
	if !spec.ChatModel {
		return false
	}
	t := strings.TrimLeftFunc(text, unicode.IsSpace)
	for _, cmd := range []string{chatModelCmd, chatEffortCmd} {
		// Of the agents with a catalog only agy has a command of its own for the level (ADR-0090).
		if cmd == chatEffortCmd && spec.ChatModelCatalog && !spec.ChatModelRoles {
			continue
		}
		if rest, ok := strings.CutPrefix(t, cmd); ok {
			if r, _ := utf8.DecodeRuneInString(rest); rest == "" || unicode.IsSpace(r) {
				return true
			}
		}
	}
	return false
}

func chatOpenPicker(m *Model, p *ChatPane, name string) {
	if p.pickerOpen {
		return
	}
	p.pickerOpen, p.modelQuery = true, ""
	p.orch = chatOrchDraft{}
	if p.chatSpec().ChatModelRoles && p.AgentModel.ID == proto.ChatModelOrchestrator {
		// The roles it runs show, ready to change (ADR-0090).
		chatOrchStart(p)
	}
	if p.chatSpec().ChatModelCatalog {
		m.do(Action{Kind: DoChatModels, Session: name})
	}
}

// ModelPickerOpen reports whether the user is still looking at the model catalog.
func (p *ChatPane) ModelPickerOpen() bool { return p.pickerOpen }

// chatCanSwitch says that the picker's commands can go now, as far as the view knows:
// as a send can, and the app checks again.
func chatCanSwitch(p *ChatPane) bool { return !p.Sending && chatSendRetry(p.Send) }

// chatModelName is the name a model shows by: the one the agent gave, else one made of
// its id, made safe either way.
func chatModelName(m ChatModelState) string {
	name := m.Name
	if name == "" {
		name = chatModelOfID(m.ID)
	}
	return textsafe.Line(name, chatModelMost)
}

// chatModelSearchMore is how many models a catalog can have with no search field
// over them (ADR-0081).
const chatModelSearchMore = 8

// chatModelGroup is a provider's models in a catalog, in the catalog's order.
type chatModelGroup struct {
	provider string
	options  []proto.ChatModelOption
}

// chatModelGroups splits the options matching query by provider, the part of a live
// catalog's id before its first "/", in the order the providers first come (ADR-0081).
// many says that the catalog has more than one provider, so that the groups show
// their names; a catalog that is not live is one group of no provider.
func chatModelGroups(options []proto.ChatModelOption, live bool, query string) (groups []chatModelGroup, many bool) {
	provider := func(id string) string {
		p, _, ok := strings.Cut(id, "/")
		if !live || !ok {
			return ""
		}
		return p
	}
	seen := map[string]int{}
	for _, o := range options {
		p := provider(o.ID)
		if _, ok := seen[p]; !ok {
			seen[p] = -1
		}
		if !chatModelMatches(o, query) {
			continue
		}
		if seen[p] < 0 {
			seen[p] = len(groups)
			groups = append(groups, chatModelGroup{provider: p})
		}
		groups[seen[p]].options = append(groups[seen[p]].options, o)
	}
	return groups, len(seen) > 1
}

// chatModelMatches says that every word of query is in the option's name or its id,
// ignoring case.
func chatModelMatches(o proto.ChatModelOption, query string) bool {
	hay := strings.ToLower(o.Name + " " + o.ID)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(hay, word) {
			return false
		}
	}
	return true
}

// chatModelOfID makes a name of a Claude model's id as the agent writes its names:
// "claude-opus-5-5" is Opus 5.5, "claude-3-5-sonnet-20241022" Sonnet 3.5. Another
// provider's id shows without its provider, "openai/gpt-6.2-sol" as gpt-6.2-sol; an
// id it can't read shows as it is.
func chatModelOfID(id string) string {
	_, s, ok := strings.Cut(id, "claude-")
	if !ok {
		if _, model, ok := strings.Cut(id, "/"); ok && model != "" {
			return model
		}
		return id
	}
	suffix := ""
	if i := strings.IndexByte(s, '['); i >= 0 {
		s, suffix = s[:i], " "+s[i:]
	}
	if i := strings.IndexAny(s, "@:"); i >= 0 {
		s = s[:i]
	}
	family := ""
	var version []string
parts:
	for _, part := range strings.Split(s, "-") {
		switch {
		case part != "" && strings.Trim(part, "abcdefghijklmnopqrstuvwxyz") == "" && family == "":
			family = part
		case part != "" && len(part) <= 2 && strings.Trim(part, "0123456789") == "":
			version = append(version, part)
		case family != "":
			// A date, or a provider's revision: the name is complete.
			break parts
		}
	}
	if family == "" {
		return id
	}
	name := strings.ToUpper(family[:1]) + family[1:]
	if len(version) > 0 {
		name += " " + strings.Join(version, ".")
	}
	return name + suffix
}

// chatModelIs says whether the agent's model is of alias's kind, as its name or id says.
// The default is a choice, not a kind: nothing says the agent is on it.
func chatModelIs(m ChatModelState, alias string) bool {
	s := m.Name
	if s == "" {
		s = m.ID
	}
	return alias != chatModels[0] && strings.Contains(strings.ToLower(s), alias)
}

// chatModelLabel is what the picker calls an alias: the kinds by Anthropic's names, the
// same in every language.
func chatModelLabel(tx locales.Messages, alias string) string {
	if alias == chatModels[0] {
		return tx.ChatModelDefault()
	}
	return strings.ToUpper(alias[:1]) + alias[1:]
}

// chatEffortWord says a level of thinking.
func chatEffortWord(tx locales.Messages, level string) string {
	switch level {
	case "auto":
		return tx.ChatEffortAuto()
	case "low":
		return tx.ChatEffortLow()
	case "medium":
		return tx.ChatEffortMedium()
	case "high":
		return tx.ChatEffortHigh()
	case "xhigh":
		return tx.ChatEffortXHigh()
	case "max":
		return tx.ChatEffortMax()
	case "none":
		return tx.ChatEffortNone()
	case "minimal":
		return tx.ChatEffortMinimal()
	case "ultra":
		return tx.ChatEffortUltra()
	case "persistent":
		return tx.ChatEffortPersistent()
	case "off":
		return tx.ChatEffortOff()
	}
	return ""
}

func chatChoiceWord(tx locales.Messages, spec proto.AgentSpec, value string) string {
	if spec.ChatAPI && spec.ChatModelLive {
		if value == "" {
			return tx.ChatModelDefault()
		}
		// A variant is a user-defined name, not necessarily a reasoning level.
		return textsafe.Line(value, 64)
	}
	if word := chatEffortWord(tx, value); word != "" || !spec.ChatModelLive {
		return word
	}
	return textsafe.Line(value, 64)
}

// The speeds (ADR-0103): Claude's fast mode is on or off, and Codex's speed is a
// service tier; Flex, which subscriptions can't use, is not one the picker offers.
const (
	chatSpeedStandard   = "standard"
	chatSpeedClaudeFast = "fast"
)

// chatSpeeds are the speeds the picker offers a Codex model of these service tiers:
// Standard, then Fast and Ultrafast as far as the model has them; none when it has
// neither.
func chatSpeeds(tiers []string) []string {
	speeds := []string{chatSpeedStandard}
	for _, tier := range []string{"priority", "ultrafast"} {
		if slices.Contains(tiers, tier) {
			speeds = append(speeds, tier)
		}
	}
	if len(speeds) == 1 {
		return nil
	}
	return speeds
}

// chatSpeedWord says a speed: Codex's priority tier and Claude's fast mode are both
// Fast. Others say nothing.
func chatSpeedWord(tx locales.Messages, speed string) string {
	switch speed {
	case chatSpeedStandard:
		return tx.ChatSpeedStandard()
	case chatSpeedClaudeFast, "priority":
		return tx.ChatSpeedFast()
	case "ultrafast":
		return tx.ChatSpeedUltrafast()
	}
	return ""
}

// chatPicker builds the picker's button on the box's bar, the model and the level of
// thinking as the record says them, and the picker under it while it is open.
func chatPicker(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string) {
	tx := locales.In(c.Locale())
	am := p.AgentModel
	spec := p.chatSpec()
	catalog := spec.ChatModelCatalog
	if catalog {
		if i := slices.IndexFunc(p.ModelOptions, func(o proto.ChatModelOption) bool { return o.ID == am.ID }); i >= 0 {
			am.Name = p.ModelOptions[i].Name
		}
	}
	label := chatModelName(am)
	if label == "" {
		label = tx.ChatModel()
	}
	if w := chatChoiceWord(tx, spec, am.Effort); am.Effort != "" && w != "" {
		label += " · " + w
	}
	if !catalog && am.Ultracode {
		label += " · " + tx.ChatUltracode()
	}
	if w := chatSpeedWord(tx, am.Speed); w != "" && am.Speed != chatSpeedStandard {
		label += " · " + w
	}
	tip := tx.ChatModelPicker()
	if spec.ChatModelRoles && am.ID == proto.ChatModelOrchestrator {
		// The Planner is the one agy's own bar names; both show over it (ADR-0090).
		if am.Planner.ID != "" || am.Planner.Name != "" {
			label += " · " + chatRoleName(am.Planner)
		}
		tip = tx.ChatModelRolesTip(chatRoleWord(tx, am.Planner), chatRoleWord(tx, am.Executor))
	}
	b := ui.ButtonBase(c).Height(t.Height.Control).Shrink(1).MinWidth(0).Padding(0, t.Space(1.5), 0, t.Space(2.5)).
		Gap(t.Space(1)).Radius(t.Radius.Md).AlignItems(ui.Center).Label(tx.ChatModelPicker()).
		Description(label).Tooltip(tip).Transition(t.Motion.Colors())
	fg := t.Color.TextSecondary
	if b.Hovered() || p.pickerOpen {
		b.Background(t.Color.StateHover)
		fg = t.Color.Text
	}
	b.Children(func() {
		text(c, label, t.Type.Small, fg).FontFeatures(t.Type.Tabular...).Shrink(1).MinWidth(0)
		icon(c, icons.ChevronDown, t.Icon.Small, t.Color.TextMuted)
	})
	if b.Clicked() {
		if p.pickerOpen {
			p.pickerOpen = false
		} else {
			chatOpenPicker(m, p, name)
		}
	}
	var search ui.Element
	searching := false
	widget.Popover(c, b, &p.pickerOpen, func(panel ui.Element) { search, searching = chatPickerPanel(c, t, m, p, name, panel) })
	if searching && !p.searchShown {
		// The search field takes the keyboard as it shows (ADR-0081): after the
		// popover noted the focus it came with, to give it back.
		search.Focus()
	}
	p.searchShown = searching
}

// chatPickerPanel builds the picker: the models, the levels and ultracode, the one the
// agent is on marked, and what choosing does to the next sessions. A choice closes it,
// and its command goes as a send would; the Chat then waits for the result (ADR-0024).
// While nothing can go it shows why, all of it disabled. It returns the search field
// over a long catalog, and whether there is one.
func chatPickerPanel(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, panel ui.Element) (search ui.Element, searching bool) {
	tx := locales.In(c.Locale())
	am := p.AgentModel
	can := chatCanSwitch(p)
	send := func(selection proto.ChatModelParams) {
		cmd, ok := proto.ChatModelCommand(p.chatSpec(), selection)
		if !ok {
			return
		}
		p.pickerOpen = false
		m.do(Action{Kind: DoChatCommand, Session: name, Name: cmd})
	}
	inset := t.Space(2.5)
	heading := func(s string) {
		text(c, s, t.Type.Caption, t.Color.TextMuted).Margin(t.Space(2), inset, t.Space(1), inset)
	}
	line := func() {
		ui.Box(c).Height(1).Shrink(0).Margin(t.Space(1), t.Space(1)).Background(t.Color.Hairline)
	}
	panel.Width(t.Layout.MenuMin + t.Space(45)).Padding(t.Space(1)).Children(func() {
		if !can {
			why := chatSendWord(tx, p.Send)
			if p.Send == ChatSendRunning {
				why = tx.ChatModelBusy()
			}
			para(c, why, t.Type.Small, t.Color.TextSecondary).Margin(t.Space(2), inset, t.Space(1), inset)
			line()
		}
		heading(tx.ChatModel())
		if p.chatSpec().ChatModelCatalog {
			search, searching = chatCatalogPicker(c, t, m, p, name, can, inset, heading, line)
			return
		}
		for _, alias := range chatModels {
			note := ""
			if alias == chatModels[0] {
				note = tx.ChatModelDefaultNote()
			}
			if chatPickerRow(c, t, alias, chatModelLabel(tx, alias), note, can, chatModelIs(am, alias), inset) {
				send(proto.ChatModelParams{Model: alias})
			}
		}
		line()
		heading(tx.ChatEffort())
		labels := make([]string, len(chatEfforts))
		for i, level := range chatEfforts {
			labels[i] = chatEffortWord(tx, level)
		}
		// At one address from frame to frame, for the indicator to slide (Segmented), and
		// set from the record each frame: a choice shows as the agent takes it.
		sel := ui.Local(panel, "chat-effort", func() int { return -1 })
		*sel = slices.Index(chatEfforts, am.Effort)
		ui.Row(c).Margin(0, inset, t.Space(1.5), inset).Children(func() {
			seg := widget.Segmented(c, sel, labels, widget.Disabled(!can)).Label(tx.ChatEffort())
			if seg.Changed() && can && *sel >= 0 {
				send(proto.ChatModelParams{Effort: chatEfforts[*sel]})
			}
		})
		line()
		on := am.Ultracode
		ui.Column(c).Margin(t.Space(1.5), inset, t.Space(1.5), inset).Gap(t.Space(.5)).Children(func() {
			sw := widget.Switch(c, &on, tx.ChatUltracode(), widget.Disabled(!can))
			if sw.Changed() && can {
				send(proto.ChatModelParams{Ultracode: &on})
			}
			para(c, tx.ChatUltracodeNote(), t.Type.Small, t.Color.TextMuted)
		})
		// Fast mode bills at a higher rate and Claude keeps it for new sessions: a
		// switch of its own, as Ultracode, not a step along the levels (ADR-0103).
		fast := am.Speed == chatSpeedClaudeFast
		ui.Column(c).Margin(t.Space(2), inset, t.Space(1.5), inset).Gap(t.Space(.5)).Children(func() {
			sw := widget.Switch(c, &fast, tx.ChatFast(), widget.Disabled(!can))
			if sw.Changed() && can {
				send(proto.ChatModelParams{Fast: &fast})
			}
			para(c, tx.ChatFastNote(), t.Type.Small, t.Color.TextMuted)
		})
		line()
		para(c, tx.ChatModelSaved(), t.Type.Small, t.Color.TextMuted).Margin(t.Space(1.5), inset, t.Space(2), inset)
	})
	return search, searching
}

func chatPickerRow(c *ui.Context, t *theme.Tokens, id, label, note string, can, selected bool, inset float32) bool {
	row := ui.ButtonBase(c.Key("chat-model-"+id)).Disabled(!can).Height(t.Height.MenuRow).Shrink(0).
		Padding(0, inset).Gap(t.Space(2.5)).Radius(t.Radius.Md).AlignItems(ui.Center).Label(label)
	if !can {
		row.Opacity(t.Opacity.Disabled)
	} else if row.Hovered() {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		text(c, label, t.Type.Body, t.Color.Text).Shrink(1).MinWidth(0)
		if note != "" {
			text(c, note, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		grow(c)
		check := ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0).TextColor(t.Color.TextSecondary)
		if selected {
			check.Children(func() { icons.Icon(c, icons.Check, t.Icon.Medium) })
		}
	})
	return row.Clicked() && can
}

func chatCatalogPicker(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, can bool, inset float32, heading func(string), line func()) (field ui.Element, search bool) {
	tx := locales.In(c.Locale())
	am := p.AgentModel
	spec := p.chatSpec()
	live := spec.ChatModelLive
	if p.ModelsLoading || len(p.ModelOptions) == 0 && !p.ModelMenuReady {
		status := tx.ChatCodexModelsUnavailable()
		if live {
			status = tx.ChatLiveModelsUnavailable()
		}
		if p.ModelsLoading {
			status = tx.ChatCodexModelsLoading()
			if live {
				status = tx.ChatLiveModelsLoading()
			}
		} else if p.ModelConflict {
			if !can && p.Send == ChatModelConflict {
				return // The reason already heads the panel.
			}
			status = tx.ChatModelConflict()
		}
		para(c, status, t.Type.Small, t.Color.TextMuted).Margin(t.Space(1), inset, t.Space(2), inset)
		return
	}
	choose := func(id, effort, speed string) {
		p.pickerOpen = false
		m.do(Action{Kind: DoChatModelChoose, Session: name, ID: id, Name: effort, Speed: speed})
	}
	if p.ModelConflict && am.ID != "" {
		// What the picker shows is the TUI's selection; it can be adopted here
		// as well as in the terminal (ADR-0080).
		told := chatModelName(am)
		if am.Effort != "" {
			told += " · " + textsafe.Line(am.Effort, chatModelMost)
		}
		adopt := !p.Sending && (can || p.Send == ChatModelConflict)
		if chatPickerRow(c, t, "adopt", tx.ChatModelAdopt(), told, adopt, false, inset) {
			choose(am.ID, am.Effort, "")
		}
		line()
	}
	var efforts, tiers []string
	defaultEffort := ""
	if i := slices.IndexFunc(p.ModelOptions, func(o proto.ChatModelOption) bool { return o.ID == am.ID }); i >= 0 {
		efforts, tiers, defaultEffort = p.ModelOptions[i].Efforts, p.ModelOptions[i].Tiers, p.ModelOptions[i].DefaultEffort
	}
	pick := func(option proto.ChatModelOption) {
		if spec.ChatModelRoles && option.ID == proto.ChatModelOrchestrator {
			// Its roles come first; Apply sends them (ADR-0090).
			chatOrchStart(p)
			return
		}
		effort := option.DefaultEffort
		if live {
			effort = ""
		} else if effort == "" {
			effort = option.Efforts[0]
		}
		choose(option.ID, effort, "")
	}
	enabled := can && !p.ModelConflict
	// A long catalog has a search field over it, the keyboard in it (ADR-0081).
	search = len(p.ModelOptions) > chatModelSearchMore && !p.ModelConflict
	query := ""
	if search {
		query = p.modelQuery
		ui.Row(c).Height(t.Height.Field).Shrink(0).Margin(0, 0, t.Space(1), 0).Padding(0, t.Space(2)).Gap(t.Space(2)).
			Radius(t.Radius.Md).Border(1, t.Color.Border).AlignItems(ui.Center).Children(func() {
			ui.Box(c).TextColor(t.Color.TextSecondary).Children(func() { icons.Icon(c, icons.Search, t.Icon.Small) })
			field = ui.TextInputBase(c.Key("chat-model-search"), &p.modelQuery).Grow(1).
				Label(tx.ChatModelSearch()).Placeholder(tx.ChatModelSearch()).
				FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
		})
	}
	groups, many := chatModelGroups(p.ModelOptions, live, query)
	if search && field.Submitted() && enabled {
		// Enter takes the first match that is a change.
	first:
		for _, g := range groups {
			for _, option := range g.options {
				if option.ID != am.ID {
					pick(option)
					break first
				}
			}
		}
	}
	rows := float32(5)
	if search {
		rows = 7
	}
	ui.Scroll(c.Key("chat-models")).MaxHeight(rows * t.Height.MenuRow).Children(func() {
		if len(groups) == 0 {
			text(c, tx.ChatModelNoMatch(), t.Type.Body, t.Color.TextSecondary).Margin(t.Space(2), inset)
		}
		for i, g := range groups {
			if many {
				top := t.Space(2)
				if i == 0 {
					top = t.Space(1)
				}
				text(c, textsafe.Line(g.provider, chatModelMost), t.Type.Caption, t.Color.TextMuted).
					Margin(top, inset, t.Space(.5), inset)
			}
			for _, option := range g.options {
				current := am.ID == option.ID
				label := chatModelName(ChatModelState{ID: option.ID, Name: option.Name})
				// The Orchestrator it runs opens its roles again.
				again := spec.ChatModelRoles && option.ID == proto.ChatModelOrchestrator && !p.orch.on
				if chatPickerRow(c, t, option.ID, label, "", enabled, current, inset) && (!current || again) {
					pick(option)
				}
			}
		}
	})
	if p.ModelMenuReady && chatPickerRow(c, t, "native-menu", tx.ChatModelNativeMenu(), "", can, false, inset) {
		p.pickerOpen = false
		m.do(Action{Kind: DoChatModelMenu, Session: name})
	}
	if spec.ChatModelRoles && p.orch.on && p.ModelRoles != nil {
		chatOrchPicker(c, t, m, p, name, can && !p.ModelConflict, inset, heading, line)
	} else if len(efforts) != 0 {
		line()
		if spec.ChatAPI && live {
			heading(tx.ChatModelVariant())
			if !slices.Contains(efforts, "") {
				efforts = append([]string{""}, efforts...)
			}
		} else {
			heading(tx.ChatEffort())
		}
		ui.Row(c).Wrap().Gap(t.Space(1)).Margin(0, inset, t.Space(1.5), inset).Children(func() {
			for _, effort := range efforts {
				if chatChoiceChip(c, t, "effort-"+effort, chatChoiceWord(tx, spec, effort), "", effort == am.Effort, can && !p.ModelConflict) {
					choose(am.ID, effort, "")
				}
			}
		})
	}
	// Codex's speed is a service tier of the model's (ADR-0103). A choice keeps the
	// model and its level, and only it carries the speed: a change of model or level
	// leaves the speed to Codex, which keeps it where the model has it.
	if speeds := chatSpeeds(tiers); !live && len(speeds) != 0 {
		line()
		heading(tx.ChatSpeed())
		ui.Row(c).Wrap().Gap(t.Space(1)).Margin(0, inset, t.Space(1), inset).Children(func() {
			for _, speed := range speeds {
				if chatChoiceChip(c, t, "speed-"+speed, chatSpeedWord(tx, speed), "", speed == am.Speed, enabled) {
					effort := am.Effort
					if !slices.Contains(efforts, effort) {
						effort = defaultEffort
					}
					if effort == "" {
						effort = efforts[0]
					}
					choose(am.ID, effort, speed)
				}
			}
		})
		para(c, tx.ChatSpeedNote(), t.Type.Small, t.Color.TextMuted).Margin(0, inset, t.Space(1.5), inset)
	}
	if !live {
		line()
		para(c, tx.ChatCodexModelSession(), t.Type.Small, t.Color.TextMuted).Margin(t.Space(1.5), inset, t.Space(2), inset)
	}
	return field, search
}
