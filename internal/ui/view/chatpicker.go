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
	p.pick, p.orch = chatPickDraft{}, chatOrchDraft{}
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

// chatPickPage is what the picker shows (ADR-0113): its card, or a list of models.
type chatPickPage int

const (
	chatPageCard chatPickPage = iota
	chatPageModels
	chatPagePlanner
	chatPageExecutor
)

// chatPickDraft is what the picker has chosen since it opened (ADR-0113). It goes as
// the picker closes, and of it only what the user touched and the agent is not on;
// discard drops it. The Orchestrator's roles are in ChatPane.orch.
type chatPickDraft struct {
	page chatPickPage
	// was says that the picker showed in the last frame; focused that the keyboard
	// went into it; back that it comes back to the card; listed that the keyboard
	// went into the list it shows.
	was, focused, back, listed bool
	// model is Claude's alias, else an option's ID; effort a level; speed a Codex
	// service tier. Each counts only with its flag.
	model, effort, speed          string
	modelSet, effortSet, speedSet bool
	ultracode, ultracodeSet       bool
	fast, fastSet                 bool
	discard                       bool
}

// chatPickShown is the picker's settings as it shows them: its draft over what the
// agent is on.
type chatPickShown struct {
	// model is Claude's alias, "" for the agent's own, else an option's ID; changed
	// says that it is another than the agent's.
	model   string
	changed bool
	option  proto.ChatModelOption
	listed  bool
	// efforts are the model's levels, low to high, without Claude's auto; effort is
	// the one chosen, "" for none told.
	efforts         []string
	effort, speed   string
	ultracode, fast bool
}

// chatPickResolve lays the draft over the agent's settings: a model chosen and no
// level brings Codex's model to its default level and leaves Pi's, OpenCode's and
// agy's to the agent; Claude's level stays.
func chatPickResolve(p *ChatPane) chatPickShown {
	am, d, spec := p.AgentModel, p.pick, p.chatSpec()
	var s chatPickShown
	if !spec.ChatModelCatalog {
		if d.modelSet {
			s.model, s.changed = d.model, d.model == chatModels[0] || !chatModelIs(am, d.model)
		}
		s.efforts = chatEfforts[1:]
		s.effort, s.ultracode, s.fast = am.Effort, am.Ultracode, am.Speed == chatSpeedClaudeFast
		if d.effortSet {
			s.effort = d.effort
		}
		if d.ultracodeSet {
			s.ultracode = d.ultracode
		}
		if d.fastSet {
			s.fast = d.fast
		}
		return s
	}
	s.model = am.ID
	if d.modelSet {
		s.model = d.model
	}
	s.changed = s.model != am.ID
	if i := slices.IndexFunc(p.ModelOptions, func(o proto.ChatModelOption) bool { return o.ID == s.model }); i >= 0 {
		s.option, s.listed = p.ModelOptions[i], true
	}
	s.efforts = s.option.Efforts
	live := spec.ChatModelLive
	if spec.ChatAPI && live && len(s.efforts) != 0 && !slices.Contains(s.efforts, "") {
		// OpenCode's first stop is its default, no variant (ADR-0079).
		s.efforts = append([]string{""}, s.efforts...)
	}
	switch {
	case d.effortSet:
		s.effort = d.effort
	case s.changed && live:
		s.effort = ""
	case s.changed:
		s.effort = s.option.DefaultEffort
		if s.effort == "" && len(s.efforts) != 0 {
			s.effort = s.efforts[0]
		}
	default:
		s.effort = am.Effort
	}
	s.speed = am.Speed
	if d.speedSet {
		s.speed = d.speed
	}
	return s
}

// chatPickOrch says that the picker shows the Orchestrator's roles (ADR-0090).
func chatPickOrch(p *ChatPane, s chatPickShown) bool {
	return p.chatSpec().ChatModelRoles && s.model == proto.ChatModelOrchestrator && p.orch.on
}

