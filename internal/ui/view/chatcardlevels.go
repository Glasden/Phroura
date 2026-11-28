package view

import (
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// How much of the cards of the agents a conversation hands work to the Chat shows
// (ADR-0060, DESIGN §9.20): native subagents' and workflows' (ADR-0044, 0046) and
// delegations' (ADR-0045), each as the settings say. Compact is a card folded to its
// head and the line of it that matters, full is the card open, and a chevron at the
// end of each card's head goes from one to the other; a line stands for the cards
// of a segment or a notice, and opens into them. What the user opened and folded is
// kept by the card, in memory, till the levels change.

// ChatCards is how much of a card shows unless the user opened or folded it.
type ChatCards int

const (
	ChatCardsHidden ChatCards = iota
	ChatCardsLine
	ChatCardsCompact
	ChatCardsFull
)

// ChatAgentCardChoices and ChatDelegationCardChoices are the levels the settings
// offer for native subagents' and workflows' cards and for delegations', in their
// controls' order, of which DefaultAgentCards and DefaultDelegationCards are the
// defaults' places. Delegations' are never hidden: what Phroura measured of a round
// stays in sight.
var (
	ChatAgentCardChoices      = [...]ChatCards{ChatCardsHidden, ChatCardsLine, ChatCardsCompact, ChatCardsFull}
	ChatDelegationCardChoices = [...]ChatCards{ChatCardsLine, ChatCardsCompact, ChatCardsFull}
)

const (
	DefaultAgentCards      = 1
	DefaultDelegationCards = 1
)

// AgentCards is the level of native subagents' and workflows' cards; one out of
// range is the default.
func (s *Settings) AgentCards() ChatCards {
	if s.ChatAgentCards < 0 || s.ChatAgentCards >= len(ChatAgentCardChoices) {
		return ChatAgentCardChoices[DefaultAgentCards]
	}
	return ChatAgentCardChoices[s.ChatAgentCards]
}

// DelegationCards is the level of delegations' cards; one out of range is the
// default.
func (s *Settings) DelegationCards() ChatCards {
	if s.ChatDelegationCards < 0 || s.ChatDelegationCards >= len(ChatDelegationCardChoices) {
		return ChatDelegationCardChoices[DefaultDelegationCards]
	}
	return ChatDelegationCardChoices[s.ChatDelegationCards]
}

// chatCardsFull are the settings' places of both full levels.
func chatCardsFull() (agents, dels int) {
	return slices.Index(ChatAgentCardChoices[:], ChatCardsFull), slices.Index(ChatDelegationCardChoices[:], ChatCardsFull)
}

// chatCardLevels are the levels a pane draws its cards at.
type chatCardLevels struct{ agents, dels ChatCards }

// SetCardLevels takes the levels the settings say, which the view gives the pane
// each frame: as they change, what the user opened and folded is forgotten.
func (p *ChatPane) SetCardLevels(agents, dels ChatCards) {
	if l := (chatCardLevels{agents, dels}); p.levels != l {
		p.levels, p.cardFolds = l, nil
	}
}

// agentsShownIn are agentsIn as far as they show: none where their cards are hidden.
func (p *ChatPane) agentsShownIn(from, to int) chatAgentsAt {
	if p.levels.agents == ChatCardsHidden {
		return chatAgentsAt{}
	}
	return p.agentsIn(from, to)
}

// cardOpen says that the card or line of key is open: as the user left it, else def.
func (p *ChatPane) cardOpen(key string, def bool) bool {
	if open, ok := p.cardFolds[key]; ok {
		return open
	}
	return def
}

func (p *ChatPane) setCardOpen(key string, open bool) {
	if p.cardFolds == nil {
		p.cardFolds = map[string]bool{}
	}
	p.cardFolds[key] = open
}

// chatCardFold is how a card stands: open or folded to its head, how far it has
// moved, and whether it is to come into view as it opens.
type chatCardFold struct {
	key      string
	open     bool
	progress float32
	reveal   *bool
}

// cardFold is how card, of key, stands, open by default where def says so.
func (p *ChatPane) cardFold(t *theme.Tokens, card ui.Element, key string, def bool) chatCardFold {
	open := p.cardOpen(key, def)
	return chatCardFold{key: key, open: open,
		progress: card.AnimateTo("fold", chatB2F(open), ui.Animation{Duration: t.Motion.Base.Duration, Ease: t.Motion.Base.Ease}),
		// Not "reveal": a result's toggle keeps its own under that name on the card.
		reveal: ui.Local(card, "foldReveal", func() bool { return false })}
}

// chatCardChevron builds the button at the end of a card's head that opens the card
// whole or folds it to its head, its chevron turned as far as it is open, and keeps
// what the user chose.
func chatCardChevron(c *ui.Context, t *theme.Tokens, p *ChatPane, f *chatCardFold) {
	tx := locales.In(c.Locale())
	label := tx.ChatCardOpen()
	if f.open {
		label = tx.ChatCardFold()
	}
	b := ui.ButtonBase(c).Size(t.Height.Compact, t.Height.Compact).Shrink(0).Margin(0, 0, 0, -t.Space(1.5)).
		Justify(ui.Center).AlignItems(ui.Center).Radius(t.Radius.Sm).Label(label).Tooltip(label).
		Role(ui.RoleDisclosure).Expanded(f.open)
	if b.Hovered() || b.Focused() {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		p.setCardOpen(f.key, !f.open)
		*f.reveal = !f.open
		// The card moves from the next frame, which nothing else may ask for.
		c.After(time.Millisecond)
	}
	b.Children(func() {
		ui.Box(c).Shrink(0).TextColor(t.Color.TextMuted).Children(func() {
			icons.Icon(c, icons.ChevronDown, t.Icon.Small).Rotate(180 * f.progress)
		})
	})
}

// chatCardBody builds what a card holds under its head: compact, the line of it that
// matters, while it is folded; body, the rest, growing into view and back over
// Motion.Base as it opens and folds, at once where motion is reduced, the card
// coming into view as the user opens it, as the folds in it do (chatRest).
func chatCardBody(c *ui.Context, card ui.Element, f chatCardFold, compact, body func()) {
	if !f.open && f.progress == 0 {
		if compact != nil {
			compact()
		}
		return
	}
	clip := ui.Column(c).Shrink(0)
	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column(c).Shrink(0)
		inner.Children(body)
	})
	if f.progress < 1 {
		clip.ClipY().Height(f.progress * inner.LayoutBounds().H)
	}
	if *f.reveal {
		card.ScrollIntoView()
		*f.reveal = f.progress < 1
	}
}

