package view

import (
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

// Claude Code's own subagents and dynamic workflows run behind the conversation
// (ADR-0044): the turn that started them mostly ends before they do, and folds. So
// they show under the line of the segment whose calls started them, open or not, as
// the images it read do, and under the turn's line once that folds. All of it is
// read: a snapshot the server takes of the agent's files (protocol §6.13 agents),
// with nothing here that acts for the agent. An agent's row shows its own record in
// place of the conversation (chatsub.go).

// chatAgentDepthMost is how deep subagents nest under one another in the list:
// past it a record that claims more is not followed.
const chatAgentDepthMost = 4

// chatAgents is the snapshot a pane holds, made safe to show, and where its items
// are found from the record's rows.
type chatAgents struct {
	subs  []proto.ChatSubagent
	flows []proto.ChatWorkflow
	// byTool has the subagents the conversation's own calls started, by the call;
	// byScript those of them that Code Mode code started, by the code's call; kids
	// those a subagent started, by its ID; byRun the workflows, by their run.
	byTool   map[string]int
	byScript map[string][]int
	kids     map[string][]int
	byRun    map[string]int
	// swarms is the swarm the conversation coordinates (ADR-0110 §5), and bySwarm
	// it by the call that added its first member.
	swarms  []proto.ChatSwarm
	bySwarm map[string]int
	// live says that a subscription stands behind the snapshot: what it says runs
	// was running a second ago. Without one it is as old as the subscription's end.
	live bool
}

// chatAgentsKey names a list of agents that folds past its first rows: the
// subagents under the line of a segment or of a turn's work, by that line's key,
// or the agents of a workflow's card there, by its run.
type chatAgentsKey struct {
	ChatKey
	Turn bool
	Run  string
}

// SetAgents takes the server's snapshot in place of what the pane had; nil is
// none. All of its text comes from the agent and is cleaned (§3.2 rule 7).
func (p *ChatPane) SetAgents(a *proto.ChatAgents) { p.agents = chatAgentsOf(a) }

// chatAgentsOf makes a snapshot safe to show and finds its items: the Chat's
// cards and the subagents panel (ADR-0067) hold it alike.
func chatAgentsOf(a *proto.ChatAgents) chatAgents {
	g := chatAgents{live: true}
	if a != nil {
		for _, s := range a.Subagents {
			s.Type = textsafe.Line(s.Type, proto.MaxChatAgentNameBytes)
			s.Label = textsafe.Line(s.Label, proto.MaxChatAgentLabelBytes)
			s.Model = textsafe.Line(s.Model, proto.MaxChatAgentNameBytes)
			g.subs = append(g.subs, s)
		}
		for _, w := range a.Workflows {
			w.Name = textsafe.Line(w.Name, proto.MaxChatAgentNameBytes)
			w.Summary = textsafe.Line(w.Summary, proto.MaxChatAgentNoteBytes)
			w.Error = textsafe.Line(w.Error, proto.MaxChatAgentNoteBytes)
			// Two phases that read the same are one, and its agents are listed once.
			var phases []string
			for _, phase := range w.Phases {
				if phase = textsafe.Line(phase, proto.MaxChatAgentNameBytes); phase != "" && !slices.Contains(phases, phase) {
					phases = append(phases, phase)
				}
			}
			w.Phases = phases
			agents := make([]proto.ChatWorkflowAgent, len(w.Agents))
			for i, agent := range w.Agents {
				agent.Label = textsafe.Line(agent.Label, proto.MaxChatAgentLabelBytes)
				agent.Model = textsafe.Line(agent.Model, proto.MaxChatAgentNameBytes)
				agent.Phase = textsafe.Line(agent.Phase, proto.MaxChatAgentNameBytes)
				agents[i] = agent
			}
			w.Agents = agents
			g.flows = append(g.flows, w)
		}
		for _, sw := range a.Swarms {
			g.swarms = append(g.swarms, chatSwarmSafe(sw))
		}
	}
	for i, s := range g.subs {
		switch {
		case s.Parent != "":
			if g.kids == nil {
				g.kids = map[string][]int{}
			}
			g.kids[s.Parent] = append(g.kids[s.Parent], i)
		case s.ToolID != "":
			if g.byTool == nil {
				g.byTool = map[string]int{}
			}
			g.byTool[s.ToolID] = i
			if s.ScriptToolID != "" {
				if g.byScript == nil {
					g.byScript = map[string][]int{}
				}
				g.byScript[s.ScriptToolID] = append(g.byScript[s.ScriptToolID], i)
			}
		}
	}
	for i, w := range g.flows {
		if g.byRun == nil {
			g.byRun = map[string]int{}
		}
		g.byRun[w.Run] = i
	}
	for i, sw := range g.swarms {
		if sw.ToolID == "" {
			continue
		}
		if g.bySwarm == nil {
			g.bySwarm = map[string]int{}
		}
		g.bySwarm[sw.ToolID] = i
	}
	return g
}

// chatSwarmSafe cleans a swarm's text for the screen: all of it is the agents'.
func chatSwarmSafe(sw proto.ChatSwarm) proto.ChatSwarm {
	sw.Title = textsafe.Line(sw.Title, proto.MaxChatAgentNameBytes)
	sw.Goal = textsafe.Line(sw.Goal, proto.MaxChatAgentNoteBytes)
	if sw.Last != nil {
		last := *sw.Last
		last.Agent = textsafe.Line(last.Agent, proto.MaxChatSwarmMemberBytes)
		last.Text = textsafe.Line(last.Text, proto.MaxChatSwarmLastTextBytes)
		sw.Last = &last
	}
	members := make([]proto.ChatSwarmMember, len(sw.Members))
	for i, m := range sw.Members {
		m.Name = textsafe.Line(m.Name, proto.MaxChatSwarmMemberBytes)
		m.Role = textsafe.Line(m.Role, proto.MaxChatAgentNameBytes)
		m.Model = textsafe.Line(m.Model, proto.MaxChatAgentNameBytes)
		members[i] = m
	}
	sw.Members = members
	return sw
}

// PauseAgents says that no subscription stands behind the snapshot any more: it
// stays as it was last told, and nothing in it turns.
func (p *ChatPane) PauseAgents() { p.agents.live, p.dels.live = false, false }

// Agents is the snapshot the pane holds, for tests and the app.
func (p *ChatPane) Agents() proto.ChatAgents {
	return proto.ChatAgents{Subagents: p.agents.subs, Workflows: p.agents.flows, Swarms: p.agents.swarms}
}

// subagentOf is the subagent a call started, nil for none the snapshot knows.
func (p *ChatPane) subagentOf(it *ChatItem) *proto.ChatSubagent {
	if it.Kind != proto.ChatKindToolUse || it.ToolID == "" {
		return nil
	}
	if i, ok := p.agents.byTool[it.ToolID]; ok {
		return &p.agents.subs[i]
	}
	return nil
}

// workflowOf is the workflow a call started, as its result says by its ref, nil
// for none the snapshot knows.
func (p *ChatPane) workflowOf(it *ChatItem) *proto.ChatWorkflow {
	res := it.Result
	if it.Kind == proto.ChatKindToolResult {
		res = &it.ChatRow
	}
	if res == nil || res.Ref == "" {
		return nil
	}
	if i, ok := p.agents.byRun[res.Ref]; ok {
		return &p.agents.flows[i]
	}
	return nil
}

// swarmOf is the swarm whose first member a call added, nil for none the snapshot
// knows.
func (p *ChatPane) swarmOf(it *ChatItem) *proto.ChatSwarm {
	if it.Kind != proto.ChatKindToolUse || it.ToolID == "" {
		return nil
	}
	if i, ok := p.agents.bySwarm[it.ToolID]; ok {
		return &p.agents.swarms[i]
	}
	return nil
}

// byItsScript says that a subagent goes with the call of the code that started it:
// that call is loaded.
func (p *ChatPane) byItsScript(s *proto.ChatSubagent) bool {
	if s.ScriptToolID == "" {
		return false
	}
	k, ok := p.tools[s.ScriptToolID]
	return ok && k < len(p.items)
}

// chatAgentsAt are the subagents, the workflows and the swarms that a stretch of
// the record's calls started, as places in the snapshot.
type chatAgentsAt struct{ subs, flows, swarms []int }

func (a chatAgentsAt) empty() bool { return len(a.subs)+len(a.flows)+len(a.swarms) == 0 }

// agentsIn are the subagents, the workflows and the swarms that the calls of the
// items from to to started, in the calls' order.
func (p *ChatPane) agentsIn(from, to int) (at chatAgentsAt) {
	g := &p.agents
	if len(g.byTool) == 0 && len(g.byRun) == 0 && len(g.bySwarm) == 0 {
		return at
	}
	for k := from; k < to; k++ {
		it := &p.items[k]
		// A subagent that Code Mode code started goes with the code's call, which the
		// record has from the start; its own call only once it ended (§6.13).
		if s := p.subagentOf(it); s != nil && !p.byItsScript(s) {
			at.subs = append(at.subs, g.byTool[it.ToolID])
		}
		if it.Kind == proto.ChatKindToolUse && it.ToolID != "" {
			at.subs = append(at.subs, g.byScript[it.ToolID]...)
		}
		if w := p.workflowOf(it); w != nil {
			at.flows = append(at.flows, g.byRun[w.Run])
		}
		if sw := p.swarmOf(it); sw != nil {
			at.swarms = append(at.swarms, g.bySwarm[it.ToolID])
		}
	}
	return at
}

// chatAgentRow is a row of a list of subagents: which, and how deep under the one
// that started it.
type chatAgentRow struct{ sub, depth int }

// agentRows are the rows of the subagents subs, each followed by those it started.
func (p *ChatPane) agentRows(subs []int) []chatAgentRow {
	g := &p.agents
	var rows []chatAgentRow
	seen := map[int]bool{}
	var walk func(i, depth int)
	walk = func(i, depth int) {
		if seen[i] || depth > chatAgentDepthMost {
			return
		}
		seen[i] = true
		rows = append(rows, chatAgentRow{i, depth})
		for _, k := range g.kids[g.subs[i].ID] {
			walk(k, depth+1)
		}
	}
	for _, i := range subs {
		walk(i, 0)
	}
	return rows
}

// toggleAgentsMore keeps that the user opened or closed the list of key.
func (p *ChatPane) toggleAgentsMore(key chatAgentsKey) {
	if p.agentsMore == nil {
		p.agentsMore = map[chatAgentsKey]bool{}
	}
	p.agentsMore[key] = !p.agentsMore[key]
}

// chatAgentsUnder builds, under the line of the segment or the work of key, the
// subagents, the workflows and the swarms its calls started, indent in, as far as
// its text: a row for each subagent, a card for each workflow and swarm, the cards
// of each delegation's round (ADR-0045). open shows an agent's own record, board a
// swarm's board.
func chatAgentsUnder(c *ui.Context, t *theme.Tokens, m *Model, p *ChatPane, key chatAgentsKey, at chatAgentsAt, dels []int, indent float32, open chatSubOpen, board func()) {
	tx := locales.In(c.Locale())
	if p.levels.agents == ChatCardsHidden {
		at = chatAgentsAt{}
	}
	// The line of each kind, where the settings have one, opens into the rows and the
	// cards it stands for (ADR-0060).
	lineKey := strconv.FormatInt(key.Offset, 10) + ":" + strconv.Itoa(key.Index) + ":" + strconv.FormatBool(key.Turn)
	ui.Column(c.Key("chat-agents")).Shrink(0).Gap(t.Space(2)).Padding(t.Space(.5), 0, t.Space(1.5), indent).Children(func() {
		native := func() { chatNativeUnder(c, t, tx, p, key, at, open, board) }
		switch {
		case at.empty():
		case p.levels.agents == ChatCardsLine:
			ui.Column(c.Key("agents-line")).Shrink(0).Children(func() {
				chatCardsFold(c, t, p, chatAgentsLine(t, tx, p, "agents:"+lineKey, at), native)
			})
		default:
			native()
		}
		switch {
		case len(dels) == 0:
		case p.levels.dels == ChatCardsLine:
			ui.Column(c.Key("dels-line")).Shrink(0).Children(func() {
				chatCardsFold(c, t, p, chatDelegationsLine(c, t, tx, p, "dels:"+lineKey, dels), func() {
					ui.Column(c).Shrink(0).Gap(t.Space(2)).Children(func() { chatDelegationsUnder(c, t, m, p, dels) })
				})
			})
		default:
			chatDelegationsUnder(c, t, m, p, dels)
		}
	})
}

// chatNativeUnder builds the native subagents, workflows and swarms a line of the
// work started, in full: a row for each subagent, a card for each workflow and swarm.
func chatNativeUnder(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, key chatAgentsKey, at chatAgentsAt, open chatSubOpen, board func()) {
	rows := p.agentRows(at.subs)
	ui.Column(c.Key("native")).Shrink(0).Gap(t.Space(2)).Children(func() {
		if len(rows) > 0 {
			// Its rows reach as far left as a line of the work's hover does, past
			// where their icons start.
			list := ui.Column(c.Key("subagents")).Shrink(0).Margin(0, 0, 0, -t.Space(1.5))
			list.Children(func() {
				shown := min(len(rows), max(t.Chat.AgentRows, 1))
				for _, r := range rows[:shown] {
					chatSubagentRow(c.Key(p.agents.subs[r.sub].ID), t, tx, p, r, open)
				}
				rest := rows[shown:]
				if len(rest) == 0 {
					return
				}
				if chatRest(c, t, p.agentsMore[key], list, tx.ChatAgentsMore(len(rest)), tx.ChatAgentsLess(), func() {
					for _, r := range rest {
						chatSubagentRow(c.Key(p.agents.subs[r.sub].ID), t, tx, p, r, open)
					}
				}) {
					p.toggleAgentsMore(key)
				}
			})
		}
		for _, i := range at.flows {
			w := &p.agents.flows[i]
			chatWorkflowCard(c.Key(w.Run), t, tx, p, chatAgentsKey{ChatKey: key.ChatKey, Turn: key.Turn, Run: w.Run}, w, open)
		}
		for _, i := range at.swarms {
			sw := &p.agents.swarms[i]
			chatSwarmCard(c.Key("swarm:"+sw.ID), t, tx, p, chatAgentsKey{ChatKey: key.ChatKey, Turn: key.Turn, Run: "swarm:" + sw.ID}, sw, open, board)
		}
	})
}

// chatAgentStateWord is the word of a state of §6.13, "" for one this version
// doesn't know. A workflow fails as a whole; a subagent stops on an error.
func chatAgentStateWord(tx locales.Messages, state string, flow bool) string {
	switch state {
	case proto.ChatAgentRunning:
		return tx.ChatAgentRunning()
	case proto.ChatAgentDone:
		return tx.ChatAgentDone()
	case proto.ChatAgentFailed:
		if flow {
			return tx.ChatWorkflowFailed()
		}
		return tx.ChatAgentFailed()
	case proto.ChatAgentStopped:
		return tx.ChatAgentStopped()
	case proto.ChatAgentInterrupted:
		return tx.ChatAgentInterrupted()
	case proto.ChatAgentIdle:
		return tx.ChatAgentIdle()
	}
	return ""
}

// chatAgentState builds a state at the end of a row: its word, after a spinner
// while it runs, which stands still when nothing says that it still does, and
// after a cross in Danger where it failed. Never the kiln red: a subagent at work
// waits on nobody (DESIGN §5).
func chatAgentState(c *ui.Context, t *theme.Tokens, tx locales.Messages, state string, flow, live bool) {
	word := chatAgentStateWord(tx, state, flow)
	if word == "" {
		return
	}
	ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
		col := t.Color.TextMuted
		switch state {
		case proto.ChatAgentRunning:
			widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, time.Time{}, !live)
		case proto.ChatAgentFailed:
			col = t.Color.Danger
			icon(c, icons.CircleX, t.Icon.Small, col)
		}
		text(c, word, t.Type.Small, col)
	})
}

