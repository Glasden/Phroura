package app

import (
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// A session's subagents tab can show the record of one of the agent's own
// subagents (ADR-0067, after ADR-0044): the user opened it from the subagent's row,
// in the tab or in the Chat, and goes back from it to the tab's list. It is a
// subscription of its own beside the conversation's, which stays as it was. Nothing
// is sent from it, and nothing of the session is told by it: it is only read.

// chatSubShow takes the user's opening of the record of the subagent id of name's
// conversation, of the workflow run if that is not "": the session's subagents tab
// opens, or is chosen, and shows it. With no id, their going back to the tab's list.
// The names are the agent's, as its files told them: one that can't be the name of a
// record of this conversation's opens nothing. UI thread.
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
	if file == "" {
		return
	}
	tab := a.openAgentsTab(name)
	if tab == nil {
		return
	}
	a.swarmClose(cs)
	if cs.sub != nil && cs.sub.path == file {
		return
	}
	a.chatSubDrop(cs)
	sub := &chatState{pane: &view.ChatPane{Agent: cs.agent, On: true, Phase: view.ChatLoading, InTab: tab.id}, agent: cs.agent, path: file}
	cs.sub = sub
	cs.pane.Sub = &view.ChatSub{Pane: sub.pane, ID: id, Run: run}
}

// chatSubDrop lets go of the subagent's record the subagents tab shows, if it does:
// the tab's list shows again. UI thread.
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

// chatRecord is the record of name's that an action of the view names: its
// conversation's, or with tab that of the subagent its subagents tab tab shows, nil
// where that tab shows none.
func (a *App) chatRecord(name, tab string) *chatState {
	cs := a.chats[name]
	if cs == nil || tab == "" {
		return cs
	}
	if cs.sub != nil && cs.sub.pane.InTab == tab {
		return cs.sub
	}
	return nil
}

// chatSubSync keeps a subscription for the subagent's record while the subagents
// tab shows it, as syncChats does for the conversation.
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
