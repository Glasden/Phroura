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

// A session's subagents tab and the chip on its stack's bar (ADR-0067) say what
// the conversation's own subagents, workflows and delegations are doing now, from a
// snapshot of their own (protocol §6.25): the Chat's cards stay with their turns.
// Only the user opens the tab, from the chip, a subagent of the Chat or the palette
// (AGENTS.md invariant 4); the record of a subagent opens in it.

// AgentsTab is a session's subagents tab: whose, and the workflows the user
// unfolded (true) or folded, by their runs. The rest are unfolded while they run.
type AgentsTab struct {
	Session string
	folds   map[string]bool
}

// chatBoard is the snapshot of subagents.changed a pane holds, made safe to show as
// the Chat's own are. got says that one came since the pane was made or forgot it:
// before then the tab says that it is reading. at is when it came, which what runs
// counts its time to while no subscription stands behind it.
type chatBoard struct {
	agents chatAgents
	dels   chatDels
	got    bool
	at     time.Time
}

// SetBoard takes the server's snapshot in place of what the pane had; nil is none.
func (p *ChatPane) SetBoard(a *proto.ChatAgents, d *proto.ChatDelegations) {
	p.board = chatBoard{agents: chatAgentsOf(a), dels: chatDelsOf(d), got: true, at: time.Now()}
}

// PauseBoard says that no subscription stands behind the snapshot any more: it
// stays as it was last told, and nothing in it turns or counts.
func (p *ChatPane) PauseBoard() { p.board.agents.live, p.board.dels.live = false, false }

// ForgetBoard lets go of the snapshot, as the conversation changes.
func (p *ChatPane) ForgetBoard() { p.board = chatBoard{} }

// Board is the snapshot the pane holds and whether one came, for tests and the app.
func (p *ChatPane) Board() (proto.ChatAgents, proto.ChatDelegations, bool) {
	return proto.ChatAgents{Subagents: p.board.agents.subs, Workflows: p.board.agents.flows},
		proto.ChatDelegations{Rounds: p.board.dels.rounds}, p.board.got
}

// boardKind is what a row of the tab stands for.
type boardKind int

const (
	boardSub boardKind = iota
	boardFlow
	boardRound
	boardSwarm
)

// boardItem is a row of the tab's list at its top level: a subagent no other
// started, a workflow, or a delegation's latest round, by its index in the
// snapshot. at is what it sorts by: when it started while it runs, else when it
// ended.
type boardItem struct {
	kind boardKind
	i    int
	at   time.Time
}

// boardItems are the tab's two groups, the latest first in each, and what the
// chip says of them: how many wait on the user, whether any of what runs is at work
// rather than standing by, and the marks of what there is.
type boardItems struct {
	running, ended []boardItem
	needs          int
	working        bool
	marks          []icons.Name
	// blocks are, by a review's latest round, the latest rounds of the blocks it
	// holds: their rows lie under its (ADR-0129).
	blocks map[int][]int
}

