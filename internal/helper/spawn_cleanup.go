package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

type spawnCleanupIdentity struct{ ID, Created, Socket string }

// Do not use noTmuxServer: permission failures must never authorize deletion.
func (s *serveState) spawnCleanupSessions(ctx context.Context) ([]spawnCleanupIdentity, bool) {
	sep := proto.NewTmuxSep()
	out, err := s.tmux.query(ctx, "list-sessions", "-F", "#{session_id}"+sep+"#{session_created}"+sep+"#{socket_path}"+sep)
	if err != nil {
		text := string(out)
		gone := strings.Contains(text, "no server running") || strings.Contains(text, "error connecting to") && (strings.Contains(text, "(No such file or directory)") || strings.Contains(text, "(Connection refused)"))
		return nil, ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) && gone
	}
	printed := strings.TrimSuffix(proto.TmuxPrinted(string(out), sep), "\n")
	// A server with no sessions answers with nothing: one on its way out, or one
	// told to stay (exit-empty off).
	if printed == "" {
		return nil, true
	}
	var result []spawnCleanupIdentity
	for _, line := range strings.Split(printed, "\n") {
		f := strings.Split(line, sep)
		if len(f) != 4 || !proto.ValidTmuxSessionID(f[0]) {
			return nil, false
		}
		n, e := strconv.ParseInt(f[1], 10, 64)
		if e != nil {
			return nil, false
		}
		result = append(result, spawnCleanupIdentity{f[0], time.Unix(n, 0).UTC().Format(time.RFC3339), f[2]})
	}
	return result, true
}

// killSessionIdentity closes the session with this ID and creation time, or
// says it is not there. A session ID is unique while tmux's server runs, and the
// time tells a server that started again from the one the caller saw.
func (s *serveState) killSessionIdentity(ctx context.Context, id, created string) error {
	sessions, known := s.spawnCleanupSessions(ctx)
	if !known {
		return proto.Errorf(proto.CodeInternalError, "tmux session lookup failed")
	}
	for _, session := range sessions {
		if session.ID == id && session.Created == created {
			at, err := time.Parse(time.RFC3339, created)
			if err != nil {
				return proto.Errorf(proto.CodeInternalError, "tmux session lookup failed")
			}
			return s.killIfCreated(ctx, id, at)
		}
	}
	return proto.Errorf(proto.CodeNotFound, "session does not exist")
}

// killIfCreated compares and closes in one step inside tmux, so that a server
// started since the list above does not lose a session that has the same ID. Its
// target must be valid; another time, or no such session, does nothing and is no
// error: the next snapshot tells what is there.
func (s *serveState) killIfCreated(ctx context.Context, id string, at time.Time) error {
	created := "#{==:#{session_created}," + strconv.FormatInt(at.Unix(), 10) + "}"
	if _, err := s.tmux.run(ctx, "if-shell", "-F", "-t", id, created, "kill-session -t '"+id+"'"); err != nil {
		return proto.Errorf(proto.CodeInternalError, "tmux session termination failed")
	}
	return nil
}

