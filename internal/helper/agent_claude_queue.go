package helper

import (
	"bytes"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

type claudeSubscriptionQueue struct {
	config, id string
	queue      claudeQueue
	floor      int64 // first record start eligible for replay
	pid        int
	start      string
	nextState  time.Time
}

func (claudeAgent) NewChatTranscriptQueue(p proto.ChatSubscribeParams, spec proto.AgentSpec) chatTranscriptQueue {
	config := spec.TranscriptRoot(p.Path)
	if config == "" {
		return nil
	}
	return &claudeSubscriptionQueue{
		config: config, id: strings.TrimSuffix(spec.RecordID(p.Path), ".jsonl"),
	}
}

func (c *claudeSubscriptionQueue) rebuild(env Env, f *os.File, size int64) error {
	offset := max(0, size-claudeQueueTail)
	boundary, err := chatBoundary(f, offset, size)
	if err != nil {
		return err
	}
	c.pid, c.start = c.activeProcess(env)
	startedAt, _ := steerProcessStartedAt(env, c.pid)
	tail := make([]byte, size-offset)
	if len(tail) > 0 {
		if _, err := f.ReadAt(tail, offset); err != nil {
			return err
		}
	}
	c.queue = claudeQueueFromTail(tail, boundary, startedAt)
	c.nextState = time.Time{}
	c.floor = offset
	if newline := bytes.LastIndexByte(tail, '\n'); newline >= 0 {
		c.floor = offset + int64(newline) + 1
	} else if !boundary {
		// The opening of this line is outside the replay window.
		c.floor = size
	}
	return nil
}

func (c *claudeSubscriptionQueue) refresh(env Env, now time.Time, size int64) {
	if !now.Before(c.nextState) {
		c.nextState = now.Add(chatPoll)
		pid, start := c.activeProcess(env)
		if pid == 0 || c.pid != 0 && (c.pid != pid || c.start != start) {
			// Resume can still replay old rows, but they cannot restore the queue.
			c.queue.clear()
			c.floor = size
		}
		c.pid, c.start = pid, start
	}
}

func (c *claudeSubscriptionQueue) accepts(start int64) bool {
	return c.pid != 0 && start >= c.floor
}

func (c *claudeSubscriptionQueue) decode(line []byte) chatQueueRecordOp {
	op, content, _ := claudeQueueRecord(line, time.Time{})
	return chatQueueRecordOp{op: op, content: content}
}

func (c *claudeSubscriptionQueue) apply(change chatQueueRecordOp) {
	c.queue.apply(change.op, change.content)
}

func (c *claudeSubscriptionQueue) value(s *serveState) proto.ChatQueue {
	var steer agentSteerState
	if c.pid != 0 && len(c.queue.entries) > 0 {
		steer = s.agentSteer(proto.AgentClaude, c.pid)
	}
	return c.queue.chatQueue(steer)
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
		start := processStartTicks(env, proc, pid)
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
