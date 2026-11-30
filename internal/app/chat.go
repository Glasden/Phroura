package app

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const (
	// chatRetryFirst and chatRetryMost space the subscriptions after one that ended or
	// failed: a record being replaced comes back at once, and one that keeps ending
	// must not take channel B's time.
	chatRetryFirst = time.Second
	chatRetryMost  = 30 * time.Second
	// chatCallTimeout bounds a call: one that takes longer closes channel B (chanb), and
	// its subscriptions with it, so that a subscribe timing out leaves nothing behind.
	chatCallTimeout = 30 * time.Second
)

// chatState is the app's side of one session's Chat (ADR-0023). Its rows live in
// pane, in memory only: nothing here goes to the disk or the log (invariant 3).
type chatState struct {
	pane  *view.ChatPane
	agent string
	// path is the record key: a transcript path or OpenCode's session ID. follows
	// counts the records followed, for a read that comes back after another.
	path    string
	follows int
	// proc is the agent process whose conversation the Chat shows: the one that named
	// its record last, or offered it with none yet. Zero while not known.
	proc agentProcess
	// id is the subscription, "" while there is none. Ended subscriptions and those
	// of a channel gone are never named again.
	id string
	// file, start and end are what the rows held cover: known says that they can
	// resume, and after a change of record, or a gap, they can't.
	file       string
	start, end int64
	known      bool
	apiState   string
	// generation goes up as the rows are replaced, for what a call brings back late.
	generation int
	// waiting says that a retry is on its timer, and retry cancels it.
	waiting bool
	retry   func()
	wait    time.Duration
	// prompt reads the screen for the agent's prompt while the Chat waits.
	prompt chatPromptState
	// send is the user's sending from the Chat (chatsend.go).
	send       chatSendState
	modelWatch *chatModelWatch
	// paneModel reads the model settings from the pane while no record tells them
	// (ADR-0082).
	paneModel chatPaneModelState
	attach    chatAttachState
	// Completion request counters invalidate replies of a previous pane or query.
	commandsRead, filesRead int
	shellRead               uint64
	shellDirRead            uint64
	shellDirApplied         uint64
	// meta is what the record last said of the session, nil while not known
	// (protocol §6.13): where the agent works and the git branch there.
	meta *proto.ChatMeta
	// base is the agent's model settings as its record begins, before the record says
	// any (protocol §6.13): those of the record before in the same agent process, or the
	// model a hook named at its start. What the record says goes over it.
	base view.ChatModelState
	// live is what the agent's status line said last of this record's model settings
	// (protocol §6.13, ADR-0037), nil while it said none.
	live *proto.ChatModel
	// images are the images of the record's tools' results taken (chatimages.go).
	images chatImages
	// sub is the record of one of the agent's own subagents that the session's
	// subagents tab shows, nil for none (chatsub.go). Of its own fields only those of
	// a subscription and its rows are used.
	sub *chatState
	// board is the subscription to the conversation's subagents (subagents.go).
	board subagentsWatch
	// swarm is the subscription to its swarm's board while the subagents tab shows it
	// (swarmboard.go).
	swarm swarmWatch
	// statsGone records a final stats failure until this conversation changes.
	statsGone bool
}

// liveModel is an agent.model as the app keeps it for a session: the record it is
// of, and the settings.
type liveModel struct {
	kind, path string
	model      proto.ChatModel
}

// chatSameRecord says whether two paths name one record: the same conversation by
// another spelling of its path, as with a linked configuration directory.
func chatSameRecord(kind, a, b string) bool {
	spec, _ := proto.LookupAgent(kind)
	if aid, bid := spec.RecordID(a), spec.RecordID(b); aid != "" && bid != "" {
		return aid == bid
	}
	return a == b
}

// chatLiveFor takes for cs what the session's status line said of its record.
func (a *App) chatLiveFor(name string, cs *chatState) {
	a.chatContextFor(name, cs)
	cs.live = nil
	if lm, ok := a.liveModels[name]; ok && lm.kind == cs.agent && chatSameRecord(cs.agent, lm.path, cs.path) {
		m := lm.model
		cs.live = &m
	}
}

// applyModel takes an agent.model of channel A (protocol §5.5): kept for the
// session, and merged into its Chat's model settings while that reads the record.
// It tells nothing else. UI thread.
func (a *App) applyModel(m chana.Model) {
	name, p := m.Session.Name, m.Params
	kind := proto.ShownAgentKind(p.Agent.Kind)
	if a.liveModels == nil {
		a.liveModels = map[string]liveModel{}
	}
	a.liveModels[name] = liveModel{kind: kind, path: p.Agent.TranscriptPath, model: p.Model}
	cs := a.chats[name]
	if cs == nil || cs.agent != kind || !chatSameRecord(kind, cs.path, p.Agent.TranscriptPath) {
		return
	}
	model := p.Model
	cs.live = &model
	a.chatModelTake(cs, &model, false)
	cs.liveWindowTake()
	a.AfterFrame()
}

