package app

import (
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// A command of the model picker can bring up the agent's confirmation, which no hook
// tells of: a paste then is dropped and Enter answers it (S12). Till the record shows the
// command, sending waits, and the screen is read as while the session waits, for the
// confirmation to show in the Chat (ADR-0024).
const (
	// chatSwitchWait is how long the Chat waits for the command's result with no prompt
	// on the screen: past it, the command or its result went astray, and sending goes
	// again.
	chatSwitchWait = 10 * time.Second
)

// chatSwitchBegin starts the wait for command's result, as Enter went. UI thread.
func (a *App) chatSwitchBegin(cs *chatState, command string) {
	a.chatSwitchEnd(cs)
	cs.send.switching, cs.send.switchFrom = command, cs.end
	a.chatSwitchArm(cs)
}

// chatSwitchArm ends the wait in a while, unless the agent's prompt shows then, which
// the user is to answer however long they take, or nothing reads the screen, as with the
// Chat not showing: nothing has looked, and the rows come as it shows again.
func (a *App) chatSwitchArm(cs *chatState) {
	cs.send.switchTimer = a.after(chatSwitchWait, func() {
		cs.send.switchTimer = nil
		if a.shutdown || cs.send.switching == "" {
			return
		}
		if cs.pane.Prompt.Open || !cs.prompt.on {
			a.chatSwitchArm(cs)
			return
		}
		a.logf("chat switch: no result")
		a.chatSwitchEnd(cs)
		a.chatSendRefused(cs, view.ChatSendSwitchLost)
		a.AfterFrame()
	})
}

// chatSwitchEnd stops waiting. UI thread.
func (a *App) chatSwitchEnd(cs *chatState) {
	if cs.send.switchTimer != nil {
		cs.send.switchTimer()
	}
	cs.send.switching, cs.send.switchTimer = "", nil
}

// chatSwitchResult ends the wait as the record shows the command: confirmed, cancelled
// or taken at once, Claude writes it as a line of the user's, the command as it went,
// after where the record ended then. UI thread.
func (a *App) chatSwitchResult(cs *chatState, rows []proto.ChatRow) {
	if cs.send.switching == "" {
		return
	}
	for _, r := range rows {
		if r.Kind == proto.ChatKindUser && r.Offset >= cs.send.switchFrom && r.Text == cs.send.switching {
			a.chatSwitchEnd(cs)
			return
		}
	}
}

// chatModelTake takes what an event says of the agent's model settings (protocol §6.13):
// a reset says all there is, and other events only what they carry, as one resuming
// knows nothing of what came before it. UI thread.
func (a *App) chatModelTake(cs *chatState, m *proto.ChatModel, reset bool) {
	if reset {
		cs.pane.AgentModel = view.ChatModelState{}
	}
	if m == nil {
		return
	}
	am := &cs.pane.AgentModel
	if m.ID != "" {
		am.ID = m.ID
	}
	if m.Name != "" {
		am.Name = m.Name
	}
	if m.Effort != "" {
		am.Effort = m.Effort
	}
	if m.Ultracode != nil {
		am.Ultracode = *m.Ultracode
	}
}
