package view

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// GiveUps are how long reconnecting goes on before it gives up (ADR-0005),
// GiveUp's choices: zero retries for ever.
var GiveUps = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 0}

// The defaults of the General group (§11.2, ADR-0005).
const (
	DefaultMaxRetry = 30 // seconds
	DefaultGiveUp   = 1  // 30 minutes
	MinMaxRetry     = 5
	MaxMaxRetry     = 300
)

// What closing the window does, Settings.CloseAction (§9.19).
const (
	// CloseAsk shows the close dialog each time.
	CloseAsk = iota
	// CloseQuit closes the window, and the connection with it.
	CloseQuit
	// CloseToTray hides the window behind a tray icon, connected.
	CloseToTray
)

// ZoomSteps are the zooms, in percent, as Ctrl+= and Ctrl+- step through them and the
// Appearance group offers them (ADR-0026), the interface's, the terminal's and the
// Chat's alike (ADR-0029).
var ZoomSteps = []int{67, 75, 80, 90, 100, 110, 125, 150, 175, 200}

// DefaultZoom is the window at its size.
const DefaultZoom = 100

// ZoomOf is z as one of ZoomSteps: the nearest, DefaultZoom for none.
func ZoomOf(z int) int {
	if z <= 0 {
		return DefaultZoom
	}
	best := ZoomSteps[0]
	for _, s := range ZoomSteps {
		if max(s-z, z-s) < max(best-z, z-best) {
			best = s
		}
	}
	return best
}

// ZoomBy is the zoom steps steps of ZoomSteps from z, larger positive, stopping
// at either end.
func ZoomBy(z, steps int) int {
	i := slices.Index(ZoomSteps, ZoomOf(z)) + steps
	return ZoomSteps[max(0, min(i, len(ZoomSteps)-1))]
}

// ZoomArea is what a zoom key or gesture zooms, each on its own (ADR-0029).
type ZoomArea int

const (
	// ZoomUI is the interface: the whole window, as a browser zooms a page.
	ZoomUI ZoomArea = iota
	// ZoomTerminal is the terminals' text: their font size, the window's zoom
	// taken back out of it.
	ZoomTerminal
	// ZoomChat is the Chat, drawn with tokens of its own scale.
	ZoomChat
)

// zoom is the setting of area a's zoom.
func (s *Settings) zoom(a ZoomArea) *int {
	switch a {
	case ZoomTerminal:
		return &s.TerminalZoom
	case ZoomChat:
		return &s.ChatZoom
	}
	return &s.Zoom
}

// zoomShown is the zoom the window shows, in percent: the interface's, as far as the
// window holds its content at Layout.MinWindow, for the layout not to break. A
// window grown again shows more of it.
func (m *Model) zoomShown() int {
	z := ZoomOf(m.Settings.Zoom)
	for z > DefaultZoom && m.zoomMost > 0 && float32(z)/100 > m.zoomMost+1e-3 {
		z = ZoomBy(z, -1)
	}
	return z
}

// zoomScale is how much larger area a shows than the window's zoom makes it: its
// own zoom over the window's, which zooms everything (ADR-0029).
func (m *Model) zoomScale(a ZoomArea) float32 {
	if a == ZoomUI {
		return 1
	}
	return float32(ZoomOf(*m.Settings.zoom(a))) / float32(m.zoomShown())
}

// TerminalScale is what the terminals' font size is multiplied by: their zoom over
// the window's, so that they show as large as their own zoom says whatever the
// window's (ADR-0029). UI thread, after the frame's Window.
func (m *Model) TerminalScale() float32 { return m.zoomScale(ZoomTerminal) }

// Zoom zooms area a steps of ZoomSteps from what it shows, or back to its size, as a
// key or a gesture asks, and says to what in a toast: the interface no further in
// than the window holds. UI thread.
func (m *Model) Zoom(a ZoomArea, steps int, reset bool) {
	v := m.Settings.zoom(a)
	from := ZoomOf(*v)
	if a == ZoomUI {
		from = m.zoomShown()
	}
	*v = ZoomBy(from, steps)
	if reset {
		*v = DefaultZoom
	}
	if a == ZoomUI {
		*v = m.zoomShown()
	}
	m.Notices = append(m.Notices, Notice{Text: NoticeZoom, Count: *v, Area: a})
}