// chatPickPlan is what the draft sends as the picker closes: Claude's commands in
// the order they go, model, level, Ultracode, fast mode last, as /fast on may change
// the model (ADR-0103); else a choice of the catalog's, nil for none.
func chatPickPlan(p *ChatPane) (commands []string, choose *Action) {
	am, d, spec := p.AgentModel, p.pick, p.chatSpec()
	s := chatPickResolve(p)
	if !spec.ChatModelCatalog {
		var params []proto.ChatModelParams
		if s.changed {
			params = append(params, proto.ChatModelParams{Model: s.model})
		}
		if d.effortSet && d.effort != am.Effort {
			params = append(params, proto.ChatModelParams{Effort: d.effort})
		}
		if on := d.ultracode; d.ultracodeSet && on != am.Ultracode {
			params = append(params, proto.ChatModelParams{Ultracode: &on})
		}
		if on := d.fast; d.fastSet && on != (am.Speed == chatSpeedClaudeFast) {
			params = append(params, proto.ChatModelParams{Fast: &on})
		}
		for _, sel := range params {
			if cmd, ok := proto.ChatModelCommand(spec, sel); ok {
				commands = append(commands, cmd)
			}
		}
		return commands, nil
	}
	if chatPickOrch(p, s) {
		o := p.orch
		same := am.ID == proto.ChatModelOrchestrator && am.Planner.ID == o.planner.ID && am.Planner.Effort == o.planner.Effort &&
			am.Executor.ID == o.executor.ID && am.Executor.Effort == o.executor.Effort
		if o.planner.ID == "" || o.executor.ID == "" || same {
			return nil, nil
		}
		roles := [2]proto.ChatModelRole{{ID: o.planner.ID, Effort: o.planner.Effort}, {ID: o.executor.ID, Effort: o.executor.Effort}}
		return nil, &Action{Kind: DoChatModelChoose, ID: proto.ChatModelOrchestrator, Roles: &roles}
	}
	speed := ""
	if d.speedSet && d.speed != am.Speed {
		speed = d.speed
	}
	if !s.listed || !s.changed && s.effort == am.Effort && speed == "" {
		return nil, nil
	}
	effort := s.effort
	if !spec.ChatModelLive && !slices.Contains(s.option.Efforts, effort) {
		// A speed alone keeps the level, or the model's default where it lacks it.
		effort = s.option.DefaultEffort
		if effort == "" && len(s.option.Efforts) != 0 {
			effort = s.option.Efforts[0]
		}
	}
	return nil, &Action{Kind: DoChatModelChoose, ID: s.model, Name: effort, Speed: speed}
}

// chatPickClose ends the picker as it closed: the draft goes but where the user
// dropped it (ADR-0113), and the picker starts afresh next time.
func chatPickClose(m *Model, p *ChatPane, name string) {
	if !p.pick.discard && chatCanSwitch(p) {
		commands, choose := chatPickPlan(p)
		if len(commands) != 0 {
			m.do(Action{Kind: DoChatCommand, Session: name, Commands: &commands})
		} else if choose != nil {
			choose.Session = name
			m.do(*choose)
		}
	}
	p.pick, p.orch, p.modelQuery = chatPickDraft{}, chatOrchDraft{}, ""
}

// chatPickTop says that a level is a top one, whose knob carries the flame (ADR-0113).
func chatPickTop(level string) bool { return level == "max" || level == proto.ChatEffortUltra }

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
	// Keyed: the bar's controls before it come and go (the hint to fill in a
	// suggestion, the mode), and by its place it would take the state of the send
	// button, its colors fading from that one's fill.
	b := ui.ButtonBase(c.Key("chat-picker")).Height(t.Height.Control).Shrink(1).MinWidth(0).Padding(0, t.Space(1.5), 0, t.Space(2.5)).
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
	var f chatPickFocus
	widget.Popover(c, b, &p.pickerOpen, func(panel ui.Element) { f = chatPickerPanel(c, t, m, p, name, panel) })
	// The keyboard goes into the picker as it opens, and to the search field as it
	// shows (ADR-0081, 0113): after the popover noted the focus it came with, to
	// give it back.
	switch {
	case f.searching && !p.searchShown:
		f.search.Focus()
	case f.hasCard && (!p.pick.focused || p.pick.back):
		f.card.Focus()
		p.pick.focused, p.pick.back = true, false
	case f.hasList && !f.searching && !p.pick.listed:
		// With no search field, the list holds the keyboard: Escape on it goes back.
		f.list.Focus()
	}
	p.pick.listed = f.hasList
	p.searchShown = f.searching
	if p.pick.was && !p.pickerOpen {
		chatPickClose(m, p, name)
	}
	p.pick.was = p.pickerOpen
}

