package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// A subagent's row shows that subagent's own record in place of the conversation
// (ADR-0044): what it was asked, what it said and did, in the same list. It is only
// read. Nothing is written to a subagent, the agent's prompt and its model are the
// conversation's, and a turn's changes are worked out from the conversation's record
// alone, so the box, the prompt and the cards stay with the conversation, a step back.

// ChatSub is the record of one of the agent's own subagents that a Chat shows in
// place of its conversation: which subagent, and what the app holds of its record.
type ChatSub struct {
	// Pane holds the record's rows, as a Chat's does its conversation's.
	Pane *ChatPane
	// ID names the subagent, and Run the workflow it is of, "" for one the
	// conversation or another subagent started: as the agent's files tell them.
	ID, Run string
}

// chatSubOpen shows the record of the subagent id, of the workflow run if that is
// not "".
type chatSubOpen func(id, run string)

// chatSubOpener shows a subagent's record in name's Chat: only the user's click does
// (AGENTS.md invariant 4).
func (m *Model) chatSubOpener(name string) chatSubOpen {
	return func(id, run string) {
		m.do(Action{Kind: DoChatAgentShow, Session: name, ID: id, Name: run})
	}
}

// chatShown is the record name's Chat shows: its conversation's, or that of the
// subagent the user opened.
func (m *Model) chatShown(name string) *ChatPane {
	p := m.Chats[name]
	if p != nil && p.Sub != nil && p.Sub.Pane != nil {
		return p.Sub.Pane
	}
	return p
}

// subShown is what the conversation's snapshot says of the subagent whose record
// shows: what its row calls it, what it is, and how it stands. A snapshot that
// doesn't know it, as one that came anew without it, says only that it is a
// subagent.
func (p *ChatPane) subShown(tx locales.Messages) (name, about, state string) {
	sub, g := p.Sub, &p.agents
	if sub.Run == "" {
		for i := range g.subs {
			if s := &g.subs[i]; s.ID == sub.ID {
				name, about = chatSubagentName(tx, s)
				return name, about, s.State
			}
		}
		return tx.ChatItemAgent(), "", ""
	}
	if i, ok := g.byRun[sub.Run]; ok {
		w := &g.flows[i]
		for k := range w.Agents {
			if agent := &w.Agents[k]; agent.ID == sub.ID {
				if name = agent.Label; name == "" {
					name = tx.ChatItemAgent()
				}
				return name, chatJoin(w.Name, agent.Phase, agent.Model), agent.State
			}
		}
	}
	return tx.ChatItemAgent(), "", ""
}

// chatSubKey keys what a Chat builds for a subagent's record: another subagent's in
// its place is another list, with nothing of the one before.
type chatSubKey struct{ session, run, id string }

