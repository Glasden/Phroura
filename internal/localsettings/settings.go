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
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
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
	// ChatFont is the Chat's font; absent, the interface's (ADR-0029).
	ChatFont                              Value[string]
	SystemAccent, Ligatures, AllMonoFonts Value[bool]
	UIFontSize, MonoFontSize              Value[int]
	LineHeight                            Value[float64]
	// Zoom is the interface's, the whole window's, in percent; TerminalZoom and
	// ChatZoom are the terminal's and the Chat's, each on its own (ADR-0029). A
	// file saved before they came apart has only "zoom", the window's, which was
	// all three's: it reads as each of them, and goes as the file is next saved.
	Zoom, TerminalZoom, ChatZoom Value[int]
}
type Terminal struct {
	Cursor     Value[string]
	HoverHints Value[bool]
}

// Chat is the Chat view's own parts (DESIGN §11.6). ContextRing is what the
// context ring's full circle stands for, "model" or "compact" (ADR-0038).
// ChangeSummary and ReadImages show a turn's changes and the images the agent
// read (ADR-0039); absent is on. OpenInChat shows a session the user opens in
// its Chat where its agent has one (ADR-0054); absent is off. AgentCards is how
// much of native subagents' and workflows' cards shows, "hidden", "line",
// "compact" or "full", absent "line"; DelegationCards that of delegations', the
// same but "hidden", absent "compact" (ADR-0060).
type Chat struct {
	ContextRing               Value[string]
	ChangeSummary, ReadImages Value[bool]
	OpenInChat                Value[bool]
	AgentCards                Value[string]
	DelegationCards           Value[string]
}

// Preview is the right pane's file viewer, images and changes (DESIGN §9.11.3, §9.11.4, §9.11.8).
// BrowserControl is letting agents drive web tabs (ADR-0035); absent is off.
type Preview struct {
	AutoBrowse, AutoChanges, Wrap, AutoZoomImage, BrowseTree, DiffTree Value[bool]
	BrowserControl                                                     Value[bool]
}

// General holds StatusUsage too: the agents' usage in the status bar
// (ADR-0043, DESIGN §11.4), switched in the Agents group; absent is on.
type General struct {
	ConnectLastHost, AutoCollapseRight, AutoReconnect Value[bool]
	StatusUsage                                       Value[bool]
	MaxIntervalSeconds                                Value[int]
	GiveUp, AutoSplit, CloseAction                    Value[string]
}

type Notifications struct{ SessionWaiting, TurnEnd, PendingRequests, Merge, SubagentTurnEnd Value[bool] }

type Ports struct {
	AgentTunnelCloseSeconds Value[int] // zero means never
	Prompt                  Value[bool]
	Ignored, Muted          []int // nil is absent; an empty non-nil slice explicitly clears it.
}

type Agent struct {
	Command, Resume Value[string]
	Roots           []string // nil is absent; an empty non-nil slice is an explicit override.
}

// Snapshot owns its slices and maps. Store methods copy them at the boundary.
type Snapshot struct {
	Appearance    Appearance
	Terminal      Terminal
	Chat          Chat
	Preview       Preview
	Presets       []SpawnPreset
	Subagents     Subagents
	Agents        map[string]Agent
	Quick         []string // nil is the default quick area; [] explicitly clears it.
	General       General
	Permissions   map[string]Value[string]
	Notifications Notifications
	Ports         Ports
	Shortcuts     map[string]Value[string]
}

func (v Snapshot) clone() Snapshot {
	v.Presets = slices.Clone(v.Presets)
	v.Subagents = v.Subagents.clone()
	v.Quick = slices.Clone(v.Quick)
	v.Agents = maps.Clone(v.Agents)
	v.Permissions = maps.Clone(v.Permissions)
	v.Shortcuts = maps.Clone(v.Shortcuts)
	v.Ports.Ignored = slices.Clone(v.Ports.Ignored)
	v.Ports.Muted = slices.Clone(v.Ports.Muted)
	for k, a := range v.Agents {
		a.Roots = slices.Clone(a.Roots)
		v.Agents[k] = a
	}
	return v
}

