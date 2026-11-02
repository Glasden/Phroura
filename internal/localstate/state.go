// Package localstate stores recently connected hosts separately from settings.json:
// connection history is runtime state, not a user preference. Methods are safe
// for concurrent use. Memory changes never wait for disk I/O; one writer saves
// the latest pending snapshot and Close drains it before stopping.
package localstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Host is a host the terminal connected to. Targets that differ only in
// case are one host, as ssh_config's Host patterns match: the list keeps
// the spelling last connected to.
type Host struct {
	Target string    `json:"target"` // SSH alias or address, as typed.
	Used   time.Time `json:"used"`   // Last successful connection, UTC.
}

// SetupMemory remembers only user acknowledgements, never remote completion.
type SetupMemory struct {
	TmuxAck   bool `json:"tmuxAck"`
	Dismissed bool `json:"dismissed"`
}

// MaxRecent bounds the list.
const MaxRecent = 20

// State owns connection history and its background writer. Use Open to create it.
type State struct {
	mu           sync.Mutex
	recent       []Host
	pending      []Host // Immutable snapshots keep changes after Close off disk.
	setup        map[string]json.RawMessage
	pendingSetup map[string]json.RawMessage
	dirty        bool
	closing      bool
	saveErr      error
	wake         chan struct{}
	done         chan struct{}

	path     string
	extra    map[string]json.RawMessage
	writable bool
	corrupt  bool // Owned by the writer after Open returns.
}

// Open reads path. Missing files are empty. Other read or decode failures return
// an empty, usable State and an error. Read failures disable writes; malformed
// files are backed up to path + ".corrupt" before the first save.
// Future versions can be read but are never overwritten. Call Close when done.
func Open(path string) (*State, error) {
	return open(path, atomicWrite)
}

// The write function lets tests pause disk I/O without timing assumptions.
func open(path string, write func(string, []byte) error) (*State, error) {
	s := &State{
		path: path, writable: true,
		wake: make(chan struct{}, 1), done: make(chan struct{}),
	}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = nil
	case err != nil:
		s.writable = false
	default:
		err = s.decode(data)
		if err != nil {
			s.recent, s.extra, s.setup = nil, nil, nil
			s.corrupt = true
			err = fmt.Errorf("decode local state: %w", err)
		}
	}
	go s.run(write)
	return s, err
}

func (s *State) decode(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("expected an object")
	}
	version := 1
	if raw, ok := fields["version"]; ok {
		if err := json.Unmarshal(raw, &version); err != nil {
			return err
		}
	}
	s.writable = version <= 1
	var entries []json.RawMessage
	if raw, ok := fields["recentHosts"]; ok {
		if err := json.Unmarshal(raw, &entries); err != nil {
			if s.writable {
				return err
			}
			// A future version may also change fields we used to understand.
			entries = nil
		}
	}
	hosts := make([]Host, 0, len(entries))
	for _, raw := range entries {
		var h Host
		if json.Unmarshal(raw, &h) == nil && validTarget(h.Target) {
			h.Used = h.Used.UTC()
			hosts = append(hosts, h)
		}
	}
	slices.SortStableFunc(hosts, func(a, b Host) int { return b.Used.Compare(a.Used) })
	seen := make(map[string]bool)
	for _, h := range hosts {
		if key := strings.ToLower(h.Target); !seen[key] {
			s.recent = append(s.recent, h)
			seen[key] = true
			if len(s.recent) == MaxRecent {
				break
			}
		}
	}
	if raw, ok := fields["hostSetup"]; ok {
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil {
			if s.writable {
				return err
			}
		}
		s.setup = map[string]json.RawMessage{}
		keys := slices.Sorted(maps.Keys(entries))
		for _, key := range keys {
			var value map[string]json.RawMessage
			if validTarget(key) && json.Unmarshal(entries[key], &value) == nil && value != nil {
				canonical := setupKey(key)
				if _, exists := s.setup[canonical]; !exists {
					s.setup[canonical] = entries[key]
				}
			}
		}
	}
	delete(fields, "hostSetup")
	delete(fields, "version")
	delete(fields, "recentHosts")
	s.extra = fields
	return nil
}

func validTarget(target string) bool {
	return strings.TrimSpace(target) != "" && len(target) <= 255 &&
		!strings.ContainsFunc(target, unicode.IsControl)
}