// liveWindowTake has the Chat of an agent whose picker reads the running TUI
// (ChatModelLive) take the window its status line told (agy, ADR-0090 §4):
// the selection the picker reads has none, and chatModelTake leaves such a
// Chat's model alone. The window stays as the selection changes: the status
// line tells it again once it is another. UI thread.
func (cs *chatState) liveWindowTake() {
	spec, _ := proto.LookupAgent(cs.agent)
	if !spec.ChatModelLive || !spec.StatuslineWindow || !cs.pane.Available {
		return
	}
	if cs.live != nil && cs.live.Window != 0 {
		cs.pane.AgentModel.Window = cs.live.Window
	}
}

// chatIDPrefix is the start of a subscription's ID (protocol §6.13).
const chatIDPrefix = "cs_"

// chatQueue makes one serve's Chat calls one at a time, in the order the UI thread asked.
// Goroutines of their own could reach it in any order, and an unsubscribe that overtakes
// its subscribe ends nothing: the subscription stays, with no one to end it, and takes
// one of the few the server allows (protocol §6.13).
type chatQueue struct {
	// serve is the one serve these calls can reach: what is left here as another
	// takes its place fails, and leaves nothing on that one.
	serve   *chanb.ChatCalls
	mu      sync.Mutex
	queue   []func()
	running bool
}

// add queues a call, and has start run the queue unless something does already.
func (q *chatQueue) add(start func(func()), call func()) {
	q.mu.Lock()
	q.queue = append(q.queue, call)
	idle := !q.running
	q.running = true
	q.mu.Unlock()
	if idle {
		start(q.run)
	}
}

func (q *chatQueue) run() {
	for {
		q.mu.Lock()
		if len(q.queue) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		call := q.queue[0]
		q.queue = q.queue[1:]
		q.mu.Unlock()
		call()
	}
}

// chatNote takes the record a hook names for a session: with chatBeforeRecord, the only
// thing that offers a Chat. A status never shows one, nor takes one away (AGENTS.md
// invariant 4). proc is the agent process that names it, zero if not known; same says
// that the process which named the record before names this one: what it was on goes
// on into a new record, as a new conversation keeps the process's model. model is the
// one a hook said the conversation started on, "" when it didn't. UI thread.
func (a *App) chatNote(name, kind, file string, proc agentProcess, same bool, model string) {
	if file == "" || !agentHasChat(kind) || !validChatRef(kind, file) {
		return
	}
	cs := a.chats[name]
	if cs == nil {
		cs = a.newChat(name, kind, file)
		a.chatLiveFor(name, cs)
		a.chatModelTake(cs, cs.live, false)
	}
	cs.pane.Available = true
	agentChanged := cs.agent != kind
	apiProcessChanged := proto.AgentChatAPI(kind) && cs.proc.pid != 0 && proc.pid != 0 && cs.proc != proc
	// A Codex is the pane's: its hook names the agent process nearest it and a snapshot
	// the one nearest the pane, which a wrapper between makes two (ADR-0069). The pane
	// still showing the process the Chat was offered for, this is its record; a snapshot
	// showing another, another's (ADR-0082).
	paneSame := paneOffered(kind) && cs.proc.pid != 0 && a.panes[name].proc == cs.proc
	if cs.path == "" && !agentChanged && (proc.pid == 0 || proc == cs.proc || paneSame) {
		// The conversation the Chat was on offer for has begun, and this is its record:
		// the Chat goes on into it as it is, with its box where it is and a send on its
		// way still going (ADR-0062). Nothing was subscribed, nor read. Another process's
		// record starts it over, as any other record does, and what was on its way to the
		// one before goes: agy runs its hooks itself, so a hook's process is the pane's.
		// What Codex's pane showed of the model is where its record begins (ADR-0082).
		if paneModels(cs) {
			cs.base = cs.pane.AgentModel
			a.paneModelStop(cs, false)
		}
		cs.chatCompleteForget()
		cs.path = file
		a.chatLiveFor(name, cs)
		a.chatModelTake(cs, cs.live, false)
		cs.liveWindowTake()
	}
	moved := cs.path != "" && cs.path != file && !agentChanged && !apiProcessChanged && chatSameRecord(kind, cs.path, file)
	if moved {
		a.chatMoved(name, cs, file)
	} else if cs.path != file || agentChanged || apiProcessChanged {
		var base view.ChatModelState
		if spec, _ := proto.LookupAgent(kind); same && !agentChanged && !spec.ChatModelLive {
			base = cs.pane.AgentModel
		}
		if model != "" && model != base.ID {
			base.ID, base.Name, base.Window = model, "", 0
		}
		a.chatFollow(name, cs, kind, file, base)
	} else if model != "" && cs.base.ID == "" {
		// The start of the conversation whose record the Chat has, as when the hook
		// that offers it is the start's.
		cs.base.ID = model
		if am := &cs.pane.AgentModel; am.ID == "" && am.Name == "" {
			am.ID = model
		}
	}
	if proc.pid != 0 {
		if cs.proc != proc {
			cs.chatCompleteForget()
		}
		cs.proc = proc
	}
	if cs.pane.Phase == view.ChatGone {
		// A record that wasn't there may be now, and this says so.
		a.chatForget(cs)
	}
	a.chatOpenWanted(name, cs)
}