// zoomPinch is how far a pinch zooms for a step of ZoomSteps, and zoomPinchGap the
// pause that ends one.
const (
	zoomPinch    = 1.15
	zoomPinchGap = 500 * time.Millisecond
)

// zoomGesture is the input handler of area a's zoom gestures (ADR-0029): the wheel's
// notches with Ctrl held, a step each, and a pinch, which Windows sends for a
// touchpad's scrolling with Ctrl held. What it leaves goes on as it would.
func (m *Model) zoomGesture(a ZoomArea) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		switch {
		case ev.Kind == ui.InputScroll && ev.Mods&ui.Ctrl != 0 && !ev.Precise:
			if ev.DY < 0 {
				m.Zoom(a, 1, false)
			} else if ev.DY > 0 {
				m.Zoom(a, -1, false)
			}
			return true
		case ev.Kind == ui.InputZoom && ev.Scale > 0:
			// A pinch goes on from where the last left off, of the same area and
			// a moment ago; another starts over.
			if m.pinch <= 0 || m.pinchArea != a || ev.Time.Sub(m.pinchAt) > zoomPinchGap {
				m.pinch = 1
			}
			m.pinchArea, m.pinchAt = a, ev.Time
			m.pinch *= ev.Scale
			for m.pinch >= zoomPinch {
				m.pinch /= zoomPinch
				m.Zoom(a, 1, false)
			}
			for m.pinch <= 1/zoomPinch {
				m.pinch *= zoomPinch
				m.Zoom(a, -1, false)
			}
			return true
		}
		return false
	}
}

// fixedZoomKey is a fixed zoom key (§9.17): steps steps, 0 to its size.
type fixedZoomKey struct {
	key   KeyCombo
	steps int
}

// zoomKeys are the zoom keys, zooming where the keyboard is (ADR-0029): Ctrl++ is
// Ctrl+Shift+= on most layouts.
var zoomKeys = []fixedZoomKey{
	{KeyCombo{ui.Ctrl, ui.KeyEqual}, 1}, {KeyCombo{ui.Ctrl | ui.Shift, ui.KeyEqual}, 1},
	{KeyCombo{ui.Ctrl, ui.KeyMinus}, -1}, {KeyCombo{ui.Ctrl, ui.Key0}, 0},
}

// zooms says that k is one of the zoom keys, which no action can take.
func (k KeyCombo) zooms() bool {
	return slices.ContainsFunc(zoomKeys, func(z fixedZoomKey) bool { return z.key == k })
}

// DefaultIgnoredPorts are left out of the tunnel panel's ports (§9.11.6):
// infrastructure services, rarely a development preview.
var DefaultIgnoredPorts = []int{22, 25, 53, 111, 631, 3306, 5432, 6379, 9200, 11211, 27017}

// Permission is a channel A method whose level the user sets (protocol
// §5.3, §11.2).
type Permission struct {
	Method string
	// Input methods have two levels, input and disabled; the others
	// auto, confirm and disabled.
	Input bool
	// AlwaysConfirm: confirm is its floor in every case, so auto is not
	// offered (file.download).
	AlwaysConfirm bool
	// ConfirmCase: some of its cases always ask, whatever the level
	// (preview.open's and tunnel.open's targets off the loopback).
	ConfirmCase bool
	// Level is the level set, Default the protocol's: indexes of the
	// method's levels (auto, confirm, disabled; input, disabled).
	Level, Default int
}

// The levels of a method that is not Input, as Permission.Level.
const (
	LevelAuto = iota
	LevelConfirm
	LevelDisabled
)

// Grant is one "Always allow in this session" of this run (protocol §5.3):
// Method allowed in Session for Key, the target's host for preview.open.
// Key came from an agent.
type Grant struct{ Session, Method, Key string }

// AlwaysAllowed is a persistent grant for the server's SSH alias (ADR-0136).
type AlwaysAllowed struct{ Host, Method, Key string }

// Secrets is the server's saved secrets (protocol §6.10, §6.11), by their
// metadata: never their values.
type Secrets struct {
	State SecretsState
	List  []SavedSecret
	// Deleting is the secret being deleted, "scope/name".
	Deleting string
}