// Recent returns a copy of the hosts, most recently used first.
func (s *State) Recent() []Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.recent)
}

// Touch moves target to the front with Used = now in UTC, in this spelling,
// trims to MaxRecent, and schedules a save without waiting for I/O. Invalid
// targets are ignored.
func (s *State) Touch(target string, now time.Time) {
	if !validTarget(target) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts := make([]Host, 1, MaxRecent)
	hosts[0] = Host{Target: target, Used: now.UTC()}
	for _, h := range s.recent {
		if !strings.EqualFold(h.Target, target) && len(hosts) < MaxRecent {
			hosts = append(hosts, h)
		}
	}
	s.recent = hosts
	s.schedule()
}

// Forget removes target, in any case, and schedules a save without waiting
// for I/O.
func (s *State) Forget(target string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.recent, func(h Host) bool { return strings.EqualFold(h.Target, target) }) {
		return
	}
	// A new slice: the writer may hold the old one as its snapshot.
	s.recent = slices.DeleteFunc(slices.Clone(s.recent), func(h Host) bool { return strings.EqualFold(h.Target, target) })
	s.schedule()
}

// setupKey is the key of a target's setup memory: the host and port
// without case, as the recent hosts match, but the user as typed. Two
// users differing in case are two accounts, with homes of their own.
func setupKey(target string) string {
	if i := strings.LastIndex(target, "@"); i >= 0 {
		return target[:i+1] + strings.ToLower(target[i+1:])
	}
	return strings.ToLower(target)
}

// Setup returns the remembered choices for target (setupKey).
func (s *State) Setup(target string) (m SetupMemory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = json.Unmarshal(s.setup[setupKey(target)], &m)
	return m
}

// SetSetup updates only known fields, retaining future per-host fields.
func (s *State) SetSetup(target string, m SetupMemory) {
	if !validTarget(target) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := setupKey(target)
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(s.setup[key], &fields)
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields["tmuxAck"], _ = json.Marshal(m.TmuxAck)
	fields["dismissed"], _ = json.Marshal(m.Dismissed)
	raw, _ := json.Marshal(fields)
	s.setup = maps.Clone(s.setup)
	if s.setup == nil {
		s.setup = map[string]json.RawMessage{}
	}
	s.setup[key] = raw
	s.schedule()
}

// schedule requires mu. Snapshots are never mutated after publication.
func (s *State) schedule() {
	if s.closing || !s.writable {
		return
	}
	s.pending, s.pendingSetup, s.dirty = s.recent, s.setup, true
	s.notify()
}

func (s *State) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Close stops accepting saves and waits for the pending save, bounded by ctx.
// Later changes affect memory only. A canceled wait does not interrupt disk I/O;
// the writer drains and stops in the background. Repeated calls are safe.
// Close returns the last save error, or ctx.Err() if the wait is canceled.
func (s *State) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	s.notify()
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.saveErr
	}
}

func (s *State) run(write func(string, []byte) error) {
	defer close(s.done)
	for range s.wake {
		for {
			s.mu.Lock()
			if !s.dirty {
				closing := s.closing
				s.mu.Unlock()
				if closing {
					return
				}
				break
			}
			hosts, setup := s.pending, s.pendingSetup
			s.pending, s.pendingSetup, s.dirty = nil, nil, false
			s.mu.Unlock()

			err := s.save(hosts, setup, write)
			s.mu.Lock()
			s.saveErr = err
			s.mu.Unlock()
		}
	}
}

func (s *State) save(hosts []Host, setup map[string]json.RawMessage, write func(string, []byte) error) error {
	fields := make(map[string]json.RawMessage, len(s.extra)+2)
	for key, raw := range s.extra {
		fields[key] = raw
	}
	fields["version"] = json.RawMessage("1")
	raw, err := json.Marshal(hosts)
	if err != nil {
		return err
	}
	fields["recentHosts"] = raw
	if len(setup) > 0 {
		raw, err = json.Marshal(setup)
		if err != nil {
			return err
		}
		fields["hostSetup"] = raw
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if s.corrupt {
		if err := os.Rename(s.path, s.path+".corrupt"); err != nil {
			return err
		}
		s.corrupt = false
	}
	return write(s.path, data)
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