// chatBeforeRecord takes the agent's own record telling a state and no conversation,
// of an agent whose conversation starts with the first message sent to it
// (AgentSpec.ChatBeforeRecord): its Chat is on offer with no record, to send that
// message from, and goes on into the record chatNote takes once there is one
// (ADR-0062). proc is the agent process. OpenCode can also return to an empty Chat
// from a conversation in the same process (ADR-0076). UI thread.
func (a *App) chatBeforeRecord(name, kind string, proc agentProcess) {
	if !agentChatsBeforeRecord(kind) || proc.pid == 0 {
		return
	}
	cs := a.chats[name]
	switch {
	case cs == nil:
		cs = a.newChat(name, kind, "")
		cs.proc = proc
		a.chatLiveFor(name, cs)
		a.chatModelTake(cs, cs.live, false)
		cs.pane.Phase = view.ChatLive
	case cs.agent != kind || cs.proc != proc || proto.AgentChatAPI(kind) && cs.path != "":
		// A new process or OpenCode's home screen starts an empty conversation.
		cs.proc = proc
		a.chatFollow(name, cs, kind, "", view.ChatModelState{})
	}
	cs.pane.Available = true
	a.chatOpenWanted(name, cs)
}

// chatFollow puts a Chat on the record file of an agent of kind, "" for a
// conversation that hasn't begun: what it read of another record goes, and base is
// the model settings the new one begins with. UI thread.
func (a *App) chatFollow(name string, cs *chatState, kind, file string, base view.ChatModelState) {
	agentChanged := cs.agent != kind
	switched := !agentChanged && cs.path != "" && file != cs.path
	if agentChanged || file != cs.path {
		cs.follows++
		cs.statsGone = false
		cs.pane.BarStats, cs.pane.BarTurn = nil, nil
		a.statsForget(name)
	}
	a.paneModelStop(cs, true)
	cs.base = base
	a.chatEndSubscription(cs)
	cs.agent, cs.path, cs.pane.Agent = kind, file, kind
	a.chatLiveFor(name, cs)
	if agentChanged {
		spec, _ := proto.LookupAgent(kind)
		if !spec.ChatAttachments {
			a.chatAttachDrop(cs)
		}
		a.chatPromptStop(cs)
	} else if switched {
		a.chatPromptForget(cs)
	}
	a.chatForget(cs)
}

// chatMoved takes a hook naming the record a Chat reads at another path, the same
// conversation's: Claude Code moves a conversation's record, with the folder of its
// subagents beside it, into the project directory of a worktree it enters and back as
// it leaves (EnterWorktree, ExitWorktree; a rename, 2.1.332). What shows of it stays,
// the Chat's rows and what was read beside them: each subscription ends at the old
// path, and the next goes on at the new one from where it was, as after a reconnection
// (protocol §6.13). The serve starts over only if the file there is not the one read.
// Followed as another record, the Chat emptied and filled again: a flash. UI thread.
func (a *App) chatMoved(name string, cs *chatState, file string) {
	from := cs.barRecord()
	a.chatRepath(cs, file)
	if sub, shown := cs.sub, cs.pane.Sub; sub != nil && shown != nil {
		spec, _ := proto.LookupAgent(cs.agent)
		if record := spec.SubagentRecord(file, shown.Run, shown.ID); record != "" {
			a.chatRepath(sub, record)
		} else {
			a.chatSubDrop(cs)
		}
	}
	a.boardEnd(cs)
	a.boardStopRetry(cs)
	cs.board.wait, cs.board.gone = 0, false
	a.swarmEnd(cs)
	a.swarmStopRetry(cs)
	cs.swarm.wait = 0
	if tab := a.statsTabFor(name); tab != nil {
		a.statsEnd(tab)
		tab.wait = 0
	}
	cs.statsGone = false
	a.chatBarMoved(from, cs.barRecord())
}

// chatRepath has cs read its record at file, where the file it read went (chatMoved).
func (a *App) chatRepath(cs *chatState, file string) {
	if cs.id == "" {
		cs.chatCompleteForget()
	} else {
		a.chatEndSubscription(cs)
	}
	a.chatStopRetry(cs)
	cs.wait = 0
	cs.path = file
	if cs.pane.Phase == view.ChatGone {
		// The old path read as gone before word came of where the file went: the rows
		// still there are its, and the next subscription's reset puts them right.
		cs.known = false
		cs.pane.Phase = view.ChatLive
		return
	}
	// A subscription that ended as the file left its path left nothing to go on from
	// (chatRows): this is where the file went, and the serve checks it is the one.
	cs.known = cs.file != ""
}

// chatAgentGone takes the end of the agent in a session: its Chat stays on screen for
// the user to read, as long as they have it there, and nothing offers it after. UI thread.
func (a *App) chatAgentGone(name string) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	cs.pane.Available = false
	cs.chatCompleteForget()
	if !cs.pane.On {
		a.chatDrop(name)
	}
}

func agentHasChat(kind string) bool {
	spec, ok := proto.LookupAgent(kind)
	return ok && spec.Chat
}

