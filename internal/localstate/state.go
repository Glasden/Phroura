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

	"phroura/internal/panes"
	"phroura/internal/proto"
)

// Host is a host the terminal connected to. Targets that differ only in
// case are one host, as ssh_config's Host patterns match: the list keeps
// the spelling last connected to.
type Host struct {
	Target string    `json:"target"` // SSH alias or address, as typed.
	Used   time.Time `json:"used"`   // Last successful connection, UTC.
}

// SetupMemory remembers card dismissal, never remote completion.
type SetupMemory struct {
	Dismissed bool `json:"dismissed"`
}

// Layout is the window's panes as the user left them (DESIGN §2.2): the
// widths dragged to, zero for the defaults, and which are hidden. DiffList
// is the height the diff tabs' file list was dragged to (DESIGN §9.8).
type Layout struct {
	Left        float32 `json:"left,omitempty"`
	Right       float32 `json:"right,omitempty"`
	DiffList    float32 `json:"diffList,omitempty"`
	LeftHidden  bool    `json:"leftHidden,omitempty"`
	RightHidden bool    `json:"rightHidden,omitempty"`
}

// Tabs are a host's terminal tabs as the window last had them (DESIGN
// §9.14): its tmux sessions in the tab bar's order and the one shown.
// Panes optionally groups them; Shown remains the focused stack's active member
// so older versions can restore that member without understanding the tree.
type Tabs struct {
	Sessions []string      `json:"sessions"`
	Shown    string        `json:"shown,omitempty"`
	Panes    *panes.Layout `json:"panes,omitempty"`
	// Chat holds the sessions showing Chat rather than their terminals, with the
	// record each reads (ADR-0023): a path on the server, never what it holds.
	Chat map[string]ChatRef `json:"chat,omitempty"`
}

// OpenHosts are the hosts the window had when it closed last (ADR-0088 §6), in
// the left column's order, and the one that was current: "connect to the last
// host" connects them all.
type OpenHosts struct {
	Hosts   []string `json:"hosts"`
	Current string   `json:"current,omitempty"`
	// Panes is the window's tree while it had several of them (ADR-0089 §5):
	// its members are WindowMember keys of these hosts' sessions. Each host's
	// own part is in its Tabs too.
	Panes *panes.Layout `json:"panes,omitempty"`
}

// WindowMember is a session's key in OpenHosts.Panes: its host's HostKey and
// its name, which a unit separator joins, as neither has control characters.
func WindowMember(host, name string) string { return HostKey(host) + "\x1f" + name }

// MaxOpen bounds the hosts OpenHosts keeps.
const MaxOpen = 16

// ChatRef is the agent record a session's Chat reads.
type ChatRef struct {
	Agent          string `json:"agent"`
	Path           string `json:"path,omitempty"`
	AgentSessionID string `json:"agentSessionId,omitempty"`
}

// Keep pane decoding separate so a malformed tree cannot discard terminal tabs.
type diskTabs struct {
	Sessions []string           `json:"sessions"`
	Shown    string             `json:"shown,omitempty"`
	Panes    json.RawMessage    `json:"panes,omitempty"`
	Chat     map[string]ChatRef `json:"chat,omitempty"`
}

// MaxRecent bounds the list.
const MaxRecent = 20

// MaxTabs bounds the sessions remembered for a host, and maxTabHosts the
// hosts tabs are remembered for.
const (
	MaxTabs     = 32
	maxTabHosts = 64
	maxPaneSize = 8192
)

// snapshot is what the writer saves. Its parts are never mutated after
// publication, so changes after Close stay off disk.
type snapshot struct {
	recent   []Host
	setup    map[string]json.RawMessage
	tabs     map[string]Tabs
	projects map[string]Projects
	layout   *Layout
	open     *OpenHosts
}