// chatNames joins the names of a line's agents as the language does: up to three,
// else the first two and how many more there are.
func chatNames(tx locales.Messages, names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return tx.ChatCardsNames2(names[0], names[1])
	case 3:
		return tx.ChatCardsNames3(names[0], names[1], names[2])
	}
	return tx.ChatCardsNamesMore(names[0], names[1], len(names)-2)
}

// chatAddMark adds n to the marks of a line, once.
func chatAddMark(marks []icons.Name, n icons.Name) []icons.Name {
	if slices.Contains(marks, n) {
		return marks
	}
	return append(marks, n)
}

// chatStateGroup is the agents of a line that stand alike: how the first of them
// says it, how several say it, how many there are, and where the group goes, those
// that wait on the user first, then those at work, then those that went wrong.
type chatStateGroup struct {
	key       string
	rank      int
	one, many chatRoundState
	n         int
}

// chatStateTally gathers the states of a line's agents into their groups.
type chatStateTally []chatStateGroup

func (g *chatStateTally) add(key string, rank int, one, many chatRoundState) {
	for i := range *g {
		if (*g)[i].key == key {
			(*g)[i].n++
			return
		}
	}
	*g = append(*g, chatStateGroup{key: key, rank: rank, one: one, many: many, n: 1})
}

// parts are what the line says of the groups: one group as its agents say it, its
// only agent with all it says (a round's time at work); several, each with how many
// stand so. counted counts even one group, for a line that names nobody.
func (g chatStateTally) parts(tx locales.Messages, counted bool) []chatRoundState {
	groups := slices.Clone(g)
	slices.SortStableFunc(groups, func(a, b chatStateGroup) int { return a.rank - b.rank })
	if len(groups) == 1 && !counted {
		if groups[0].n == 1 {
			return []chatRoundState{groups[0].one}
		}
		return []chatRoundState{groups[0].many}
	}
	out := make([]chatRoundState, len(groups))
	for i, gr := range groups {
		out[i] = gr.many
		out[i].word = tx.ChatCardsCount(gr.many.word, gr.n)
	}
	return out
}