// chatPickFocus is where the keyboard goes in the picker: the card's slider or its
// body, the list's search field or its body.
type chatPickFocus struct {
	card, search, list          ui.Element
	hasCard, searching, hasList bool
}

// chatPickerPanel builds the picker: its card, or the list of models it opened
// (ADR-0113). While nothing can go it shows why, all of it disabled. On the card,
// Escape drops the draft and closes it, and Enter closes it, which sends; on a
// list Escape goes back to the card.
func chatPickerPanel(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, panel ui.Element) (f chatPickFocus) {
	tx := locales.In(c.Locale())
	can := chatCanSwitch(p)
	panel.Width(t.Layout.MenuMin + t.Space(35)).Padding(t.Space(1)).Children(func() {
		// The body takes the keyboard where the card has no slider: Enter closes it
		// rather than open the list again from the model's button.
		body := ui.Column(c.Key("chat-pick-body")).Focusable().FocusRing(false).Children(func() {
			if !can {
				why := chatSendWord(tx, p.Send)
				if p.Send == ChatSendRunning {
					why = tx.ChatModelBusy()
				}
				para(c, why, t.Type.Small, t.Color.TextSecondary).Margin(t.Space(2), t.Space(2.5), t.Space(1), t.Space(2.5))
				chatPickLine(c, t)
			}
			if p.pick.page == chatPageCard {
				f.card, f.hasCard = chatPickCard(c, t, m, p, name, can)
			} else {
				f.search, f.searching = chatPickList(c, t, m, p, name, can)
			}
		})
		if f.hasCard && f.card == (ui.Element{}) {
			f.card = body
		}
		if p.pick.page != chatPageCard {
			f.list, f.hasList = body, true
		}
		if body.Shortcut(0, ui.KeyEscape) {
			if p.pick.page != chatPageCard {
				p.pick.page, p.pick.back, p.modelQuery = chatPageCard, true, ""
			} else {
				p.pick.discard, p.pickerOpen = true, false
			}
		} else if p.pick.page == chatPageCard && body.Shortcut(0, ui.KeyEnter) {
			p.pickerOpen = false
		}
	})
	return f
}

func chatPickLine(c *ui.Context, t *theme.Tokens) {
	ui.Box(c).Height(1).Shrink(0).Margin(t.Space(1), t.Space(1)).Background(t.Color.Hairline)
}

