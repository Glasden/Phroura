package app

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Codex's conversation begins with the first message, and until then no record tells
// of it, nor any hook (protocol appendix B): its process in the pane is all there is,
// and its status line tells the model settings, which serve reads by pane (ADR-0082).
const (
	// paneModelRetry is how long a read that found no model waits before the next:
	// the TUI may not have drawn its status line yet.
	paneModelRetry = 2 * time.Second
	// paneModelTries bounds the reads of one process that find none: a status line
	// with no model in it never shows one.
	paneModelTries = 3
	// paneHookGrace is how long a hook can come before a snapshot shows the process
	// it is of: serve looks at the panes every DefaultTmuxIntervalMs.
	paneHookGrace = 2 * time.Duration(proto.DefaultTmuxIntervalMs) * time.Millisecond
)

// chatPaneModelState is the reading of a Chat's model settings from its agent's pane.
type chatPaneModelState struct {
	proc    agentProcess // the process the reads below are of
	read    int          // goes up with each read, for what one brings back late
	busy    bool         // a read is on its way
	catalog bool         // the read on its way is the picker's, with the catalog
	tries   int          // reads of proc that found no model
	next    time.Time    // after one found none, when the next may go
	// switching is the send generation of a switch on its way to serve, 0 for none;
	// drop keeps it from going while it waits its turn in the queue.
	switching int
	drop      func()
}

// resumedRecord is the record of a conversation the user resumed in a session, which
// its Chat reads until the agent there names one (ADR-0082).
type resumedRecord struct {
	kind, path string
	// id and created are the tmux session instance's, "" before a snapshot showed it;
	// proc is the agent process it was offered for, zero before the first.
	id, created string
	proc        agentProcess
}

// paneSeen remembers the last agent process shown in a session's pane, when it was
// seen, and whether the current snapshot says it takes submit chords.
type paneSeen struct {
	proc  agentProcess
	last  time.Time
	steer string
}

// paneOffered says that kind's Chat with no record is offered by its process in the
// pane alone: it tells no state of its own (AgentSpec.HookState), and its conversation
// begins with the first message (ADR-0082).
func paneOffered(kind string) bool {
	spec, _ := proto.LookupAgent(kind)
	return spec.HookState && agentChatsBeforeRecord(kind)
}

// paneModels says that a Chat's model settings come from its agent's pane: Codex's,
// before its first message names a record (ADR-0082).
func paneModels(cs *chatState) bool {
	spec, _ := proto.LookupAgent(cs.agent)
	return cs.path == "" && spec.ChatModelCatalog && !spec.ChatModelLive && paneOffered(cs.agent)
}

// chatPaneBeforeRecord takes an agent in name's pane that a snapshot tells neither a
// state nor a conversation of. One paneOffered hasn't begun its conversation while no
// record of its kind is known for the session, and the Chat is on offer with none
// (ADR-0082). In a session the user resumed a conversation in, the Chat reads that
// one's record first. It reports whether it offered one. UI thread.
func (a *App) chatPaneBeforeRecord(name, kind string, proc agentProcess) bool {
	if !paneOffered(kind) || proc.pid == 0 {
		return false
	}
	if st, ok := a.statuses[name]; ok && st.kind == kind && st.chatRecord != "" {
		// A record told of in the session: its process is on, or one that went a
		// moment ago, whose status goes in a while (showStatuses). One that came
		// before this process did went with paneMoved.
		delete(a.resumed, name)
		return false
	}
	if cs := a.chats[name]; cs != nil && cs.agent == kind && cs.proc == proc && cs.path != "" {
		return false
	}
	if r, ok := a.resumed[name]; ok && r.kind == kind && r.proc == proc {
		// resumedCheck bound it to this process, or dropped it.
		a.chatNote(name, kind, r.path, proc, false, "")
		return true
	}
	a.chatBeforeRecord(name, kind, proc)
	return true
}

