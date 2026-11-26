package helper

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"phroura/internal/proto"
)

const (
	chatScreenQueueRunningPoll = 500 * time.Millisecond
	chatScreenQueueIdlePoll    = 2 * time.Second
	chatScreenQueuePaneTTL     = 2 * time.Second
)

// The subscription worker owns the live queue and screen values sent over
// chat.rows. History and the other request handlers never use this state.
type chatSubscriptionQueue struct {
	transcript chatTranscriptQueue

	screen            chatScreenQueueReader
	screenValue       proto.ChatQueue
	suggest           chatScreenSuggestionReader
	recap             chatScreenRecapReader
	suggestion        proto.ChatSuggestion
	recapValue        proto.ChatRecap
	suggestionOutcome chatSuggestionOutcome
	screenTimer       *time.Timer
	nextScreen        time.Time
	screenPane        chatScreenQueuePane

	emitted chatSubscriptionValues
}

type chatSubscriptionValues struct {
	queue      *proto.ChatQueue
	suggestion *proto.ChatSuggestion
	recap      *proto.ChatRecap
}

func (v chatSubscriptionValues) empty() bool {
	return v.queue == nil && v.suggestion == nil && v.recap == nil
}

type chatScreenQueuePane struct {
	pid        int
	validUntil time.Time
	agent      *proto.PaneAgent
}

// Record operations are decoded before batching and applied only once the
// corresponding record is consumed.
type chatQueueRecordOp struct{ op, content string }

type chatTranscriptQueue interface {
	rebuild(Env, *os.File, int64) error
	refresh(Env, time.Time, int64)
	accepts(start int64) bool
	decode(line []byte) chatQueueRecordOp
	apply(chatQueueRecordOp)
	value(*serveState) proto.ChatQueue
}

func newChatSubscriptionQueue(p proto.ChatSubscribeParams, spec proto.AgentSpec) *chatSubscriptionQueue {
	adapter := lookupAdapter(p.Agent)
	if reader, ok := adapter.(chatTranscriptQueueReader); ok {
		if transcript := reader.NewChatTranscriptQueue(p, spec); transcript != nil {
			q := &chatSubscriptionQueue{transcript: transcript}
			if spec.ChatSuggestScreen && p.Session != "" {
				q.suggest, _ = adapter.(chatScreenSuggestionReader)
			}
			return q
		}
	}
	if reader, ok := adapter.(chatScreenQueueReader); ok && spec.ChatQueueScreen && p.Session != "" {
		q := &chatSubscriptionQueue{screen: reader}
		if spec.ChatRecapScreen {
			q.recap, _ = adapter.(chatScreenRecapReader)
		}
		return q
	}
	return nil
}

func (q *chatSubscriptionQueue) rebuild(env Env, f *os.File, size int64) error {
	if q == nil || q.transcript == nil {
		return nil
	}
	return q.transcript.rebuild(env, f, size)
}

func (q *chatSubscriptionQueue) recordQueue(start int64) chatTranscriptQueue {
	if q == nil || q.transcript == nil || !q.transcript.accepts(start) {
		return nil
	}
	return q.transcript
}

func (q *chatSubscriptionQueue) refresh(ctx context.Context, s *serveState, p proto.ChatSubscribeParams, size int64) {
	if q == nil {
		return
	}
	now := time.Now()
	if q.transcript != nil {
		q.transcript.refresh(s.cli.env, now, size)
		return
	}
	if now.Before(q.nextScreen) {
		return
	}
	value, running := q.readScreen(ctx, s, p)
	q.screenValue = value
	interval := chatScreenQueueIdlePoll
	if running {
		interval = chatScreenQueueRunningPoll
	}
	q.scheduleScreen(now.Add(interval))
}

func (q *chatSubscriptionQueue) scheduleScreen(next time.Time) {
	q.nextScreen = next
	if q.screenTimer == nil {
		q.screenTimer = time.NewTimer(time.Until(q.nextScreen))
	} else {
		q.screenTimer.Reset(time.Until(q.nextScreen))
	}
}

func (q *chatSubscriptionQueue) readScreen(ctx context.Context, s *serveState, p proto.ChatSubscribeParams) (proto.ChatQueue, bool) {
	empty := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	q.recapValue = proto.ChatRecap{}
	pane, ok := q.captureScreen(ctx, s, p)
	if !ok {
		return empty, false
	}
	value, running := q.screen.ReadChatScreenQueue(pane, func() []string { return s.chatSentTexts(pane.pid) })
	if !running && q.recap != nil {
		q.recapValue = q.recap.ReadChatScreenRecap(pane)
	}
	if len(value.Items) != 0 {
		steer := s.agentSteer(p.Agent, q.screenPane.agent.PID)
		value.SendNow = value.SendNow && steer.SendNow
		if !steer.Withdraw {
			for i := range value.Items {
				value.Items[i].Withdrawable = false
			}
		}
	}
	return value, running
}