// chatAgentLine builds the row of an agent, a line of the work tall: its mark,
// what it was asked to do, what it is (its type, its model) and how it stands.
// inset is how far it lies in, under the one that started it. It is a button, as
// a file's row of the changes' card is: it shows the agent's own record, and
// reports that it was asked to.
func chatAgentLine(c *ui.Context, t *theme.Tokens, tx locales.Messages, label, name, about, state string, live bool, inset float32) bool {
	row := ui.ButtonBase(c).Height(t.Chat.Line).Shrink(0).Margin(0, 0, 0, inset).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).
		AlignItems(ui.Center).Radius(t.Radius.Sm).Label(label).Tooltip(tx.ChatSubOpen())
	near := row.Hovered() || row.Focused()
	if near {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		icon(c, icons.Bot, t.Icon.Small, t.Color.TextMuted)
		col := t.Color.TextSecondary
		if near {
			col = t.Color.Text
		}
		text(c, name, t.Type.Small, col).Shrink(1).MinWidth(0)
		if about != "" {
			text(c, about, t.Type.Caption, t.Color.TextMuted).Shrink(100).MinWidth(0)
		}
		grow(c)
		chatAgentState(c, t, tx, state, false, live)
	})
	return row.Clicked()
}

// chatSubagentRow builds a subagent's row.
func chatSubagentRow(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, r chatAgentRow, open chatSubOpen) {
	s := &p.agents.subs[r.sub]
	name, about := chatSubagentName(tx, s)
	label := tx.ChatAgentLabel(name, chatAgentStateWord(tx, s.State, false))
	if chatAgentLine(c, t, tx, label, name, about, s.State, p.agents.live, float32(r.depth)*t.Chat.Indent) {
		open(s.ID, "")
	}
}

