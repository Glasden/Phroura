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

// The subscription worker owns the live queue and the last value sent over
// chat.rows. History and the other request handlers never use this state.
type chatSubscriptionQueue struct {
	transcript chatTranscriptQueue

	screen      chatScreenQueueReader
	screenValue proto.ChatQueue
	screenTimer *time.Timer
	nextScreen  time.Time
	screenPane  chatScreenQueuePane

	emitted *proto.ChatQueue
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
			return &chatSubscriptionQueue{transcript: transcript}
		}
	}
	if reader, ok := adapter.(chatScreenQueueReader); ok && spec.ChatQueueScreen && p.Session != "" {
		return &chatSubscriptionQueue{screen: reader}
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
	q.nextScreen = now.Add(interval)
	if q.screenTimer == nil {
		q.screenTimer = time.NewTimer(time.Until(q.nextScreen))
	} else {
		q.screenTimer.Reset(time.Until(q.nextScreen))
	}
}

func (q *chatSubscriptionQueue) readScreen(ctx context.Context, s *serveState, p proto.ChatSubscribeParams) (proto.ChatQueue, bool) {
	empty := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	env := s.cli.env
	if env.ProcRoot == "" {
		return empty, false
	}
	captureCtx, cancel := context.WithTimeout(ctx, agentScreenTimeout)
	pane, err := s.captureChatReadyPane(captureCtx, p.Session, true)
	cancel()
	if err != nil || !q.screenPane.accepts(ctx, env, pane.pid, p.Agent, p.Path, time.Now()) {
		return empty, false
	}
	value, running := q.screen.ReadChatScreenQueue(pane, func() []string { return s.chatSentTexts(pane.pid) })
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

func (c *chatScreenQueuePane) accepts(ctx context.Context, env Env, pid int, kind, record string, now time.Time) bool {
	if pid != c.pid || !now.Before(c.validUntil) {
		c.pid, c.validUntil = pid, now.Add(chatScreenQueuePaneTTL)
		c.agent = scanProcesses(ctx, env.ProcRoot).agent(pid)
	}
	if c.agent == nil || c.agent.Kind != kind {
		return false
	}
	// Re-resolve the record every time: the running TUI can change records.
	if reader, ok := lookupAdapter(kind).(selfStateReader); ok {
		_, _, current, _ := reader.ReadSelfState(env, c.agent.PID, nil)
		return current != "" && current == record
	}
	agent := *c.agent
	readAgentHookState(readHookStates(ctx, env), &agent)
	return agent.State == "" || agent.TranscriptPath == record
}

func (q *chatSubscriptionQueue) change(s *serveState) *proto.ChatQueue {
	if q == nil {
		return nil
	}
	current := q.screenValue
	if q.transcript != nil {
		current = q.transcript.value(s)
	}
	if q.emitted != nil && current.SendNow == q.emitted.SendNow && slices.Equal(current.Items, q.emitted.Items) {
		return nil
	}
	return &current
}

// A first empty queue can ride on the first rows or snapshot event when
// resuming a quiet record. A nonempty queue and later clears are updates.
func (q *chatSubscriptionQueue) standalone(change *proto.ChatQueue) bool {
	return change != nil && (q.emitted != nil || len(change.Items) > 0)
}

func (q *chatSubscriptionQueue) notify(req *proto.Request, event proto.ChatRowsParams, change *proto.ChatQueue) error {
	event.Queue = change
	err := req.Notify(proto.NotifyChatRows, event)
	if errors.Is(err, proto.ErrTooLarge) && (event.Agents != nil || event.Delegations != nil) {
		return q.notifySeparateSnapshots(req, event, change)
	}
	if change != nil && errors.Is(err, proto.ErrTooLarge) {
		// Queue text and rows fit separately. Preserve the reset and first
		// queue even when escaping their texts puts the combined frame over 1 MiB.
		first := proto.ChatRowsParams{
			SubscriptionID: event.SubscriptionID, Reset: event.Reset, File: event.File,
			Start: event.Start, End: event.Start, Rows: []proto.ChatRow{}, Queue: change,
		}
		if err = req.Notify(proto.NotifyChatRows, first); err != nil {
			return err
		}
		event.Reset, event.File, event.Queue = false, "", nil
		err = req.Notify(proto.NotifyChatRows, event)
	}
	if err == nil && change != nil {
		q.emitted = change
	}
	return err
}

// On a full frame, send transcript rows before the snapshots at their new
// cursor. A reset keeps its file identity and row data on the first frame.
func (q *chatSubscriptionQueue) notifySeparateSnapshots(req *proto.Request, event proto.ChatRowsParams, change *proto.ChatQueue) error {
	agents, delegations := event.Agents, event.Delegations
	event.Agents, event.Delegations = nil, nil
	if event.Reset || len(event.Rows) > 0 || event.Meta != nil || event.Model != nil || event.Context != nil || change != nil {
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