func agentChatsBeforeRecord(kind string) bool {
	spec, ok := proto.LookupAgent(kind)
	return ok && spec.Chat && spec.ChatSend && spec.ChatBeforeRecord
}

func validChatRef(kind, file string) bool {
	if proto.AgentChatAPI(kind) {
		return proto.ValidOpenCodeSessionID(file)
	}
	p := proto.ChatSubscribeParams{SubscriptionID: chatIDPrefix + "x", Agent: kind, Path: file}
	return p.Validate() == nil
}

func (a *App) newChat(name, kind, file string) *chatState {
	cs := &chatState{pane: &view.ChatPane{Agent: kind}, agent: kind, path: file}
	if a.chats == nil {
		a.chats, a.chatIDs = map[string]*chatState{}, map[string]*chatState{}
	}
	if a.m.Chats == nil {
		a.m.Chats = map[string]*view.ChatPane{}
	}
	a.chats[name], a.m.Chats[name] = cs, cs.pane
	a.chatContextFor(name, cs)
	return cs
}

// chatForget drops the rows and what they cover: the next subscription starts over.
func (a *App) chatForget(cs *chatState) {
	cs.stopModelWatch()
	// A subagent's record is of the conversation that goes, and so is what its
	// subagents are doing.
	a.chatSubDrop(cs)
	a.swarmClose(cs)
	a.boardForget(cs)
	cs.generation++
	cs.known, cs.file, cs.start, cs.end = false, "", 0, 0
	cs.apiState = ""
	cs.pane.Queue = proto.ChatQueue{}
	cs.pane.SetSuggestion("")
	cs.pane.SetRecap(proto.ChatRecap{}, time.Time{})
	cs.wait, cs.meta = 0, nil
	cs.pane.Context = view.ChatContext{}
	cs.pane.AgentModel = cs.base
	a.chatModelTake(cs, cs.live, false)
	cs.liveWindowTake()
	cs.pane.ModelOptions, cs.pane.ModelsLoading = nil, false
	cs.chatCompleteForget()
	a.chatStopRetry(cs)
	// What was sent to the record before is not this one's to wait for.
	a.chatSendForget(cs)
	a.chatImagesDrop(cs)
	cs.pane.Clear()
	cs.pane.Phase, cs.pane.More, cs.pane.Paging = view.ChatLoading, false, false
	if cs.path == "" {
		// A conversation that hasn't begun has nothing to read (chatBeforeRecord).
		cs.pane.Phase = view.ChatLive
	}
}

func (a *App) chatStopRetry(cs *chatState) {
	if cs.retry != nil {
		cs.retry()
		cs.retry = nil
	}
	cs.waiting = false
}

// chatDrop forgets a session's Chat altogether. UI thread.
func (a *App) chatDrop(name string) {
	delete(a.chatWant, name)
	cs := a.chats[name]
	if cs == nil {
		return
	}
	if c := a.current; c != nil {
		c.shell.drop(cs.pane)
	}
	cs.stopModelWatch()
	a.chatSubDrop(cs)
	a.swarmClose(cs)
	a.boardForget(cs)
	a.chatAttachDrop(cs)
	a.statsForget(name)
	a.chatEndSubscription(cs)
	a.chatStopRetry(cs)
	a.chatPromptStop(cs)
	a.chatSendForget(cs)
	a.chatImagesDrop(cs)
	cs.generation++
	delete(a.chats, name)
	delete(a.m.Chats, name)
}

// chatClosed takes a tab being closed: what it held goes, and opening it again shows
// the terminal as any tab does. The session goes on, and its Chat stays on offer.
func (a *App) chatClosed(name string) {
	delete(a.chatWant, name)
	cs := a.chats[name]
	if cs == nil {
		return
	}
	a.chatEndSubscription(cs)
	a.chatForget(cs)
	cs.pane.On = false
	if !cs.pane.Available {
		a.chatDrop(name)
	}
}

// chatRename moves a Chat with its session. The name it goes to may be a deleted
// session's reused between snapshots, whose Chat is not this one's.
func (a *App) chatRename(old, name string) {
	a.chatDrop(name)
	delete(a.chatWant, old)
	cs := a.chats[old]
	if cs == nil {
		return
	}
	// The screen was read by the old name, which another session can take: what
	// comes back of it is not this one's (protocol §6.14). The next frame reads by
	// the new name, if it is to.
	a.chatPromptStop(cs)
	if cs.send.switchPending != nil {
		a.chatSendForget(cs)
	}
	if spec, _ := proto.LookupAgent(cs.agent); spec.ChatSubscribeSession() {
		// Active branches and screen queues target the named session.
		a.chatEndSubscription(cs)
	}
	cs.pane.ModelOptions, cs.pane.ModelsLoading = nil, false
	cs.chatCompleteForget()
	delete(a.chats, old)
	delete(a.m.Chats, old)
	a.chats[name], a.m.Chats[name] = cs, cs.pane
}