func (q *chatSubscriptionQueue) captureScreen(ctx context.Context, s *serveState, p proto.ChatSubscribeParams) (chatReadyPane, bool) {
	env := s.cli.env
	if env.ProcRoot == "" {
		return chatReadyPane{}, false
	}
	captureCtx, cancel := context.WithTimeout(ctx, agentScreenTimeout)
	pane, err := s.captureChatReadyPane(captureCtx, p.Session, true)
	cancel()
	return pane, err == nil && q.screenPane.accepts(ctx, env, pane.pid, p.Agent, p.Path, time.Now())
}

func (q *chatSubscriptionQueue) refreshSuggestion(ctx context.Context, s *serveState, p proto.ChatSubscribeParams, queued bool) {
	if queued || q.suggestionOutcome.blocked {
		q.suggestion = proto.ChatSuggestion{}
		return
	}
	now := time.Now()
	if now.Before(q.nextScreen) {
		return
	}
	q.suggestion = q.readSuggestion(ctx, s, p)
	q.scheduleScreen(now.Add(chatScreenQueueIdlePoll))
}

func (q *chatSubscriptionQueue) readSuggestion(ctx context.Context, s *serveState, p proto.ChatSubscribeParams) proto.ChatSuggestion {
	env := s.cli.env
	if env.ProcRoot == "" {
		return proto.ChatSuggestion{}
	}
	capture := func(screen bool) (chatReadyPane, error) {
		captureCtx, cancel := context.WithTimeout(ctx, agentScreenTimeout)
		defer cancel()
		return s.captureChatReadyPane(captureCtx, p.Session, screen)
	}
	pane := &q.screenPane
	if latest, at := s.chatSuggestionPane(p.Session); !at.IsZero() && at.After(pane.validUntil.Add(-chatScreenQueuePaneTTL)) {
		*pane = chatScreenQueuePane{pid: latest.PID, agent: latest.Agent, validUntil: at.Add(chatScreenQueuePaneTTL)}
	}
	// An expired pane binding must be refreshed before trusting its process,
	// even if that process is still busy after the user switched panes.
	if !time.Now().Before(pane.validUntil) {
		current, err := capture(false)
		if err != nil || current.inMode || current.dead {
			*pane = chatScreenQueuePane{validUntil: time.Now().Add(chatScreenQueuePaneTTL)}
			return proto.ChatSuggestion{}
		}
		pane.matchesAgent(ctx, env, current.pid, p.Agent, time.Now())
	}
	if pane.agent == nil || pane.agent.Kind != p.Agent {
		return proto.ChatSuggestion{}
	}
	pid := pane.agent.PID
	if !q.suggest.ChatSuggestionIdle(env, &s.selfStates, pid, p.Path) {
		return proto.ChatSuggestion{}
	}
	screen, err := capture(true)
	// The active pane or Claude's conversation and state can change during
	// capture. Read the process's self-state again before using the screen.
	if err != nil {
		return proto.ChatSuggestion{}
	}
	if screen.pid != pane.pid {
		*pane = chatScreenQueuePane{}
		return proto.ChatSuggestion{}
	}
	if !q.suggest.ChatSuggestionIdle(env, &s.selfStates, pid, p.Path) {
		return proto.ChatSuggestion{}
	}
	return q.suggest.ReadChatScreenSuggestion(screen)
}

func (s *serveState) chatSuggestionPane(session string) (proto.TmuxPane, time.Time) {
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	for _, candidate := range s.turns.snapshot.Sessions {
		if candidate.Name != session {
			continue
		}
		for _, window := range candidate.Windows {
			if window.Active {
				for _, pane := range window.Panes {
					if pane.Active {
						return pane, s.turns.snapshotAt
					}
				}
				break
			}
		}
		break
	}
	return proto.TmuxPane{}, s.turns.snapshotAt
}

func (q *chatSubscriptionQueue) screenTick() <-chan time.Time {
	if q == nil || q.screenTimer == nil {
		return nil
	}
	return q.screenTimer.C
}

func (q *chatSubscriptionQueue) stop() {
	if q != nil && q.screenTimer != nil {
		q.screenTimer.Stop()
	}
}

func (c *chatScreenQueuePane) matchesAgent(ctx context.Context, env Env, pid int, kind string, now time.Time) bool {
	if pid != c.pid || !now.Before(c.validUntil) {
		c.pid, c.validUntil = pid, now.Add(chatScreenQueuePaneTTL)
		c.agent = scanProcesses(ctx, env.ProcRoot).agent(pid)
	}
	return c.agent != nil && c.agent.Kind == kind
}

func (c *chatScreenQueuePane) accepts(ctx context.Context, env Env, pid int, kind, record string, now time.Time) bool {
	if !c.matchesAgent(ctx, env, pid, kind, now) {
		return false
	}
	// Re-resolve the record every time: the running TUI can change records.
	if reader, ok := lookupAdapter(kind).(selfStateReader); ok {
		_, _, current, _ := reader.ReadSelfState(env, c.agent.PID, nil)
		return current != "" && chatSameRecordFile(current, record)
	}
	agent := *c.agent
	readAgentHookState(readHookStates(ctx, env), &agent)
	return agent.State == "" || chatSameRecordFile(agent.TranscriptPath, record)
}