// State owns connection history and its background writer. Use Open to create it.
type State struct {
	mu       sync.Mutex
	recent   []Host
	setup    map[string]json.RawMessage
	tabs     map[string]Tabs
	projects map[string]Projects
	layout   *Layout
	open     *OpenHosts
	pending  snapshot
	dirty    bool
	closing  bool
	saveErr  error
	wake     chan struct{}
	done     chan struct{}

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
			s.recent, s.extra, s.setup, s.tabs, s.projects, s.layout, s.open = nil, nil, nil, nil, nil, nil, nil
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
	// The layout and the tabs are conveniences: a value that does not
	// read is dropped, not a reason to set the file aside as corrupt.
	if raw, ok := fields["layout"]; ok {
		var l Layout
		if json.Unmarshal(raw, &l) == nil {
			l = cleanLayout(l)
			s.layout = &l
		}
	}
	if raw, ok := fields["hostTabs"]; ok {
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) == nil {
			keys := slices.Sorted(maps.Keys(entries))
			for _, key := range keys {
				var entry diskTabs
				if json.Unmarshal(entries[key], &entry) != nil {
					continue
				}
				t, ok := cleanTabs(Tabs{Sessions: entry.Sessions, Shown: entry.Shown, Panes: panes.Decode(entry.Panes), Chat: entry.Chat})
				if !validTarget(key) || !ok {
					continue
				}
				if s.tabs == nil {
					s.tabs = map[string]Tabs{}
				}
				if _, exists := s.tabs[setupKey(key)]; !exists && len(s.tabs) < maxTabHosts {
					s.tabs[setupKey(key)] = t
				}
			}
		}
	}
	if raw, ok := fields["hostProjects"]; ok {
		s.decodeProjects(raw)
	}
	if raw, ok := fields["openHosts"]; ok {
		// The tree on its own: one gone bad leaves the hosts to open.
		var d struct {
			Hosts   []string        `json:"hosts"`
			Current string          `json:"current"`
			Panes   json.RawMessage `json:"panes"`
		}
		if json.Unmarshal(raw, &d) == nil {
			if o := cleanOpen(OpenHosts{Hosts: d.Hosts, Current: d.Current, Panes: panes.Decode(d.Panes)}); len(o.Hosts) > 0 {
				s.open = &o
			}
		}
	}
	for _, k := range []string{"hostProjects", "hostSetup", "layout", "hostTabs", "openHosts", "version", "recentHosts"} {
		delete(fields, k)
	}
	s.extra = fields
	return nil
}

func validTarget(target string) bool {
	return strings.TrimSpace(target) != "" && len(target) <= 255 &&
		!strings.ContainsFunc(target, unicode.IsControl)
}

// openTarget reports whether target can name a host the window connects
// as sshx.Config.Target takes one: 1-255 bytes, one host, no space or
// control character. The recent hosts keep any spelling the user typed.
func openTarget(target string) bool {
	return validTarget(target) && !strings.Contains(target, ",") && !strings.ContainsFunc(target, unicode.IsSpace)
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

// Open returns the hosts the window had open when it closed last, none when
// it kept none.
func (s *State) Open() OpenHosts {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		return OpenHosts{}
	}
	return OpenHosts{Hosts: slices.Clone(s.open.Hosts), Current: s.open.Current, Panes: s.open.Panes.Clone()}
}

// SetOpen keeps o as the hosts the window has open, and schedules a save when
// it differs. Hosts that are no target, or the same host again, are left
// out, and a Current not among them is dropped.
func (s *State) SetOpen(o OpenHosts) {
	o = cleanOpen(o)
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.open; old == nil && len(o.Hosts) == 0 || old != nil && slices.Equal(old.Hosts, o.Hosts) && old.Current == o.Current && panes.Equal(old.Panes, o.Panes) {
		return
	}
	s.open = nil
	if len(o.Hosts) > 0 {
		s.open = &o
	}
	s.schedule()
}