// chatShow takes the user's choice between a session's Chat and its terminal.
func (a *App) chatShow(name string, on bool) {
	// The user's choice, or the one the setting made for them: nothing waits any more.
	delete(a.chatWant, name)
	cs := a.chats[name]
	if cs == nil {
		return
	}
	cs.pane.On = on
	spec, _ := proto.LookupAgent(cs.agent)
	// serve pastes a switch of the pane's model itself, holding the pane till it's done
	// (ADR-0082): the terminal shown doesn't stop it.
	serveSwitch := cs.paneModel.switching != 0 && cs.paneModel.switching == cs.send.gen
	if !on && cs.send.busy && !spec.ChatDirectSend && !spec.ChatAPI && !cs.send.serverAction && !serveSwitch {
		// The user may type into the terminal as soon as it shows. Leave any
		// text already pasted there for the user to review.
		a.chatSendForget(cs)
	}
	switch {
	case on && cs.pane.Phase == view.ChatGone:
		a.chatForget(cs)
	case !on && !cs.pane.Available:
		a.chatDrop(name)
	}
}

// chatsNotReady takes channel B going away: its subscriptions went with it, and calls
// still queued for it find it closed. UI thread.
func (a *App) chatsNotReady(c *connection) {
	c.chatQueue = nil
	a.statsNotReady()
	a.chatBarNotReady()
	for _, cs := range a.chats {
		a.chatLost(cs)
		a.chatPromptStop(cs)
		if cs.sub != nil {
			a.chatLost(cs.sub)
		}
		a.boardLost(cs)
	}
}

// chatsReady takes channel B being ready, on a new connection too: what any before
// it subscribed is gone. syncChats subscribes again, resuming from where each left off.
func (a *App) chatsReady(c *connection, serve *chanb.ChatCalls) {
	a.chatsNotReady(c)
	c.chatQueue = &chatQueue{serve: serve}
	for _, cs := range a.chats {
		a.chatStopRetry(cs)
		cs.wait = 0
		if cs.sub != nil {
			a.chatStopRetry(cs.sub)
			cs.sub.wait = 0
		}
		// Another serve may read what the last couldn't.
		a.boardStopRetry(cs)
		cs.board.wait, cs.board.gone = 0, false
	}
}

// chatLost says that a subscription is gone with no word to the server.
func (a *App) chatLost(cs *chatState) {
	cs.stopModelWatch()
	if cs.id != "" {
		delete(a.chatIDs, cs.id)
		cs.id = ""
	}
	cs.pane.Paging = false
	cs.pane.Queue = proto.ChatQueue{}
	cs.pane.SetSuggestion("")
	cs.pane.SetRecap(proto.ChatRecap{}, time.Time{})
	cs.apiState = ""
	cs.pane.ModelOptions, cs.pane.ModelsLoading = nil, false
	cs.chatCompleteForget()
	// What the agent's subagents were doing stays as it was last told, and says so
	// by standing still: nothing reads their files now.
	cs.pane.PauseAgents()
	cs.generation++
}

// chatEndSubscription ends a subscription still on the server, as the Chat stopped
// showing or is to read another record. The unsubscribe needs no answer, and an event on
// the way is dropped with the ID.
func (a *App) chatEndSubscription(cs *chatState) {
	id := cs.id
	if id == "" {
		return
	}
	a.chatLost(cs)
	c := a.current
	if c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		if err := q.serve.Unsubscribe(ctx, id); err != nil {
			a.logf("chat unsubscribe failed (%s)", codeReason(err))
		}
	})
}

// syncChats keeps the subscriptions for visible panes and agent tabs, and the PTY
// behind each open Chat at the size of its pane: nothing else tells it, with no
// terminal view built. UI thread.
func (a *App) syncChats() {
	c := a.current
	ready := c != nil && a.live(c) && c.chatQueue != nil
	visible := a.m.VisibleSessions()
	for name, cs := range a.chats {
		alive := a.chatPaneAlive(name)
		seen := alive && slices.Contains(visible, name)
		tab := alive && a.agentsTabShown(name)
		shows := cs.pane.On && seen
		api := proto.AgentChatAPI(cs.agent)
		reads := shows && (!api || cs.pane.Available)
		// The API sends live-only deltas. Keep an open stream when this visible pane
		// switches to the terminal, including before the first running event arrives.
		keep := api && seen && cs.pane.Available && cs.id != ""
		switch {
		case !ready:
			if cs.id != "" {
				a.chatLost(cs)
			}
		case reads && cs.id == "" && !cs.waiting && cs.pane.Phase != view.ChatGone && cs.path != "":
			a.chatSubscribe(c, name, cs)
		case !reads && !keep && cs.id != "":
			a.chatEndSubscription(cs)
		}
		a.chatSubSync(c, name, cs, tab, ready)
		a.swarmSync(c, cs, tab, ready)
		// The chip shows for the member a stack shows, terminal or Chat (ADR-0067).
		a.boardSync(c, cs, !api && (seen || tab), ready)
		if shows {
			a.chatResize(name)
		}
		a.chatWhere(name, cs)
		a.chatPromptSync(c, name, cs, shows && ready)
		a.syncChatModel(c, name, cs, shows && ready && cs.pane.Available && !a.shutdown)
		a.syncPaneModel(c, name, cs, shows && ready && cs.pane.Available && !a.shutdown)
		a.chatSendSync(name, cs)
		a.chatImagesPump(cs)
	}
	a.syncChatBar(c, visible, ready)
}