// chatAgentStatePart is a native agent's state as a part of a line: its word, after
// a spinner while it runs or a cross where it failed, as its row says it.
func chatAgentStatePart(t *theme.Tokens, tx locales.Messages, state string, flow bool) chatRoundState {
	s := chatRoundState{word: chatAgentStateWord(tx, state, flow), col: t.Color.TextMuted}
	switch state {
	case proto.ChatAgentRunning:
		s.spin = true
	case proto.ChatAgentFailed:
		s.col, s.mark = t.Color.Danger, icons.CircleX
	}
	return s
}

// chatAgentStateRank orders native agents' states on a line.
func chatAgentStateRank(state string) int {
	switch state {
	case proto.ChatAgentRunning, proto.ChatAgentIdle:
		return 0
	case proto.ChatAgentFailed:
		return 1
	}
	return 2
}

// chatRoundStateGroup is how a round stands as a group of a line: the key it goes by,
// where it goes, and its state as several say it, a round at work without its time.
func chatRoundStateGroup(t *theme.Tokens, tx locales.Messages, r *proto.ChatDelegation, s chatRoundState) (string, int, chatRoundState) {
	many := s
	switch {
	case r.Verdict == proto.VerdictNeedsUser:
		return "needs", 0, many
	case r.Verdict == proto.VerdictWorking:
		many.word = tx.ChatTurnWorking()
		return "working", 1, many
	case chatAwaitingChecks(r) && r.Checking:
		return "checking", 1, many
	case chatAwaitingChecks(r):
		return "awaiting", 1, many
	}
	switch s.review {
	case "":
	case chatReviewAwaiting, chatReviewRunning:
		return "r:" + s.review, 1, many
	case proto.ReviewPass:
		return "r:" + s.review, 3, many
	default:
		return "r:" + s.review, 2, many
	}
	switch r.Verdict {
	case proto.VerdictCrashed, proto.VerdictUnmet, proto.VerdictFailed:
		return "v:" + r.Verdict, 2, many
	}
	return "v:" + r.Verdict, 3, many
}

// chatStateParts builds the parts of a line's state, " · " between them; still has
// a spinner stand still, nothing saying that it still runs.
func chatStateParts(c *ui.Context, t *theme.Tokens, parts []chatRoundState, still bool) {
	for i, s := range parts {
		if i > 0 {
			text(c, "·", t.Type.Small, t.Color.TextMuted).Shrink(0)
		}
		ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
			switch {
			case s.spin:
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, still)
			case s.needs:
				dot(c, t.Space(2), t.Color.AccentDot)
			case s.mark != 0:
				icon(c, s.mark, t.Icon.Small, s.col)
			}
			text(c, s.word, t.Type.Small, s.col)
		})
	}
}

// chatStateWords says the parts of a line's state as words, for its label.
func chatStateWords(parts []chatRoundState) string {
	words := make([]string, len(parts))
	for i, s := range parts {
		words[i] = s.word
	}
	return chatJoin(words...)
}

// chatLineItem is an agent a line names with how it stands: a line where work came
// back says each one's result after its name.
type chatLineItem struct {
	name  string
	state []chatRoundState
}

// chatCardsLine is a line in place of cards: the marks of the kinds of agents in it;
// either their names and what happened to them, with their state at its end, or each
// of them with its own state (items), or, more than a line names, the states counted.
type chatCardsLine struct {
	key   string
	marks []icons.Name
	names string
	verb  string
	items []chatLineItem
	state []chatRoundState
	// end has the state at the line's end rather than after its words.
	end   bool
	still bool
}

// label is what the line says, for assistive technology and the tests.
func (l *chatCardsLine) label(tx locales.Messages) string {
	if l.verb != "" {
		return tx.ChatCardsStartedLabel(l.names, chatStateWords(l.state))
	}
	var parts []string
	for _, it := range l.items {
		parts = append(parts, it.name+" "+chatStateWords(it.state))
	}
	if len(parts) == 0 {
		return chatStateWords(l.state)
	}
	return chatJoin(parts...)
}