// chatPickCard builds the card (ADR-0113): the level in large type over the model,
// which opens the list; the slider; Claude's fast mode and Ultracode or Codex's
// speeds; and a line of what to know. It returns where the keyboard goes as it
// shows, its slider or none, and whether there is anything.
func chatPickCard(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, can bool) (focus ui.Element, ok bool) {
	tx := locales.In(c.Locale())
	am, spec := p.AgentModel, p.chatSpec()
	catalog, live := spec.ChatModelCatalog, spec.ChatModelLive
	inset := t.Space(2.5)
	if catalog && (p.ModelsLoading || len(p.ModelOptions) == 0 && !p.ModelMenuReady) {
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
				return focus, false // The reason already heads the panel.
			}
			status = tx.ChatModelConflict()
		}
		para(c, status, t.Type.Small, t.Color.TextMuted).Margin(t.Space(2), inset, t.Space(2), inset)
		return focus, false
	}
	if p.ModelConflict && am.ID != "" {
		// What the picker shows is the TUI's selection; it can be adopted here
		// as well as in the terminal (ADR-0080). It goes at once.
		told := chatModelName(am)
		if am.Effort != "" {
			told += " · " + textsafe.Line(am.Effort, chatModelMost)
		}
		adopt := !p.Sending && (can || p.Send == ChatModelConflict)
		if chatPickerRow(c, t, "adopt", tx.ChatModelAdopt(), told, adopt, false, inset) {
			p.pick.discard, p.pickerOpen = true, false
			m.do(Action{Kind: DoChatModelChoose, Session: name, ID: am.ID, Name: am.Effort})
		}
		chatPickLine(c, t)
	}
	enabled := can && !p.ModelConflict
	s := chatPickResolve(p)
	orch := chatPickOrch(p, s)
	if orch {
		chatOrchFit(p)
	}
	// The model's name: the alias chosen, else the agent's own.
	model := chatModelName(am)
	switch {
	case !catalog && s.model != "":
		model = chatModelLabel(tx, s.model)
	case catalog && s.listed:
		model = chatModelName(ChatModelState{ID: s.option.ID, Name: s.option.Name})
	}
	if model == "" {
		model = tx.ChatModel()
	}
	levels := len(s.efforts) >= 2 && !orch
	title, titleInk, sub := tx.ChatEffort(), t.Color.TextMuted, model
	switch {
	case !levels:
		title, titleInk, sub = model, t.Color.Text, tx.ChatModelChange()
	case s.effort == "auto" && !catalog:
		title, titleInk = tx.ChatEffortAuto(), t.Color.Text
	case slices.Contains(s.efforts, s.effort):
		title, titleInk = chatChoiceWord(tx, spec, s.effort), t.Color.Text
	case s.effort == "" && s.changed && live:
		title, titleInk = tx.ChatEffortAgentDefault(), t.Color.Text
	}
	commands, choose := chatPickPlan(p)
	changed := len(commands) != 0 || choose != nil
	var slider ui.Element
	hasSlider := false
	ui.Box(c).Margin(t.Space(2), 0, 0, 0).Children(func() {
		ui.Column(c).AlignItems(ui.Center).Gap(t.Space(.5)).Padding(0, t.Space(8)).Children(func() {
			text(c, title, t.Type.Heading, titleInk).SingleLine().Shrink(1).MinWidth(0)
			chatPickModelButton(c, t, "chat-pick-model", sub, tx.ChatModel()+" "+model, enabled, func() {
				p.pick.page = chatPageModels
			})
		})
		if changed {
			undo := ui.ButtonBase(c.Key("chat-pick-undo")).Absolute().Top(0).Right(t.Space(1)).
				Size(t.Height.Compact, t.Height.Compact).Radius(t.Radius.Md).Center().
				Label(tx.ChatPickerUndo()).Tooltip(tx.ChatPickerUndo()).TextColor(t.Color.TextSecondary)
			if undo.Hovered() {
				undo.Background(t.Color.StateHover)
			}
			undo.Children(func() { icons.Icon(c, icons.RotateCcw, t.Icon.Small) })
			if undo.Clicked() {
				page := p.pick.page
				p.pick = chatPickDraft{was: true, focused: true, back: true, page: page}
				p.orch = chatOrchDraft{}
				if spec.ChatModelRoles && am.ID == proto.ChatModelOrchestrator {
					chatOrchStart(p)
				}
			}
		}
	})
	if orch {
		slider, hasSlider = chatOrchRoles(c, t, p, enabled)
	} else if levels {
		ui.Row(c).Margin(t.Space(3), inset, 0, inset).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
			if !catalog {
				lead := widget.LevelLead(c.Key("chat-pick-auto"), tx.ChatEffortAuto(), s.effort == "auto", widget.Disabled(!enabled))
				if lead.Clicked() && enabled && s.effort != "auto" {
					p.pick.effort, p.pick.effortSet = "auto", true
				}
			}
			stops := make([]widget.SliderStop, len(s.efforts))
			for i, e := range s.efforts {
				stops[i] = widget.SliderStop{Label: chatChoiceWord(tx, spec, e), Top: chatPickTop(e)}
			}
			sel := slices.Index(s.efforts, s.effort) // Claude's auto is none of them
			slider = widget.LevelSlider(c.Key("chat-pick-levels"), &sel, stops, widget.Disabled(!enabled)).Label(tx.ChatEffort())
			hasSlider = true
			if slider.Changed() && enabled && sel >= 0 {
				p.pick.effort, p.pick.effortSet = s.efforts[sel], true
			}
		})
	} else if catalog && s.listed {
		text(c, tx.ChatModelOneLevel(), t.Type.Small, t.Color.TextMuted).Margin(t.Space(3), inset, 0, inset).AlignSelf(ui.Center)
	}
	if !catalog {
		// Fast mode bills at a higher rate and Claude keeps it for new sessions:
		// a switch of its own, not a step along the levels (ADR-0103).
		ui.Row(c).Margin(t.Space(3), inset, 0, inset).Gap(t.Space(1)).Justify(ui.Center).Children(func() {
			if chatChoiceToggle(c, t, "chat-pick-fast", tx.ChatFast(), tx.ChatFastNote(), s.fast, enabled) {
				p.pick.fast, p.pick.fastSet = !s.fast, true
			}
			if chatChoiceToggle(c, t, "chat-pick-ultracode", tx.ChatUltracode(), tx.ChatUltracodeNote(), s.ultracode, enabled) {
				p.pick.ultracode, p.pick.ultracodeSet = !s.ultracode, true
			}
		})
	} else if speeds := chatSpeeds(s.option.Tiers); !live && len(speeds) != 0 && !orch {
		// Codex's speed is a service tier of the model's (ADR-0103).
		labels := make([]string, len(speeds))
		for i, speed := range speeds {
			labels[i] = chatSpeedWord(tx, speed)
		}
		// At one address from frame to frame, for the indicator to slide (Segmented).
		sel := &p.pickSpeed
		*sel = slices.Index(speeds, s.speed)
		ui.Row(c).Margin(t.Space(3), inset, 0, inset).Justify(ui.Center).Children(func() {
			seg := widget.Segmented(c.Key("chat-pick-speeds"), sel, labels, widget.Disabled(!enabled), widget.Compact()).
				Label(tx.ChatSpeed()).Tooltip(tx.ChatSpeedNote())
			if seg.Changed() && enabled && *sel >= 0 {
				p.pick.speed, p.pick.speedSet = speeds[*sel], true
			}
		})
	}
	hint := ""
	switch {
	case !changed && orch:
		hint = tx.ChatModelOrchestratorNote()
	case !changed && !catalog:
		hint = tx.ChatModelSaved()
	case !changed && !live:
		hint = tx.ChatCodexModelSession()
	case changed:
		hint = tx.ChatPickerOnClose()
		note := ""
		switch {
		case !catalog && p.pick.effortSet && p.pick.effort == "max" && am.Effort != "max":
			note = tx.ChatPickerMaxNote()
		case !catalog && p.pick.ultracodeSet && p.pick.ultracode && !am.Ultracode:
			note = tx.ChatPickerUltracodeNote()
		case !catalog && p.pick.fastSet && p.pick.fast && am.Speed != chatSpeedClaudeFast,
			catalog && p.pick.speedSet && p.pick.speed != chatSpeedStandard && p.pick.speed != am.Speed:
			note = tx.ChatPickerRateNote()
		}
		if note != "" {
			hint = note + " · " + hint
		}
	}
	ui.Box(c).Height(t.Height.Chip).Margin(t.Space(2.5), inset, t.Space(1.5), inset).Center().Tooltip(hint).Children(func() {
		text(c, hint, t.Type.Caption, t.Color.TextMuted).SingleLine().Shrink(1).MinWidth(0)
	})
	if hasSlider && enabled {
		return slider, true
	}
	return ui.Element{}, true
}