func (a *App) chatPaneAlive(name string) bool {
	return !a.m.NoTmux && !a.m.Ended[name] && !a.m.NoSlot[name]
}

// chatWhere says under a Chat's box where its agent works: as the record says last,
// with the git branch there, else the session's directory with no branch, which goes
// by the same hooks the record would and is all a record not there yet leaves.
func (a *App) chatWhere(name string, cs *chatState) {
	cs.pane.Home = a.serverHome
	if cs.meta != nil {
		cs.pane.Dir, cs.pane.Branch = cs.meta.CWD, cs.meta.Branch
		return
	}
	cs.pane.Dir, cs.pane.Branch = a.sessionWorkDir(name), ""
}

// chatResize tells the PTY behind a Chat the size of its pane: the agent lays out for
// it, and it is what the terminal comes back to (ADR-0023).
func (a *App) chatResize(name string) {
	tab := a.terminals[name]
	if tab == nil || tab.term == nil {
		return
	}
	cols, rows, ok := a.m.GridOf(name)
	if !ok {
		return
	}
	if c0, r0 := tab.term.Size(); c0 != cols || r0 != rows {
		tab.term.Resize(cols, rows)
	}
}

// chatSubscribe registers an ID before the call, as the first event can come before
// its result (protocol §6.13).
func (a *App) chatSubscribe(c *connection, name string, cs *chatState) {
	a.chatSerial++
	id := chatIDPrefix + strconv.FormatUint(a.chatSerial, 10)
	cs.id = id
	a.chatIDs[id] = cs
	if cs.pane.Phase != view.ChatLive {
		cs.pane.Phase = view.ChatLoading
	}
	p := proto.ChatSubscribeParams{SubscriptionID: id, Agent: cs.agent, Path: cs.path}
	spec, _ := proto.LookupAgent(cs.agent)
	if spec.ChatAPI {
		p.Path, p.Session, p.AgentSessionID = "", name, cs.path
	} else {
		if spec.ChatSubscribeSession() && cs.pane.Available {
			p.Session = name
		}
		if cs.known {
			after := cs.end
			p.After, p.File = &after, cs.file
		}
	}
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		err := q.serve.Subscribe(ctx, p)
		if err == nil {
			return
		}
		a.logf("chat subscribe failed (%s)", codeReason(err))
		a.o.Platform.Post(func() {
			if a.shutdown || cs.id != id {
				return
			}
			a.chatLost(cs)
			if e, ok := proto.AsError(err); ok && chatFailureFinal(e.Code) {
				cs.pane.Phase = view.ChatGone
				a.AfterFrame()
				return
			}
			a.chatRetryLater(cs)
		})
	})
}

// chatFailureFinal says that subscribing again would get the same answer until something
// changes: a hook naming a record, or the user asking again.
func chatFailureFinal(code int) bool {
	return code == proto.CodeNotFound || code == proto.CodeInvalidParams || code == proto.CodeUnsupported
}

// chatRetryLater subscribes again in a while, from the start.
func (a *App) chatRetryLater(cs *chatState) {
	cs.wait = min(max(cs.wait*2, chatRetryFirst), chatRetryMost)
	a.chatStopRetry(cs)
	cs.waiting = true
	cs.retry = a.after(cs.wait, func() {
		cs.retry, cs.waiting = nil, false
		if !a.shutdown {
			a.AfterFrame()
		}
	})
}