// items works out the tab's rows. A subagent another started lies under it, in its
// group, and counts for nothing; a delegation counts once by its name, as its
// latest round.
func (b *chatBoard) items() boardItems {
	var out boardItems
	add := func(it boardItem, running bool) {
		if running {
			out.running = append(out.running, it)
		} else {
			out.ended = append(out.ended, it)
		}
	}
	g := &b.agents
	ids := make(map[string]bool, len(g.subs))
	for _, s := range g.subs {
		ids[s.ID] = true
	}
	subs := false
	for i := range g.subs {
		s := &g.subs[i]
		if s.Parent != "" && ids[s.Parent] {
			continue
		}
		subs = true
		running := s.State == proto.ChatAgentRunning
		out.working = out.working || running
		add(boardItem{kind: boardSub, i: i, at: boardAt(running, s.StartedAt, s.EndedAt)}, running)
	}
	for i := range g.flows {
		w := &g.flows[i]
		running := w.State == proto.ChatAgentRunning
		out.working = out.working || running
		add(boardItem{kind: boardFlow, i: i, at: boardAt(running, w.StartedAt, w.EndedAt)}, running)
	}
	// A swarm standing by hasn't ended: it waits for posts (ADR-0110 §5).
	for i := range g.swarms {
		sw := &g.swarms[i]
		running := sw.State == proto.ChatAgentRunning || sw.State == proto.ChatAgentIdle
		out.working = out.working || sw.State == proto.ChatAgentRunning
		add(boardItem{kind: boardSwarm, i: i, at: boardAt(running, sw.StartedAt, sw.EndedAt)}, running)
	}
	// A delegation's latest round is the one of its name that started last: a name
	// delegated again after its last delegation closed starts over at round 1
	// (ADR-0077). The rounds come in the order they were created, to the second; of
	// two in the same second, startedAt tells.
	latest := map[string]int{}
	var names []string
	for i, r := range b.dels.rounds {
		j, ok := latest[r.Name]
		if !ok {
			names = append(names, r.Name)
		}
		if !ok || !boardTime(r.StartedAt).Before(boardTime(b.dels.rounds[j].StartedAt)) {
			latest[r.Name] = i
		}
	}
	// A block whose review has a round lies under the review's row, which runs while
	// any of them does and sorts by the latest of them.
	type roundGroup struct {
		running bool
		at      time.Time
	}
	groups := map[int]*roundGroup{}
	var tops []int
	newest, mark := time.Time{}, icons.Name(0)
	for _, name := range names {
		i := latest[name]
		r := &b.dels.rounds[i]
		running := boardRoundRunning(r)
		out.working = out.working || running
		// Held for a review that hasn't reported, a block's work isn't over.
		running = running || boardInReview(&b.dels, r)
		if r.Verdict == proto.VerdictNeedsUser {
			out.needs++
		}
		started := boardTime(r.StartedAt)
		if mark == 0 || started.After(newest) {
			newest, mark = started, chatKindMark(r.Kind)
		}
		at := started
		if !running {
			if settled := boardTime(r.SettledAt); !settled.IsZero() {
				at = settled
			}
		}
		top := i
		if j, ok := latest[r.ReviewedBy]; ok && r.ReviewedBy != r.Name && len(b.dels.rounds[j].Reviews) > 0 {
			top = j
			if out.blocks == nil {
				out.blocks = map[int][]int{}
			}
			out.blocks[j] = append(out.blocks[j], i)
		}
		g, ok := groups[top]
		if !ok {
			g = &roundGroup{}
			groups[top] = g
			tops = append(tops, top)
		}
		if running && !g.running {
			g.running, g.at = true, time.Time{}
		}
		if running == g.running && at.After(g.at) {
			g.at = at
		}
	}
	for _, i := range tops {
		add(boardItem{kind: boardRound, i: i, at: groups[i].at}, groups[i].running)
	}
	latestFirst := func(a, b boardItem) int {
		switch {
		case a.at.Equal(b.at):
			return 0
		case a.at.IsZero():
			return 1
		case b.at.IsZero():
			return -1
		}
		return b.at.Compare(a.at)
	}
	slices.SortStableFunc(out.running, latestFirst)
	slices.SortStableFunc(out.ended, latestFirst)
	if subs {
		out.marks = append(out.marks, icons.Bot)
	}
	if len(g.flows) > 0 {
		out.marks = append(out.marks, icons.Workflow)
	}
	if len(g.swarms) > 0 {
		out.marks = append(out.marks, icons.MessagesSquare)
	}
	if mark != 0 {
		out.marks = append(out.marks, mark)
	}
	return out
}

// boardRoundRunning says that a round is not over: at work, waiting on the user,
// or its checks yet to run.
func boardRoundRunning(r *proto.ChatDelegation) bool {
	return r.Verdict == proto.VerdictWorking || r.Verdict == proto.VerdictNeedsUser || chatAwaitingChecks(r)
}

// boardInReview says that block round r is held for a review that hasn't reported
// yet, or hasn't started (ADR-0129).
func boardInReview(g *chatDels, r *proto.ChatDelegation) bool {
	if !chatHeld(r) {
		return false
	}
	rv := g.reviewOf(r)
	return rv == nil || boardRoundRunning(rv)
}

// boardAt is when an item sorts by: its start while it runs, else its end, or its
// start where the end isn't known.
func boardAt(running bool, started, ended string) time.Time {
	if !running {
		if t, ok := proto.ParseChatAgentTime(ended); ok {
			return t
		}
	}
	t, _ := proto.ParseChatAgentTime(started)
	return t
}

