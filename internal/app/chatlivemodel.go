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
	catalog string // that catalog's own binding, which a disagreement lends out (ADR-0080)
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
	// The window came from the status line, not from this watch.
	cs.liveWindowTake()
}

func (a *App) syncChatModel(c *connection, name string, cs *chatState, visible bool) {
	spec, _ := proto.LookupAgent(cs.agent)
	if !visible || !spec.ChatModelLive {
		cs.stopModelWatch()
		return
	}
	target := proto.ChatModelsParams{Session: name, Agent: cs.agent}
	switch {
	case spec.ChatModelRoles && cs.path == "":
		// agy before its first message: its process in the pane (ADR-0090).
		target.AgentPID = cs.proc.pid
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
		w.binding, w.catalog = "", ""
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(w.c.ctx, chatCallTimeout)
		result, err := w.queue.serve.Models(ctx, p)
		cancel()
		a.o.Platform.Post(func() {
			if a.shutdown || cs.modelWatch != w || read != w.read {
				return
			}
			spec, _ := proto.LookupAgent(p.Agent)
			valid := err == nil && result.ValidLiveFor(spec)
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
				a.applyLiveSelection(cs, result.Current)
				if result.Reason == "" {
					// Each read tells the mode it saw; one without a selection saw nothing.
					cs.pane.Mode = result.Mode
				}
				if currentOnly && w.binding != "" {
					// The adopt row shows this read's selection and sends its binding;
					// once the two sides agree again, the catalog's is back.
					w.binding = w.catalog
					if cs.pane.ModelConflict {
						w.binding = result.Binding
					}
				}
				if !currentOnly {
					cs.pane.ModelOptions, cs.pane.ModelRoles = result.Models, result.Orchestrator
					w.binding, w.catalog = result.Binding, result.Binding
					// The native menu is the fallback where the plugin cannot change
					// the home screen's model itself (ADR-0080).
					cs.pane.ModelMenuReady = p.AgentPID > 0 && result.Reason == "" && len(result.Models) <= 1
				}
			} else {
				a.applyLiveSelection(cs, nil)
				cs.pane.Mode = ""
			}
			a.AfterFrame()
		})
	})
}

// maxLiveModelNames bounds the names kept; past it they start over.
const maxLiveModelNames = 256

// The agent reports the whole selection. An empty effort explicitly clears
// the old variant when the TUI returns to its default. A selection told
// without a name keeps the one it was told by before, in any session.
func (a *App) applyLiveSelection(cs *chatState, m *proto.ChatModelSelection) {
	if m == nil {
		cs.pane.AgentModel = view.ChatModelState{}
		cs.liveWindowTake()
		return
	}
	key := cs.agent + " " + m.ID
	name := m.Name
	switch {
	case name != "":
		if _, ok := a.liveModelNames[key]; a.liveModelNames == nil || !ok && len(a.liveModelNames) >= maxLiveModelNames {
			a.liveModelNames = map[string]string{}
		}
		a.liveModelNames[key] = name
	default:
		name = a.liveModelNames[key]
		if name == "" && cs.pane.AgentModel.ID == m.ID {
			name = cs.pane.AgentModel.Name
		}
	}
	state := view.ChatModelState{ID: m.ID, Name: name, Effort: m.Effort}
	if m.Planner != nil && m.Executor != nil {
		state.Planner, state.Executor = *m.Planner, *m.Executor
	}
	cs.pane.AgentModel = state
	cs.liveWindowTake()
}