// chatPickModelButton is the model under the level, which opens the list: its name
// and an arrow.
func chatPickModelButton(c *ui.Context, t *theme.Tokens, key, label, name string, can bool, open func()) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Disabled(!can).Height(t.Height.Compact).Shrink(1).MinWidth(0).
		Padding(0, t.Space(1.5), 0, t.Space(2)).Gap(t.Space(.5)).Radius(t.Radius.Md).AlignItems(ui.Center).
		Label(name).Transition(t.Motion.Colors())
	if !can {
		b.Opacity(t.Opacity.Disabled)
	} else if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	b.Children(func() {
		text(c, label, t.Type.Small, t.Color.TextSecondary).SingleLine().Shrink(1).MinWidth(0)
		icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
	})
	if b.Clicked() && can {
		open()
	}
	return b
}

// chatChoiceToggle is one of Claude's switches on the card, fast mode and Ultracode:
// a capsule on the slider's track, filled as its stretch while on (ADR-0113), with
// what it does as its tooltip. It reports a click.
func chatChoiceToggle(c *ui.Context, t *theme.Tokens, key, label, note string, on, can bool) bool {
	s := t.LevelSlider
	b := ui.ButtonBase(c.Key(key)).Height(t.Segmented.ItemHeight).Radius(t.Segmented.ItemHeight/2).Padding(0, t.Space(3)).
		AlignItems(ui.Center).Label(label).Tooltip(note).Disabled(!can).Transition(t.Motion.Colors())
	fg, bg := t.Color.TextSecondary, s.Track
	if on {
		fg, bg = s.Knob, s.Fill
	} else if b.Hovered() {
		fg = t.Color.Text
	}
	b.Background(bg)
	if !can {
		b.Opacity(t.Opacity.Disabled)
	}
	b.Children(func() { text(c, label, t.Type.Label, fg) })
	return b.Clicked() && can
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

// chatPickList builds the picker's list of models (ADR-0113): a way back to the
// card and a title, the search field over a long one (ADR-0081), the models with
// the chosen one ticked. A choice goes back to the card. The Orchestrator's roles
// list their candidates the same way. It returns the search field, and whether
// there is one.
func chatPickList(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, name string, can bool) (field ui.Element, search bool) {
	tx := locales.In(c.Locale())
	am, spec := p.AgentModel, p.chatSpec()
	live := spec.ChatModelLive
	inset := t.Space(2.5)
	enabled := can && !p.ModelConflict
	s := chatPickResolve(p)
	page := p.pick.page
	back := func() { p.pick.page, p.pick.back, p.modelQuery = chatPageCard, true, "" }
	title := tx.ChatModel()
	switch page {
	case chatPagePlanner:
		title = tx.ChatModelPlannerList()
	case chatPageExecutor:
		title = tx.ChatModelExecutorList()
	}
	ui.Row(c).Height(t.Height.Control).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Margin(0, 0, t.Space(1), 0).Children(func() {
		b := ui.ButtonBase(c.Key("chat-pick-back")).Size(t.Height.Control, t.Height.Control).Shrink(0).Radius(t.Radius.Md).
			Center().Label(tx.ChatPickerBack()).Tooltip(tx.ChatPickerBack()).TextColor(t.Color.TextSecondary)
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		b.Children(func() { icons.Icon(c, icons.ArrowLeft, t.Icon.Small) })
		if b.Clicked() {
			back()
		}
		text(c, title, t.Type.Label, t.Color.TextSecondary).SingleLine().Shrink(1).MinWidth(0)
	})
	if !spec.ChatModelCatalog {
		for _, alias := range chatModels {
			note := ""
			if alias == chatModels[0] {
				note = tx.ChatModelDefaultNote()
			}
			chosen := s.model == alias || s.model == "" && chatModelIs(am, alias)
			if chatPickerRow(c, t, alias, chatModelLabel(tx, alias), note, enabled, chosen, inset) {
				p.pick.model, p.pick.modelSet = alias, true
				back()
			}
		}
		return field, false
	}
	options, chosen := p.ModelOptions, s.model
	var role *proto.ChatModelRole
	if page != chatPageModels && p.ModelRoles != nil {
		options, role = p.ModelRoles.Planners, &p.orch.planner
		if page == chatPageExecutor {
			options, role = p.ModelRoles.Executors, &p.orch.executor
		}
		chosen = role.ID
	}
	pick := func(option proto.ChatModelOption) {
		switch {
		case role != nil:
			*role = chatOrchRole(proto.ChatModelRole{ID: option.ID, Effort: role.Effort}, options)
		case spec.ChatModelRoles && option.ID == proto.ChatModelOrchestrator:
			// Its roles show on the card; they go as the picker closes (ADR-0090).
			p.pick.model, p.pick.modelSet = option.ID, true
			if !p.orch.on {
				chatOrchStart(p)
			}
		default:
			p.pick.model, p.pick.modelSet, p.orch.on = option.ID, true, false
			// The level follows the model, as resolved.
			p.pick.effort, p.pick.effortSet = "", false
		}
		back()
	}
	search = len(options) > chatModelSearchMore && !p.ModelConflict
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
	groups, many := chatModelGroups(options, live && role == nil, query)
	if search && field.Submitted() && enabled {
		// Enter takes the first match that is a change.
	first:
		for _, g := range groups {
			for _, option := range g.options {
				if option.ID != chosen {
					pick(option)
					break first
				}
			}
		}
	}
	rows := float32(chatModelSearchMore)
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
				label := chatModelName(ChatModelState{ID: option.ID, Name: option.Name})
				if chatPickerRow(c, t, option.ID, label, "", enabled, option.ID == chosen, inset) {
					pick(option)
				}
			}
		}
	})
	if role == nil && p.ModelMenuReady && chatPickerRow(c, t, "native-menu", tx.ChatModelNativeMenu(), "", can, false, inset) {
		p.pick.discard, p.pickerOpen = true, false
		m.do(Action{Kind: DoChatModelMenu, Session: name})
	}
	return field, search
}