// boardTime reads a round's time, zero where it says none that reads.
func boardTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// agentsView builds a session's subagents tab: the record of the subagent the user
// opened, or the list.
func agentsView(c *ui.Context, t *theme.Tokens, m *Model, id string, a *AgentsTab) {
	tx := locales.In(c.Locale())
	p := m.Chats[a.Session]
	switch {
	case p == nil:
		empty(c, t, icons.Bot, tx.AgentsNoChatTitle(), tx.AgentsNoChatDesc(), "", nil)
	case p.Sub != nil && p.Sub.Pane != nil:
		agentsRecord(c, t, m, a, p)
	case p.SwarmBoard != nil:
		agentsSwarmBoard(c, t, m, a, p)
	case !p.board.got:
		ui.Column(c).Fill().Center().Children(func() { text(c, tx.AgentsLoading(), t.Type.Small, t.Color.TextMuted) })
	default:
		agentsList(c, t, m, a, p)
	}
}

// agentsList builds the tab's list in its two groups, what runs and what ended,
// the latest first in each.
func agentsList(c *ui.Context, t *theme.Tokens, m *Model, a *AgentsTab, p *ChatPane) {
	tx := locales.In(c.Locale())
	b := &p.board
	items := b.items()
	bl := p.blockedAt()
	if len(items.running)+len(items.ended) == 0 && len(bl.unmatched) == 0 {
		empty(c, t, icons.Bot, tx.AgentsEmptyTitle(), tx.AgentsEmptyDesc(), "", nil)
		return
	}
	ui.Scroll(c.Key("agents")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		ui.Column(c).Padding(theme.Space(2)).Gap(theme.Space(.5)).Children(func() {
			// What waits for approval and matches no row is the session's (ADR-0110 §7).
			if len(bl.unmatched) > 0 {
				ui.Row(c.Key("approval")).Height(t.Height.MenuRow).Shrink(0).Padding(0, theme.Space(2)).Gap(theme.Space(2)).
					AlignItems(ui.Center).Children(func() {
					dot(c, theme.Space(2), t.Color.AccentDot)
					text(c, tx.AgentsApprovalUnmatched(), t.Type.Small, t.Color.AccentInk).Shrink(1).MinWidth(0)
				})
			}
			for _, g := range []struct {
				title string
				items []boardItem
			}{{tx.AgentsRunning(len(items.running)), items.running}, {tx.AgentsEnded(len(items.ended)), items.ended}} {
				text(c, g.title, t.Type.Caption, t.Color.TextMuted).Shrink(0).
					Padding(theme.Space(2), theme.Space(2), theme.Space(1), theme.Space(2))
				for _, it := range g.items {
					switch it.kind {
					case boardSub:
						agentsSubRows(c, t, m, a.Session, b, &bl, it.i, 0)
					case boardFlow:
						agentsFlowRows(c, t, m, a, b, &bl, it.i)
					case boardSwarm:
						agentsSwarmRows(c, t, m, a, b, &bl, it.i)
					case boardRound:
						agentsReviewRows(c, t, m, a, b, items.blocks[it.i], it.i)
					}
				}
			}
		})
	})
}

// agentsLine is what a row of the tab shows: its mark, what it is called and what
// follows of what it is, how far it lies in, and, for a workflow's, whether it is
// unfolded. label is what assistive technology hears of it, tip its tooltip: one
// without does nothing as it is clicked.
type agentsLine struct {
	mark        icons.Name
	name, about string
	label, tip  string
	inset       float32
	flow, open  bool
}

