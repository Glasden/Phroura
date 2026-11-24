package helper

import (
	"context"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

type agyProcessCache struct {
	started time.Time
	pending <-chan time.Time
}

func (c *agyProcessCache) refresh(parent context.Context, env Env, root, id string) time.Time {
	if env.ProcRoot == "" {
		return time.Time{}
	}
	if parent.Err() != nil {
		return c.started
	}
	if c.pending != nil {
		select {
		case <-c.pending:
			c.pending = nil
		default:
			// A timed-out filesystem call can still be blocked. Keep at
			// most one scan outstanding for this subscription.
			return c.started
		}
	}
	// Half the poll: a busy host can take a while to list /proc, and a scan
	// that always times out would call every running agent interrupted.
	ctx, cancel := context.WithTimeout(parent, 500*time.Millisecond)
	defer cancel()
	result := make(chan time.Time, 1)
	c.pending = result
	go func() { result <- agyFindProcess(ctx, env, root, id) }()
	select {
	case started := <-result:
		c.pending = nil
		if ctx.Err() == nil {
			c.started = started
		}
	case <-ctx.Done():
	}
	return c.started
}

func agyFindProcess(ctx context.Context, env Env, root, id string) time.Time {
	tree := scanProcesses(ctx, env.ProcRoot)
	var latest time.Time
	for pid, proc := range tree.processes {
		if ctx.Err() != nil {
			break
		}
		if agentKind(proc.comm, nil) != proto.AgentAgy {
			continue
		}
		if agyProcessHolds(ctx, path.Join(env.ProcRoot, strconv.Itoa(pid), "fd"), root, id) {
			at, ok := steerProcessStartedAt(env, pid)
			if ok && at.After(latest) {
				latest = at
			}
		}
	}
	return latest
}

func agyProcessHolds(ctx context.Context, fdPath, root, id string) bool {
	dir, err := openDirectory(fdPath)
	if err != nil {
		return false
	}
	defer dir.Close()
	for ctx.Err() == nil {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return false
			}
			link, err := os.Readlink(path.Join(fdPath, entry.Name()))
			if err == nil {
				linkedRoot, linkedID := agyPresencePath(strings.TrimSuffix(link, " (deleted)"))
				if linkedRoot == root && linkedID == id {
					return true
				}
			}
		}
		if err != nil {
			break
		}
	}
	return false
}

func agyWrittenSince(at, started time.Time) bool {
	return !at.IsZero() && !started.IsZero() && !at.Truncate(time.Second).Before(started)
}
