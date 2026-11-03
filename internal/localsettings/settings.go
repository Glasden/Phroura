// Package localsettings stores local preferences without knowing UI defaults.
// Memory changes never wait for disk I/O. One writer debounces immutable snapshots.
package localsettings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

// Value distinguishes an override from an absent preference. Its zero value is absent.
type Value[T comparable] struct {
	V       T
	Present bool
}

func Of[T comparable](v T) Value[T] { return Value[T]{v, true} }

// Appearance contains overrides only; defaults belong to the caller.
type Appearance struct {
	ColorMode, Motion, Language, UIFont, MonoFont Value[string]
	SystemAccent, Ligatures, AllMonoFonts         Value[bool]
	UIFontSize, MonoFontSize                      Value[int]
	LineHeight                                    Value[float64]
}
type Terminal struct {
	Cursor     Value[string]
	HoverHints Value[bool]
}

type Agent struct {
	Command, Resume Value[string]
	Roots           []string // nil is absent; an empty non-nil slice is an explicit override.
}

// Snapshot owns its slices and maps. Store methods copy them at the boundary.
type Snapshot struct {
	Appearance Appearance
	Terminal   Terminal
	Agents     map[string]Agent
	Quick      []string // nil is the default quick area; [] explicitly clears it.
}

func (v Snapshot) clone() Snapshot {
	v.Quick = slices.Clone(v.Quick)
	v.Agents = maps.Clone(v.Agents)
	for k, a := range v.Agents {
		a.Roots = slices.Clone(a.Roots)
		v.Agents[k] = a
	}
	return v
}

// Equal compares persistent values, including absent versus empty arrays.
func (v Snapshot) Equal(b Snapshot) bool {
	if v.Appearance != b.Appearance || v.Terminal != b.Terminal || (v.Quick == nil) != (b.Quick == nil) || !slices.Equal(v.Quick, b.Quick) || len(v.Agents) != len(b.Agents) {
		return false
	}
	for k, a := range v.Agents {
		z, ok := b.Agents[k]
		if !ok || a.Command != z.Command || a.Resume != z.Resume || (a.Roots == nil) != (z.Roots == nil) || !slices.Equal(a.Roots, z.Roots) {
			return false
		}
	}
	return true
}

type object = map[string]json.RawMessage

// Store retains unknown fields independently of the caller's known overrides.
// Use Open and close it when the window exits. Methods are safe for concurrent use.
type Store struct {
	mu                sync.Mutex
	current, pending  Snapshot
	dirty, closing    bool
	changed           time.Time
	saveErr           error
	wake, done        chan struct{}
	path              string
	original          object // immutable after Open
	writable, corrupt bool
}

// Open synchronously reads a small JSON file. Missing files are empty. Read
// failures disable saves; malformed JSON is backed up as .corrupt before saving.
// Future versions are readable but never overwritten. Errors contain no values.
func Open(path string) (*Store, error) { return open(path, atomicWrite, 250*time.Millisecond) }

func open(path string, write func(string, []byte) error, debounce time.Duration) (*Store, error) {
	s := &Store{path: path, writable: true, wake: make(chan struct{}, 1), done: make(chan struct{})}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		err = nil
	case err != nil:
		s.writable = false
		err = fmt.Errorf("read settings failed (%T)", err)
	default:
		if !json.Valid(data) || json.Unmarshal(data, &s.original) != nil || s.original == nil {
			s.original = nil
			s.corrupt = true
			err = errors.New("decode settings: expected a JSON object")
		} else {
			s.decode()
		}
	}
	go s.run(write, debounce)
	return s, err
}

func obj(raw json.RawMessage) object {
	var v object
	_ = json.Unmarshal(raw, &v)
	if v == nil {
		v = object{}
	}
	return v
}
func read[T comparable](m object, k string, valid func(T) bool) Value[T] {
	var v T
	raw := m[k]
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &v) != nil || (valid != nil && !valid(v)) {
		return Value[T]{}
	}
	return Of(v)
}
func oneOf(options ...string) func(string) bool {
	return func(v string) bool { return slices.Contains(options, v) }
}
func array(m object, key string) []string {
	var entries []json.RawMessage
	if json.Unmarshal(m[key], &entries) != nil || entries == nil {
		return nil
	}
	values := make([]string, 0, len(entries))
	for _, raw := range entries {
		v := read[string](object{"v": raw}, "v", nil)
		if !v.Present {
			return nil
		}
		values = append(values, v.V)
	}
	return values
}
func (s *Store) decode() {
	// ParseFloat also identifies future versions too large for float64 (+Inf).
	version, _ := strconv.ParseFloat(string(s.original["version"]), 64)
	s.writable = version <= 1
	a := obj(s.original["appearance"])
	s.current.Appearance = Appearance{
		ColorMode: read(a, "colorMode", oneOf("light", "dark")), Motion: read(a, "motion", oneOf("full", "reduced")), Language: read(a, "language", oneOf("zh-Hans", "en")),
		UIFont: read[string](a, "uiFont", nil), MonoFont: read[string](a, "monoFont", nil),
		SystemAccent: read[bool](a, "systemAccent", nil), Ligatures: read[bool](a, "ligatures", nil), AllMonoFonts: read[bool](a, "allMonoFonts", nil),
		UIFontSize: read(a, "uiFontSize", func(v int) bool { return v >= 12 && v <= 18 }), MonoFontSize: read(a, "monoFontSize", func(v int) bool { return v >= 10 && v <= 20 }),
		LineHeight: read(a, "lineHeight", func(v float64) bool { return v == 1 || v == 1.2 || v == 1.4 }),
	}
	terminal := obj(s.original["terminal"])
	s.current.Terminal = Terminal{Cursor: read(terminal, "cursor", oneOf("block", "bar", "underline")), HoverHints: read[bool](terminal, "hoverHints", nil)}
	s.current.Agents = map[string]Agent{}
	for k, raw := range obj(s.original["agents"]) {
		a := obj(raw)
		s.current.Agents[k] = Agent{read[string](a, "command", nil), read[string](a, "resume", nil), array(a, "roots")}
	}
	s.current.Quick = array(s.original, "quick")
}

