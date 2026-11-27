package helper

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

const agyPresenceBudget = 100 * time.Millisecond

type agyAgent struct{}

func (agyAgent) Kind() string                     { return proto.AgentAgy }
func (agyAgent) MatchProcess(comm, _ string) bool { return comm == "agy" }
func (agyAgent) HookSource([]string) hookSource   { return hookStdin }

var agyHookEvents = []hookEvent{
	{Name: "PreInvocation", State: proto.StateRunning},
	{Name: "Stop", State: proto.StateIdle, TurnEnd: true},
}

func (agyAgent) HookEvents(src hookSource) []hookEvent {
	if src == hookStdin {
		return agyHookEvents
	}
	return nil
}

func (a agyAgent) ParseHook(src hookSource, input []byte) (*proto.SessionStatusParams, error) {
	if src != hookStdin {
		return nil, nil
	}
	// Intentionally omit user input, errors and all other unrelated payload fields.
	// The termination reason is only compared, never kept.
	var event struct {
		Name        string          `json:"hookEventName"`
		ID          string          `json:"conversationId"`
		Transcript  string          `json:"transcriptPath"`
		CWD         string          `json:"cwd"`
		FullyIdle   *bool           `json:"fullyIdle"`
		Termination json.RawMessage `json:"terminationReason"`
	}
	if err := json.Unmarshal(input, &event); err != nil {
		return nil, err
	}
	for _, hook := range a.HookEvents(src) {
		if event.Name != hook.Name {
			continue
		}
		spec, _ := proto.LookupAgent(a.Kind())
		if spec.TranscriptRoot(event.Transcript) == "" {
			event.Transcript = ""
		}
		p := &proto.SessionStatusParams{State: hook.State, TurnEnd: hook.TurnEnd,
			Agent: &proto.StatusAgent{SessionID: event.ID, TranscriptPath: event.Transcript, CWD: event.CWD}}
		if hook.TurnEnd && event.FullyIdle != nil && !*event.FullyIdle {
			p.Background = &proto.StatusBackground{Other: 1}
		}
		if hook.TurnEnd {
			p.End = agyTurnEnd(event.Termination)
		}
		return p, nil
	}
	return nil, nil
}

// agyTurnEnd is how a Stop's turn ended when agy says it ended in no reply, by
// the reasons its hook documentation lists (§5.5): the user's cancel, or an error
// or a limit. NO_TOOL_CALL is the normal end; a reason it does not list, or one
// renamed, reads the record as before, so a change in agy costs a notification
// its words, never the notification. An error's turn that the record shows
// parked on swarm_wait is told parked instead (FinishHook, ADR-0128).
func agyTurnEnd(raw json.RawMessage) string {
	var reason string
	if json.Unmarshal(raw, &reason) != nil {
		return ""
	}
	switch reason {
	case "USER_CANCELED":
		return proto.StatusEndInterrupted
	case "ERROR", "MAX_INVOCATIONS", "MAX_FORCED_INVOCATIONS", "MAX_TOKEN_BUDGET_EXCEEDED", "TERMINAL_CUSTOM_HOOK":
		return proto.StatusEndError
	}
	return ""
}