// chatCardsFold builds a line that stands for cards (ADR-0060): a fold, as a
// segment's line is, which opens into them, body.
func chatCardsFold(c *ui.Context, t *theme.Tokens, p *ChatPane, l chatCardsLine, body func()) {
	tx := locales.In(c.Locale())
	open := p.cardOpen(l.key, false)
	if chatDisclose(c, t, chatDisclosure{
		label: l.label(tx),
		open:  open,
		head: func(progress float32, near bool) {
			name := t.Color.TextSecondary
			if near {
				name = t.Color.Text
			}
			ui.Row(c).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
				for _, n := range l.marks {
					icon(c, n, t.Icon.Small, t.Color.TextMuted)
				}
			})
			if l.names != "" {
				text(c, l.names, t.Type.Small, name).Shrink(1).MinWidth(0)
			}
			for i, it := range l.items {
				if i > 0 {
					text(c, "·", t.Type.Small, t.Color.TextMuted).Shrink(0)
				}
				text(c, it.name, t.Type.Small, name).Shrink(1).MinWidth(0)
				chatStateParts(c, t, it.state, l.still)
			}
			if l.verb != "" {
				text(c, l.verb, t.Type.Small, t.Color.TextMuted).Shrink(0)
			}
			if !l.end {
				chatStateParts(c, t, l.state, l.still)
			}
			chatChevron(c, t, progress, true)
			if l.end {
				grow(c)
				chatStateParts(c, t, l.state, l.still)
			}
		},
		body: body,
	}) {
		p.setCardOpen(l.key, !open)
	}
}

// chatAgentsLine is the line of the native subagents, workflows and swarms a
// segment's calls started: their marks and names, that they started, and how they
// stand, counted by state where they stand apart. The subagents they started in
// turn are in none.
func chatAgentsLine(t *theme.Tokens, tx locales.Messages, p *ChatPane, key string, at chatAgentsAt) chatCardsLine {
	subs, flows := at.subs, at.flows
	l := chatCardsLine{key: key, verb: tx.ChatCardsStarted(), end: true, still: !p.agents.live}
	var names []string
	var tally chatStateTally
	flowsOnly := len(subs) == 0
	for _, i := range subs {
		s := &p.agents.subs[i]
		l.marks = chatAddMark(l.marks, icons.Bot)
		name, _ := chatSubagentName(tx, s)
		names = append(names, name)
		tally.add(s.State, chatAgentStateRank(s.State), chatAgentStatePart(t, tx, s.State, false), chatAgentStatePart(t, tx, s.State, false))
	}
	for _, i := range flows {
		w := &p.agents.flows[i]
		l.marks = chatAddMark(l.marks, icons.Workflow)
		name := w.Name
		if name == "" {
			name = tx.ChatItemWorkflow()
		}
		names = append(names, name)
		// Several that failed say it as subagents do, unless they are workflows alone.
		tally.add(w.State, chatAgentStateRank(w.State), chatAgentStatePart(t, tx, w.State, true), chatAgentStatePart(t, tx, w.State, flowsOnly))
	}
	for _, i := range at.swarms {
		sw := &p.agents.swarms[i]
		l.marks = chatAddMark(l.marks, icons.MessagesSquare)
		names = append(names, chatSwarmName(tx, sw))
		tally.add(sw.State, chatAgentStateRank(sw.State), chatAgentStatePart(t, tx, sw.State, true), chatAgentStatePart(t, tx, sw.State, flowsOnly))
	}
	l.names, l.state = chatNames(tx, names), tally.parts(tx, false)
	return l
}

// chatDelegationsLine is the line of the rounds dels a segment's calls started: the
// marks of the agents they run, their names, that they started, and how they stand.
func chatDelegationsLine(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, key string, dels []int) chatCardsLine {
	l := chatCardsLine{key: key, verb: tx.ChatCardsStarted(), end: true, still: !p.dels.live}
	var names []string
	var tally chatStateTally
	for _, i := range dels {
		r := &p.dels.rounds[i]
		l.marks = chatAddMark(l.marks, chatKindMark(r.Kind))
		names = append(names, r.Name)
		s := chatRoundStateOf(c, t, tx, &p.dels, r)
		k, rank, many := chatRoundStateGroup(t, tx, r, s)
		tally.add(k, rank, s, many)
	}
	l.names, l.state = chatNames(tx, names), tally.parts(tx, false)
	return l
}

// chatCardsLineMost is how many agents a line where work came back names, each with
// its own result: past it, it counts them by result.
const chatCardsLineMost = 3