// cleanOpen keeps o's valid targets once each, by HostKey, at most MaxOpen,
// and its Current in the list's spelling when the list has it.
func cleanOpen(o OpenHosts) OpenHosts {
	var out OpenHosts
	seen := map[string]bool{}
	for _, h := range o.Hosts {
		if !openTarget(h) || seen[setupKey(h)] || len(out.Hosts) == MaxOpen {
			continue
		}
		seen[setupKey(h)] = true
		out.Hosts = append(out.Hosts, h)
	}
	for _, h := range out.Hosts {
		if openTarget(o.Current) && setupKey(h) == setupKey(o.Current) {
			out.Current = h
		}
	}
	// A tree of these hosts' sessions only, each once; one stack in its tabs
	// stays a tree here, as no host's tabs say the order across hosts.
	out.Panes = o.Panes.Clean(func(member string) bool {
		host, name, ok := strings.Cut(member, "\x1f")
		return ok && seen[host] && validSession(name)
	})
	if out.Panes != nil && len(out.Panes.Members()) > MaxOpen*MaxTabs {
		out.Panes = nil
	}
	return out
}

// setupKey is the key of a target's setup memory: the host and port
// without case, as the recent hosts match, but the user as typed. Two
// users differing in case are two accounts, with homes of their own.
// HostKey is the key a target's records have, here and under settings.json's
// "servers" (ADR-0086): setupKey's.
func HostKey(target string) string { return setupKey(target) }

// Hosts returns the keys (HostKey) of every host with a record: recent, setup
// memory, tabs or projects. Sorted.
// ReadHosts reads the hosts the state at path knows, without opening it for
// writing: the recent ones, most recently used first, and every host's key
// (Hosts). For what has to be known before the window opens (ADR-0086); a
// missing file knows none.
func ReadHosts(path string) ([]Host, []string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	s := &State{}
	if err := s.decode(data); err != nil {
		return nil, nil, fmt.Errorf("decode local state: %w", err)
	}
	return s.Recent(), s.Hosts(), nil
}

func (s *State) Hosts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, h := range s.recent {
		seen[setupKey(h.Target)] = true
	}
	for _, m := range []map[string]bool{keysOf(s.setup), keysOf(s.tabs), keysOf(s.projects)} {
		maps.Copy(seen, m)
	}
	return slices.Sorted(maps.Keys(seen))
}

func keysOf[V any](m map[string]V) map[string]bool {
	out := make(map[string]bool, len(m))
	for k := range m {
		out[k] = true
	}
	return out
}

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
	fields["dismissed"], _ = json.Marshal(m.Dismissed)
	raw, _ := json.Marshal(fields)
	s.setup = maps.Clone(s.setup)
	if s.setup == nil {
		s.setup = map[string]json.RawMessage{}
	}
	s.setup[key] = raw
	s.schedule()
}

// Layout returns the panes as the user left them; ok is false when none
// were kept.
func (s *State) Layout() (l Layout, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.layout == nil {
		return Layout{}, false
	}
	return *s.layout, true
}

// SetLayout keeps l, and schedules a save when it differs.
func (s *State) SetLayout(l Layout) {
	l = cleanLayout(l)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.layout != nil && *s.layout == l {
		return
	}
	s.layout = &l
	s.schedule()
}

// cleanLayout drops widths no window could show.
func cleanLayout(l Layout) Layout {
	for _, w := range []*float32{&l.Left, &l.Right, &l.DiffList} {
		if !(*w > 0 && *w <= maxPaneSize) {
			*w = 0
		}
	}
	return l
}

// Tabs returns target's tabs (setupKey), none when nothing was kept.
func (s *State) Tabs(target string) Tabs {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.tabs[setupKey(target)]
	t.Sessions = slices.Clone(t.Sessions)
	t.Panes = t.Panes.Clone()
	t.Chat = maps.Clone(t.Chat)
	return t
}