// chatSubagentName is what a subagent's row calls it, what it was asked to do or
// else its type, and what follows of what it is: its type and its model.
func chatSubagentName(tx locales.Messages, s *proto.ChatSubagent) (name, about string) {
	name, kind := s.Label, s.Type
	if name == "" {
		name, kind = s.Type, ""
	}
	if name == "" {
		name = tx.ChatItemAgent()
	}
	return name, chatJoin(kind, s.Model)
}

// chatJoin joins the parts that say something with " · ".
func chatJoin(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// chatFlowRow is a row of a workflow's card: an agent of it, or with agent -1 the
// head of a phase, of whose started agents ended have ended.
type chatFlowRow struct {
	agent          int
	phase          string
	ended, started int
}

// chatWorkflowRows are the rows of a workflow's card: the agents of no phase, then
// each phase's head and its agents, in the order they started.
func chatWorkflowRows(w *proto.ChatWorkflow) []chatFlowRow {
	var rows []chatFlowRow
	for i, agent := range w.Agents {
		if agent.Phase == "" || !slices.Contains(w.Phases, agent.Phase) {
			rows = append(rows, chatFlowRow{agent: i})
		}
	}
	for _, phase := range w.Phases {
		head := len(rows)
		rows = append(rows, chatFlowRow{agent: -1, phase: phase})
		for i, agent := range w.Agents {
			if agent.Phase != phase {
				continue
			}
			rows = append(rows, chatFlowRow{agent: i})
			rows[head].started++
			if agent.State != proto.ChatAgentRunning {
				rows[head].ended++
			}
		}
	}
	return rows
}

// chatWorkflowCard builds a workflow's card: its name, what it is for and how it
// stands; its agents by phase; and once it ended, what it took and why it failed.
// No bar and no percent: the script decides how many agents there are as it runs.
func chatWorkflowCard(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, key chatAgentsKey, w *proto.ChatWorkflow, open chatSubOpen) {
	name := w.Name
	if name == "" {
		name = tx.ChatItemWorkflow()
	}
	over := w.State != proto.ChatAgentRunning
	rows := chatWorkflowRows(w)
	card := ui.Column(c).Shrink(0).Radius(t.Radius.Lg).Border(1, t.Color.Hairline).Clip().
		Label(tx.ChatWorkflowLabel(name, chatAgentStateWord(tx, w.State, true)))
	// Folded, its head and the line of its phases (ADR-0060).
	f := p.cardFold(t, card, "flow:"+w.Run, p.levels.agents != ChatCardsCompact)
	card.Children(func() {
		ui.Row(c).Shrink(0).Padding(t.Space(2.5), t.Space(2), t.Space(2.5), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(t.Chat.ChangeMark, t.Chat.ChangeMark).Shrink(0).Radius(t.Radius.Md).Background(t.Color.Raised).
				Center().Children(func() { icon(c, icons.Workflow, t.Icon.Small, t.Color.TextSecondary) })
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				text(c, name, t.Type.BodyStrong, t.Color.Text)
				if w.Summary != "" {
					text(c, w.Summary, t.Type.Small, t.Color.TextMuted).Tooltip(w.Summary)
				}
			})
			chatAgentState(c, t, tx, w.State, true, p.agents.live)
			chatCardChevron(c, t, p, &f)
		})
		chatCardBody(c, card, f, func() { chatResultPhases(c, t, tx, w, w.State == proto.ChatAgentFailed) }, func() {
			chatWorkflowBody(c, t, tx, p, key, card, w, rows, over, open)
		})
	})
}