// chatSubView builds, where a session's Chat would be, the record of the subagent the
// user opened in it: a bar that leads back to the conversation and says whose record
// it is, and the list. The list has the keyboard, as a Chat's that can't be written
// to: there is no box.
func chatSubView(c *ui.Context, wt *theme.Tokens, m *Model, s stackPane, main *ChatPane, name string, own bool) {
	tx := locales.In(c.Locale())
	sub := main.Sub
	p := sub.Pane
	if name == m.Shown && m.ShowLinkToasts != nil {
		m.ShowLinkToasts(c)
	}
	t := m.chatTokens(wt)
	root := ui.Themed(c.Key(chatSubKey{name, sub.Run, sub.ID}), &t.UI).Background(ui.Transparent).Grow(1).Shrink(1).MinHeight(0).
		HandleInput(m.zoomGesture(ZoomChat))
	if root.FocusWithin() {
		m.zoomFocus = ZoomChat
	}
	quiet := *ui.Local(root, "quiet", func() bool { return name == m.focus.quiet })
	keyboard := own && s.focus && !quiet
	back := func() { m.do(Action{Kind: DoChatAgentShow, Session: name}) }
	who, about, state := main.subShown(tx)
	root.Children(func() {
		chatSubBar(c, t, tx, main, who, about, state, back)
		if p.Phase == ChatGone {
			m.standIn(s, own, empty(c, t, icons.Bot, tx.ChatSubGoneTitle(), tx.ChatSubGoneDesc(), tx.ChatSubBack(), back))
			return
		}
		p.SetCards(false)
		// Only a subagent the snapshot says is running may still write to it, and
		// the turn it left ended as the subagent did.
		over, as := true, chatTurnDone
		switch state {
		case proto.ChatAgentRunning:
			over = false
		case proto.ChatAgentFailed:
			as = chatTurnFailed
		case proto.ChatAgentStopped, proto.ChatAgentInterrupted:
			as = chatTurnInterrupted
		}
		p.setOver(over, as)
		p.laidOut()
		p.settle()
		loading := p.Phase == ChatLoading || p.More || p.Paging
		p.list.Key = func(i int) any { return p.entryKey(i) }
		p.list.FollowEnd = !c.Now().Before(p.followAt)
		list := ui.List(c, &p.list, len(p.entries), func(i int) { chatRow(c, t, m, p, name, i) }).
			Grow(1).Shrink(1).MinHeight(0).Padding(t.Space(3), 0).Focusable().FocusRing(false).Label(tx.ChatSubList())
		if own {
			list.Bind(m.termHandle(s.id))
			if keyboard {
				list.AutoFocus()
			}
		}
		list.Children(func() {
			if len(p.items) == 0 && loading {
				ui.Column(c).Fill().Center().Children(func() { text(c, tx.ChatSubLoading(), t.Type.Small, t.Color.TextMuted) })
			}
		})
		chatKeys(list, p)
		if list.Shortcut(0, ui.KeyEscape) {
			back()
		}
		p.view = list.LayoutBounds().H
		first, last := p.list.Visible()
		if p.More && !p.Paging && (len(p.items) == 0 || last >= 0 && first <= chatHistoryRoom) {
			m.do(Action{Kind: DoChatHistory, Session: name})
		}
		if len(p.entries) > 0 && last >= 0 && !p.list.AtEnd() {
			chatToLatest(c, t, p, 0, state == proto.ChatAgentRunning && main.agents.live)
		}
	})
	if p.linkOpen {
		chatLinkDialog(c, m, p, name)
	}
}

// chatSubBar builds the bar over a subagent's record, as wide as the list's column:
// the way back to the conversation, then whose record it is, as its row said, and
// how it stands. While the agent of the conversation asks the user something, which
// only the conversation shows, a dot and a word say so beside the way back: the one
// thing here that is the user's to deal with (DESIGN §5).
func chatSubBar(c *ui.Context, t *theme.Tokens, tx locales.Messages, main *ChatPane, name, about, state string, back func()) {
	ui.Row(c.Key("chat-sub-bar")).Shrink(0).Justify(ui.Center).Padding(t.Space(1.5), t.Chat.Inset).Children(func() {
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
			// Its hover reaches past where the column's text starts, as a line of
			// the work's does: the arrow stands near the column's edge.
			b := widget.Button(c, widget.Ghost, tx.ChatSubBack(), widget.Icon(icons.ArrowLeft), widget.Compact()).
				Shrink(0).Margin(0, 0, 0, -t.Space(1.5))
			if b.Clicked() {
				back()
			}
			if main.promptOpen() {
				ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
					dot := t.SessionRow.Dot
					ui.Box(c).Size(dot, dot).Radius(dot / 2).Background(t.SessionRow.PendingDot)
					text(c, tx.ChatSubWaiting(), t.Type.Small, t.Color.Text)
				})
			}
			ui.Box(c).Width(1).Height(t.Icon.Small).Shrink(0).Background(t.Color.Hairline)
			icon(c, icons.Bot, t.Icon.Small, t.Color.TextMuted)
			text(c, name, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0).Tooltip(name)
			if about != "" {
				text(c, about, t.Type.Caption, t.Color.TextMuted).Shrink(100).MinWidth(0)
			}
			grow(c)
			chatAgentState(c, t, tx, state, false, main.agents.live)
		})
	})
	ui.Box(c).Height(1).Shrink(0).Background(t.Color.Hairline)
}