// paneMoved keeps the agent process a snapshot shows in name's pane. Another Codex there
// than the one seen last hasn't begun a conversation the session's status could tell of,
// and nothing on its way from the Chat was for it (ADR-0082): a send or a switch goes, and
// so does the status of the one before, the record and the state, as a send would
// otherwise go by it to this one. A status is the one before's when its snapshot told it,
// or its hook did longer ago than a hook can come before a snapshot shows its process;
// one younger may be this process's hook, which serve's next look shows.
// UI thread.
func (a *App) paneMoved(name string, ag *proto.PaneAgent, now time.Time) {
	proc := agentProcess{ag.Kind, ag.PID}
	seen, ok := a.panes[name]
	if a.panes == nil {
		a.panes = map[string]paneSeen{}
	}
	a.panes[name] = paneSeen{proc: proc, last: now, steer: ag.Steer}
	kind := proto.ShownAgentKind(proc.kind)
	if !ok || seen.proc == proc {
		return
	}
	cs := a.chats[name]
	if cs != nil {
		// Completion targets the process in the pane even before its record is known.
		cs.chatCompleteForget()
	}
	if !paneOffered(kind) {
		return
	}
	if cs != nil && cs.agent == kind {
		a.chatSendForget(cs)
		a.paneModelStop(cs, true)
	}
	if st, had := a.statuses[name]; had && st.kind == kind && (st.chatProcess == seen.proc || now.Sub(st.at) > paneHookGrace) {
		delete(a.statuses, name)
	}
}

// resumedCheck takes what a snapshot shows of a session a conversation was resumed in:
// the record is the first Codex process's there, in this instance of the session, and
// only until it names one. Its Chat, offered by that process alone, goes with it.
// UI thread.
func (a *App) resumedCheck(s proto.TmuxSession, ag *proto.PaneAgent) {
	r, ok := a.resumed[s.Name]
	if !ok {
		return
	}
	if r.id == "" {
		r.id, r.created = s.ID, s.Created
	}
	gone, named := r.id != s.ID || r.created != s.Created, false
	switch {
	case gone:
	case ag == nil:
		gone = r.proc.pid != 0
	case proto.ShownAgentKind(ag.Kind) != r.kind:
		gone = true
	case r.proc.pid != 0 && r.proc != (agentProcess{ag.Kind, ag.PID}):
		gone = true
	case ag.TranscriptPath != "":
		// It names its record: the Chat goes on by that (applySelf).
		named = true
	default:
		r.proc = agentProcess{ag.Kind, ag.PID}
	}
	if !gone && !named {
		a.resumed[s.Name] = r
		return
	}
	delete(a.resumed, s.Name)
	if !gone || r.proc.pid == 0 {
		return
	}
	if cs := a.chats[s.Name]; cs != nil && cs.agent == r.kind && cs.path == r.path {
		if st, told := a.statuses[s.Name]; !told || st.kind != r.kind || st.chatRecord == "" {
			a.chatAgentGone(s.Name)
		}
	}
}

// chatPaneSweep takes a snapshot's agents, the pane's agent of each session by name:
// a Chat offered by a process alone goes with it, as no status of its own ends it, and
// a resumed record goes with its session. UI thread.
func (a *App) chatPaneSweep(s proto.TmuxSnapshot, agents map[string]*proto.PaneAgent) {
	for name, cs := range a.chats {
		ag := agents[name]
		if cs.path == "" && cs.pane.Available && paneOffered(cs.agent) && (ag == nil || proto.ShownAgentKind(ag.Kind) != cs.agent) {
			a.chatAgentGone(name)
		}
	}
	shown := func(name string) bool {
		return slices.ContainsFunc(s.Sessions, func(t proto.TmuxSession) bool { return t.Name == name })
	}
	for name := range a.resumed {
		if !a.creating[name] && !shown(name) {
			delete(a.resumed, name)
		}
	}
	for name, seen := range a.panes {
		if !shown(name) {
			delete(a.panes, name)
		} else if agents[name] == nil && seen.steer != "" {
			// Keep the process for comparison when an agent comes back to the
			// foreground. Only a pane that shows one can offer steering.
			seen.steer = ""
			a.panes[name] = seen
		}
	}
}

