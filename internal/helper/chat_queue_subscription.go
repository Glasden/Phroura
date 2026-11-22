package helper

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	codexQueueRunningPoll = 500 * time.Millisecond
	codexQueueIdlePoll    = 2 * time.Second
	codexQueuePaneTTL     = 2 * time.Second
)

// The subscription worker owns the live queue and the last value sent over
// chat.rows. History and the other request handlers never use this state.
type chatSubscriptionQueue struct {
	claude *claudeSubscriptionQueue

	screen      bool
	screenValue proto.ChatQueue
	screenTimer *time.Timer
	nextScreen  time.Time
	screenPane  codexQueuePane

	emitted *proto.ChatQueue
}

type codexQueuePane struct {
	pid        int
	validUntil time.Time
	matches    bool
}

type claudeSubscriptionQueue struct {
	config, id string
	queue      claudeQueue
	floor      int64 // first record start eligible for replay
	pid        int
	start      string
	nextState  time.Time
}

type claudeQueueOperation struct{ op, content string }

func newChatSubscriptionQueue(p proto.ChatSubscribeParams, spec proto.AgentSpec) *chatSubscriptionQueue {
	if p.Agent == proto.AgentClaude {
		if config := spec.TranscriptRoot(p.Path); config != "" {
			return &chatSubscriptionQueue{claude: &claudeSubscriptionQueue{
				config: config, id: strings.TrimSuffix(spec.RecordID(p.Path), ".jsonl"),
			}}
		}
	}
	if spec.ChatQueueScreen && p.Session != "" {
		return &chatSubscriptionQueue{screen: true}
	}
	return nil
}

func (q *chatSubscriptionQueue) rebuild(f *os.File, size int64) error {
	if q == nil || q.claude == nil {
		return nil
	}
	offset := max(0, size-claudeQueueTail)
	tail := make([]byte, size-offset)
	if len(tail) > 0 {
		if _, err := f.ReadAt(tail, offset); err != nil {
			return err
		}
	}
	q.claude.queue = claudeQueueFromTail(tail, offset)
	q.claude.nextState = time.Time{}
	if newline := bytes.LastIndexByte(tail, '\n'); newline >= 0 {
		q.claude.floor = offset + int64(newline) + 1
	} else if offset > 0 {
		// The opening of this line is outside the replay window.
		q.claude.floor = size
	}
	return nil
}

func (q *chatSubscriptionQueue) refresh(ctx context.Context, s *serveState, p proto.ChatSubscribeParams, size int64) {
	if q == nil {
		return
	}
	now := time.Now()
	if c := q.claude; c != nil {
		if !now.Before(c.nextState) {
			c.nextState = now.Add(chatPoll)
			pid, start := c.activeProcess(s.cli.env)
			if pid == 0 || c.pid != 0 && (c.pid != pid || c.start != start) {
				// Resume can still replay old rows, but they cannot restore the queue.
				c.queue.clear()
				c.floor = size
			}
			c.pid, c.start = pid, start
		}
		return
	}
	if now.Before(q.nextScreen) {
		return
	}
	value, running := q.readCodex(ctx, s, p)
	q.screenValue = value
	interval := codexQueueIdlePoll
	if running {
		interval = codexQueueRunningPoll
	}
	q.nextScreen = now.Add(interval)
	if q.screenTimer == nil {
		q.screenTimer = time.NewTimer(time.Until(q.nextScreen))
	} else {
		q.screenTimer.Reset(time.Until(q.nextScreen))
	}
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

func (c *claudeSubscriptionQueue) activeProcess(env Env) (int, string) {
	if env.ProcRoot == "" || !proto.ValidAgentSessionID(c.id) {
		return 0, ""
	}
	sessionDir := path.Join(c.config, "sessions")
	check := func(pid int) string {
		name := strconv.Itoa(pid)
		data := readSelfStateFile(env, path.Join(sessionDir, name+".json"), maxClaudeSelfStateBytes)
		if len(data) == 0 {
			return ""
		}
		proc := path.Join(env.ProcRoot, name)
		start := claudeProcessStart(env, proc, pid)
		row, state := parseClaudeSelfState(data, pid, start)
		if (state == proto.StateRunning || state == proto.StateWaiting) && *row.SessionID == c.id &&
			path.Clean(claudeProcessConfig(env, proc)) == c.config {
			return start
		}
		return ""
	}
	if c.pid != 0 {
		if start := check(c.pid); start != "" {
			return c.pid, start
		}
	}
	entries, _ := os.ReadDir(sessionDir)
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		pid, err := strconv.Atoi(name)
		if !ok || err != nil || pid <= 0 || pid == c.pid || name != strconv.Itoa(pid) {
			continue
		}
		if start := check(pid); start != "" {
			return pid, start
		}
	}
	return 0, ""
}

func (c *codexQueuePane) accepts(ctx context.Context, env Env, pid int, record string, now time.Time) bool {
	if pid == c.pid && now.Before(c.validUntil) {
		return c.matches
	}
	// Use the snapshot's pane agent and hook ancestry to resolve wrappers.
	c.pid, c.validUntil, c.matches = pid, now.Add(codexQueuePaneTTL), false
	agent := scanProcesses(env.ProcRoot).agent(pid)
	if agent != nil && agent.Kind == proto.AgentCodex {
		readAgentHookState(readHookStates(ctx, env), agent)
		c.matches = agent.State == "" || agent.TranscriptPath == record
	}
	return c.matches
}

func (q *chatSubscriptionQueue) readCodex(ctx context.Context, s *serveState, p proto.ChatSubscribeParams) (proto.ChatQueue, bool) {
	empty := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	env := s.cli.env
	if env.ProcRoot == "" {
		return empty, false
	}
	captureCtx, cancel := context.WithTimeout(ctx, agentScreenTimeout)
	pane, err := s.captureChatReadyPane(captureCtx, p.Session, true)
	cancel()
	if err != nil || !q.screenPane.accepts(ctx, env, pane.pid, p.Path, time.Now()) || !pane.cursorVisible {
		return empty, false
	}
	screen := pane.plainScreen()
	if screen == nil {
		return empty, false
	}
	top, _, _, ok := codexComposer(pane.rows, pane.cols, pane.cursorX, pane.cursorY)
	if !ok {
		return empty, false
	}
	items, running := codexQueue(screen.rows, top)
	if len(items) == 0 {
		return empty, running
	}
	return chatQueueFromCodex(items, s.chatSentTexts(pane.pid)), running
}

func (q *chatSubscriptionQueue) claudeRecord(start int64) bool {
	return q != nil && q.claude != nil && q.claude.pid != 0 && start >= q.claude.floor
}

func (q *chatSubscriptionQueue) change(s *serveState) *proto.ChatQueue {
	if q == nil {
		return nil
	}
	current := q.screenValue
	if c := q.claude; c != nil {
		current = c.queue.chatQueue(false)
		if c.pid != 0 && len(current.Items) > 0 {
			current.SendNow = s.agentSteer(proto.AgentClaude, c.pid).SendNow
		}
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