// agyPresence bounds both the ancestor walk and fd scan. Blocking filesystem
// operations have no context API, so the caller stops waiting when ctx expires.
// No lock or unreadable /proc deliberately leaves hooks unfiltered.
func agyPresence(ctx context.Context, env Env, pid int, ancestors bool) (root, id string) {
	if ctx.Err() != nil || env.ProcRoot == "" || pid <= 0 {
		return
	}
	type identity struct{ root, id string }
	done := make(chan identity, 1)
	go func() {
		var result identity
		defer func() { done <- result }()
		for range maxAncestors {
			if ctx.Err() != nil || pid <= 1 {
				return
			}
			proc := path.Join(env.ProcRoot, strconv.Itoa(pid))
			parent := 0
			if ancestors {
				comm, next, ok := readStat(path.Join(proc, "stat"))
				if !ok || strings.HasPrefix(comm, "tmux") {
					return
				}
				parent = next
				if comm != "agy" {
					pid = parent
					continue
				}
			}
			dir, err := openDirectory(path.Join(proc, "fd"))
			if err != nil {
				return
			}
			const maxFDs = 1024
			entries, err := dir.ReadDir(maxFDs + 1)
			dir.Close()
			if ctx.Err() != nil || err != nil && err != io.EOF || len(entries) > maxFDs {
				return
			}
			for _, entry := range entries {
				if ctx.Err() != nil {
					return
				}
				target, err := os.Readlink(path.Join(proc, "fd", entry.Name()))
				if err != nil {
					continue
				}
				r, session := agyPresencePath(strings.TrimSuffix(target, " (deleted)"))
				if session == "" {
					continue
				}
				if result.id != "" && (result.id != session || result.root != r) {
					result = identity{}
					return
				}
				result = identity{r, session}
			}
			// An agy process without a lock is a helper of the one that holds it.
			if result.id != "" || !ancestors {
				return
			}
			pid = parent
		}
	}()
	select {
	case found := <-done:
		if ctx.Err() == nil {
			return found.root, found.id
		}
	case <-ctx.Done():
	}
	return
}

func agyPresencePath(name string) (root, id string) {
	const marker = "/antigravity-cli/presence/"
	at := strings.LastIndex(name, marker)
	if at < 0 {
		return "", ""
	}
	root, rest := name[:at], name[at+len(marker):]
	if !strings.HasSuffix(rest, ".lock") || !proto.ValidSessionRoot(root) {
		return "", ""
	}
	id = strings.TrimSuffix(rest, ".lock")
	if agyTranscript(root, id) == "" {
		return "", ""
	}
	return root, id
}

func agyTranscript(root, id string) string {
	record := root + "/antigravity-cli/brain/" + id + "/.system_generated/logs/transcript_full.jsonl"
	spec, _ := proto.LookupAgent(proto.AgentAgy)
	if spec.TranscriptRoot(record) != root {
		return ""
	}
	return record
}

func (agyAgent) FinishHook(ctx context.Context, env Env, p *proto.SessionStatusParams) bool {
	// Leave time for delivery when /proc stalls: lookup failure is fail-open,
	// while the outer context still bounds the entire hook.
	ctx, cancel := context.WithTimeout(ctx, agyPresenceBudget)
	defer cancel()
	// Stop carries no reply, and the record has it by then: read beside the lookup,
	// within the same budget, it gives the notification its words, or tells a turn
	// parked on the swarm's board (§5.5, ADR-0127). A read that runs late leaves the
	// message out, not the turn's end. A turn agy says ended in an error or by a
	// hook gets no words from it, yet may have parked: the swarm parks a turn on
	// swarm_wait through a hook of its own, told as TERMINAL_CUSTOM_HOOK (ADR-0128).
	// A cancel is the user's and is read as one.
	type tail struct {
		reply  string
		parked bool
	}
	var reply chan tail
	if p.TurnEnd && (p.End == "" || p.End == proto.StatusEndError) && p.Agent != nil && p.Agent.TranscriptPath != "" {
		record := p.Agent.TranscriptPath
		reply = make(chan tail, 1)
		go func() {
			defer func() {
				if recover() != nil {
					reply <- tail{}
				}
			}()
			text, parked := agyStopTail(record)
			reply <- tail{text, parked}
		}()
	}
	_, id := agyPresence(ctx, env, env.getppid(), true)
	if id != "" && p.Agent != nil && id != p.Agent.SessionID {
		return false
	}
	if reply != nil {
		select {
		case t := <-reply:
			switch {
			case t.parked:
				p.End = proto.StatusEndParked
			case p.End == "":
				p.Message = statusMessage(t.reply)
			}
		case <-ctx.Done():
		}
	}
	return true
}

func (agyAgent) ReadSelfState(env Env, pid int, _ *agentStateCache) (state, sessionID, transcriptPath, waiting string) {
	ctx, cancel := context.WithTimeout(context.Background(), agyPresenceBudget)
	defer cancel()
	root, id := agyPresence(ctx, env, pid, false)
	if id != "" {
		sessionID, transcriptPath = id, agyTranscript(root, id)
	}
	return
}