// chatWorkflowBody builds a workflow's card under its head, open: its agents by
// phase, and once it ended, what it took and why it failed.
func chatWorkflowBody(c *ui.Context, t *theme.Tokens, tx locales.Messages, p *ChatPane, key chatAgentsKey, card ui.Element, w *proto.ChatWorkflow, rows []chatFlowRow, over bool, open chatSubOpen) {
	if len(rows) > 0 {
		ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
		ui.Column(c).Shrink(0).Padding(t.Space(1), t.Space(1.5)).Children(func() {
			// As many agents as show at first, with the heads of their phases; the
			// rest fold away, unless that is only heads.
			shown, agents := len(rows), 0
			for i, r := range rows {
				if r.agent < 0 {
					continue
				}
				if agents++; agents == max(t.Chat.AgentRows, 1) && len(w.Agents) > agents {
					shown = i + 1
					break
				}
			}
			build := func(rows []chatFlowRow) {
				for _, r := range rows {
					if r.agent < 0 {
						chatWorkflowPhase(c.Key("phase:"+r.phase), t, tx, r, over)
						continue
					}
					agent := &w.Agents[r.agent]
					if chatWorkflowAgent(c.Key(agent.ID), t, tx, agent, p.agents.live) {
						open(agent.ID, w.Run)
					}
				}
			}
			build(rows[:shown])
			if rest := len(w.Agents) - agents; shown < len(rows) {
				if chatRest(c, t, p.agentsMore[key], card, tx.ChatAgentsMore(rest), tx.ChatAgentsLess(), func() { build(rows[shown:]) }) {
					p.toggleAgentsMore(key)
				}
			}
		})
	}
	total := chatWorkflowTotal(c, tx, w, over)
	if total == "" && w.Error == "" {
		return
	}
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
	ui.Column(c).Shrink(0).Padding(t.Space(2), t.Space(3)).Gap(t.Space(1)).Children(func() {
		if total != "" {
			text(c, total, t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...)
		}
		if w.Error != "" {
			para(c, w.Error, t.Type.Small, t.Color.Danger).Selectable()
		}
	})
}

