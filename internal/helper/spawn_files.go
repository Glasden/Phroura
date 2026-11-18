package helper

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"

	"phroura/internal/proto"
)

func spawnEventID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// Pin every directory and reject symlinks at each private path component.
func spawnBase(e Env, create bool) (*os.Root, error) {
	home, err := e.homeDir()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{".phroura", "spawn"} {
		if create {
			if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				root.Close()
				return nil, err
			}
		}
		child, err := openCleanupRoot(root, name)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}
func spawnDirectory(e Env, id string) (*os.Root, error) {
	if !proto.ValidSpawnID(id) {
		return nil, os.ErrInvalid
	}
	base, err := spawnBase(e, false)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return openCleanupRoot(base, id)
}
func spawnRead(root *os.Root, name string, limit int64) ([]byte, error) {
	// Root.OpenFile may resolve in-root symlinks even with O_NOFOLLOW. Pin the
	// regular file's identity before opening and verify it before reading.
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	f, err := root.OpenFile(name, os.O_RDONLY|spawnNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, os.ErrInvalid
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// maxSpawnJSON bounds a round file read whole. meta.json holds a delegation's
// writes and checks, which JSON escaping can make several times their 24 KiB.
const maxSpawnJSON = 256 << 10

func spawnJSON(root *os.Root, name string, value any) bool {
	b, err := spawnRead(root, name, maxSpawnJSON)
	return err == nil && json.Unmarshal(b, value) == nil
}
func spawnAtomic(root *os.Root, name string, data []byte) error {
	tmp := ".tmp-" + spawnEventID()
	if tmp == ".tmp-" {
		return os.ErrInvalid
	}
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|spawnNoFollow, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return root.Rename(tmp, name)
}
func spawnWriteJSON(root *os.Root, name string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return spawnAtomic(root, name, append(b, '\n'))
}
func spawnAppend(root *os.Root, event proto.SpawnEvent) error {
	if event.E == "" {
		event.E = spawnEventID()
	}
	if event.E == "" {
		return os.ErrInvalid
	}
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if len(b) >= proto.MaxSpawnEventBytes {
		return os.ErrInvalid
	}
	f, err := root.OpenFile(proto.SpawnEventsFile, os.O_WRONLY|os.O_CREATE|os.O_APPEND|spawnNoFollow, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return os.ErrInvalid
	}
	_, err = f.Write(b)
	return err // one O_APPEND write, including the newline
}

// Read a bounded head and tail. Exec writes started at the head, SessionStart
// next, and exited/serve state at the tail; old tool chatter cannot slow polls.
func spawnEvents(root *os.Root) []proto.SpawnEvent {
	const window = 64 << 10
	f, err := root.OpenFile(proto.SpawnEventsFile, os.O_RDONLY|spawnNoFollow, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, 2*window))
	if info.Size() > 2*window {
		if len(b) > window {
			b = b[:window]
		}
		if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
			b = b[:i+1]
		} else {
			b = nil
		}
		tail := make([]byte, window)
		n, _ := f.ReadAt(tail, info.Size()-window)
		tail = tail[:n]
		if i := bytes.IndexByte(tail, '\n'); i >= 0 {
			b = append(b, tail[i+1:]...)
		}
	}
	var events []proto.SpawnEvent
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if len(line) == 0 || len(line) >= proto.MaxSpawnEventBytes {
			continue
		}
		var event proto.SpawnEvent
		if json.Unmarshal(line, &event) == nil {
			events = append(events, event)
		}
	}
	return events
}
func spawnMetas(e Env) []proto.SpawnMeta {
	base, err := spawnBase(e, false)
	if err != nil {
		return nil
	}
	defer base.Close()
	f, err := base.Open(".")
	if err != nil {
		return nil
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return nil
	}
	var metas []proto.SpawnMeta
	for _, entry := range entries {
		id := entry.Name()
		if !proto.ValidSpawnID(id) {
			continue
		}
		dir, err := openCleanupRoot(base, id)
		if err != nil {
			continue
		}
		var meta proto.SpawnMeta
		ok := spawnJSON(dir, proto.SpawnMetaFile, &meta)
		dir.Close()
		if ok && meta.ID == id {
			metas = append(metas, meta)
		}
	}
	return metas
}
func spawnPath(e Env, id string) (string, error) {
	if !proto.ValidSpawnID(id) {
		return "", os.ErrInvalid
	}
	home, err := e.homeDir()
	if err != nil {
		return "", err
	}
	return path.Join(home, proto.SpawnDir, id), nil
}

const (
	maxSpawnHookSoftBytes   = 1 << 20
	maxSpawnHookHardBytes   = 8 << 20
	maxSpawnEventsReadBytes = 9 << 20
)

// TUI turn numbers require history from the beginning. A partial final write
// is invisible until its newline arrives.
func spawnAllEvents(root *os.Root) []proto.SpawnEvent {
	b, err := spawnRead(root, proto.SpawnEventsFile, maxSpawnEventsReadBytes)
	if err != nil {
		return nil
	}
	var events []proto.SpawnEvent
	lines := bytes.Split(b, []byte{'\n'})
	for _, line := range lines[:len(lines)-1] {
		if len(line) == 0 || len(line) >= proto.MaxSpawnEventBytes {
			continue
		}
		var e proto.SpawnEvent
		if json.Unmarshal(line, &e) == nil {
			events = append(events, e)
		}
	}
	return events
}