func (q *chatSubscriptionQueue) change(ctx context.Context, s *serveState, p proto.ChatSubscribeParams, reset, rewind bool) chatSubscriptionValues {
	var change chatSubscriptionValues
	if q == nil {
		return change
	}
	current := q.screenValue
	if q.transcript != nil {
		current = q.transcript.value(s)
	}
	if last := q.emitted.queue; rewind || last == nil || current.SendNow != last.SendNow || !slices.Equal(current.Items, last.Items) {
		change.queue = &current
	}
	if q.suggest != nil {
		q.refreshSuggestion(ctx, s, p, len(current.Items) != 0)
		value := q.suggestion
		if last := q.emitted.suggestion; reset || last == nil || *last != value {
			change.suggestion = &value
		}
	}
	if q.recap != nil {
		value := q.recapValue
		if last := q.emitted.recap; reset || last == nil || *last != value {
			change.recap = &value
		}
	}
	return change
}

// First empty values can ride on the first rows or snapshot event when
// resuming a quiet record. Nonempty values and later clears are updates.
func (q *chatSubscriptionQueue) standalone(change chatSubscriptionValues) bool {
	return change.queue != nil && (q.emitted.queue != nil || len(change.queue.Items) > 0) ||
		change.suggestion != nil && (q.emitted.suggestion != nil || change.suggestion.Text != "") ||
		change.recap != nil && (q.emitted.recap != nil || change.recap.Text != "")
}

func (q *chatSubscriptionQueue) screenOnly(change chatSubscriptionValues) bool {
	if change.empty() {
		return false
	}
	// A Claude queue update can advance the record cursor. Carry the first
	// empty queue with any suggestion, even while resuming invisible records.
	return q.screen != nil || change.suggestion != nil &&
		(change.queue == nil || q.emitted.queue == nil && len(change.queue.Items) == 0)
}

func (q *chatSubscriptionQueue) notify(req *proto.Request, event proto.ChatRowsParams, change chatSubscriptionValues) error {
	event.Queue, event.Suggestion, event.Recap = change.queue, change.suggestion, change.recap
	err := req.Notify(proto.NotifyChatRows, event)
	if errors.Is(err, proto.ErrTooLarge) && (event.Agents != nil || event.Delegations != nil) {
		return q.notifySeparateSnapshots(req, event, change)
	}
	if !change.empty() && errors.Is(err, proto.ErrTooLarge) {
		// Values and rows fit separately. Preserve the reset and its values
		// even when escaping the texts puts the combined frame over 1 MiB.
		first := proto.ChatRowsParams{
			SubscriptionID: event.SubscriptionID, Reset: event.Reset, File: event.File,
			Start: event.Start, End: event.Start, Rows: []proto.ChatRow{},
			Queue: change.queue, Suggestion: change.suggestion, Recap: change.recap,
		}
		if err = req.Notify(proto.NotifyChatRows, first); err != nil {
			return err
		}
		event.Reset, event.File = false, ""
		event.Queue, event.Suggestion, event.Recap = nil, nil, nil
		err = req.Notify(proto.NotifyChatRows, event)
	}
	if err == nil && !change.empty() {
		if change.queue != nil {
			q.emitted.queue = change.queue
		}
		if change.suggestion != nil {
			q.emitted.suggestion = change.suggestion
		}
		if change.recap != nil {
			q.emitted.recap = change.recap
		}
	}
	return err
}

// On a full frame, send transcript rows before the snapshots at their new
// cursor. A reset keeps its file identity and row data on the first frame.
func (q *chatSubscriptionQueue) notifySeparateSnapshots(req *proto.Request, event proto.ChatRowsParams, change chatSubscriptionValues) error {
	agents, delegations := event.Agents, event.Delegations
	event.Agents, event.Delegations = nil, nil
	if event.Reset || len(event.Rows) > 0 || event.Meta != nil || event.Model != nil || event.Context != nil || !change.empty() {
		if err := q.notify(req, event, change); err != nil {
			return err
		}
	}
	snapshot := proto.ChatRowsParams{
		SubscriptionID: event.SubscriptionID, Start: event.End, End: event.End,
		Rows: []proto.ChatRow{}, Agents: agents, Delegations: delegations,
	}
	err := req.Notify(proto.NotifyChatRows, snapshot)
	if !errors.Is(err, proto.ErrTooLarge) || agents == nil || delegations == nil {
		return err
	}
	snapshot.Delegations = nil
	if err := req.Notify(proto.NotifyChatRows, snapshot); err != nil {
		return err
	}
	snapshot.Agents, snapshot.Delegations = nil, delegations
	return req.Notify(proto.NotifyChatRows, snapshot)
}