// Equal compares persistent values, including absent versus empty arrays.
func (v Snapshot) Equal(b Snapshot) bool {
	if (v.Presets == nil) != (b.Presets == nil) || !slices.Equal(v.Presets, b.Presets) {
		return false
	}
	if !v.Subagents.Equal(b.Subagents) {
		return false
	}
	if v.Appearance != b.Appearance || v.Terminal != b.Terminal || v.Chat != b.Chat || v.Preview != b.Preview || (v.Quick == nil) != (b.Quick == nil) || !slices.Equal(v.Quick, b.Quick) || len(v.Agents) != len(b.Agents) {
		return false
	}
	if v.General != b.General || v.Notifications != b.Notifications || v.Ports.Prompt != b.Ports.Prompt || v.Ports.AgentTunnelCloseSeconds != b.Ports.AgentTunnelCloseSeconds ||
		(v.Ports.Ignored == nil) != (b.Ports.Ignored == nil) || !slices.Equal(v.Ports.Ignored, b.Ports.Ignored) ||
		(v.Ports.Muted == nil) != (b.Ports.Muted == nil) || !slices.Equal(v.Ports.Muted, b.Ports.Muted) ||
		!maps.Equal(v.Permissions, b.Permissions) || !maps.Equal(v.Shortcuts, b.Shortcuts) {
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

var permissionKey = regexp.MustCompile(`^[a-z][a-z.]{0,63}$`)
var shortcutKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,63}$`)

func stringMap(m object, keyValid, valueValid func(string) bool) map[string]Value[string] {
	values := map[string]Value[string]{}
	for k := range m {
		if v := read(m, k, valueValid); keyValid(k) && v.Present {
			values[k] = v
		}
	}
	return values
}

func portArray(m object, key string) []int {
	var entries []json.RawMessage
	if json.Unmarshal(m[key], &entries) != nil || entries == nil {
		return nil
	}
	values := make([]int, 0, len(entries))
	seen := map[int]bool{}
	for _, entry := range entries {
		v := read(object{"v": entry}, "v", func(v int) bool { return v >= 1 && v <= 65535 })
		if v.Present && !seen[v.V] {
			values = append(values, v.V)
			seen[v.V] = true
		}
	}
	return values
}

// zoomValid says that v is a zoom mygo takes, in percent.
func zoomValid(v int) bool { return v >= 25 && v <= 500 }

func (s *Store) decode() {
	// ParseFloat also identifies future versions too large for float64 (+Inf).
	version, _ := strconv.ParseFloat(string(s.original["version"]), 64)
	s.writable = version <= 1
	a := obj(s.original["appearance"])
	s.current.Appearance = Appearance{
		ColorMode: read(a, "colorMode", oneOf("light", "dark")), Motion: read(a, "motion", oneOf("full", "reduced")), Language: read(a, "language", oneOf("zh-Hans", "en")),
		UIFont: read[string](a, "uiFont", nil), MonoFont: read[string](a, "monoFont", nil), ChatFont: read[string](a, "chatFont", nil),
		SystemAccent: read[bool](a, "systemAccent", nil), Ligatures: read[bool](a, "ligatures", nil), AllMonoFonts: read[bool](a, "allMonoFonts", nil),
		UIFontSize: read(a, "uiFontSize", func(v int) bool { return v >= 12 && v <= 18 }), MonoFontSize: read(a, "monoFontSize", func(v int) bool { return v >= 10 && v <= 20 }),
		LineHeight:   read(a, "lineHeight", func(v float64) bool { return v == 1 || v == 1.2 || v == 1.4 }),
		Zoom:         read(a, "uiZoom", zoomValid),
		TerminalZoom: read(a, "terminalZoom", zoomValid),
		ChatZoom:     read(a, "chatZoom", zoomValid),
	}
	if _, apart := a["uiZoom"]; !apart {
		if _, t := a["terminalZoom"]; !t {
			if _, c := a["chatZoom"]; !c {
				z := read(a, "zoom", zoomValid)
				s.current.Appearance.Zoom, s.current.Appearance.TerminalZoom, s.current.Appearance.ChatZoom = z, z, z
			}
		}
	}
	terminal := obj(s.original["terminal"])
	s.current.Terminal = Terminal{Cursor: read(terminal, "cursor", oneOf("block", "bar", "underline")), HoverHints: read[bool](terminal, "hoverHints", nil)}
	chat := obj(s.original["chat"])
	s.current.Chat = Chat{ContextRing: read(chat, "contextRing", oneOf("model", "compact")),
		ChangeSummary: read[bool](chat, "changeSummary", nil), ReadImages: read[bool](chat, "readImages", nil),
		OpenInChat:      read[bool](chat, "openInChat", nil),
		AgentCards:      read(chat, "agentCards", oneOf("hidden", "line", "compact", "full")),
		DelegationCards: read(chat, "delegationCards", oneOf("line", "compact", "full"))}
	preview := obj(s.original["preview"])
	s.current.Preview = Preview{read[bool](preview, "autoBrowse", nil), read[bool](preview, "autoChanges", nil), read[bool](preview, "wrap", nil), read[bool](preview, "autoZoomImage", nil), read[bool](preview, "browseTree", nil), read[bool](preview, "diffTree", nil), read[bool](preview, "browserControl", nil)}
	s.current.Agents = map[string]Agent{}
	for k, raw := range obj(s.original["agents"]) {
		a := obj(raw)
		s.current.Agents[k] = Agent{read[string](a, "command", nil), read[string](a, "resume", nil), array(a, "roots")}
	}
	s.current.Presets = decodePresets(s.original["presets"])
	s.current.Subagents = decodeSubagents(s.original["subagents"])
	s.current.Quick = array(s.original, "quick")
	g := obj(s.original["general"])
	r := obj(g["reconnect"])
	s.current.General = General{
		ConnectLastHost:   read[bool](g, "connectLastHost", nil),
		CloseAction:       read(g, "closeAction", oneOf("ask", "quit", "tray")),
		AutoCollapseRight: read[bool](g, "autoCollapseRight", nil),
		AutoSplit:         read(g, "autoSplit", oneOf("off", "tabs", "overview", "grid")),
		StatusUsage:       read[bool](g, "statusUsage", nil),
		AutoReconnect:     read[bool](r, "auto", nil), MaxIntervalSeconds: read(r, "maxIntervalSeconds", func(v int) bool { return v >= 5 && v <= 300 }),
		GiveUp: read(r, "giveUp", oneOf("5m", "30m", "2h", "never")),
	}
	s.current.Permissions = stringMap(obj(s.original["permissions"]), permissionKey.MatchString, oneOf("auto", "confirm", "disabled"))
	n := obj(s.original["notifications"])
	s.current.Notifications = Notifications{read[bool](n, "sessionWaiting", nil), read[bool](n, "turnEnd", nil), read[bool](n, "pendingRequests", nil), read[bool](n, "merge", nil), read[bool](n, "subagentTurnEnd", nil)}
	ports := obj(s.original["ports"])
	s.current.Ports = Ports{Prompt: read[bool](ports, "prompt", nil), Ignored: portArray(ports, "ignored"), Muted: portArray(ports, "muted"), AgentTunnelCloseSeconds: read(ports, "agentTunnelCloseSeconds", func(v int) bool { return v >= 0 && int64(v) <= int64((1<<63-1)/time.Second) })}
	s.current.Shortcuts = stringMap(obj(s.original["shortcuts"]), shortcutKey.MatchString, func(v string) bool { n := utf8.RuneCountInString(v); return n >= 1 && n <= 64 })
}

// Writable reports whether this file can be saved, as determined by Open.
func (s *Store) Writable() bool { return s.writable }

func (s *Store) Snapshot() Snapshot { s.mu.Lock(); defer s.mu.Unlock(); return s.current.clone() }

// Set replaces known preferences. Agent kinds supplied here replace only their
// command/resume/roots; omitted kinds and all unknown fields survive unchanged.
// Permissions and shortcuts update only supplied keys; absent Values reset them.
func (s *Store) Set(v Snapshot) {
	v = v.clone()
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.Presets == nil {
		v.Presets = slices.Clone(s.current.Presets)
	}
	v.Permissions = mergeValues(s.current.Permissions, v.Permissions)
	v.Shortcuts = mergeValues(s.current.Shortcuts, v.Shortcuts)
	s.current = v
	if s.closing || !s.writable {
		return
	}
	s.pending, s.dirty, s.changed = v, true, time.Now()
	s.notify()
}

func mergeValues(current, updates map[string]Value[string]) map[string]Value[string] {
	if len(current) == 0 {
		return updates
	}
	merged := maps.Clone(current)
	maps.Copy(merged, updates)
	return merged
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
func putArray[T any](m object, k string, v []T) {
	delete(m, k)
	if v != nil {
		m[k] = raw(v)
	}
}

func putStringMap(fields object, key string, values map[string]Value[string], validKey func(string) bool) {
	m := obj(fields[key])
	for k, v := range values {
		if validKey(k) {
			put(m, k, v)
		}
	}
	putObject(fields, key, m)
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
	put(a, "chatFont", p.ChatFont)
	put(a, "uiFontSize", p.UIFontSize)
	put(a, "monoFontSize", p.MonoFontSize)
	put(a, "lineHeight", p.LineHeight)
	delete(a, "zoom") // read as the three below (Appearance.Zoom)
	put(a, "uiZoom", p.Zoom)
	put(a, "terminalZoom", p.TerminalZoom)
	put(a, "chatZoom", p.ChatZoom)
	put(a, "systemAccent", p.SystemAccent)
	put(a, "ligatures", p.Ligatures)
	put(a, "allMonoFonts", p.AllMonoFonts)
	putObject(fields, "appearance", a)
	terminal := obj(fields["terminal"])
	put(terminal, "cursor", v.Terminal.Cursor)
	put(terminal, "hoverHints", v.Terminal.HoverHints)
	putObject(fields, "terminal", terminal)
	chat := obj(fields["chat"])
	put(chat, "contextRing", v.Chat.ContextRing)
	put(chat, "changeSummary", v.Chat.ChangeSummary)
	put(chat, "readImages", v.Chat.ReadImages)
	put(chat, "openInChat", v.Chat.OpenInChat)
	put(chat, "agentCards", v.Chat.AgentCards)
	put(chat, "delegationCards", v.Chat.DelegationCards)
	putObject(fields, "chat", chat)
	preview := obj(fields["preview"])
	put(preview, "autoBrowse", v.Preview.AutoBrowse)
	put(preview, "autoChanges", v.Preview.AutoChanges)
	put(preview, "wrap", v.Preview.Wrap)
	put(preview, "autoZoomImage", v.Preview.AutoZoomImage)
	put(preview, "browseTree", v.Preview.BrowseTree)
	put(preview, "diffTree", v.Preview.DiffTree)
	put(preview, "browserControl", v.Preview.BrowserControl)
	putObject(fields, "preview", preview)
	agents := obj(fields["agents"])
	for k, agent := range v.Agents {
		a := obj(agents[k])
		put(a, "command", agent.Command)
		put(a, "resume", agent.Resume)
		putArray(a, "roots", agent.Roots)
		putObject(agents, k, a)
	}
	putObject(fields, "agents", agents)
	mergePresets(fields, v.Presets)
	putSubagents(fields, v.Subagents)
	putArray(fields, "quick", v.Quick)
	g := obj(fields["general"])
	put(g, "connectLastHost", v.General.ConnectLastHost)
	put(g, "closeAction", v.General.CloseAction)
	// closeAction took its place, and asking, all it could say, is the default
	// (ADR-0020): no build reads it any more.
	delete(g, "confirmClose")
	put(g, "autoCollapseRight", v.General.AutoCollapseRight)
	put(g, "autoSplit", v.General.AutoSplit)
	put(g, "statusUsage", v.General.StatusUsage)
	r := obj(g["reconnect"])
	put(r, "auto", v.General.AutoReconnect)
	put(r, "maxIntervalSeconds", v.General.MaxIntervalSeconds)
	put(r, "giveUp", v.General.GiveUp)
	putObject(g, "reconnect", r)
	putObject(fields, "general", g)
	putStringMap(fields, "permissions", v.Permissions, permissionKey.MatchString)
	n := obj(fields["notifications"])
	put(n, "sessionWaiting", v.Notifications.SessionWaiting)
	put(n, "turnEnd", v.Notifications.TurnEnd)
	put(n, "pendingRequests", v.Notifications.PendingRequests)
	put(n, "merge", v.Notifications.Merge)
	put(n, "subagentTurnEnd", v.Notifications.SubagentTurnEnd)
	putObject(fields, "notifications", n)
	ports := obj(fields["ports"])
	put(ports, "prompt", v.Ports.Prompt)
	put(ports, "agentTunnelCloseSeconds", v.Ports.AgentTunnelCloseSeconds)
	putArray(ports, "ignored", v.Ports.Ignored)
	putArray(ports, "muted", v.Ports.Muted)
	putObject(fields, "ports", ports)
	putStringMap(fields, "shortcuts", v.Shortcuts, shortcutKey.MatchString)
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