// agentsRow builds a row of the tab, a menu's row tall: end builds its end, how it
// stands. It reports a click on it.
func agentsRow(c *ui.Context, t *theme.Tokens, l agentsLine, end func()) bool {
	var row ui.Element
	if l.tip != "" {
		row = ui.ButtonBase(c).Tooltip(l.tip)
	} else {
		row = ui.Row(c)
	}
	row.Height(t.Height.MenuRow).Shrink(0).Margin(0, 0, 0, l.inset).Padding(0, theme.Space(2)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Radius(t.Radius.Md).Label(l.label)
	near := l.tip != "" && (row.Hovered() || row.Focused())
	if near {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		if l.flow {
			chevron := icons.ChevronRight
			if l.open {
				chevron = icons.ChevronDown
			}
			icon(c, chevron, t.Icon.Small, t.Color.TextMuted).Shrink(0)
		}
		icon(c, l.mark, t.Icon.Small, t.Color.TextMuted).Shrink(0)
		col := t.Color.TextSecondary
		if near {
			col = t.Color.Text
		}
		text(c, l.name, t.Type.Small, col).Shrink(1).MinWidth(0)
		if l.about != "" {
			text(c, l.about, t.Type.Caption, t.Color.TextMuted).Shrink(100).MinWidth(0)
		}
		grow(c)
		ui.Row(c).Shrink(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(end)
	})
	return l.tip != "" && row.Clicked()
}

// agentsSubRows builds subagent i's row and, under it, those it started, as deep
// as a Chat follows them.
func agentsSubRows(c *ui.Context, t *theme.Tokens, m *Model, session string, b *chatBoard, bl *chatBlockedAt, i, depth int) {
	tx := locales.In(c.Locale())
	s := &b.agents.subs[i]
	name, about := chatSubagentName(tx, s)
	l := agentsLine{mark: icons.Bot, name: name, about: about, label: tx.ChatAgentLabel(name, chatAgentStateWord(tx, s.State, false)),
		tip: tx.ChatSubOpen(), inset: float32(depth) * t.Chat.Indent}
	end := func() { agentsEnd(c, t, tx, b, s.State, false, s.StartedAt, s.EndedAt) }
	if w, ok := bl.byID[s.ID]; ok {
		end = func() { agentsBlockedEnd(c, t, tx, w) }
	}
	if agentsRow(c.Key("sub-"+s.ID), t, l, end) {
		m.do(Action{Kind: DoChatAgentShow, Session: session, ID: s.ID})
	}
	if depth+1 >= chatAgentDepthMost {
		return
	}
	for _, k := range b.agents.kids[s.ID] {
		agentsSubRows(c, t, m, session, b, bl, k, depth+1)
	}
}

// agentsFlowRows builds workflow i's row, which unfolds and folds it, and while it
// is unfolded those of its agents.
func agentsFlowRows(c *ui.Context, t *theme.Tokens, m *Model, a *AgentsTab, b *chatBoard, bl *chatBlockedAt, i int) {
	tx := locales.In(c.Locale())
	w := &b.agents.flows[i]
	open, set := a.folds[w.Run]
	if !set {
		open = w.State == proto.ChatAgentRunning
	}
	name := w.Name
	if name == "" {
		name = tx.ChatItemWorkflow()
	}
	tip := tx.AgentsUnfold()
	if open {
		tip = tx.AgentsFold()
	}
	l := agentsLine{mark: icons.Workflow, name: name, about: tx.ChatWorkflowPhaseAgents(len(w.Agents)),
		label: tx.ChatWorkflowLabel(name, chatAgentStateWord(tx, w.State, true)), tip: tip, flow: true, open: open}
	if agentsRow(c.Key("flow-"+w.Run), t, l, func() { agentsEnd(c, t, tx, b, w.State, true, w.StartedAt, w.EndedAt) }) {
		if a.folds == nil {
			a.folds = map[string]bool{}
		}
		a.folds[w.Run] = !open
	}
	if !open {
		return
	}
	for k := range w.Agents {
		agent := &w.Agents[k]
		name := agent.Label
		if name == "" {
			name = tx.ChatItemAgent()
		}
		l := agentsLine{mark: icons.Bot, name: name, about: chatJoin(agent.Phase, agent.Model),
			label: tx.ChatAgentLabel(name, chatAgentStateWord(tx, agent.State, false)), inset: t.Chat.Indent}
		if agent.ID != "" {
			l.tip = tx.ChatSubOpen()
		}
		end := func() { chatAgentState(c, t, tx, agent.State, false, b.agents.live) }
		if wb, ok := bl.byID[agent.ID]; ok && agent.ID != "" {
			end = func() { agentsBlockedEnd(c, t, tx, wb) }
		}
		if agentsRow(c.Key("flow-"+w.Run+"-"+agent.ID), t, l, end) {
			m.do(Action{Kind: DoChatAgentShow, Session: a.Session, ID: agent.ID, Name: w.Run})
		}
	}
}

// agentsBlockedEnd builds the end of a row whose agent waits for approval: the
// kiln red, as it waits on the user (DESIGN §5).
func agentsBlockedEnd(c *ui.Context, t *theme.Tokens, tx locales.Messages, b proto.PaneBlocked) {
	dot(c, theme.Space(2), t.Color.AccentDot)
	text(c, tx.AgentsApproval(b.Tool), t.Type.Small, t.Color.AccentInk).Tooltip(b.Detail)
}

// agentsSwarmRows builds swarm i's row, which unfolds and folds it, and while it is
// unfolded the rows of its members and of its board (ADR-0110 §5).
func agentsSwarmRows(c *ui.Context, t *theme.Tokens, m *Model, a *AgentsTab, b *chatBoard, bl *chatBlockedAt, i int) {
	tx := locales.In(c.Locale())
	sw := &b.agents.swarms[i]
	key := "swarm:" + sw.ID
	open, set := a.folds[key]
	if !set {
		open = sw.State == proto.ChatAgentRunning || sw.State == proto.ChatAgentIdle
	}
	name := chatSwarmName(tx, sw)
	tip := tx.AgentsUnfold()
	if open {
		tip = tx.AgentsFold()
	}
	l := agentsLine{mark: icons.MessagesSquare, name: name, about: chatJoin(tx.ChatSwarmMembers(len(sw.Members)), tx.ChatSwarmPosts(sw.Posts)),
		label: tx.ChatSwarmLabel(name, chatAgentStateWord(tx, sw.State, true)), tip: tip, flow: true, open: open}
	if agentsRow(c.Key("swarm-"+sw.ID), t, l, func() { agentsEnd(c, t, tx, b, sw.State, true, sw.StartedAt, sw.EndedAt) }) {
		if a.folds == nil {
			a.folds = map[string]bool{}
		}
		a.folds[key] = !open
	}
	if !open {
		return
	}
	for k := range sw.Members {
		mb := &sw.Members[k]
		l := agentsLine{mark: icons.Bot, name: mb.Name, about: chatJoin(mb.Role, mb.Model),
			label: tx.ChatAgentLabel(mb.Name, chatAgentStateWord(tx, mb.State, false)), tip: tx.ChatSubOpen(), inset: t.Chat.Indent}
		end := func() { chatAgentState(c, t, tx, mb.State, false, b.agents.live) }
		if wb, ok := bl.byID[mb.ID]; ok {
			end = func() { agentsBlockedEnd(c, t, tx, wb) }
		}
		if agentsRow(c.Key("swarm-"+sw.ID+"-"+mb.ID), t, l, end) {
			m.do(Action{Kind: DoChatAgentShow, Session: a.Session, ID: mb.ID})
		}
	}
	board := agentsLine{mark: icons.MessageSquareText, name: tx.AgentsBoard(), about: tx.ChatSwarmPosts(sw.Posts),
		label: tx.AgentsBoard(), tip: tx.ChatSwarmBoardOpen(), inset: t.Chat.Indent}
	if agentsRow(c.Key("swarm-"+sw.ID+"-board"), t, board, func() {
		if last := sw.Last; last != nil {
			if at, ok := proto.ParseChatAgentTime(last.Time); ok {
				text(c, agentsAgo(c, tx, at), t.Type.Small, t.Color.TextMuted)
			}
		}
	}) {
		m.do(Action{Kind: DoSwarmBoardShow, Session: a.Session, On: true})
	}
}

// agentsRoundRow builds the row of a delegation, as its latest round i: whom it
// asked, with what, and how it stands. It shows the round's session while that is
// there, else the reply it saved (ADR-0077): the user's click, which may change
// what the center shows.
func agentsRoundRow(c *ui.Context, t *theme.Tokens, m *Model, b *chatBoard, i int) {
	agentsRoundLine(c, t, m, b, i, agentsLine{})
}

// agentsReviewRows builds the row of delegation i and, for a review, the rows of
// the blocks it holds under it, while it is unfolded: by default while any of them
// runs (§9.11.9).
func agentsReviewRows(c *ui.Context, t *theme.Tokens, m *Model, a *AgentsTab, b *chatBoard, blocks []int, i int) {
	r := &b.dels.rounds[i]
	if len(r.Reviews) == 0 {
		agentsRoundRow(c, t, m, b, i)
		return
	}
	key := "review:" + r.Name
	open, set := a.folds[key]
	if !set {
		// In a coordinator session the reviews are what it does: they stay open
		// (ADR-0130 §8).
		open = m.SessionRoles[a.Session] == proto.RoleCoordinator || boardRoundRunning(r) || slices.ContainsFunc(blocks, func(k int) bool {
			return boardRoundRunning(&b.dels.rounds[k]) || boardInReview(&b.dels, &b.dels.rounds[k])
		})
	}
	fold := agentsLine{flow: len(blocks) > 0, open: open}
	if agentsRoundLine(c, t, m, b, i, fold) {
		if a.folds == nil {
			a.folds = map[string]bool{}
		}
		a.folds[key] = !open
	}
	if !open {
		return
	}
	for _, k := range blocks {
		agentsRoundLine(c, t, m, b, k, agentsLine{inset: t.Chat.Indent})
	}
}

// agentsRoundLine builds a delegation's row as agentsRoundRow says, with what of
// shape tells: how far in it lies, and whether it unfolds and folds what lies under
// it, as a workflow's does, rather than show its session. It reports such a click.
func agentsRoundLine(c *ui.Context, t *theme.Tokens, m *Model, b *chatBoard, i int, shape agentsLine) bool {
	tx := locales.In(c.Locale())
	r := &b.dels.rounds[i]
	s := chatRoundStateOf(c, t, tx, &b.dels, r)
	l := agentsLine{mark: chatKindMark(r.Kind), name: r.Name, about: chatJoin(chatReviewWord(tx, r), chatPresetName(r), tx.DelegationRound(r.Round)),
		label: tx.ChatDelegationLabel(r.Name, r.Round, s.word), inset: shape.inset, flow: shape.flow, open: shape.open}
	session, live := chatRoundSession(m, r)
	switch {
	case shape.flow && shape.open:
		l.tip = tx.AgentsFold()
	case shape.flow:
		l.tip = tx.AgentsUnfold()
	case live:
		l.tip = tx.ChatDelegationOpenSession()
	case r.ReplyPath != "":
		l.tip = tx.ChatDelegationReport()
	}
	end := func() {
		if r.Verdict == proto.VerdictWorking {
			// As a subagent's: a spinner and how long, the word left to the Chat.
			took := chatRoundTook(c, &b.dels, r)
			if b.dels.live {
				c.After(time.Second - took%time.Second)
			}
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, !b.dels.live)
			text(c, chatSpan(tx, took), t.Type.Small, t.Color.TextMuted)
			return
		}
		chatRoundStateView(c, t, &b.dels, s)
		if !boardRoundRunning(r) && !boardInReview(&b.dels, r) {
			if at := boardTime(r.SettledAt); !at.IsZero() {
				text(c, agentsAgo(c, tx, at), t.Type.Small, t.Color.TextMuted)
			}
		}
	}
	clicked := agentsRow(c.Key("round-"+r.Name), t, l, end)
	switch {
	case !clicked || shape.flow:
	case live:
		m.do(Action{Kind: DoOpenSession, Session: session})
	default:
		m.do(Action{Kind: DoOpenPath, Path: r.ReplyPath})
	}
	return clicked && shape.flow
}