// chatPaneAgain offers name's Chat again from the agent the last snapshot showed in its
// pane: once a status went, no snapshot may come to tell it. UI thread.
func (a *App) chatPaneAgain(name string) {
	if a.tmux == nil {
		return
	}
	for i := range a.tmux.Sessions {
		if a.tmux.Sessions[i].Name != name {
			continue
		}
		if pane, _ := sessionPanes(a.tmux.Sessions[i]); pane != nil && pane.Agent != nil {
			if ag := pane.Agent; ag.State == "" && ag.SessionID == "" && ag.TranscriptPath == "" {
				a.chatPaneBeforeRecord(name, proto.ShownAgentKind(ag.Kind), agentProcess{ag.Kind, ag.PID})
			}
		}
		return
	}
}

// noteResumed keeps the record of the conversation of kind with id, which the session
// name was made to resume, for its Chat to read until the agent names one: before its
// first message Codex names none, and its Chat would show a conversation that hasn't
// begun (ADR-0082). UI thread.
func (a *App) noteResumed(name, kind, id string) {
	if !paneOffered(kind) {
		return
	}
	spec, _ := proto.LookupAgent(kind)
	for _, s := range a.history {
		// As serve reads it: under the agent's own layout (protocol §6.13).
		if s.Agent == kind && s.ID == id && validChatRef(kind, s.TranscriptPath) && spec.TranscriptRoot(s.TranscriptPath) != "" {
			if a.resumed == nil {
				a.resumed = map[string]resumedRecord{}
			}
			a.resumed[name] = resumedRecord{kind: kind, path: s.TranscriptPath}
			return
		}
	}
}

// syncPaneModel reads the model settings a visible Chat's pane shows, while it shows
// none. UI thread.
func (a *App) syncPaneModel(c *connection, name string, cs *chatState, visible bool) {
	pm := &cs.paneModel
	if pm.proc != cs.proc {
		// Reads of the process before say nothing of this one.
		a.paneModelStop(cs, false)
		pm.proc, pm.tries, pm.next = cs.proc, 0, time.Time{}
	}
	if !visible || !paneModels(cs) || pm.busy || cs.pane.AgentModel.ID != "" || pm.tries >= paneModelTries || a.now().Before(pm.next) {
		return
	}
	a.readPaneModel(c, name, cs, true)
}

// readPaneModel asks serve for the Codex catalog of name's pane with the model its
// status line shows, or for that model alone. UI thread.
func (a *App) readPaneModel(c *connection, name string, cs *chatState, currentOnly bool) {
	p := proto.ChatModelsParams{Session: name, Agent: cs.agent, CurrentOnly: currentOnly}
	if p.Validate() != nil {
		return
	}
	pm := &cs.paneModel
	pm.read++
	read, q := pm.read, c.chatQueue
	pm.busy, pm.catalog = true, !currentOnly
	if !currentOnly {
		cs.pane.ModelsLoading = true
	}
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		res, err := q.serve.Models(ctx, p)
		a.o.Platform.Post(func() {
			// A read another took the place of, or one of a process or a record
			// since, cleared what it set (paneModelStop). A session renamed keeps
			// its Chat.
			if a.shutdown || pm.read != read {
				return
			}
			pm.busy, pm.catalog = false, false
			defer a.AfterFrame()
			if !currentOnly {
				cs.pane.ModelsLoading = false
			}
			if !paneModels(cs) {
				// The record named since tells the settings, and its picker reads.
				return
			}
			valid := err == nil && res.Valid()
			if !currentOnly {
				cs.pane.ModelOptions = nil
				if valid {
					cs.pane.ModelOptions = res.Models
				}
			}
			if valid && res.Current != nil {
				a.takePaneModel(cs, res.Current)
				return
			}
			if currentOnly {
				if pm.tries++; pm.tries < paneModelTries {
					pm.next = a.now().Add(paneModelRetry)
					a.after(paneModelRetry, a.AfterFrame)
				}
			}
		})
	})
}

