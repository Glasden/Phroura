package helper

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	steerRecordName = "steer.json"
	maxSteerRecords = 32
)

type steerRecords struct {
	Codex map[string]string `json:"codex"`
}

func openSteerDir(home string, uid int, create bool) (*os.File, error) {
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return privateDir(int(parent.Fd()), ".phroura", uid, create)
}

func readSteerRecords(base *os.File, uid int) (steerRecords, error) {
	cache := statuslineCache{File: base, uid: uid}
	f, err := cache.open(steerRecordName)
	if err != nil {
		return steerRecords{}, err
	}
	defer f.Close()
	return decodeSteerRecords(f)
}

func decodeSteerRecords(f *os.File) (steerRecords, error) {
	data, err := io.ReadAll(io.LimitReader(f, tmuxSetupLimit+1))
	if err != nil {
		return steerRecords{}, err
	}
	var record steerRecords
	if len(data) > tmuxSetupLimit || json.Unmarshal(data, &record) != nil || record.Codex == nil {
		return steerRecords{}, os.ErrInvalid
	}
	for name, at := range record.Codex {
		stamp, err := time.Parse(time.RFC3339, at)
		if !path.IsAbs(name) || err != nil || stamp.UTC().Format(time.RFC3339) != at {
			return steerRecords{}, os.ErrInvalid
		}
	}
	return record, nil
}

func (c *steerConfigCache) codexSteerTimestamp(home, config string, env Env) time.Time {
	dir := path.Join(home, ".phroura")
	dirInfo, err := os.Lstat(dir)
	if err != nil || dirInfo.Mode() != os.ModeDir|0700 || !processOwnedBy(dirInfo, env) {
		return time.Time{}
	}
	name := path.Join(dir, steerRecordName)
	info, err := os.Lstat(name)
	if err != nil || info.Mode() != 0600 || info.Size() > tmuxSetupLimit || !processOwnedBy(info, env) {
		return time.Time{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.steerRecord.name == name && sameSteerFile(c.steerRecord.info, info) {
		at, _ := time.Parse(time.RFC3339, c.steerRecord.entries[config])
		return at
	}
	uid := env.Getuid()
	base, err := openSteerDir(home, uid, false)
	if err != nil {
		return time.Time{}
	}
	defer base.Close()
	cache := statuslineCache{File: base, uid: uid}
	file, err := cache.open(steerRecordName)
	if err != nil {
		return time.Time{}
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !sameSteerFile(info, opened) {
		return time.Time{}
	}
	record, err := decodeSteerRecords(file)
	if err != nil && !errors.Is(err, os.ErrInvalid) {
		return time.Time{}
	}
	after, err := file.Stat()
	if err != nil || !sameSteerFile(info, after) {
		return time.Time{}
	}
	c.steerRecord.name, c.steerRecord.info, c.steerRecord.entries = name, info, record.Codex
	at, _ := time.Parse(time.RFC3339, record.Codex[config])
	return at
}

func setupKeysRealPath(name string) string {
	if _, err := os.Stat(name); err == nil {
		return setupRealFile(name)
	}
	// There can be a record for a file removed outside setup, including
	// when its configuration directory is reached through an alias.
	parent, err := openDirectory(path.Dir(name))
	if err != nil {
		return name
	}
	defer parent.Close()
	real, err := os.Readlink(fdPath(parent))
	if err != nil {
		return name
	}
	return path.Join(real, path.Base(name))
}

func updateSteerRecord(home, name, at string) {
	uid := os.Getuid()
	base, err := openSteerDir(home, uid, at != "")
	if err != nil {
		return
	}
	defer base.Close()
	for {
		err = syscall.Flock(int(base.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return
	}
	record, err := readSteerRecords(base, uid)
	if err != nil && !os.IsNotExist(err) {
		return
	}
	if record.Codex == nil {
		record.Codex = map[string]string{}
	}
	if record.Codex[name] == at {
		return
	}
	if at == "" {
		delete(record.Codex, name)
	} else {
		// Concurrent setup processes may take timestamps in a different order
		// from acquiring the record lock. Keep the latest write for the path.
		if at < record.Codex[name] {
			return
		}
		record.Codex[name] = at
	}
	if len(record.Codex) > maxSteerRecords {
		names := make([]string, 0, len(record.Codex))
		for name := range record.Codex {
			names = append(names, name)
		}
		slices.SortFunc(names, func(a, b string) int {
			if c := strings.Compare(record.Codex[a], record.Codex[b]); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		})
		for _, old := range names[:len(names)-maxSteerRecords] {
			delete(record.Codex, old)
		}
	}
	data, err := json.Marshal(record)
	if err != nil || len(data)+1 > tmuxSetupLimit {
		return
	}
	file, err := os.CreateTemp(fdPath(base), ".steer-*")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(0o600); err != nil {
		return
	}
	_, writeErr := file.Write(append(data, '\n'))
	if closeErr := file.Close(); writeErr != nil || closeErr != nil {
		return
	}
	cache := statuslineCache{File: base, uid: uid}
	current, err := cache.open(steerRecordName)
	if err == nil {
		current.Close()
	} else if !os.IsNotExist(err) {
		return
	}
	_ = syscall.Renameat(int(base.Fd()), path.Base(file.Name()), int(base.Fd()), steerRecordName)
}
