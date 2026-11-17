package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Reuse statusline's descriptor-relative, no-follow owner/mode checks. Readers
// never create directories, and an unknown uid cannot establish ownership.
func openHookStateCache(env Env, create bool) (*statuslineCache, error) {
	if env.Getuid == nil {
		return nil, os.ErrPermission
	}
	home, err := env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	uid := env.Getuid()
	for _, name := range []string{".phroura", "run", "hookstate"} {
		child, err := privateDir(int(parent.Fd()), name, uid, create)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = child
	}
	return &statuslineCache{File: parent, uid: uid}, nil
}

func readHookState(cache *statuslineCache, name string) (hookStateRecord, os.FileInfo, error) {
	var record hookStateRecord
	f, err := cache.open(name)
	if err != nil {
		return record, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return record, nil, err
	}
	if info.Size() > maxHookStateBytes {
		return record, info, os.ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(f, maxHookStateBytes+1))
	if err != nil {
		return record, info, err
	}
	if len(b) > maxHookStateBytes || !utf8.Valid(b) {
		return record, info, os.ErrInvalid
	}
	err = json.Unmarshal(b, &record)
	return record, info, err
}

// flockHookStates takes the directory's exclusive lock if it is free. Hook
// writers hold it from reading a record to replacing it, and serve holds it to
// remove one, so that neither undoes the other's newer work (§7.5). A
// filesystem that cannot lock directories goes unlocked, as before the lock:
// busy is false and unlock does nothing.
func flockHookStates(cache *statuslineCache) (unlock func(), busy bool) {
	fd := int(cache.Fd())
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return func() { _ = syscall.Flock(fd, syscall.LOCK_UN) }, false
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return nil, true
		default:
			return func() {}, false
		}
	}
}

// lockHookStates waits for the lock until ctx ends.
func lockHookStates(ctx context.Context, cache *statuslineCache) (func(), error) {
	for {
		if unlock, busy := flockHookStates(cache); !busy {
			return unlock, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// Do not delete an atomic replacement made since this record was read. The
// caller holds the lock: a hook could otherwise replace it between the check
// and the unlink.
func removeHookState(cache *statuslineCache, name string, info os.FileInfo) error {
	current, err := os.Lstat(path.Join(fdPath(cache.File), name))
	if err != nil {
		return err
	}
	if info == nil || !os.SameFile(info, current) {
		return nil
	}
	return syscall.Unlinkat(int(cache.Fd()), name)
}

func (c *cli) writeHookState(ctx context.Context, source hookSource, input []byte, p *proto.SessionStatusParams) error {
	if c.env.ProcRoot == "" {
		return nil
	}
	agent, shared := findAgent(c.env.ProcRoot, c.env.getppid())
	if agent == nil || shared || agent.Kind != p.Agent.Kind {
		return nil
	}
	start := claudeProcessStart(c.env, path.Join(c.env.ProcRoot, strconv.Itoa(agent.PID)), agent.PID)
	if start == "" || ctx.Err() != nil {
		return ctx.Err()
	}
	cache, err := openHookStateCache(c.env, p.State != proto.StateEnded)
	if err != nil {
		if p.State == proto.StateEnded && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer cache.Close()
	unlock, err := lockHookStates(ctx, cache)
	if err != nil {
		return err
	}
	defer unlock()
	name := strconv.Itoa(agent.PID) + ".json"
	old, info, readErr := readHookState(cache, name)
	// Malformed JSON can be replaced; an unsafe or oversized file cannot.
	if readErr != nil && !os.IsNotExist(readErr) {
		var syntax *json.SyntaxError
		var fieldType *json.UnmarshalTypeError
		if !errors.As(readErr, &syntax) && !errors.As(readErr, &fieldType) {
			return readErr
		}
	}
	matched := readErr == nil && old.PID == agent.PID && old.ProcStart == start && old.Kind == agent.Kind
	if p.State == proto.StateEnded {
		if matched && ctx.Err() == nil {
			return removeHookState(cache, name, info)
		}
		return ctx.Err()
	}
	r := hookStateRecord{
		Kind: agent.Kind, PID: agent.PID, ProcStart: start, State: p.State,
		SessionID: p.Agent.SessionID, TranscriptPath: p.Agent.TranscriptPath,
		Waiting: hookStateWaiting(agent.Kind, source, input), At: c.env.now().UTC().Format(time.RFC3339),
	}
	if !r.normalize() {
		return os.ErrInvalid
	}
	if r.TranscriptPath == "" && matched {
		if r.SessionID != "" && r.SessionID != old.SessionID {
			return nil
		}
		// A status-only event cannot change the conversation's identity.
		r.SessionID, r.TranscriptPath = old.SessionID, old.TranscriptPath
		r.normalize()
	}
	b, err := json.Marshal(r)
	if err != nil || len(b)+1 > maxHookStateBytes {
		return os.ErrInvalid
	}
	f, err := os.CreateTemp(fdPath(cache.File), ".hookstate-*")
	if err != nil {
		return err
	}
	temp := path.Base(f.Name())
	defer syscall.Unlinkat(int(cache.Fd()), temp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	_, err = f.Write(append(b, '\n'))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Recheck the destination just as statusline does; never replace a link.
	if existing, err := cache.open(name); err == nil {
		existing.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	// The check may have stalled past the budget, and the caller gone on.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return syscall.Renameat(int(cache.Fd()), temp, int(cache.Fd()), name)
}

// One bounded directory listing serves every pane and doubles as maintenance.
// Unreadable procfs is not proof of exit: only ENOENT or a known different
// starttime permits deletion. Removals wait for a free lock: serve does not
// wait for hooks, a busy round leaves them to the next.
func readHookStates(ctx context.Context, env Env) []hookStateRecord {
	if env.ProcRoot == "" || ctx.Err() != nil {
		return nil
	}
	cache, err := openHookStateCache(env, false)
	if err != nil {
		return nil
	}
	defer cache.Close()
	entries, err := cache.ReadDir(maxHookStates)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	var records []hookStateRecord
	type staleState struct {
		name string
		info os.FileInfo
	}
	var stale []staleState
	defer func() {
		if len(stale) == 0 {
			return
		}
		unlock, busy := flockHookStates(cache)
		if busy {
			return
		}
		defer unlock()
		for _, s := range stale {
			removeHookState(cache, s.name, s.info)
		}
	}()
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".json")
		pid, err := strconv.Atoi(id)
		if !ok || err != nil || pid <= 1 || strconv.Itoa(pid) != id {
			continue
		}
		r, info, err := readHookState(cache, name)
		if err != nil || r.PID != pid || r.ProcStart == "" {
			continue
		}
		stat := path.Join(env.ProcRoot, id, "stat")
		data := readSelfStateFile(env, stat, maxStatSize)
		start := parseClaudeProcessStart(data, pid)
		if start == "" {
			if _, err := os.Lstat(stat); os.IsNotExist(err) {
				stale = append(stale, staleState{name, info})
			}
			continue
		}
		if start != r.ProcStart {
			stale = append(stale, staleState{name, info})
			continue
		}
		if r.normalize() {
			r.ancestors = hookStateAncestors(env, pid)
			records = append(records, r)
		}
	}
	return records
}
