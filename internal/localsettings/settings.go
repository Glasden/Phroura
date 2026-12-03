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
	"strings"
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
	Bar                       ChatBar
	ChangeSummary, ReadImages Value[bool]
	OpenInChat                Value[bool]
	AgentCards                Value[string]
	DelegationCards           Value[string]
}

// ChatBar holds the two sides of the input box's information bar. Present
// distinguishes an explicit choice (including an empty bar) from the default.
type ChatBar struct {
	Present     bool
	Left, Right []string
}

func (c Chat) equal(b Chat) bool {
	return c.ContextRing == b.ContextRing && c.ChangeSummary == b.ChangeSummary &&
		c.ReadImages == b.ReadImages && c.OpenInChat == b.OpenInChat &&
		c.AgentCards == b.AgentCards && c.DelegationCards == b.DelegationCards &&
		c.Bar.Present == b.Bar.Present && slices.Equal(c.Bar.Left, b.Bar.Left) && slices.Equal(c.Bar.Right, b.Bar.Right)
}

// Preview holds the preferences for the file viewer, images and changes.
// BrowserControl is letting agents drive web tabs (ADR-0035); absent is off.
type Preview struct {
	AutoBrowse, AutoChanges, Wrap, AutoZoomImage, BrowseTree, DiffTree Value[bool]
	BrowserControl                                                     Value[bool]
	OpenIn                                                             Value[string]
}

// General holds StatusUsage too: the switch of the agents' usage in the
// status bar (ADR-0043), absent on. Snapshot.UsageItems took its place
// (ADR-0114): it is only read, for a false to become an empty choice, and
// goes as the file is next saved.
type General struct {
	ConnectLastHost, AutoCollapseRight, AutoReconnect Value[bool]
	StatusUsage                                       Value[bool]
	MaxIntervalSeconds                                Value[int]
	GiveUp, AutoSplit, CloseAction                    Value[string]
}

type Notifications struct{ SessionWaiting, TurnEnd, PendingRequests, Merge, SubagentTurnEnd Value[bool] }

// Ports is the "ports" section. Its old "prompt", "ignored" and "muted",
// at the top and under "servers", are no longer read or written: they stay
// in the file as they are (ADR-0094).
type Ports struct {
	AgentTunnelCloseSeconds Value[int] // zero means never
}

type Agent struct {
	Command, Resume Value[string]
	Roots           []string // nil is absent; an empty non-nil slice is an explicit override.
}

// Snapshot owns its slices and maps. Store methods copy them at the boundary.
type Snapshot struct {
	Appearance        Appearance
	Terminal          Terminal
	Chat              Chat
	Preview           Preview
	Presets           []SpawnPreset
	Subagents         Subagents
	Agents            map[string]Agent
	Quick             []string // nil is the default quick area; [] explicitly clears it.
	CoordinatorSystem string   // the top-level override, as in Server
	// UsageItems are general.statusUsageItems, the windows the status bar
	// shows in order (ADR-0114): nil is the default, [] none.
	UsageItems    []string
	General       General
	Permissions   map[string]Value[string]
	AlwaysAllowed []AlwaysAllowed
	Notifications Notifications
	Ports         Ports
	Shortcuts     map[string]Value[string]
	// Servers are the servers' layers by host key (ADR-0086). ServersRead says
	// the file has "servers": a build that knows them copies the top level's
	// layer to the hosts known before, once, while it is false.
	Servers     map[string]Server
	ServersRead bool
}

func (v Snapshot) clone() Snapshot {
	v.Chat.Bar.Left = slices.Clone(v.Chat.Bar.Left)
	v.Chat.Bar.Right = slices.Clone(v.Chat.Bar.Right)
	v.Presets = slices.Clone(v.Presets)
	v.Subagents = v.Subagents.clone()
	v.Quick = slices.Clone(v.Quick)
	v.UsageItems = slices.Clone(v.UsageItems)
	v.Agents = maps.Clone(v.Agents)
	v.Permissions = maps.Clone(v.Permissions)
	v.AlwaysAllowed = slices.Clone(v.AlwaysAllowed)
	v.Shortcuts = maps.Clone(v.Shortcuts)
	for k, a := range v.Agents {
		a.Roots = slices.Clone(a.Roots)
		v.Agents[k] = a
	}
	v.Servers = cloneServers(v.Servers)
	return v
}