func (a *App) chooseLiveModel(name, id, effort string, roles *[2]proto.ChatModelRole, nativeMenu bool) {
	cs := a.chats[name]
	if cs == nil || !cs.pane.On || cs.send.busy || cs.pane.ModelsLoading || cs.modelWatch == nil {
		return
	}
	w := cs.modelWatch
	current := cs.pane.AgentModel
	spec, _ := proto.LookupAgent(cs.agent)
	orch := spec.ChatModelRoles && id == proto.ChatModelOrchestrator
	if orch != (roles != nil) || orch && (effort != "" || !chatRolesOffered(cs.pane.ModelRoles, roles)) {
		return
	}
	// Where OpenCode's TUI and its session disagree, the one choice that can go is
	// the TUI's own: writing it to the session adopts it (ADR-0080).
	adopt := !nativeMenu && cs.pane.ModelConflict && current.ID == id && current.Effort == effort
	block := a.chatSendBlock(name, cs)
	if w.binding == "" || block != view.ChatSendReady && !(adopt && block == view.ChatModelConflict) {
		return
	}
	if nativeMenu {
		if !cs.pane.ModelMenuReady {
			return
		}
	} else if !adopt && (current.ID == id && current.Effort == effort && (!orch || chatRolesSame(current, roles)) || !slices.ContainsFunc(cs.pane.ModelOptions, func(m proto.ChatModelOption) bool {
		return m.ID == id && (effort == "" || slices.Contains(m.Efforts, effort))
	})) {
		// The TUI's selection came from the server, which checks it again.
		return
	}
	p := proto.ChatModelParams{Session: name, Agent: cs.agent, TranscriptPath: w.target.TranscriptPath,
		AgentSessionID: w.target.AgentSessionID, AgentPID: w.target.AgentPID,
		Model: id, Effort: effort, Binding: w.binding, NativeMenu: nativeMenu}
	if orch {
		p.Planner, p.Executor = &proto.ChatModelRole{ID: roles[0].ID, Effort: roles[0].Effort}, &proto.ChatModelRole{ID: roles[1].ID, Effort: roles[1].Effort}
	}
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
			w.binding, w.catalog = "", ""
			// agy given no level takes the model's own (protocol §6.23).
			applied := result.Current.ValidFor(spec) && result.Current.ID == id &&
				(result.Current.Effort == effort || effort == "" && result.Current.Effort != "" && (p.TranscriptPath != "" || spec.ChatModelRoles)) &&
				(!orch || chatRolesTaken(result.Current, roles))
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
				cs.pane.ModelConflict = false
				a.applyLiveSelection(cs, result.Current)
			}
			// The write also invalidates reads started before it. Read back both
			// confirmed and ambiguous outcomes before the next normal poll.
			a.readLiveModel(cs, w, !cs.pane.ModelsLoading)
		})
	})
}

// chatRolesOffered says that both of the Orchestrator's roles are among the candidates the
// picker showed, each at a level its model has (ADR-0090).
func chatRolesOffered(options *proto.ChatModelRoleOptions, roles *[2]proto.ChatModelRole) bool {
	if options == nil || roles == nil {
		return false
	}
	offered := func(r proto.ChatModelRole, list []proto.ChatModelOption) bool {
		return slices.ContainsFunc(list, func(o proto.ChatModelOption) bool {
			return o.ID == r.ID && (r.Effort == "" || slices.Contains(o.Efforts, r.Effort))
		})
	}
	return offered(roles[0], options.Planners) && offered(roles[1], options.Executors)
}

// chatRolesSame says that the agent already runs these roles.
func chatRolesSame(m view.ChatModelState, roles *[2]proto.ChatModelRole) bool {
	return roles != nil && m.Planner.ID == roles[0].ID && m.Planner.Effort == roles[0].Effort &&
		m.Executor.ID == roles[1].ID && m.Executor.Effort == roles[1].Effort
}

// chatRolesTaken says that the agent read back runs the roles chosen: a role given no
// level takes whatever its model's is.
func chatRolesTaken(m *proto.ChatModelSelection, roles *[2]proto.ChatModelRole) bool {
	took := func(r *proto.ChatModelRole, want proto.ChatModelRole) bool {
		return r != nil && r.ID == want.ID && (want.Effort == "" || r.Effort == want.Effort)
	}
	return m != nil && roles != nil && took(m.Planner, roles[0]) && took(m.Executor, roles[1])
}