// SetTabs keeps t for target, and schedules a save when it differs. Names
// that are no tmux session's are left out; a Shown not among Sessions is
// dropped.
func (s *State) SetTabs(target string, t Tabs) {
	if !validTarget(target) {
		return
	}
	t, _ = cleanTabs(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := setupKey(target)
	if old, ok := s.tabs[key]; ok && slices.Equal(old.Sessions, t.Sessions) && old.Shown == t.Shown && maps.Equal(old.Chat, t.Chat) && panes.Equal(old.Panes, t.Panes) {
		return
	}
	tabs := maps.Clone(s.tabs)
	if tabs == nil {
		tabs = map[string]Tabs{}
	}
	tabs[key] = t
	if len(tabs) > maxTabHosts {
		// Hosts no longer recent go first, then any but this one.
		recent := map[string]bool{key: true}
		for _, h := range s.recent {
			recent[setupKey(h.Target)] = true
		}
		for _, k := range slices.Sorted(maps.Keys(tabs)) {
			if len(tabs) > maxTabHosts && !recent[k] {
				delete(tabs, k)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(tabs)) {
			if len(tabs) > maxTabHosts && k != key {
				delete(tabs, k)
			}
		}
	}
	s.tabs = tabs
	s.schedule()
}

// cleanTabs keeps the names a tmux session can have, once each, at most
// MaxTabs; ok is false when t held a name that is none.
func cleanTabs(t Tabs) (Tabs, bool) {
	ok := true
	var out Tabs
	for _, name := range t.Sessions {
		if !validSession(name) || slices.Contains(out.Sessions, name) {
			ok = false
			continue
		}
		if len(out.Sessions) == MaxTabs {
			continue
		}
		out.Sessions = append(out.Sessions, name)
	}
	if slices.Contains(out.Sessions, t.Shown) {
		out.Shown = t.Shown
	} else if t.Shown != "" && !slices.Contains(t.Sessions, t.Shown) {
		ok = false
	}
	out.Panes = t.Panes.Clean(func(name string) bool { return slices.Contains(out.Sessions, name) })
	if out.Panes != nil {
		out.Shown = out.Panes.FocusStack().Active
	}
	// One stack in its tabs is what no tree says; in another view, only a tree holds it.
	if out.Panes.Plain() {
		out.Panes = nil
	}
	// A record of no use only goes: the tabs stay, showing their terminals.
	for name, ref := range t.Chat {
		p := proto.ChatSubscribeParams{SubscriptionID: "cs_state", Agent: ref.Agent, Path: ref.Path, AgentSessionID: ref.AgentSessionID}
		if proto.AgentChatAPI(ref.Agent) {
			p.Session = name
		}
		if slices.Contains(out.Sessions, name) && p.Validate() == nil {
			if out.Chat == nil {
				out.Chat = map[string]ChatRef{}
			}
			out.Chat[name] = ref
		}
	}
	return out, ok
}

// validSession matches the terminal's check of a tmux session name.
func validSession(name string) bool {
	return name != "" && len(name) <= 255 && !strings.ContainsAny(name, ".:") &&
		!strings.ContainsFunc(name, unicode.IsControl)
}

// schedule requires mu. Snapshots are never mutated after publication.
func (s *State) schedule() {
	if s.closing || !s.writable {
		return
	}
	s.pending, s.dirty = snapshot{recent: s.recent, setup: s.setup, tabs: s.tabs, projects: s.projects, layout: s.layout, open: s.open}, true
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
			snap := s.pending
			s.pending, s.dirty = snapshot{}, false
			s.mu.Unlock()

			err := s.save(snap, write)
			s.mu.Lock()
			s.saveErr = err
			s.mu.Unlock()
		}
	}
}

func (s *State) save(snap snapshot, write func(string, []byte) error) error {
	fields := make(map[string]json.RawMessage, len(s.extra)+5)
	for key, raw := range s.extra {
		fields[key] = raw
	}
	fields["version"] = json.RawMessage("1")
	raw, err := json.Marshal(snap.recent)
	if err != nil {
		return err
	}
	fields["recentHosts"] = raw
	if len(snap.setup) > 0 {
		if fields["hostSetup"], err = json.Marshal(snap.setup); err != nil {
			return err
		}
	}
	if len(snap.tabs) > 0 {
		if fields["hostTabs"], err = json.Marshal(snap.tabs); err != nil {
			return err
		}
	}
	if len(snap.projects) > 0 {
		if fields["hostProjects"], err = json.Marshal(snap.projects); err != nil {
			return err
		}
	}
	if snap.layout != nil {
		if fields["layout"], err = json.Marshal(snap.layout); err != nil {
			return err
		}
	}
	if snap.open != nil {
		if fields["openHosts"], err = json.Marshal(snap.open); err != nil {
			return err
		}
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