// Equal compares persistent values, including absent versus empty arrays.
// Preset origins are edit metadata.
func (v Snapshot) Equal(b Snapshot) bool {
	if !presetsEqual(v.Presets, b.Presets) {
		return false
	}
	if !v.Subagents.Equal(b.Subagents) || v.ServersRead != b.ServersRead || !maps.EqualFunc(v.Servers, b.Servers, Server.Equal) {
		return false
	}
	if v.Appearance != b.Appearance || v.Terminal != b.Terminal || !v.Chat.equal(b.Chat) || v.Preview != b.Preview || (v.Quick == nil) != (b.Quick == nil) || !slices.Equal(v.Quick, b.Quick) || !agentsEqual(v.Agents, b.Agents) ||
		v.CoordinatorSystem != b.CoordinatorSystem {
		return false
	}
	if (v.UsageItems == nil) != (b.UsageItems == nil) || !slices.Equal(v.UsageItems, b.UsageItems) {
		return false
	}
	if v.General != b.General || v.Notifications != b.Notifications || v.Ports != b.Ports ||
		!maps.Equal(v.Permissions, b.Permissions) || !maps.Equal(v.Shortcuts, b.Shortcuts) ||
		(v.AlwaysAllowed == nil) != (b.AlwaysAllowed == nil) || !slices.Equal(v.AlwaysAllowed, b.AlwaysAllowed) {
		return false
	}
	return true
}

type object = map[string]json.RawMessage

// Store retains unknown fields independently of the caller's known overrides.
// Use Open and close it when the window exits. Methods are safe for concurrent use.
type Store struct {
	mu                sync.Mutex
	current           Snapshot
	fields, pending   object // immutable once published to the writer
	dirty, closing    bool
	changed           time.Time
	saveErr           error
	wake, done        chan struct{}
	path              string
	original          object // the file's preset origins stay valid until reopened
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
		if !json.Valid(data) || json.Unmarshal(data, &s.fields) != nil || s.fields == nil {
			s.fields = nil
			s.corrupt = true
			err = errors.New("decode settings: expected a JSON object")
		} else {
			s.original = s.fields
			// ParseFloat also identifies future versions too large for float64 (+Inf).
			version, _ := strconv.ParseFloat(string(s.fields["version"]), 64)
			s.writable = version <= 1
			s.current = decode(s.fields)
		}
	}
	go s.run(write, debounce)
	return s, err
}

func obj(raw json.RawMessage) object {
	v := readObject(raw)
	if v == nil {
		v = object{}
	}
	return v
}

