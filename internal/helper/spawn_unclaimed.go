package helper

import (
	"context"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

const (
	maxSnapshotSpawnEntries  = 1024
	maxSnapshotMetaReads     = 64
	maxSnapshotOfflineSpawns = 16
	// The other keys in serve's delegation map are validated spawn IDs.
	spawnIndexKey = "unclaimed-index"
)

type spawnSnapshotIndex struct {
	base        os.FileInfo
	rounds      map[string]*spawnIndexedRound
	pending     []string
	unscanned   int
	overflow    bool
	lastOffline string
}

type spawnIndexedRound struct {
	meta      proto.SpawnMeta
	settledAt time.Time
	scanned   bool
}

func (s *serveState) spawnIndex() *spawnSnapshotIndex {
	if s.delegations == nil {
		s.delegations = map[string]delegationRound{}
	}
	entry := s.delegations[spawnIndexKey]
	if entry.index == nil {
		entry.index = &spawnSnapshotIndex{}
		s.delegations[spawnIndexKey] = entry
	}
	return entry.index
}

// Refresh directory membership by mtime. Published metadata is immutable;
// entries discovered before publication are retried on the next poll.
func (c *spawnSnapshotIndex) refresh(ctx context.Context, env Env, known map[string]proto.SpawnMeta, initial bool) {
	base, err := spawnBase(env, false)
	if err != nil {
		c.base, c.rounds = nil, nil
		return
	}
	defer base.Close()
	info, err := base.Stat(".")
	if err != nil {
		c.base, c.rounds = nil, nil
		return
	}
	same := c.base != nil && os.SameFile(info, c.base)
	if !same || !info.ModTime().Equal(c.base.ModTime()) {
		f, err := base.Open(".")
		if err != nil {
			c.base, c.rounds = nil, nil
			return
		}
		entries, err := f.ReadDir(maxSnapshotSpawnEntries + 1)
		f.Close()
		if err != nil && err != io.EOF {
			c.base, c.rounds = nil, nil
			return
		}
		c.overflow = len(entries) > maxSnapshotSpawnEntries
		rounds := make(map[string]*spawnIndexedRound)
		c.pending, c.unscanned = nil, 0
		if !c.overflow {
			for _, entry := range entries {
				id := entry.Name()
				if !entry.IsDir() || !proto.ValidSpawnID(id) {
					continue
				}
				if old := c.rounds[id]; same && old != nil {
					rounds[id] = old
				} else {
					rounds[id] = &spawnIndexedRound{}
				}
				if rounds[id].meta.ID == "" {
					c.pending = append(c.pending, id)
				}
				if !rounds[id].scanned {
					c.unscanned++
				}
			}
		}
		slices.Sort(c.pending)
		c.base, c.rounds = info, rounds
	}
	for range min(len(c.pending), maxSnapshotMetaReads) {
		if ctx.Err() != nil {
			break
		}
		id := c.pending[0]
		c.pending = c.pending[1:]
		entry := c.rounds[id]
		if !entry.scanned {
			entry.scanned = true
			c.unscanned--
		}
		if meta, ok := known[id]; ok {
			entry.meta = meta
			continue
		}
		if dir, err := openCleanupRoot(base, id); err == nil {
			var meta proto.SpawnMeta
			if spawnJSON(dir, proto.SpawnMetaFile, &meta) && meta.ID == id {
				entry.meta = meta
				// Only delegations need discovery after the original offline
				// recovery pass. Other spawns join through launch or a live pane.
				if initial || meta.Round > 0 {
					known[id] = meta
				}
			}
			dir.Close()
		}
		if entry.meta.ID == "" {
			c.pending = append(c.pending, id)
		}
	}
}

type spawnSnapshotServer struct {
	pid   int
	start string
}

func (s *serveState) spawnCountServer(ctx context.Context, socket string, parent *proto.TmuxSession) spawnSnapshotServer {
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	sep := proto.NewTmuxSep()
	format := strings.Join([]string{"#{pid}", "#{socket_path}", "#{session_created}", ""}, sep)
	data, err := s.tmux.run(ctx, "display-message", "-p", "-t", parent.ID, format)
	if err != nil {
		return spawnSnapshotServer{}
	}
	pidText, rest, _ := strings.Cut(proto.TmuxPrinted(string(data), sep), sep)
	name, rest, _ := strings.Cut(rest, sep)
	createdText, _, _ := strings.Cut(rest, sep)
	created, timeErr := strconv.ParseInt(createdText, 10, 64)
	pid, err := strconv.Atoi(pidText)
	if err != nil || pid <= 0 || socket != name || timeErr != nil || parent.Created != time.Unix(created, 0).UTC().Format(time.RFC3339) {
		return spawnSnapshotServer{}
	}
	return spawnSnapshotServer{pid, spawnServerStart(s.cli.env, pid)}
}

func (server spawnSnapshotServer) matches(meta proto.SpawnMeta) bool {
	// Legacy or unreadable values follow §6.12's parent matching rules.
	return server.pid != 0 && (meta.ServerPid == 0 || meta.ServerPid == server.pid &&
		(meta.ServerStart == "" || server.start == "" || meta.ServerStart == server.start))
}

func spawnRoundPresent(session *proto.TmuxSession, meta proto.SpawnMeta, socket string) bool {
	return session != nil && session.ID == meta.TmuxID && session.Created == meta.Created && socket == meta.Socket
}

func spawnRoundOpen(session *proto.TmuxSession, meta proto.SpawnMeta, socket string) bool {
	return spawnRoundPresent(session, meta, socket) && session.Spawn != nil && session.Spawn.ID == meta.ID
}

func (c *spawnSnapshotIndex) count(env Env, socket string, server spawnSnapshotServer, sessions map[string]*proto.TmuxSession) {
	if server.pid == 0 || c.overflow || c.unscanned > 0 {
		return
	}
	type key struct{ parent, name string }
	current := make(map[key]*spawnIndexedRound)
	for _, entry := range c.rounds {
		meta := entry.meta
		if meta.Round < 1 || !proto.ValidDelegationName(meta.Name) || meta.ParentSocket != socket ||
			!server.matches(meta) || sessions[meta.Parent] == nil {
			continue
		}
		k := key{meta.Parent, meta.Name}
		if old := current[k]; old == nil || delegationNewer(meta, old.meta) {
			current[k] = entry
		}
	}
	now := env.now()
	for k, entry := range current {
		meta := entry.meta
		if !spawnRoundPresent(sessions[meta.TmuxID], meta, socket) && delegationUnread(env, meta.ID, entry.settledAt, now) {
			sessions[k.parent].Unclaimed++
		}
	}
}

func delegationUnread(env Env, id string, settledAt, now time.Time) bool {
	return delegationUnreadWithLease(env, id, settledAt, now, delegation.LeaseHeld)
}

func delegationUnreadWithLease(env Env, id string, settledAt, now time.Time, leaseHeld func(string) bool) bool {
	if settledAt.IsZero() || now.Sub(settledAt) < time.Minute {
		return false
	}
	dir, err := spawnPath(env, id)
	if err != nil {
		return false
	}
	meta := path.Join(dir, proto.SpawnMetaFile)
	info, err := os.Lstat(meta)
	// The waiter publishes announced before releasing the lease. Read the
	// marker after checking the lease to observe a claim made during the poll.
	return err == nil && info.Mode().IsRegular() && !leaseHeld(meta) && !delegation.Claimed(dir)
}