// chatWorkflowPhase builds the head of a phase: its name, and how far its agents
// are, or once the workflow is over how many there were.
func chatWorkflowPhase(c *ui.Context, t *theme.Tokens, tx locales.Messages, r chatFlowRow, over bool) {
	tail := tx.ChatWorkflowPhaseProgress(r.ended, r.started)
	switch {
	case r.started == 0:
		tail = tx.ChatWorkflowPhaseNone()
	case over:
		tail = tx.ChatWorkflowPhaseAgents(r.started)
	}
	ui.Row(c).Height(t.Chat.Line).Shrink(0).Padding(0, t.Space(1.5)).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
		text(c, r.phase, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		grow(c)
		text(c, tail, t.Type.Caption, t.Color.TextMuted).Shrink(0).FontFeatures(t.Type.Tabular...)
	})
}

// chatWorkflowAgent builds the row of an agent of a workflow, and reports that it
// was asked for the agent's record.
func chatWorkflowAgent(c *ui.Context, t *theme.Tokens, tx locales.Messages, agent *proto.ChatWorkflowAgent, live bool) bool {
	name := agent.Label
	if name == "" {
		name = tx.ChatItemAgent()
	}
	label := tx.ChatAgentLabel(name, chatAgentStateWord(tx, agent.State, false))
	return chatAgentLine(c, t, tx, label, name, agent.Model, agent.State, live, 0)
}

// chatWorkflowTotal is what a workflow that is over took, as far as its summary
// says: its agents, their tokens and tool calls, and its time.
func chatWorkflowTotal(c *ui.Context, tx locales.Messages, w *proto.ChatWorkflow, over bool) string {
	if !over || w.Tokens == 0 && w.ToolCalls == 0 && w.DurationMs == 0 {
		return ""
	}
	var parts []string
	if n := len(w.Agents); n > 0 {
		parts = append(parts, tx.ChatWorkflowPhaseAgents(n))
	}
	if w.Tokens > 0 {
		parts = append(parts, tx.ChatWorkflowTokens(chatTokens(tx, c.Locale(), w.Tokens)))
	}
	if w.ToolCalls > 0 {
		parts = append(parts, tx.ChatWorkflowCalls(w.ToolCalls))
	}
	if w.DurationMs > 0 {
		parts = append(parts, tx.ChatWorkflowTook(chatSpan(tx, time.Duration(w.DurationMs)*time.Millisecond)))
	}
	return strings.Join(parts, " · ")
}
