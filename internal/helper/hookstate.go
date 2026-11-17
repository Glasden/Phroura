package helper

import (
	"context"
	"path"
	"slices"
	"strconv"
	"time"

	"phroura/internal/proto"
)

const (
	maxHookStateBytes = 4 << 10
	maxHookStates     = 64
	hookStateBudget   = 100 * time.Millisecond
)

type hookStateRecord struct {
	Kind           string `json:"kind"`
	PID            int    `json:"pid"`
	ProcStart      string `json:"procStart"`
	State          string `json:"state"`
	Waiting        string `json:"waiting,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	At             string `json:"at"`
	ancestors      []int
}

// A separate cap bounds procfs and filesystem stalls within the existing hook
// deadline. A slow disk does not cost the terminal its report: a missed
// notification is worse than a snapshot that lags it for a poll (ADR-0069).
// A write cut off by the cap renames nothing, so it cannot land out of order.
// ok says that the report goes on; late, that the cap cut the write off, which
// the caller logs after the report: the log may stall on the same disk.
func (c *cli) persistHookState(ctx context.Context, source hookSource, input []byte, p *proto.SessionStatusParams) (ok, late bool) {
	spec, _ := proto.LookupAgent(p.Agent.Kind)
	if !spec.HookState {
		return true, false
	}
	if ctx.Err() != nil {
		return false, false
	}
	wctx, cancel := context.WithTimeout(ctx, hookStateBudget)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		defer func() {
			if recover() != nil {
				c.writeHookLog(p.Agent.Kind, "hook state failed", "panic")
			}
		}()
		if err := c.writeHookState(wctx, source, input, p); err != nil {
			c.writeHookLog(p.Agent.Kind, "hook state failed", hookErrorCategory(err))
		}
	}()
	select {
	case <-done:
		return ctx.Err() == nil, false
	case <-wctx.Done():
		return ctx.Err() == nil, true
	}
}

// hookStateWaiter tells from a hook's input what its agent waits for (§7.5):
// permission or question. A kind without one records waiting with no reason.
type hookStateWaiter interface {
	agentAdapter
	HookStateWaiting(source hookSource, input []byte) string
}

func hookStateWaiting(kind string, source hookSource, input []byte) string {
	if w, ok := lookupAdapter(kind).(hookStateWaiter); ok {
		return w.HookStateWaiting(source, input)
	}
	return ""
}

func (r *hookStateRecord) normalize() bool {
	spec, _ := proto.LookupAgent(r.Kind)
	if !spec.HookState || r.PID <= 1 || r.ProcStart == "" {
		return false
	}
	switch r.State {
	case proto.StateIdle, proto.StateRunning, proto.StateWaiting:
	default:
		return false
	}
	if r.State != proto.StateWaiting || r.Waiting != proto.AgentWaitingPermission && r.Waiting != proto.AgentWaitingQuestion {
		r.Waiting = ""
	}
	if !proto.ValidAgentSessionID(r.SessionID) {
		r.SessionID = ""
	}
	if spec.TranscriptRoot(r.TranscriptPath) == "" {
		r.TranscriptPath = ""
	}
	at, err := time.Parse(time.RFC3339, r.At)
	return err == nil && at.UTC().Format(time.RFC3339) == r.At
}

// The record's process is the nearest agent to its hook, while the pane may
// name an outer wrapper. Compute each bounded ancestry just once per snapshot.
func hookStateAncestors(env Env, pid int) []int {
	var result []int
	for range maxAncestors {
		if pid <= 1 || slices.Contains(result, pid) {
			break
		}
		result = append(result, pid)
		_, parent, ok := readStat(path.Join(env.ProcRoot, strconv.Itoa(pid), "stat"))
		if !ok {
			break
		}
		pid = parent
	}
	return result
}

// Only snapshots call this fallback: Chat must still inspect the live composer.
func readAgentHookState(records []hookStateRecord, agent *proto.PaneAgent) {
	if agent == nil || agent.State != "" {
		return
	}
	spec, _ := proto.LookupAgent(agent.Kind)
	if !spec.HookState {
		return
	}
	var newest *hookStateRecord
	for i := range records {
		r := &records[i]
		if r.Kind == agent.Kind && slices.Contains(r.ancestors, agent.PID) && (newest == nil || r.At > newest.At) {
			newest = r
		}
	}
	if newest != nil {
		agent.State, agent.Waiting = newest.State, newest.Waiting
		agent.SessionID, agent.TranscriptPath = newest.SessionID, newest.TranscriptPath
	}
}
