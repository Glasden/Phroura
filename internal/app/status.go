package app

import (
	"regexp"
	"slices"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// agentStatus is what session.status last said of the agent in a session
// (protocol §5.5): the agent's claims.
type agentStatus struct {
	state   string
	message string
	kind    string    // the agent's kind, "" when nothing told it
	id      string    // its conversation's ID, valid (proto.ValidAgentSessionID) or ""
	at      time.Time // when it came
	// idleSince is when the agent went idle, for the tooltip (DESIGN
	// §9.2): idle statuses after the first keep it.
	idleSince time.Time
	// hooked are the agent processes whose statuses here told their
	// transcripts, as hooks do: an idle of theirs without one that names
	// another conversation comes from an internal thread of the agent's,
	// not from the session.
	hooked []agentProcess
	// cwd is the directory the agent's hook last said it works in, cleaned,
	// "" when none did: the worktree the session follows (ADR-0014).
	cwd string
	// turnEndAt is when a status last said a turn ended.
	turnEndAt time.Time
	// background is what the agent left running behind the turn that last
	// ended, as that status said (protocol §5.5): kept while the agent is idle.
	background proto.StatusBackground
	// hook says that the state came from the agent's own hook, not from the CLI that
	// anything in the session can run: Chat sends only on a hook's word (ADR-0023).
	hook bool
	// chatRecord binds the input state to the transcript the hook reported.
	chatRecord  string
	chatProcess agentProcess
	// waiting is what the agent's own record or screen said it waits on (protocol
	// §6.5's waiting), "" from a hook: agy's proto.AgentWaitingSubagent leaves its
	// composer in use (ADR-0110 §7).
	waiting string
	// self says that the agent's own record told its state (ADR-0034, applySelf): what
	// a Chat may send on as on a hook's word, with no hook for the prompts needed, as
	// the record tells of them. selfSet says that the state shown came from it and not
	// from a status: the status that follows is the first to say so, and notifies.
	self, selfSet bool
	// selfState is the state the agent's own record or screen last told (applySelf),
	// whatever statuses said since, and selfAt when that reading came. Those readings
	// come in the order channel B took them; statuses come from processes of their
	// own (a status line per refresh) and can come after newer ones (ADR-0090 §3).
	selfState string
	selfAt    time.Time
}

// agentProcess is an agent process by its origin (protocol §5.2).
type agentProcess struct {
	kind string
	pid  int
}

const (
	// statusGrace is how long a status stands although the tmux snapshot
	// shows no agent in its session: the snapshot may be older than the
	// agent that reported it.
	statusGrace = 5 * time.Second
	// historySoonDelay gathers the statuses of a while into one
	// sessions.list, for the titles they need.
	historySoonDelay = 5 * time.Second
	// maxHookRoots bounds the roots hooks add to an agent's (protocol §6.7).
	maxHookRoots = 8
	// maxHooked bounds the agent processes a session's status remembers.
	maxHooked = 8
	// turnEndRepeat is how soon another end of a turn, with the agent idle
	// since the last, is that same turn's: Codex's Stop and notify both report
	// it about 0.3 s apart, and a Stop can come twice (protocol appendix B). A
	// time and not "idle to idle": with only notify, every turn comes that way.
	turnEndRepeat = 5 * time.Second
)

// autoName matches the names Phroura gives sessions (proto.SessionName): a
// session named otherwise was named by the user, and its row shows the
// name rather than the conversation's title (DESIGN §9.2).
var autoName = regexp.MustCompile(`^ph-.+-[0-9]+$`)

// onStatus takes a session.status from channel A's goroutine.
func (a *App) onStatus(s chana.Status) {
	a.o.Platform.Post(func() {
		if !a.shutdown {
			a.applyStatus(s)
		}
	})
}

// applyStatus shows a session.status in its session's row (DESIGN §9.2):
// its state's marker, the agent's message in the tooltip, and "updated"
// when the agent finished a turn while the session was not shown; ended
// turns the row back to a shell. The conversation it names gives the row
// its title, and its transcript's configuration directory is where
// sessions.list looks too (ADR-0006). UI thread.
func (a *App) applyStatus(s chana.Status) {
	name, p := s.Session.Name, s.Params
	prev, had := a.statuses[name]
	var proc agentProcess
	if s.Origin.Agent != nil {
		proc = agentProcess{s.Origin.Agent.Kind, s.Origin.Agent.PID}
	}
	// Codex's notify also fires for the thread that names a conversation,
	// even while its turn waits for approval (protocol §5.5, ADR-0009).
	if had && p.State == proto.StateIdle && p.Agent != nil && p.Agent.TranscriptPath == "" && p.Agent.SessionID != "" && p.Agent.SessionID != prev.id && proc.pid != 0 && slices.Contains(prev.hooked, proc) {
		return
	}
	if p.State == proto.StateEnded {
		delete(a.statuses, name)
		delete(a.liveModels, name)
		delete(a.liveContexts, name)
		a.chatAgentGone(name)
		a.editSession(name, func(row *widget.Session) {
			if row.Child != "" {
				return
			}
			if row.State != widget.SessionPending {
				row.State = widget.SessionShell
			}
			row.Icon, row.Status, row.Title = icons.SquareTerminal, "", ""
			row.Background = widget.SessionBackground{}
		})
		a.requestAutoCheck(name)
		a.refreshShownBrowse()
		a.AfterFrame()
		return
	}
	st := agentStatus{state: p.State, message: p.Message, id: prev.id, kind: prev.kind, at: a.now(), hooked: prev.hooked, cwd: prev.cwd, turnEndAt: prev.turnEndAt, self: prev.self, selfState: prev.selfState, selfAt: prev.selfAt}
	newTurnEnd := false
	if p.State == proto.StateIdle && p.TurnEnd {
		newTurnEnd = prev.state != proto.StateIdle || prev.turnEndAt.IsZero() || st.at.Sub(prev.turnEndAt) >= turnEndRepeat
		st.turnEndAt = st.at
	}
	if p.State == proto.StateIdle {
		st.idleSince = st.at
		if had && prev.state == proto.StateIdle && !prev.idleSince.IsZero() {
			st.idleSince = prev.idleSince
		}
		// Each end of a turn says what runs behind it, or by saying nothing that
		// nothing does; an idle that ends none leaves what the last said.
		switch {
		case p.TurnEnd && p.Background != nil:
			st.background = *p.Background
		case !p.TurnEnd && prev.state == proto.StateIdle:
			st.background = prev.background
		}
	}
	if s.Origin.Agent != nil {
		st.kind = proto.ShownAgentKind(s.Origin.Agent.Kind)
	}
	st.hook = s.Origin.Via == proto.ViaHook && p.Agent != nil
	if p.Agent != nil {
		st.kind = proto.ShownAgentKind(p.Agent.Kind)
		if p.Agent.SessionID != st.id {
			st.id = ""
			if proto.ValidAgentSessionID(p.Agent.SessionID) {
				st.id = p.Agent.SessionID
			}
		}
		if st.hook {
			switch {
			case p.Agent.TranscriptPath != "":
				st.chatRecord, st.chatProcess = p.Agent.TranscriptPath, proc
			case st.state == proto.StateIdle && prev.state == proto.StateIdle && st.kind == prev.kind &&
				st.id != "" && st.id == prev.id && proc.pid != 0 && proc == prev.chatProcess:
				// Codex also notifies after Stop. A duplicate can retain the
				// binding, but a pathless idle cannot create one.
				st.chatRecord, st.chatProcess = prev.chatRecord, prev.chatProcess
			}
		}
		a.addHookRoot(st.kind, p.Agent.TranscriptPath)
		if p.Agent.TranscriptPath != "" {
			// The agent names its record: the one a session was made to resume is
			// no longer what its Chat goes by (ADR-0082).
			delete(a.resumed, name)
		}
		a.chatNote(name, st.kind, p.Agent.TranscriptPath, proc, had && proc.pid != 0 && proc == prev.chatProcess, p.Agent.Model)
		if dir := cleanServerPath(p.Agent.CWD); dir != "" {
			st.cwd = dir
		}
		if p.Agent.TranscriptPath != "" && proc.pid != 0 && !slices.Contains(st.hooked, proc) {
			st.hooked = append(slices.Clone(st.hooked), proc)
			if len(st.hooked) > maxHooked {
				st.hooked = st.hooked[1:]
			}
		}
	}
	if st.kind != prev.kind {
		// Another agent's record told that.
		st.self = false
	}
	if a.statuses == nil {
		a.statuses = map[string]agentStatus{}
	}
	a.statuses[name] = st
	// An idle without turnEnd here does not say a turn was interrupted: of the agents
	// whose interrupts Chat infers (ChatInferInterrupt), only a status line sends one,
	// from a process per refresh, and one read before the turn began can come after
	// its running. applySelf tells it from readings in order.
	switch {
	case p.State == proto.StateIdle && p.TurnEnd:
		a.chatClearInterrupted(name, true)
	case p.State == proto.StateRunning || p.State == proto.StateWaiting:
		a.chatClearInterrupted(name, false)
	}
	if p.State == proto.StateWaiting && st.hook {
		if cs := a.chats[name]; cs != nil && cs.prompt.on {
			a.chatProbeSoon(cs)
		}
	}
	a.gitAgentsChanged()
	if st.cwd != prev.cwd {
		a.updateWorktreeOccupancy()
	}
	// The usage that turn's requests used (ADR-0043).
	if p.State == proto.StateIdle && (p.TurnEnd || had && prev.state == proto.StateRunning) {
		a.usageSoon()
	}
	// A wait the agent's own record told first was told to no one (applySelf).
	if p.State == proto.StateWaiting && (!had || prev.state != proto.StateWaiting || prev.selfSet) && a.m.Settings.NotifyWaiting && a.outOfSight(name) {
		body := textsafe.Line(p.Message, 200)
		if body == "" {
			body = locales.In(i18n.Locale()).NotifyWaitingBody()
		}
		a.notifySession(name, body)
	}
	// A turn ends where the hook says so (turnEnd, protocol §5.5) or where
	// running turns idle; no agent kind is special here. One that parked to wait
	// for what it left behind to wake it is no news (ADR-0127).
	parked := p.End == proto.StatusEndParked
	finished := p.State == proto.StateIdle && (p.TurnEnd || had && prev.state == proto.StateRunning) && !parked
	notifyTurnEnd := false
	a.editSession(name, func(row *widget.Session) {
		a.showStatus(row, st)
		// Out of sight as notifications are (§9.6): the shown session's turn
		// ending while the window is in the background is news too (ADR-0070).
		if finished && row.Child == "" && a.outOfSight(name) {
			row.Updated = true
		}
		// A child's reply goes to its parent, which is what the user waits on,
		// unless the user asked for children's turns too (ADR-0084). A turn the
		// user cancelled tells them nothing (ADR-0122), nor one that parked.
		notifyTurnEnd = newTurnEnd && p.End != proto.StatusEndInterrupted && !parked && (row.Child == "" || a.m.Settings.NotifySubagents)
	})
	if notifyTurnEnd && a.m.Settings.NotifyTurnEnd && a.outOfSight(name) {
		body := replyOpening(p.Message)
		switch {
		case p.End == proto.StatusEndError:
			// It stopped short of a reply: neither the last one nor "replied".
			body = locales.In(i18n.Locale()).NotifyTurnEndStoppedBody()
		case body == "":
			body = locales.In(i18n.Locale()).NotifyTurnEndBody()
		}
		a.notifySession(name, body)
	}
	if st.id != "" && (p.State == proto.StateIdle || a.conversationTitle(st) == "") {
		a.historySoon()
	}
	if a.tmux != nil && !slices.ContainsFunc(a.tmux.Sessions, func(s proto.TmuxSession) bool { return s.Name == name }) {
		a.regroupAfterGrace()
	}
	a.requestAutoCheck(name)
	a.refreshShownBrowse()
	a.AfterFrame()
}

// applySelf takes what an agent's own record says it is doing, as channel B read it at
// the time at (protocol §5.5, ADR-0034): the state of the agent in name's pane, its
// conversation and that one's record. Hooks are events, and some things send none: a
// terminal that was not connected, Esc at a prompt, a turn interrupted, the TUI's own
// dialogs. The newer of the two stands. It changes what shows and what a Chat may do,
// and tells no one: notifications and "updated" stay the hooks'. It reports whether
// anything changed. UI thread.
func (a *App) applySelf(name string, ag proto.PaneAgent, at time.Time) bool {
	kind := proto.ShownAgentKind(ag.Kind)
	api := proto.AgentChatAPI(kind)
	if api && ag.SessionID != "" && !proto.ValidOpenCodeSessionID(ag.SessionID) {
		a.chatAgentGone(name)
		return false
	}
	hasState := ag.State != ""
	switch ag.State {
	case proto.StateIdle, proto.StateRunning, proto.StateWaiting:
	case "":
		if ag.SessionID == "" && ag.TranscriptPath == "" {
			// Codex tells nothing of its own: its process in the pane is all (ADR-0082).
			return a.chatPaneBeforeRecord(name, kind, agentProcess{ag.Kind, ag.PID})
		}
	default:
		return false
	}
	prev, had := a.statuses[name]
	if !hasState && (!had || prev.kind != kind) {
		// Identity alone cannot establish a state, nor pass to another agent's.
		return false
	}
	if had && prev.at.After(at) {
		// A status came since this was read.
		return false
	}
	st := prev
	if hasState && (!had || prev.kind != kind) {
		st = agentStatus{at: at}
	}
	selfPrev, selfPrevAt := st.selfState, st.selfAt
	if hasState {
		st.kind, st.self = kind, true
		st.selfState, st.selfAt = ag.State, at
	}
	selfMoved := hasState && selfPrev != ag.State
	state := ag.State
	if st.state == proto.StateError && state == proto.StateIdle {
		// An agent that failed is idle after: its record doesn't take the failure back.
		state = proto.StateError
	}
	changed := hasState && st.state != state
	spec, _ := proto.LookupAgent(kind)
	notifyWait := changed && state == proto.StateWaiting && spec.SelfWaitingNotify && had && prev.kind == kind && prev.state != proto.StateWaiting
	if changed {
		st.state, st.message, st.at, st.hook, st.selfSet = state, "", at, false, !notifyWait
		st.idleSince = time.Time{}
		// What ran behind a turn that ended says nothing of the agent now: a
		// turn it started since has no end yet.
		st.background = proto.StatusBackground{}
		if state == proto.StateIdle {
			st.idleSince = at
		}
	}
	if hasState {
		waiting := ""
		if state == proto.StateWaiting {
			waiting = ag.Waiting
		}
		if st.waiting != waiting {
			st.waiting, changed = waiting, true
		}
	}
	if id := ag.SessionID; id != st.id && proto.ValidAgentSessionID(id) {
		st.id, changed = id, true
	}
	record := ag.TranscriptPath
	if api {
		record = ag.SessionID
	}
	proc := agentProcess{ag.Kind, ag.PID}
	before := false
	same := had && proc.pid != 0 && proc == prev.chatProcess
	if record != "" {
		// The same conversation by another spelling of its path, as a hook's can be
		// with a linked configuration directory, is the one already known: going
		// between the two would start the Chat over each time.
		if chatSameRecord(kind, st.chatRecord, record) {
			record = st.chatRecord
		} else if cs := a.chats[name]; cs != nil && cs.agent == kind && chatSameRecord(kind, cs.path, record) {
			record = cs.path
		}
		if st.chatRecord != record || st.chatProcess != proc {
			st.chatRecord, st.chatProcess, changed = record, proc, true
		}
	} else if hasState && ag.SessionID == "" && agentChatsBeforeRecord(kind) && !paneOffered(kind) {
		// agy keeps the record it last named when a read misses it (ADR-0062).
		// OpenCode can return to its home screen in the same process (ADR-0076).
		if st.chatProcess != proc || api && st.chatRecord != "" {
			st.chatRecord, st.chatProcess, changed = "", proc, true
		}
		if api && st.id != "" {
			// The conversation it left is not the agent's any more: no title, no resume.
			st.id, changed = "", true
		}
		before = st.chatRecord == ""
	} else if !hasState && st.chatProcess != proc {
		st.chatProcess, changed = proc, true
	}
	if !changed && !selfMoved && (prev.self || !hasState) {
		if cs := a.chats[name]; !api || cs != nil && cs.pane.Available {
			if hasState {
				// The reading's time, for what came after it (selfAt).
				a.statuses[name] = st
			}
			return false
		}
	}
	if a.statuses == nil {
		a.statuses = map[string]agentStatus{}
	}
	a.statuses[name] = st
	a.addHookRoot(kind, record)
	a.chatNote(name, kind, record, proc, same, "")
	if before {
		a.chatBeforeRecord(name, kind, proc)
	}
	if !hasState || !changed && !selfMoved {
		return true
	}
	// A turn was interrupted where the agent's own readings go from running to idle
	// with no turnEnd in between (ADR-0090 §3). A status line's idle is not one: it
	// can come after a newer running. A running a status told since, as a hook
	// starting the next turn tells, keeps a turnEnd before it from counting.
	if ag.State == proto.StateIdle && selfPrev == proto.StateRunning &&
		(prev.state == proto.StateRunning || !prev.turnEndAt.After(selfPrevAt)) && sameInterruptedConversation(prev, st) {
		a.chatNoteInterrupted(name, kind)
	} else if changed && (state == proto.StateRunning || state == proto.StateWaiting) {
		a.chatClearInterrupted(name, false)
	}
	if !changed {
		return true
	}
	a.gitAgentsChanged()
	a.editSession(name, func(row *widget.Session) { a.showStatus(row, st) })
	if notifyWait && a.m.Settings.NotifyWaiting && a.outOfSight(name) {
		body := locales.In(i18n.Locale()).NotifyWaitingBody()
		if st.waiting == proto.AgentWaitingSubagent {
			body = locales.In(i18n.Locale()).NotifySubagentWaitingBody()
		}
		a.notifySession(name, body)
	}
	if st.id != "" && (state == proto.StateIdle || a.conversationTitle(st) == "") {
		a.historySoon()
	}
	a.requestAutoCheck(name)
	return true
}

func sameInterruptedConversation(prev, cur agentStatus) bool {
	if prev.kind != cur.kind {
		return false
	}
	if prev.chatProcess.pid != 0 && cur.chatProcess.pid != 0 && prev.chatProcess != cur.chatProcess {
		return false
	}
	if prev.chatRecord == cur.chatRecord {
		return true
	}
	// An empty pre-record Chat entering its first record in the same process is one
	// conversation (ADR-0062); switching between two records is not.
	return prev.chatRecord == "" && cur.chatRecord != "" &&
		prev.chatProcess.pid != 0 && prev.chatProcess == cur.chatProcess
}

// applySelfSnapshot takes the agents' own records of a tmux snapshot: of each session,
// the agent in the pane a Chat would send to (protocol §6.5). UI thread.
func (a *App) applySelfSnapshot(s proto.TmuxSnapshot) {
	now := a.now()
	agents := map[string]*proto.PaneAgent{}
	for i := range s.Sessions {
		name := s.Sessions[i].Name
		var ag *proto.PaneAgent
		if pane, _ := sessionPanes(s.Sessions[i]); pane != nil {
			ag = pane.Agent
		}
		a.resumedCheck(s.Sessions[i], ag)
		if ag == nil {
			continue
		}
		agents[name] = ag
		a.paneMoved(name, ag, now)
		a.applySelf(name, *ag, now)
	}
	// What waits on the user's approval is what the screen shows now, whatever a
	// hook said since: the Chat, the subagents tab and the chip say it (ADR-0110 §7).
	for name, cs := range a.chats {
		var blocked []proto.PaneBlocked
		if ag := agents[name]; ag != nil && ag.Waiting == proto.AgentWaitingSubagent && proto.ShownAgentKind(ag.Kind) == cs.agent {
			blocked = ag.Blocked
		}
		cs.pane.SetBlocked(blocked)
	}
	a.chatPaneSweep(s, agents)
}

// regroupAfterGrace builds the left column again once a status of a session the
// snapshot lacks, or shows no agent in, is past statusGrace (showStatuses). A
// snapshot would do it, but nothing changing in tmux sends none. UI thread.
func (a *App) regroupAfterGrace() {
	if a.statusTimer != nil {
		a.statusTimer()
	}
	a.statusTimer = a.after(statusGrace+time.Second, func() {
		a.statusTimer = nil
		if !a.shutdown && a.tmux != nil {
			a.regroup()
			a.AfterFrame()
		}
	})
}

// showStatus puts st into row, a pending request of Phroura's own staying
// the marker shown.
func (a *App) showStatus(row *widget.Session, st agentStatus) {
	if row.Child != "" {
		return
	}
	if st.kind != "" {
		row.Icon = view.AgentInfoOf(st.kind).Icon
	}
	if row.State != widget.SessionPending {
		switch st.state {
		case proto.StateRunning:
			row.State = widget.SessionRunning
		case proto.StateWaiting:
			row.State = widget.SessionWaiting
		case proto.StateError:
			row.State = widget.SessionError
		default:
			row.State = widget.SessionIdle
		}
	}
	row.Status, row.IdleSince = st.message, time.Time{}
	if st.kind != "" && (row.Status == "" && st.state != proto.StateWaiting || st.state == proto.StateIdle) {
		// Idle, the agent's name and for how long (§9.2). Waiting, what shows is the
		// agent's own words in quotes: with none, nothing.
		row.Status = view.AgentInfoOf(st.kind).Name
	}
	if row.Status == "" && st.state == proto.StateWaiting && st.waiting == proto.AgentWaitingSubagent {
		// No words of the agent's: what the screen showed (ADR-0110 §7).
		row.Status = locales.In(i18n.Locale()).SessionSubagentWaiting()
	}
	row.Background = widget.SessionBackground{}
	if st.state == proto.StateIdle {
		row.IdleSince = st.idleSince
		b := st.background
		row.Background = widget.SessionBackground{Subagents: b.Subagents, Workflows: b.Workflows, Other: b.Other}
	}
	if title := a.conversationTitle(st); title != "" && autoName.MatchString(row.Name) {
		row.Title = title
	}
}

// conversationTitle is the title sessions.list gave st's conversation, ""
// when it is not listed.
func (a *App) conversationTitle(st agentStatus) string {
	if st.id == "" {
		return ""
	}
	for _, s := range a.history {
		if s.ID == st.id && s.Agent == st.kind {
			return s.Title
		}
	}
	return ""
}

// showStatuses puts the statuses into the rows after the left column was
// built again, from a snapshot or a list: a status of a session the
// snapshot shows no agent in, or does not show at all, goes once it is older
// than statusGrace, as its agent ended without saying so. One that stands for
// being young is looked at again when it no longer is: the snapshot that showed
// its agent gone may be the last for long, an agent killed a moment after its
// turn ended leaving nothing more to change in tmux. UI thread.
func (a *App) showStatuses() {
	now := a.now()
	var ended []string
	young := false
	for name, st := range a.statuses {
		found := false
		gone := a.tmux != nil && !slices.ContainsFunc(a.tmux.Sessions, func(s proto.TmuxSession) bool { return s.Name == name })
		a.editSession(name, func(row *widget.Session) {
			found = true
			if row.State == widget.SessionShell || gone {
				if now.Sub(st.at) > statusGrace {
					delete(a.statuses, name)
					ended = append(ended, name)
					return
				}
				young = true
			}
			a.showStatus(row, st)
		})
		if !found && gone {
			delete(a.statuses, name)
		}
	}
	// As a status of its end would: the agent's own record can have told of it again
	// after that one, read as the agent was going (applySelf).
	for _, name := range ended {
		a.chatAgentGone(name)
		a.chatPaneAgain(name)
	}
	if young {
		a.regroupAfterGrace()
	}
}

// historySoon lists the conversations again in a while. UI thread.
func (a *App) historySoon() {
	if a.historyTimer != nil {
		return
	}
	a.historyTimer = a.after(historySoonDelay, func() {
		a.historyTimer = nil
		if a.historyBusy {
			// The list on its way may have read the records before what this one
			// is for, a conversation's first title: wait for it, not drop this one.
			a.historySoon()
			return
		}
		a.loadHistory(a.current)
	})
}

// addHookRoot adds the configuration directory of a transcript a hook
// told of to where sessions.list looks for kind's conversations, using its
// registered transcript directory layout (protocol §6.7). UI thread.
func (a *App) addHookRoot(kind, transcript string) {
	spec, ok := proto.LookupAgent(kind)
	root := spec.TranscriptRoot(transcript)
	if !ok || root == "" {
		return
	}
	if a.hookRoots == nil {
		a.hookRoots = map[string][]string{}
	}
	if roots := a.hookRoots[kind]; !slices.Contains(roots, root) && len(roots) < maxHookRoots {
		a.hookRoots[kind] = append(roots, root)
		a.syncSetup()
	}
}