// SecretsState is where listing the server's secrets is.
type SecretsState int

const (
	SecretsIdle    SecretsState = iota // not listed since the connection came up
	SecretsLoading                     // being listed
	SecretsReady                       // List is the server's
	SecretsFailed                      // listing failed; DoSecretsLoad tries again
)

// SavedSecret is one saved secret: Name in Scope, a session's name; Why is the
// agent's reason, untrusted text.
type SavedSecret struct {
	Scope, Name, Why string
	Created, Expires time.Time
}

// The window's shortcuts (§9.17), by the action they do.
const (
	ShortcutToggleLeft  = "toggleLeft"
	ShortcutToggleRight = "toggleRight"
	ShortcutNewSession  = "newSession"
	ShortcutBrowse      = "browseFiles"
	ShortcutPalette     = "palette"
	ShortcutSearch      = "searchTerminal"
	// These two work only while the terminal is split (§2.3): otherwise their
	// keys stay the terminal's.
	ActionFocusNextPane = "focusNextPane"
	ActionFocusPrevPane = "focusPrevPane"
)

// ShortcutActions are the actions with a shortcut the user can change, in
// the Shortcuts group's order.
var ShortcutActions = []string{ShortcutPalette, ShortcutToggleLeft, ShortcutToggleRight, ShortcutSearch, ShortcutNewSession, ShortcutBrowse, ActionFocusNextPane, ActionFocusPrevPane}

// KeyCombo is a key with the modifiers held: a shortcut.
type KeyCombo struct {
	Mods ui.Modifiers
	Key  ui.Key
}

// DefaultShortcuts are §9.17's: Ctrl+Shift, and Ctrl+Alt for the arrows, away
// from the shell's, readline's and tmux's keys.
func DefaultShortcuts() map[string]KeyCombo {
	cs, ca := ui.Ctrl|ui.Shift, ui.Ctrl|ui.Alt
	return map[string]KeyCombo{
		ActionFocusNextPane: {ca, ui.KeyRight},
		ActionFocusPrevPane: {ca, ui.KeyLeft},
		ShortcutToggleLeft:  {cs, ui.KeyB},
		ShortcutToggleRight: {cs, ui.KeyJ},
		ShortcutNewSession:  {cs, ui.KeyT},
		ShortcutBrowse:      {cs, ui.KeyE},
		ShortcutPalette:     {cs, ui.KeyP},
		ShortcutSearch:      {cs, ui.KeyF},
	}
}

// keyNames names the keys a shortcut can take, as written in settings.json
// and shown: the letters and digits by themselves.
var keyNames = map[ui.Key]string{
	ui.KeyF1: "F1", ui.KeyF2: "F2", ui.KeyF3: "F3", ui.KeyF4: "F4", ui.KeyF5: "F5", ui.KeyF6: "F6",
	ui.KeyF7: "F7", ui.KeyF8: "F8", ui.KeyF9: "F9", ui.KeyF10: "F10", ui.KeyF11: "F11", ui.KeyF12: "F12",
	ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".", ui.KeySlash: "/",
	ui.KeySemicolon: ";", ui.KeyQuote: "'", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]",
	ui.KeyBackslash: "\\", ui.KeyBackquote: "`", ui.KeySpace: "Space", ui.KeyEnter: "Enter",
	ui.KeyTab: "Tab", ui.KeyBackspace: "Backspace", ui.KeyDelete: "Delete", ui.KeyInsert: "Insert",
	ui.KeyHome: "Home", ui.KeyEnd: "End", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
	ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
}

func keyName(k ui.Key) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + k - ui.Key0))
	}
	return keyNames[k]
}

// String writes k as "Ctrl+Shift+B": the modifiers in Ctrl, Alt, Shift
// order, then the key. It is "" for a key with no name.
func (k KeyCombo) String() string {
	name := keyName(k.Key)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if k.Mods&m.mod != 0 {
			b.WriteString(m.name + "+")
		}
	}
	return b.String() + name
}