// chatResultsLine is the line of the rounds a notice brought back: each round's name
// and verdict, or, more than the line names, the verdicts counted.
func chatResultsLine(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, key string, rounds []int) chatCardsLine {
	l := chatCardsLine{key: key, still: !p.dels.live}
	var tally chatStateTally
	for _, i := range rounds {
		r := &p.dels.rounds[i]
		l.marks = chatAddMark(l.marks, chatKindMark(r.Kind))
		s := chatRoundStateOf(c, t, tx, &p.dels, r)
		k, rank, many := chatRoundStateGroup(t, tx, r, s)
		tally.add(k, rank, s, many)
		l.items = append(l.items, chatLineItem{name: r.Name, state: []chatRoundState{s}})
	}
	if len(l.items) > chatCardsLineMost {
		l.items, l.state = nil, tally.parts(tx, true)
	}
	return l
}

// chatNativeResultLine is the line of what a native subagent or a workflow reported:
// its mark, its name and how it ended, and how many of a workflow's agents failed.
func chatNativeResultLine(t *theme.Tokens, tx locales.Messages, key string, it *ChatItem, sub *proto.ChatSubagent, flow *proto.ChatWorkflow) chatCardsLine {
	who, mark := it.Text, icons.Bot
	switch {
	case sub != nil:
		who, _ = chatSubagentName(tx, sub)
	case flow != nil:
		mark, who = icons.Workflow, flow.Name
		if who == "" {
			who = tx.ChatItemWorkflow()
		}
	}
	word, col, failed := chatTaskStateWord(t, tx, ChatTask(it).Status, flow != nil)
	s := chatRoundState{word: word, col: col}
	if failed {
		s.mark = icons.CircleX
	}
	state := []chatRoundState{s}
	if flow != nil {
		bad := 0
		for _, a := range flow.Agents {
			if a.State == proto.ChatAgentFailed {
				bad++
			}
		}
		if bad > 0 {
			state = append(state, chatRoundState{word: tx.ChatResultFailedAgents(bad), col: t.Color.Danger})
		}
	}
	return chatCardsLine{key: key, marks: []icons.Name{mark}, items: []chatLineItem{{name: who, state: state}}}
}

// chatResultFacts builds the line a round's result card keeps folded: what Phroura
// measured, the checks that passed and failed and what the round changed; nothing
// where it measured nothing yet.
func chatResultFacts(c *ui.Context, t *theme.Tokens, tx locales.Messages, r *proto.ChatDelegation) {
	passed, failed := 0, 0
	for _, res := range r.CheckResults {
		if res.Exit != 0 || res.TimedOut {
			failed++
		} else {
			passed++
		}
	}
	ch := r.Changes
	if passed+failed == 0 && ch == nil {
		return
	}
	chatRule(c, t)
	ui.Row(c.Key("facts")).Shrink(0).Padding(t.Space(2), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
		if passed+failed > 0 {
			ui.Row(c).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Label(tx.ChatCardsChecks(passed, failed)).Children(func() {
				count := func(n icons.Name, col ui.Color, k int) {
					ui.Row(c).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
						icon(c, n, t.Icon.Small, col)
						text(c, strconv.Itoa(k), t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
					})
				}
				if passed > 0 {
					count(icons.CircleCheck, t.Color.Success, passed)
				}
				if failed > 0 {
					count(icons.CircleX, t.Color.Danger, failed)
				}
			})
		}
		if ch == nil {
			return
		}
		added, removed, counted := chatChangeTotals(ch)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
			if n := len(ch.Files) + ch.More; n == 0 {
				text(c, tx.ChatDelegationNoChanges(), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			} else {
				text(c, tx.ChatDelegationChanged(n), t.Type.Small, t.Color.TextSecondary).Shrink(0)
				if counted {
					chatChangeCounts(c, t, added, removed)
				}
			}
			if k := len(ch.Outside) + ch.OutsideMore; k > 0 {
				text(c, tx.ChatDelegationOutside(k), t.Type.Small, t.Color.Warning).Shrink(0)
			}
			if ch.Commits > 0 {
				text(c, tx.ChatDelegationCommits(ch.Commits), t.Type.Small, t.Color.TextSecondary).Shrink(0)
			}
		})
	})
}