func readObject(raw json.RawMessage) object {
	var v object
	if json.Unmarshal(raw, &v) != nil {
		return nil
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
var chatBarItem = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var usageItem = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}\.[0-9]{1,4}[a-z]$`)

// readUsageItems reads general.statusUsageItems: nil without an array, the
// strings shaped as items otherwise.
func readUsageItems(g object) []string {
	var entries []json.RawMessage
	if json.Unmarshal(g["statusUsageItems"], &entries) != nil || entries == nil {
		return nil
	}
	items := make([]string, 0, len(entries))
	for _, entry := range entries {
		var item string
		if json.Unmarshal(entry, &item) == nil && usageItem.MatchString(item) {
			items = append(items, item)
		}
	}
	return items
}

func readChatBar(chat object) ChatBar {
	bar := readObject(chat["bar"])
	side := func(key string) []string {
		var entries []json.RawMessage
		if json.Unmarshal(bar[key], &entries) != nil || entries == nil {
			return nil
		}
		items := make([]string, 0, len(entries))
		for _, entry := range entries {
			var item string
			if json.Unmarshal(entry, &item) == nil && chatBarItem.MatchString(item) {
				items = append(items, item)
			}
		}
		return items
	}
	left, right := side("left"), side("right")
	if left == nil || right == nil {
		return ChatBar{}
	}
	return ChatBar{Present: true, Left: left, Right: right}
}

func stringMap(m object, keyValid, valueValid func(string) bool) map[string]Value[string] {
	values := map[string]Value[string]{}
	for k := range m {
		if v := read(m, k, valueValid); keyValid(k) && v.Present {
			values[k] = v
		}
	}
	return values
}

// zoomValid says that v is a zoom mygo takes, in percent.
func zoomValid(v int) bool { return v >= 25 && v <= 500 }

func decode(fields object) Snapshot {
	var v Snapshot
	a := obj(fields["appearance"])
	v.Appearance = Appearance{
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
				v.Appearance.Zoom, v.Appearance.TerminalZoom, v.Appearance.ChatZoom = z, z, z
			}
		}
	}
	terminal := obj(fields["terminal"])
	v.Terminal = Terminal{Cursor: read(terminal, "cursor", oneOf("block", "bar", "underline")), HoverHints: read[bool](terminal, "hoverHints", nil)}
	chat := obj(fields["chat"])
	v.Chat = Chat{ContextRing: read(chat, "contextRing", oneOf("model", "compact")),
		Bar:           readChatBar(chat),
		ChangeSummary: read[bool](chat, "changeSummary", nil), ReadImages: read[bool](chat, "readImages", nil),
		OpenInChat:      read[bool](chat, "openInChat", nil),
		AgentCards:      read(chat, "agentCards", oneOf("hidden", "line", "compact", "full")),
		DelegationCards: read(chat, "delegationCards", oneOf("line", "compact", "full"))}
	preview := obj(fields["preview"])
	v.Preview = Preview{
		AutoBrowse: read[bool](preview, "autoBrowse", nil), AutoChanges: read[bool](preview, "autoChanges", nil),
		Wrap: read[bool](preview, "wrap", nil), AutoZoomImage: read[bool](preview, "autoZoomImage", nil),
		BrowseTree: read[bool](preview, "browseTree", nil), DiffTree: read[bool](preview, "diffTree", nil),
		BrowserControl: read[bool](preview, "browserControl", nil), OpenIn: read(preview, "openIn", oneOf("ask", "right", "center")),
	}
	v.Agents = decodeAgents(fields["agents"])
	servers, present := fields["servers"]
	v.Servers, v.ServersRead = decodeServers(servers, present)
	v.Presets = decodePresets(fields["presets"])
	v.Subagents = decodeSubagents(fields["subagents"])
	v.Quick = array(fields, "quick")
	v.CoordinatorSystem = decodeCoordinator(fields)
	g := obj(fields["general"])
	r := obj(g["reconnect"])
	v.UsageItems = readUsageItems(g)
	v.General = General{
		ConnectLastHost:   read[bool](g, "connectLastHost", nil),
		CloseAction:       read(g, "closeAction", oneOf("ask", "quit", "tray")),
		AutoCollapseRight: read[bool](g, "autoCollapseRight", nil),
		AutoSplit:         read(g, "autoSplit", oneOf("off", "tabs", "overview", "grid")),
		StatusUsage:       read[bool](g, "statusUsage", nil),
		AutoReconnect:     read[bool](r, "auto", nil), MaxIntervalSeconds: read(r, "maxIntervalSeconds", func(v int) bool { return v >= 5 && v <= 300 }),
		GiveUp: read(r, "giveUp", oneOf("5m", "30m", "2h", "never")),
	}
	v.Permissions = stringMap(obj(fields["permissions"]), permissionKey.MatchString, oneOf("auto", "confirm", "disabled"))
	v.AlwaysAllowed = decodeAlwaysAllowed(fields["alwaysAllowed"])
	n := obj(fields["notifications"])
	v.Notifications = Notifications{read[bool](n, "sessionWaiting", nil), read[bool](n, "turnEnd", nil), read[bool](n, "pendingRequests", nil), read[bool](n, "merge", nil), read[bool](n, "subagentTurnEnd", nil)}
	ports := obj(fields["ports"])
	v.Ports = Ports{AgentTunnelCloseSeconds: read(ports, "agentTunnelCloseSeconds", func(v int) bool { return v >= 0 && int64(v) <= int64((1<<63-1)/time.Second) })}
	v.Shortcuts = stringMap(obj(fields["shortcuts"]), shortcutKey.MatchString, func(v string) bool { n := utf8.RuneCountInString(v); return n >= 1 && n <= 64 })
	return v
}

// Writable reports whether this file can be saved, as determined by Open.
func (s *Store) Writable() bool { return s.writable }

func (s *Store) Snapshot() Snapshot { s.mu.Lock(); defer s.mu.Unlock(); return s.current.clone() }

// Set replaces known preferences. Agent kinds supplied here replace only their
// command/resume/roots; omitted kinds and all unknown fields survive unchanged.
// Permissions and shortcuts update only supplied keys; absent Values reset them.
// Servers supplied replace their layers; omitted servers survive unchanged,
// for nothing removes a server's layer (ADR-0086).
func (s *Store) Set(v Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Which preset each one was read as is settled once, for what is
	// written and for the snapshot alike, against the entries each list had
	// in the file as it was opened.
	v.Presets = resolveOrigins(v.Presets, s.current.Presets, presetKeys(s.original["presets"]))
	if v.Servers != nil {
		opened := obj(s.original["servers"])
		servers := make(map[string]Server, len(v.Servers))
		for k, layer := range v.Servers {
			layer.Presets = resolveOrigins(layer.Presets, s.current.Servers[k].Presets, presetKeys(obj(opened[k])["presets"]))
			servers[k] = layer
		}
		v.Servers = servers
	}
	// Read back the same fields the writer will save, so preserved values and
	// values normalized by the file format are visible immediately.
	fields := updateFields(s.fields, s.original, v, s.current)
	same := maps.EqualFunc(fields, s.fields, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) })
	s.fields = fields
	next := decode(s.fields)
	given := func(updates, previous []SpawnPreset) []SpawnPreset {
		if updates != nil {
			return updates
		}
		return previous
	}
	setOrigins(next.Presets, given(v.Presets, s.current.Presets))
	for key, layer := range next.Servers {
		setOrigins(layer.Presets, given(v.Servers[key].Presets, s.current.Servers[key].Presets))
	}
	s.current = next
	// Nothing to write: a write already waiting stays as it is. The fields,
	// not the snapshot, say so: not all of the file is in it.
	if same || s.closing || !s.writable {
		return
	}
	s.pending, s.dirty, s.changed = s.fields, true, time.Now()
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

// raw writes JSON without HTML escaping: the file is for people to read,
// and commands like `claude 2>&1` should stay as typed.
func raw(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage("null")
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// Assemble containers without passing their values through encoding/json,
// which would reformat even untouched json.RawMessages.
func rawObject(m object, depth int) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	indent := strings.Repeat("  ", depth)
	for i, k := range slices.Sorted(maps.Keys(m)) {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("\n" + indent + "  ")
		b.Write(raw(k))
		b.WriteString(": ")
		b.Write(m[k])
	}
	if len(m) > 0 {
		b.WriteString("\n" + indent)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func rawArray(values []json.RawMessage, depth int) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('[')
	indent := strings.Repeat("  ", depth)
	for i, value := range values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("\n" + indent + "  ")
		b.Write(value)
	}
	if len(values) > 0 {
		b.WriteString("\n" + indent)
	}
	b.WriteByte(']')
	return b.Bytes()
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
	putObject(fields, key, m, 1)
}
func putObject(m object, k string, v object, depth int) {
	delete(m, k)
	if len(v) > 0 {
		m[k] = rawObject(v, depth)
	}
}
func updateFields(current, original object, v Snapshot, cur Snapshot) object {
	fields := maps.Clone(current)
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
	putObject(fields, "appearance", a, 1)
	terminal := obj(fields["terminal"])
	put(terminal, "cursor", v.Terminal.Cursor)
	put(terminal, "hoverHints", v.Terminal.HoverHints)
	putObject(fields, "terminal", terminal, 1)
	chat := obj(fields["chat"])
	put(chat, "contextRing", v.Chat.ContextRing)
	bar := obj(chat["bar"])
	delete(bar, "left")
	delete(bar, "right")
	if v.Chat.Bar.Present {
		bar["left"] = raw(append([]string{}, v.Chat.Bar.Left...))
		bar["right"] = raw(append([]string{}, v.Chat.Bar.Right...))
	}
	putObject(chat, "bar", bar, 2)
	put(chat, "changeSummary", v.Chat.ChangeSummary)
	put(chat, "readImages", v.Chat.ReadImages)
	put(chat, "openInChat", v.Chat.OpenInChat)
	put(chat, "agentCards", v.Chat.AgentCards)
	put(chat, "delegationCards", v.Chat.DelegationCards)
	putObject(fields, "chat", chat, 1)
	preview := obj(fields["preview"])
	put(preview, "autoBrowse", v.Preview.AutoBrowse)
	put(preview, "autoChanges", v.Preview.AutoChanges)
	put(preview, "wrap", v.Preview.Wrap)
	put(preview, "autoZoomImage", v.Preview.AutoZoomImage)
	put(preview, "browseTree", v.Preview.BrowseTree)
	put(preview, "diffTree", v.Preview.DiffTree)
	put(preview, "browserControl", v.Preview.BrowserControl)
	put(preview, "openIn", v.Preview.OpenIn)
	putObject(fields, "preview", preview, 1)
	putAgents(fields, v.Agents, 1)
	putCoordinator(fields, v.CoordinatorSystem, 1)
	if v.Servers != nil || v.ServersRead {
		putServers(fields, original["servers"], v.Servers, cur.Servers)
	}
	mergePresets(fields, v.Presets, original["presets"], cur.Presets)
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
	putArray(g, "statusUsageItems", v.UsageItems)
	r := obj(g["reconnect"])
	put(r, "auto", v.General.AutoReconnect)
	put(r, "maxIntervalSeconds", v.General.MaxIntervalSeconds)
	put(r, "giveUp", v.General.GiveUp)
	putObject(g, "reconnect", r, 2)
	putObject(fields, "general", g, 1)
	putStringMap(fields, "permissions", v.Permissions, permissionKey.MatchString)
	mergeAlwaysAllowed(fields, v.AlwaysAllowed)
	n := obj(fields["notifications"])
	put(n, "sessionWaiting", v.Notifications.SessionWaiting)
	put(n, "turnEnd", v.Notifications.TurnEnd)
	put(n, "pendingRequests", v.Notifications.PendingRequests)
	put(n, "merge", v.Notifications.Merge)
	put(n, "subagentTurnEnd", v.Notifications.SubagentTurnEnd)
	putObject(fields, "notifications", n, 1)
	ports := obj(fields["ports"])
	put(ports, "agentTunnelCloseSeconds", v.Ports.AgentTunnelCloseSeconds)
	putObject(fields, "ports", ports, 1)
	putStringMap(fields, "shortcuts", v.Shortcuts, shortcutKey.MatchString)
	return fields
}

func (s *Store) save(fields object, write func(string, []byte) error) error {
	data := append(rawObject(fields, 0), '\n')
	// The file is put together from raw values: one that is no JSON would
	// make the whole file corrupt on the next start, so nothing is written.
	if !json.Valid(data) {
		return errors.New("save settings failed: the assembled file is not JSON")
	}
	var err error
	if s.corrupt {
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