// ParseKeyCombo reads what String writes; it reports false for anything
// else, the Windows key included.
func ParseKeyCombo(s string) (KeyCombo, bool) {
	parts := strings.Split(s, "+")
	var k KeyCombo
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "Ctrl":
			k.Mods |= ui.Ctrl
		case "Alt":
			k.Mods |= ui.Alt
		case "Shift":
			k.Mods |= ui.Shift
		default:
			return KeyCombo{}, false
		}
	}
	key, ok := keyByName(parts[len(parts)-1])
	if !ok {
		return KeyCombo{}, false
	}
	k.Key = key
	// One spelling only: the modifiers once each, in String's order.
	return k, k.String() == s
}

func keyByName(name string) (ui.Key, bool) {
	if len(name) == 1 {
		switch c := name[0]; {
		case c >= 'A' && c <= 'Z':
			return ui.KeyA + ui.Key(c-'A'), true
		case c >= '0' && c <= '9':
			return ui.Key0 + ui.Key(c-'0'), true
		}
	}
	for k, n := range keyNames {
		if n == name {
			return k, true
		}
	}
	return ui.KeyUnknown, false
}

// usable reports whether k may be a window shortcut. The window takes its
// shortcuts before the terminal (§9.17), so they must be keys no shell,
// readline, tmux or full-screen program uses: Ctrl+Shift or Ctrl+Alt with
// a key that types or a function key, not Enter, Tab, Space and the keys
// that delete.
func (k KeyCombo) usable() bool {
	return keyName(k.Key) != "" && k.Mods&ui.Ctrl != 0 && k.Mods&(ui.Shift|ui.Alt) != 0 &&
		!slices.Contains([]ui.Key{ui.KeyEnter, ui.KeyTab, ui.KeyBackspace, ui.KeyDelete, ui.KeySpace}, k.Key)
}

// reserved names what the terminal does with k, the keys it binds
// (terminal.DefaultKeybinds on Windows, §9.17); reservedNone for none.
func (k KeyCombo) reserved() int {
	if k.Mods != ui.Ctrl|ui.Shift {
		return reservedNone
	}
	switch k.Key {
	case ui.KeyC:
		return reservedCopy
	case ui.KeyV:
		return reservedPaste
	case ui.KeyA:
		return reservedSelectAll
	}
	return reservedNone
}

const (
	reservedNone = iota
	reservedCopy
	reservedPaste
	reservedSelectAll
)

// shortcutNote is what the Shortcuts group says of the key just pressed.
type shortcutNote struct {
	reason int    // noteNone, noteUnusable, noteReserved, noteTaken or noteZoom
	other  string // the action that has it, for noteTaken
	use    int    // what the terminal does with it, for noteReserved
}

const (
	noteNone = iota
	noteUnusable
	noteReserved
	noteTaken
	// noteZoom: the window zooms with it.
	noteZoom
)

// NormalizeShortcuts is m with a key for each of ShortcutActions: m's
// where the Shortcuts group could have recorded it, the default where m
// has none or one it would have refused (§9.17): unusable, the terminal's,
// or another action's already. Of two actions with one key, the one the
// user set goes back to its default, the later first.
func NormalizeShortcuts(m map[string]KeyCombo) map[string]KeyCombo {
	def := DefaultShortcuts()
	out := DefaultShortcuts()
	for _, a := range ShortcutActions {
		if k, ok := m[a]; ok && k.usable() && k.reserved() == reservedNone {
			out[a] = k
		}
	}
	// Each pass puts one more action back to its default, so it ends.
	for clash := true; clash; {
		clash = false
		for i, a := range ShortcutActions {
			for _, b := range ShortcutActions[i+1:] {
				if out[a] != out[b] {
					continue
				}
				for _, x := range []string{b, a} {
					if out[x] != def[x] {
						out[x], clash = def[x], true
						break
					}
				}
			}
		}
	}
	return out
}

// ShortcutFor returns the key of action: the user's, or the default.
func (s *Settings) ShortcutFor(action string) KeyCombo {
	if k, ok := s.Shortcuts[action]; ok {
		return k
	}
	return DefaultShortcuts()[action]
}

// AgentTunnelCloseOptions are offered by settings; custom positive values survive.
var AgentTunnelCloseOptions = []time.Duration{time.Minute, 10 * time.Minute, time.Hour, 0}

const DefaultAgentTunnelCloseAfter = 10 * time.Minute
