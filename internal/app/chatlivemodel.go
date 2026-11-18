package app

import (
	"context"
	"slices"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Refresh only the active selection while a Chat is visible. The full catalog
// can be much larger and is read only when the user opens the picker.
const chatModelPoll = 3 * time.Second

type chatModelWatch struct {
	c       *connection
	queue   *chatQueue
	target  proto.ChatModelsParams
	proc    agentProcess
	cancel  func()
	read    int
	binding string // the catalog the user made their choice from
	retried bool   // one retry per opening if the agent's catalog is still starting
}

func (cs *chatState) stopModelWatch() {
	w := cs.modelWatch
	if w == nil {
		return
	}
	if w.cancel != nil {
		w.cancel()
	}
	cs.modelWatch = nil
	cs.pane.ForgetLiveModel()
}

func (a *App) syncChatModel(c *connection, name string, cs *chatState, visible bool) {
	spec, _ := proto.LookupAgent(cs.agent)
	if !visible || !spec.ChatModelLive {
		cs.stopModelWatch()
		return
	}
	target := proto.ChatModelsParams{Session: name, Agent: cs.agent}
	switch {
	case !spec.ChatAPI:
		target.TranscriptPath = cs.path
	case cs.path != "":
		target.AgentSessionID = cs.path
	default:
		target.AgentPID = cs.proc.pid
	}
	if target.Validate() != nil {
		cs.stopModelWatch()
		return
	}
	if w := cs.modelWatch; w != nil && w.queue == c.chatQueue && w.target == target && w.proc == cs.proc {
		return
	}
	cs.stopModelWatch()
	w := &chatModelWatch{c: c, queue: c.chatQueue, target: target, proc: cs.proc}
	cs.modelWatch = w
	a.readLiveModel(cs, w, !cs.pane.ModelPickerOpen())
}

func (a *App) readLiveModel(cs *chatState, w *chatModelWatch, currentOnly bool) {
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	w.read++
	read := w.read
	p := w.target
	p.CurrentOnly = currentOnly
	if !currentOnly {
		cs.pane.ModelsLoading = true
		cs.pane.ModelMenuReady = false
		w.binding = ""
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(w.c.ctx, chatCallTimeout)
		result, err := w.queue.serve.Models(ctx, p)
		cancel()
		a.o.Platform.Post(func() {
			if a.shutdown || cs.modelWatch != w || read != w.read {
				return
			}
			valid := err == nil && result.ValidLive()
			retry := !currentOnly && !w.retried && (!valid || result.Reason == proto.ChatReasonUnknown || result.Reason == proto.ChatReasonChanged)
			w.cancel = a.after(chatModelPoll, func() {
				w.cancel = nil
				if !a.shutdown && cs.modelWatch == w {
					catalog := retry && cs.pane.ModelPickerOpen() && !cs.send.modelApplying
					if catalog {
						w.retried = true
					}
					a.readLiveModel(cs, w, !catalog)
				}
			})
			if !currentOnly {
				cs.pane.ModelsLoading = false
				cs.pane.ModelOptions = nil
			}
			if valid {
				cs.pane.ModelConflict = result.Reason == proto.ChatReasonModelConflict
				applyLiveSelection(cs, result.Current)
				if !currentOnly {
					cs.pane.ModelOptions = result.Models
					w.binding = result.Binding
					cs.pane.ModelMenuReady = p.AgentPID > 0 && result.Reason == ""
				}
			} else {
				applyLiveSelection(cs, nil)
			}
			a.AfterFrame()
		})
	})
}

// The agent reports the whole selection. An empty effort explicitly clears
// the old variant when the TUI returns to its default.
func applyLiveSelection(cs *chatState, m *proto.ChatModelSelection) {
	if m == nil {
		cs.pane.AgentModel = view.ChatModelState{}
		return
	}
	name := m.Name
	if name == "" && cs.pane.AgentModel.ID == m.ID {
		name = cs.pane.AgentModel.Name
	}
	cs.pane.AgentModel = view.ChatModelState{ID: m.ID, Name: name, Effort: m.Effort}
}

func (a *App) chooseLiveModel(name, id, effort string, nativeMenu bool) {
	cs := a.chats[name]
	if cs == nil || !cs.pane.On || cs.send.busy || cs.pane.ModelsLoading || cs.modelWatch == nil {
		return
	}
	w := cs.modelWatch
	if w.binding == "" || a.chatSendBlock(name, cs) != view.ChatSendReady {
		return
	}
	if nativeMenu {
		if !cs.pane.ModelMenuReady {
			return
		}
	} else {
		current := cs.pane.AgentModel
		if current.ID == id && current.Effort == effort || !slices.ContainsFunc(cs.pane.ModelOptions, func(m proto.ChatModelOption) bool {
			return m.ID == id && (effort == "" || slices.Contains(m.Efforts, effort))
		}) {
			return
		}
	}
	p := proto.ChatModelParams{Session: name, Agent: cs.agent, TranscriptPath: w.target.TranscriptPath,
		AgentSessionID: w.target.AgentSessionID, AgentPID: w.target.AgentPID,
		Model: id, Effort: effort, Binding: w.binding, NativeMenu: nativeMenu}
	if p.Validate() != nil {
		return
	}
	a.noteInput(name)
	a.chatSendClear(cs)
	cs.send.busy, cs.send.modelApplying = true, true
	cs.send.gen++
	gen := cs.send.gen
	a.chatSendSync(name, cs)
	a.worker(func() {
		ctx, cancel := context.WithTimeout(w.c.ctx, chatCallTimeout)
		result, err := w.queue.serve.Model(ctx, p)
		cancel()
		a.o.Platform.Post(func() {
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy, cs.send.modelApplying = false, false
			defer a.AfterFrame()
			if cs.modelWatch != w {
				return
			}
			w.binding = ""
			applied := result.Current.Valid() && result.Current.ID == id &&
				(result.Current.Effort == effort || p.TranscriptPath != "" && effort == "" && result.Current.Effort != "")
			if err != nil || !result.Sent || result.Pasted || result.Command != "" || result.Reason != "" || !nativeMenu && !applied {
				why := view.ChatSendSwitchLost
				if result.Reason == proto.ChatReasonModelConflict {
					cs.pane.ModelConflict, why = true, view.ChatModelConflict
				} else if result.Reason == proto.ChatReasonChanged || result.Reason == proto.ChatReasonConversation {
					why = view.ChatModelChanged
				} else if reason := chatDirectRefusal(result.Reason); reason != view.ChatSendUnconfirmed {
					why = reason
				}
				a.chatSendRefused(cs, why)
			} else if nativeMenu {
				a.chatShow(name, false)
				return
			} else {
				applyLiveSelection(cs, result.Current)
			}
			// The write also invalidates reads started before it. Read back both
			// confirmed and ambiguous outcomes before the next normal poll.
			a.readLiveModel(cs, w, !cs.pane.ModelsLoading)
		})
	})
}