// Walk pinned roots only. Symlinks and special files are neither opened nor
// followed. File mtimes, rather than the directory mtime, cover append writers.
func spawnUsage(ctx context.Context, root *os.Root, depth int) (bytes int64, latest time.Time, ok bool) {
	if depth > 32 || ctx.Err() != nil {
		return 0, time.Time{}, false
	}
	f, err := root.Open(".")
	if err != nil {
		return 0, latest, false
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return 0, latest, false
	}
	for _, entry := range entries {
		info, err := root.Lstat(entry.Name())
		if err != nil {
			return 0, latest, false
		}
		if info.Mode().IsRegular() {
			bytes += info.Size()
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		} else if info.IsDir() {
			child, err := openCleanupRoot(root, entry.Name())
			if err != nil {
				return 0, latest, false
			}
			n, t, valid := spawnUsage(ctx, child, depth+1)
			child.Close()
			if !valid {
				return 0, latest, false
			}
			bytes += n
			if t.After(latest) {
				latest = t
			}
		}
	}
	return bytes, latest, true
}
func (s *serveState) cleanupSpawn(ctx context.Context, base *os.Root) {
	root, err := openCleanupRoot(base, "spawn")
	if err != nil {
		return
	}
	defer root.Close()
	before := s.cli.env.now().Add(-delegateHandoffMaxAge)
	if handoffs, err := openCleanupRoot(root, delegateHandoffDir); err == nil {
		cleanupOldRoot(ctx, handoffs, before)
		handoffs.Close()
	}
	cleanupReviewRegistrations(ctx, root, before)
	identities, known := s.spawnCleanupSessions(ctx)
	socket := s.tmux.socket
	if socket == "" {
		socket = spawnCaller(s.cli.env).socket
	}
	if len(identities) > 0 {
		socket = identities[0].Socket
	}
	f, err := root.Open(".")
	if err != nil {
		return
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return
	}
	type candidate struct {
		id     string
		size   int64
		end    time.Time
		absent bool
		info   os.FileInfo
		old    bool
	}
	var candidates []candidate
	var total int64
	now := s.cli.env.now()
	for _, entry := range entries {
		id := entry.Name()
		if !proto.ValidSpawnID(id) || ctx.Err() != nil {
			continue
		}
		info, err := root.Lstat(id)
		if err != nil {
			continue
		}
		dir, err := openCleanupRoot(root, id)
		if err != nil {
			continue
		}
		size, latest, valid := spawnUsage(ctx, dir, 0)
		if !valid {
			dir.Close()
			continue
		}
		total += size
		// Empty unfinished directories have no file timestamp to consult.
		if latest.IsZero() {
			latest = info.ModTime()
		}
		var meta proto.SpawnMeta
		hasMeta := spawnJSON(dir, proto.SpawnMetaFile, &meta) && meta.ID == id
		if !hasMeta {
			_, metaErr := dir.Lstat(proto.SpawnMetaFile)
			dir.Close()
			if os.IsNotExist(metaErr) && now.Sub(latest) > time.Hour {
				candidates = append(candidates, candidate{id, size, latest, true, info, true})
			}
			continue
		}
		var exit proto.SpawnExit
		hasExit := spawnJSON(dir, proto.SpawnExitFile, &exit)
		end := latest
		if hasExit {
			if t, e := time.Parse(time.RFC3339Nano, exit.At); e == nil {
				end = t
			} else {
				hasExit = false
			}
		}
		absent := known && socket != "" && meta.Socket == socket
		for _, current := range identities {
			if current.Socket == meta.Socket && current.ID == meta.TmuxID && current.Created == meta.Created {
				absent = false
				break
			}
		}
		// A positively matched open session is never removed, including under
		// storage pressure: its join and close must remain usable.
		matched := false
		for _, current := range identities {
			if current.Socket == meta.Socket && current.ID == meta.TmuxID && current.Created == meta.Created {
				matched = true
			}
		}
		ended := hasExit
		if !ended && absent {
			out := spawnEvaluate(s.cli.env, dir, meta, spawnProbe{})
			ended = out.State == proto.SpawnStateClosed || out.State == proto.SpawnStateInterrupted || out.State == proto.SpawnStateFailed || out.State == proto.SpawnStateExited
		}
		dir.Close()
		if matched || !ended {
			continue
		}
		if absent {
			candidates = append(candidates, candidate{id, size, end, true, info, now.Sub(end) > 24*time.Hour})
		} else if hasExit && now.Sub(end) > 7*24*time.Hour {
			candidates = append(candidates, candidate{id, size, end, false, info, true})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].absent != candidates[j].absent {
			return candidates[i].absent
		}
		return candidates[i].end.Before(candidates[j].end)
	})
	for _, c := range candidates {
		if ctx.Err() != nil {
			return
		}
		if !c.old && total <= 64<<20 {
			continue
		}
		current, err := root.Lstat(c.id)
		if err != nil || !os.SameFile(c.info, current) {
			continue
		}
		if root.RemoveAll(c.id) == nil {
			total -= c.size
		}
	}
}

func cleanupReviewRegistrations(ctx context.Context, spawn *os.Root, before time.Time) {
	root, err := openCleanupRoot(spawn, delegation.ReviewRegistrationsDir)
	if err != nil {
		return
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		id := entry.Name()
		if !entry.IsDir() || !delegation.ValidReviewID(id) {
			continue
		}
		info, err := root.Lstat(id)
		if err != nil || !info.IsDir() || !info.ModTime().Before(before) {
			continue
		}
		// Review files are published atomically. The directory mtime tracks
		// the last publication, and the launch lock protects that transition.
		record := reviewRecord{dir: path.Join(root.Name(), id)}
		unlock, err := record.tryLaunchLock()
		if err != nil {
			continue
		}
		if current, err := root.Lstat(id); err == nil && os.SameFile(info, current) && current.ModTime().Before(before) {
			_ = root.RemoveAll(id)
		}
		unlock()
	}
}