// Writable reports whether this file can be saved, as determined by Open.
func (s *Store) Writable() bool { return s.writable }

func (s *Store) Snapshot() Snapshot { s.mu.Lock(); defer s.mu.Unlock(); return s.current.clone() }

// Set replaces known preferences. Agent kinds supplied here replace only their
// command/resume/roots; omitted kinds and all unknown fields survive unchanged.
func (s *Store) Set(v Snapshot) {
	v = v.clone()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = v
	if s.closing || !s.writable {
		return
	}
	s.pending, s.dirty, s.changed = v, true, time.Now()
	s.notify()
}
func (s *Store) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Close flushes without debounce and stops accepting disk changes. A canceled
// wait does not interrupt I/O. Later Set calls change memory only. Repeatable.
func (s *Store) Close(ctx context.Context) error {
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
func (s *Store) run(write func(string, []byte) error, debounce time.Duration) {
	defer close(s.done)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		s.mu.Lock()
		if !s.dirty {
			closing := s.closing
			s.mu.Unlock()
			if closing {
				return
			}
			<-s.wake
			continue
		}
		remaining := debounce - time.Since(s.changed)
		if !s.closing && remaining > 0 {
			s.mu.Unlock()
			timer.Reset(remaining)
			select {
			case <-s.wake:
				timer.Stop()
			case <-timer.C:
			}
			continue
		}
		v := s.pending
		s.dirty = false
		s.mu.Unlock()
		err := s.save(v, write)
		s.mu.Lock()
		s.saveErr = err
		s.mu.Unlock()
	}
}

// encode writes JSON without HTML escaping: the file is for people to read,
// and commands like `claude 2>&1` should stay as typed.
func encode(v any, indent bool) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func raw(v any) json.RawMessage {
	data, _ := encode(v, false)
	return bytes.TrimSuffix(data, []byte("\n"))
}

func put[T comparable](m object, k string, v Value[T]) {
	delete(m, k)
	if v.Present {
		m[k] = raw(v.V)
	}
}
func putArray(m object, k string, v []string) {
	delete(m, k)
	if v != nil {
		m[k] = raw(v)
	}
}
func putObject(m object, k string, v object) {
	delete(m, k)
	if len(v) > 0 {
		m[k] = raw(v)
	}
}
func (s *Store) save(v Snapshot, write func(string, []byte) error) error {
	fields := maps.Clone(s.original)
	if fields == nil {
		fields = object{}
	}
	fields["version"] = json.RawMessage("1")
	a := obj(fields["appearance"])
	p := v.Appearance
	put(a, "colorMode", p.ColorMode)
	put(a, "motion", p.Motion)
	put(a, "language", p.Language)
	put(a, "uiFont", p.UIFont)
	put(a, "monoFont", p.MonoFont)
	put(a, "uiFontSize", p.UIFontSize)
	put(a, "monoFontSize", p.MonoFontSize)
	put(a, "lineHeight", p.LineHeight)
	put(a, "systemAccent", p.SystemAccent)
	put(a, "ligatures", p.Ligatures)
	put(a, "allMonoFonts", p.AllMonoFonts)
	putObject(fields, "appearance", a)
	terminal := obj(fields["terminal"])
	put(terminal, "cursor", v.Terminal.Cursor)
	put(terminal, "hoverHints", v.Terminal.HoverHints)
	putObject(fields, "terminal", terminal)
	agents := obj(fields["agents"])
	for k, agent := range v.Agents {
		a := obj(agents[k])
		put(a, "command", agent.Command)
		put(a, "resume", agent.Resume)
		putArray(a, "roots", agent.Roots)
		putObject(agents, k, a)
	}
	putObject(fields, "agents", agents)
	putArray(fields, "quick", v.Quick)
	data, err := encode(fields, true)
	if err == nil && s.corrupt {
		err = os.Rename(s.path, s.path+".corrupt")
		if err == nil {
			s.corrupt = false
		}
	}
	if err == nil {
		err = write(s.path, data)
	}
	if err != nil {
		return fmt.Errorf("save settings failed (%T)", err)
	}
	return nil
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