// agentsEnd builds how a subagent or a workflow stands at the end of its row: while
// it runs, a spinner and how long it has; once it ended, how long ago, after its
// state's word where it didn't end as it should. A failure is in Danger; nothing
// here is in the kiln red, as nothing of it waits on the user (DESIGN §5).
func agentsEnd(c *ui.Context, t *theme.Tokens, tx locales.Messages, b *chatBoard, state string, flow bool, started, ended string) {
	live := b.agents.live
	if state == proto.ChatAgentIdle {
		// Standing by: neither a time it has run nor one it ended.
		chatAgentState(c, t, tx, state, flow, live)
		return
	}
	if state == proto.ChatAgentRunning {
		at, ok := proto.ParseChatAgentTime(started)
		if !ok {
			chatAgentState(c, t, tx, state, flow, live)
			return
		}
		now := c.Now()
		if !live {
			now = b.at
		}
		took := max(now.Sub(at), 0)
		if live {
			c.After(time.Second - took%time.Second)
		}
		widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, !live)
		text(c, chatSpan(tx, took), t.Type.Small, t.Color.TextMuted)
		return
	}
	at, ok := proto.ParseChatAgentTime(ended)
	if !ok {
		at, ok = proto.ParseChatAgentTime(started)
	}
	if state != proto.ChatAgentDone || !ok {
		chatAgentState(c, t, tx, state, flow, live)
	}
	if ok {
		text(c, agentsAgo(c, tx, at), t.Type.Small, t.Color.TextMuted)
	}
}

