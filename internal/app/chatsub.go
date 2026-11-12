package app

import (
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// A Chat can show, in place of its conversation, the record of one of the agent's
// own subagents (ADR-0044): the user opened it from the subagent's row, and goes
// back from it. It is a subscription of its own beside the conversation's, which
// stays: what the subagents are doing, the one shown among them, comes with the
// conversation's rows. Nothing is sent from it, and nothing of the session is
// told by it: it is only read.

// chatSubShow takes the user's opening of the record of the subagent id of
// name's conversation, of the workflow run if that is not "", in place of the
// conversation in its Chat; with no id, their going back. The names are the
// agent's, as its files told them: one that can't be the name of a record of this
// conversation's opens nothing. UI thread.
func (a *App) chatSubShow(name, id, run string) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	if id == "" {
		a.chatSubDrop(cs)
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	file := spec.SubagentRecord(cs.path, run, id)
	if file == "" || !cs.pane.On {
		return
	}
	if cs.sub != nil && cs.sub.path == file {
		return
	}
	a.chatSubDrop(cs)
	sub := &chatState{pane: &view.ChatPane{Agent: cs.agent, On: true, Phase: view.ChatLoading}, agent: cs.agent, path: file}
	cs.sub = sub
	cs.pane.Sub = &view.ChatSub{Pane: sub.pane, ID: id, Run: run}
}

// chatSubDrop lets go of the subagent's record a Chat shows, if it does: the
// conversation shows again. UI thread.
func (a *App) chatSubDrop(cs *chatState) {
	sub := cs.sub
	if sub == nil {
		return
	}
	a.chatEndSubscription(sub)
	a.chatStopRetry(sub)
	a.chatImagesDrop(sub)
	sub.generation++
	cs.sub, cs.pane.Sub = nil, nil
}

// chatShown is the record name's Chat shows: its conversation's, or that of the
// subagent the user opened. What the list asks for is asked of it.
func (a *App) chatShown(name string) *chatState {
	cs := a.chats[name]
	if cs != nil && cs.sub != nil {
		return cs.sub
	}
	return cs
}

// chatSubSync keeps a subscription for the subagent's record a Chat shows, as
// syncChats does for its conversation.
func (a *App) chatSubSync(c *connection, name string, cs *chatState, shows, ready bool) {
	sub := cs.sub
	if sub == nil {
		return
	}
	switch {
	case !ready:
		if sub.id != "" {
			a.chatLost(sub)
		}
	case shows && sub.id == "" && !sub.waiting && sub.pane.Phase != view.ChatGone:
		a.chatSubscribe(c, name, sub)
	case !shows && sub.id != "":
		a.chatEndSubscription(sub)
	}
	sub.pane.Home = a.serverHome
	if sub.meta != nil {
		sub.pane.Dir = sub.meta.CWD
	}
	a.chatImagesPump(sub)
}