// chatRows takes an event of channel B. UI thread.
func (a *App) chatRows(p proto.ChatRowsParams) {
	cs := a.chatIDs[p.SubscriptionID]
	if cs == nil || cs.id != p.SubscriptionID {
		return
	}
	api := proto.AgentChatAPI(cs.agent)
	if api && p.State != "" {
		cs.apiState = p.State
	}
	switch {
	case p.Ended:
		// Not looked into any further: a record that couldn't be read as it began has no
		// position to tell (0 and 0). The next subscription replaces what shows.
		a.chatLost(cs)
		cs.known = false
		a.chatRetryLater(cs)
	case p.Reset && p.File == "" && cs.file != "":
		// The record it read is gone. The server waits for one at its path, as a new
		// session's isn't there before its first message, but this one's isn't coming back.
		a.chatEndSubscription(cs)
		cs.pane.Context = view.ChatContext{}
		cs.pane.Phase = view.ChatGone
	case p.Reset:
		wasKnown := cs.known
		keepPendingInterrupt := !wasKnown && cs.pane.HasPendingInterrupt()
		cs.generation++
		if p.File != cs.file {
			if cs.file != "" {
				cs.chatCompleteForget()
			}
			a.chatImagesDrop(cs)
		}
		// Without a file the record isn't there yet, and there is nothing to go on from:
		// the next subscription starts over.
		cs.known, cs.file, cs.start, cs.end, cs.wait = p.File != "", p.File, p.Start, p.End, 0
		// What the rows before said of the session goes with them: none here is not known.
		cs.meta = p.Meta
		cs.pane.Context = view.ChatContext{}
		if p.Context != nil {
			cs.pane.Context = view.ChatContext{Used: p.Context.Used, UsedKnown: true}
		}
		a.chatModelTake(cs, p.Model, true)
		a.chatSwitchResult(cs, p)
		cs.pane.Reset(p.Rows)
		if keepPendingInterrupt {
			cs.pane.RestorePendingInterrupt()
		}
		// The whole of it, as the rows: none here is none (protocol §6.13).
		cs.pane.SetAgents(p.Agents)
		cs.pane.SetDelegations(p.Delegations)
		cs.pane.Phase, cs.pane.More, cs.pane.Paging = view.ChatLive, p.Start > 0, false
	case p.Replace:
		if !api || !cs.known || p.File != cs.file || p.Start < cs.start || p.Start > cs.end {
			a.chatEndSubscription(cs)
			cs.known = false
			break
		}
		cs.end, cs.wait = p.End, 0
		cs.pane.ReplaceTail(p.Start, p.Rows)
		cs.pane.Phase = view.ChatLive
	case !cs.known && cs.file == "" && p.File == "" && p.Start == 0 && p.End == 0 &&
		len(p.Rows) == 0 && (p.Queue != nil || p.Suggestion != nil || p.Recap != nil) && p.State == "" &&
		p.Meta == nil && p.Model == nil && p.Context == nil && p.Agents == nil && p.Delegations == nil:
		// While the record is missing, serve sends queue changes at offset zero.
	case !cs.known || p.Start != cs.end:
		// Rows lost between these would never show, and nothing would say so.
		a.logf("chat rows out of order")
		a.chatEndSubscription(cs)
		cs.known = false
	default:
		cs.end, cs.wait = p.End, 0
		for _, row := range p.Rows {
			if row.Kind == proto.ChatKindNotice && row.Notice == proto.ChatNoticeCompacted {
				cs.pane.Context = view.ChatContext{}
			}
		}
		if p.Context != nil {
			cs.pane.Context = view.ChatContext{Used: p.Context.Used, UsedKnown: true}
		}
		if p.Meta != nil {
			cs.meta = p.Meta
		}
		a.chatModelTake(cs, p.Model, false)
		a.chatSwitchResult(cs, p)
		cs.pane.Phase = view.ChatLive
		cs.pane.Append(p.Rows)
		// A snapshot replaces the one before it, and comes only as it changed: often
		// alone, with no rows (ADR-0044).
		if p.Agents != nil {
			cs.pane.SetAgents(p.Agents)
		}
		// So do the delegations' rounds (ADR-0045).
		if p.Delegations != nil {
			cs.pane.SetDelegations(p.Delegations)
		}
	}
	if p.Queue != nil && cs.id == p.SubscriptionID {
		cs.pane.Queue = *p.Queue
	}
	// What only the TUI shows comes as the queue does (ADR-0119).
	if p.Suggestion != nil && cs.id == p.SubscriptionID {
		cs.pane.SetSuggestion(p.Suggestion.Text)
	}
	if p.Recap != nil && cs.id == p.SubscriptionID {
		cs.pane.SetRecap(*p.Recap, time.Now())
	}
	a.AfterFrame()
}

// chatHistory asks for the rows before those a Chat holds. A page can be empty and not
// the last (protocol §6.13): the view asks for the next as it sees that it still has
// room. UI thread.
func (a *App) chatHistory(name, tab string) {
	cs := a.chatRecord(name, tab)
	c := a.current
	if cs == nil || cs.id == "" || !cs.known || cs.pane.Paging || !cs.pane.More || c == nil || !a.live(c) || c.chatQueue == nil {
		return
	}
	cs.pane.Paging = true
	id, before, generation := cs.id, cs.start, cs.generation
	q := c.chatQueue
	q.add(a.worker, func() {
		ctx, cancel := context.WithTimeout(c.ctx, chatCallTimeout)
		defer cancel()
		res, err := q.serve.History(ctx, proto.ChatHistoryParams{SubscriptionID: id, Before: before})
		a.o.Platform.Post(func() {
			if a.shutdown || cs.generation != generation {
				return
			}
			if err != nil {
				a.logf("chat history failed (%s)", codeReason(err))
				// Paging stays on for this long, so that the view doesn't ask at once.
				a.after(chatRetryFirst, func() {
					if cs.generation == generation {
						cs.pane.Paging = false
					}
				})
				return
			}
			cs.start = res.Start
			cs.pane.Prepend(res.Rows)
			cs.pane.More, cs.pane.Paging = res.Start > 0, false
			a.AfterFrame()
		})
	})
}

// chatLink opens a link of a reply as the terminal's are, for a session whose tab may
// not be up: only what needs nothing of a tab opens then. A link there looks like one
// to click, unlike text in the terminal: one that opens nothing says so.
func (a *App) chatLink(name, link string) {
	if m := conversationLink.FindStringSubmatch(link); m != nil {
		a.chatConversationLink(name, m[1])
		return
	}
	tab := a.terminals[name]
	kind, _ := classifyLink(link)
	if kind == linkDiscard {
		if !a.shutdown {
			a.linkToasts = append(a.linkToasts, linkToast{unsupported: true})
		}
		return
	}
	if tab == nil && kind != linkExternal {
		return
	}
	a.openTerminalLink(tab, link)
}