// agentsAgo says how long ago at was, as the usage's tooltip does, and builds the
// frame again as that changes.
func agentsAgo(c *ui.Context, tx locales.Messages, at time.Time) string {
	now := c.Now()
	d := max(now.Sub(at), 0)
	switch {
	case d < time.Minute:
		c.After(time.Minute - d)
		return tx.AgoNow()
	case d < time.Hour:
		c.After(time.Minute - d%time.Minute)
		return tx.AgoMinutes(int(d / time.Minute))
	case d < 24*time.Hour:
		c.After(time.Hour - d%time.Hour)
		return tx.AgoHours(int(d / time.Hour))
	}
	return day(c.Locale(), at.In(now.Location()))
}

// agentsChipInfo is what the chip on a stack's bar says of a session's subagents:
// the marks of what there is, and a word, with whether some wait on the user or
// run.
type agentsChipInfo struct {
	marks          []icons.Name
	word           string
	needs, running bool
	// spin says that some of what runs is at work: a swarm standing by is no reason
	// to turn.
	spin bool
	live bool
}

// agentsChipOf is what the chip says of name's subagents, and whether it shows: only
// for a conversation that has some.
func (m *Model) agentsChipOf(tx locales.Messages, name string) (agentsChipInfo, bool) {
	p := m.Chats[name]
	if p == nil || m.NoTmux || m.Ended[name] || m.NoSlot[name] {
		return agentsChipInfo{}, false
	}
	// Subagents waiting for approval count as soon as the screen shows them, the
	// snapshot or none (ADR-0110 §7).
	var items boardItems
	if p.board.got {
		items = p.board.items()
	}
	needs := items.needs + len(p.blocked)
	if len(items.running)+len(items.ended) == 0 && needs == 0 {
		return agentsChipInfo{}, false
	}
	marks := items.marks
	if len(marks) == 0 {
		marks = []icons.Name{icons.Bot}
	}
	ch := agentsChipInfo{marks: marks, live: p.board.agents.live, spin: items.working}
	switch {
	case needs > 0:
		ch.word, ch.needs = tx.AgentsChipNeeds(needs), true
	case len(items.running) > 0:
		ch.word, ch.running = tx.AgentsChipRunning(len(items.running)), true
	default:
		ch.word = tx.AgentsChipEnded(len(items.ended))
	}
	return ch, true
}