// takePaneModel puts the model settings a pane shows into its Chat. UI thread.
func (a *App) takePaneModel(cs *chatState, m *proto.ChatModelSelection) {
	cs.pane.AgentModel = view.ChatModelState{ID: m.ID, Name: m.Name, Effort: m.Effort, Speed: m.Speed}
}

// paneModelStop leaves what the Chat read from its pane: its record is named, or its
// process is another. What a read on its way brings back goes, and the picker's wait for
// it ends. With switches, a switch waiting its turn doesn't go either: it was for the
// process before. UI thread.
func (a *App) paneModelStop(cs *chatState, switches bool) {
	pm := &cs.paneModel
	if pm.busy && pm.catalog {
		cs.pane.ModelsLoading = false
	}
	pm.read++
	pm.busy, pm.catalog = false, false
	if switches {
		if pm.drop != nil {
			pm.drop()
		}
		pm.drop, pm.switching = nil, 0
	}
}

// choosePaneModel changes the model settings of a Codex that hasn't begun its
// conversation: serve sends the command and reads the status line after, as no record
// will tell (ADR-0082). Only a model and effort advertised to this Chat go, and a
// speed of the model's, "" for none (ADR-0103). UI thread.
func (a *App) choosePaneModel(name string, cs *chatState, id, effort, speed string) {
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil || !cs.pane.On || cs.send.busy || cs.pane.ModelsLoading {
		return
	}
	if current := cs.pane.AgentModel; current.ID == id && current.Effort == effort && (speed == "" || speed == current.Speed) {
		return
	}
	i := slices.IndexFunc(cs.pane.ModelOptions, func(o proto.ChatModelOption) bool {
		return chatModelOffers(o, id, effort, speed)
	})
	if i < 0 || a.chatSendBlock(name, cs) != view.ChatSendReady {
		return
	}
	p := proto.ChatModelParams{Session: name, Agent: cs.agent, Model: id, Effort: effort, Speed: speed}
	if p.Validate() != nil {
		return
	}
	option := cs.pane.ModelOptions[i]
	a.noteInput(name)
	a.chatSendClear(cs)
	pm := &cs.paneModel
	cs.send.busy = true
	cs.send.gen++
	gen, q, proc := cs.send.gen, c.chatQueue, cs.proc
	pm.switching = gen
	var dropped atomic.Bool
	pm.drop = func() { dropped.Store(true) }
	a.chatSendSync(name, cs)
	q.add(a.worker, func() {
		var result proto.ChatModelResult
		var err error
		// serve checks the agent and its composer, and knows nothing of the process
		// the user chose for: one that took its place while this waited stops it here.
		if !dropped.Load() {
			ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
			result, err = q.serve.Model(ctx, p)
			cancel()
		}
		a.o.Platform.Post(func() {
			if pm.switching == gen {
				pm.switching, pm.drop = 0, nil
			}
			if a.shutdown || cs.send.gen != gen {
				return
			}
			cs.send.busy = false
			defer a.AfterFrame()
			if dropped.Load() || !paneModels(cs) || cs.proc != proc {
				// The record named since tells the settings, or another process is
				// the pane's: nothing of this switch is the Chat's to say.
				return
			}
			if err != nil || !result.Sent || result.Reason != "" {
				why := view.ChatSendSwitchLost
				if reason := chatDirectRefusal(result.Reason); reason != view.ChatSendUnconfirmed {
					why = reason
				}
				a.chatSendRefused(cs, why)
				return
			}
			if current := result.Current; current.ValidCodex() {
				a.takePaneModel(cs, current)
				if current.ID != id || current.Effort != effort || speed != "" && current.Speed != speed {
					// Codex turned it down: the model is not available, or the level
					// or the speed not one of its.
					a.chatSendRefused(cs, view.ChatSendSwitchLost)
				}
				return
			}
			// A status line with no model in it shows nothing to go by: what was asked
			// for went, and the first turn's record will tell.
			a.takePaneModel(cs, &proto.ChatModelSelection{ID: id, Name: option.Name, Effort: effort})
		})
	})
}