// conversationLink is a link to a conversation, as agy writes one to a subagent's,
// a workflow agent's or a swarm member's (ADR-0090 §6): its UUID in lower case, and
// nothing more.
var conversationLink = regexp.MustCompile(`^conversation://([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// chatConversationLink opens the record of conversation id, which a link in name's
// Chat names, in the session's subagents tab, read only, as the user clicked it
// (invariant 4): a record beside the conversation's own, under the same root. One to
// the conversation itself is what the Chat shows already, and does nothing; an agent
// whose records don't lie so writes no such links, and the link is one the terminal
// can't open.
// It never reaches the system's handler of URLs. UI thread.
func (a *App) chatConversationLink(name, id string) {
	cs := a.chats[name]
	if cs == nil {
		return
	}
	spec, _ := proto.LookupAgent(cs.agent)
	file := spec.SubagentRecord(cs.path, "", id)
	switch {
	case !spec.ConversationLinks():
		if !a.shutdown {
			a.linkToasts = append(a.linkToasts, linkToast{unsupported: true})
		}
	case file != "":
		// "" is the conversation itself, or a record that doesn't fit the layout.
		a.chatSubShow(name, id, "")
	}
}

// chatCopy writes to the clipboard, which may block.
func (a *App) chatCopy(s string) {
	a.worker(func() {
		if err := a.o.Platform.WriteClipboard(s); err != nil {
			a.logf("chat copy failed (%T)", err)
		}
	})
}

// chatRefs are the Chats to show again in the next run (DESIGN §9.14), of the tabs given.
func (a *App) chatRefs(tabs []string) map[string]localstate.ChatRef {
	var refs map[string]localstate.ChatRef
	for _, name := range tabs {
		// A conversation that hasn't begun has no record to show again: the agent's
		// own record offers its Chat again after the restart (chatBeforeRecord).
		if cs := a.chats[name]; cs != nil && cs.pane.On && cs.path != "" {
			if refs == nil {
				refs = map[string]localstate.ChatRef{}
			}
			refs[name] = localstate.ChatRef{Agent: cs.agent, Path: cs.path}
			if proto.AgentChatAPI(cs.agent) {
				refs[name] = localstate.ChatRef{Agent: cs.agent, AgentSessionID: cs.path}
			}
		}
	}
	return refs
}

// chatRestore shows again the Chats of the tabs reopened. No hook has told of them yet,
// so what the last run knew is all there is; it goes through the same checks, and
// shows as gone if the record is. UI thread.
func (a *App) chatRestore(refs map[string]localstate.ChatRef, tabs []string) {
	for _, name := range tabs {
		ref, ok := refs[name]
		record := ref.Path
		if proto.AgentChatAPI(ref.Agent) {
			record = ref.AgentSessionID
		}
		if !ok || !agentHasChat(ref.Agent) || !validChatRef(ref.Agent, record) {
			continue
		}
		// A hook that came first knows better which record it is.
		cs := a.chats[name]
		if cs == nil {
			cs = a.newChat(name, ref.Agent, record)
		}
		cs.pane.Available, cs.pane.On = true, true
	}
}

type liveContext = proto.AgentContextParams

// Context reports do not offer Chat, grant sending, or touch status. Only the
// currently read Claude record can use the last report for its tmux session.
func (a *App) applyContext(report chana.Context) {
	if a.liveContexts == nil {
		a.liveContexts = map[string]liveContext{}
	}
	a.liveContexts[report.Session.Name] = report.Params
	if cs := a.chats[report.Session.Name]; cs != nil {
		a.chatContextFor(report.Session.Name, cs)
		a.AfterFrame()
	}
}

func (a *App) chatContextFor(name string, cs *chatState) {
	cs.pane.Compaction = view.ChatCompaction{}
	p, ok := a.liveContexts[name]
	if !ok || cs.agent != p.Agent.Kind || !strings.HasSuffix(cs.path, ".jsonl") || strings.TrimSuffix(path.Base(cs.path), ".jsonl") != p.Agent.SessionID {
		return
	}
	c := p.Context
	threshold := 0
	if c.Threshold != nil {
		threshold = *c.Threshold
	}
	cs.pane.Compaction = view.ChatCompaction{Known: true, Window: c.Window, CompactWindow: c.CompactWindow, AutoCompact: c.AutoCompact, Threshold: threshold, Categories: slices.Clone(c.Categories)}
}

func (a *App) chatNoteInterrupted(name, kind string) {
	spec, _ := proto.LookupAgent(kind)
	cs := a.chats[name]
	if !spec.ChatInferInterrupt || cs == nil || cs.agent != kind {
		return
	}
	cs.pane.NoteTurnInterrupted()
}

func (a *App) chatClearInterrupted(name string, turnEnd bool) {
	if cs := a.chats[name]; cs != nil {
		cs.pane.ClearTurnInterrupted(turnEnd)
	}
}