// agentsChipWidth is how wide the chip is, with its margin.
func (m *Model) agentsChipWidth(t *theme.Tokens, ch agentsChipInfo) float32 {
	w := theme.Space(1) + 2*theme.Space(1.5) + float32(len(ch.marks))*(t.Icon.Small+theme.Space(1)) + theme.Space(1) + m.textWidth(t, ch.word, t.Type.Small)
	if ch.needs || ch.running && ch.spin {
		w += t.Icon.Small + theme.Space(1)
	}
	return w
}

// agentsChip builds the chip on a stack's bar for the member it shows (ADR-0067):
// the marks of its subagents, in one color, and a word of how they stand. A click
// opens the session's subagents tab, the stack taking the focus.
func agentsChip(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, ch agentsChipInfo) {
	tx := locales.In(c.Locale())
	b := ui.ButtonBase(c.Key("agents-chip")).Height(t.Chip.Height).Shrink(0).Margin(0, theme.Space(1), 0, 0).Padding(0, theme.Space(1.5)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(t.Chip.Radius).Label(tx.AgentsChipLabel(ch.word)).Tooltip(tx.AgentsChipTip())
	fg := t.Color.TextMuted
	if b.Hovered() {
		b.Background(t.Color.StateHover)
		fg = t.Color.TextSecondary
	}
	b.Children(func() {
		for _, n := range ch.marks {
			icon(c, n, t.Icon.Small, fg).Shrink(0)
		}
		ui.Row(c).Gap(theme.Space(1)).Margin(0, 0, 0, theme.Space(1)).AlignItems(ui.Center).Shrink(0).Children(func() {
			switch {
			case ch.needs:
				dot(c, theme.Space(2), t.Color.AccentDot)
				text(c, ch.word, t.Type.Small, t.Color.AccentInk)
			case ch.running:
				if ch.spin {
					widget.Spinner(c, t.Icon.Small, fg, time.Time{}, !ch.live)
				}
				text(c, ch.word, t.Type.Small, fg)
			default:
				text(c, ch.word, t.Type.Small, fg)
			}
		})
	})
	if b.Clicked() {
		// m is the session's server's: the action takes its name, not the
		// window's key (ADR-0089 §1).
		name, _ := m.win().own(m, s.active)
		id := s.id
		m.later(func() {
			m.FocusStack(id)
			m.do(Action{Kind: DoAgentsShow, Session: name})
		})
	}
}
