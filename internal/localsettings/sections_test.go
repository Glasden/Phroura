package localsettings

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sectionsJSON = `{
	"version":1,
	"general":{"connectLastHost":true,"closeAction":"tray","autoCollapseRight":true,"autoSplit":"grid","reconnect":{"auto":true,"maxIntervalSeconds":30,"giveUp":"30m"}},
	"permissions":{"preview.open":"confirm","future.method":"disabled"},
	"notifications":{"sessionWaiting":true,"turnEnd":false,"pendingRequests":false,"merge":true,"subagentTurnEnd":true},
	"ports":{"agentTunnelCloseSeconds":60},
	"shortcuts":{"toggleLeft":"Ctrl+Shift+B","Future2":"Alt+F"},
	"preview":{"autoBrowse":false,"autoChanges":false,"wrap":true,"autoZoomImage":true,"browseTree":false,"diffTree":false},
	"chat":{"contextRing":"compact","changeSummary":false,"readImages":true,"openInChat":true,"agentCards":"hidden","delegationCards":"full"},
 "subagents":{"enabled":false,"visibility":{"claude":[],"codex":["claude/default"]},"hideFooter":{"codex":true},"systemPrompt":"common","maxRunning":4,"autoClose":"15m"}
}`

func sectionOverrides() Snapshot {
	return Snapshot{
		Subagents:     Subagents{Enabled: Of(false), Visibility: map[string][]string{"claude": {}, "codex": {"claude/default"}}, HideFooter: map[string]bool{"codex": true}, SystemPrompt: Of("common"), MaxRunning: Of(4), AutoClose: Of("15m")},
		General:       General{ConnectLastHost: Of(true), CloseAction: Of("tray"), AutoCollapseRight: Of(true), AutoSplit: Of("grid"), AutoReconnect: Of(true), MaxIntervalSeconds: Of(30), GiveUp: Of("30m")},
		Permissions:   map[string]Value[string]{"preview.open": Of("confirm"), "future.method": Of("disabled")},
		Notifications: Notifications{SessionWaiting: Of(true), TurnEnd: Of(false), PendingRequests: Of(false), Merge: Of(true), SubagentTurnEnd: Of(true)},
		Ports:         Ports{AgentTunnelCloseSeconds: Of(60)},
		Shortcuts:     map[string]Value[string]{"toggleLeft": Of("Ctrl+Shift+B"), "Future2": Of("Alt+F")},
		Preview:       Preview{AutoBrowse: Of(false), AutoChanges: Of(false), Wrap: Of(true), AutoZoomImage: Of(true), BrowseTree: Of(false), DiffTree: Of(false)},
		Chat:          Chat{ContextRing: Of("compact"), ChangeSummary: Of(false), ReadImages: Of(true), OpenInChat: Of(true), AgentCards: Of("hidden"), DelegationCards: Of("full")},
	}
}

func TestSectionsReadWriteAndOwnership(t *testing.T) {
	for _, fromDisk := range []bool{false, true} {
		name := filepath.Join(t.TempDir(), "settings.json")
		if fromDisk {
			file(t, name, sectionsJSON)
		}
		s := openStore(t, name)
		want := sectionOverrides()
		if fromDisk && !s.Snapshot().Equal(want) {
			t.Fatal("new sections decoded incorrectly")
		}
		v := sectionOverrides()
		s.Set(v)
		v.Permissions["preview.open"] = Of("auto")
		v.Shortcuts["toggleLeft"] = Of("mutated")
		copy := s.Snapshot()
		if !copy.Equal(want) {
			t.Fatal("Set retained caller-owned data")
		}
		copy.Permissions["preview.open"] = Of("auto")
		copy.Shortcuts["toggleLeft"] = Of("mutated")
		if !s.Snapshot().Equal(want) {
			t.Fatal("Snapshot exposed internal data")
		}
		closeStore(t, s)
		if !sameJSON(raw(disk(t, name)), json.RawMessage(sectionsJSON)) {
			t.Fatal("new sections encoded incorrectly")
		}
		if !openStore(t, name).Snapshot().Equal(want) {
			t.Fatal("new sections did not round trip")
		}
	}
}

func TestInvalidSectionValuesAreAbsent(t *testing.T) {
	for _, data := range []string{
		`{"general":null,"permissions":[],"notifications":42,"ports":false,"shortcuts":"bad"}`,
		`{"general":{"connectLastHost":"true","closeAction":"minimize","autoCollapseRight":"true","autoSplit":"left","reconnect":{"auto":null,"maxIntervalSeconds":4,"giveUp":"1h"}},"notifications":{"sessionWaiting":0,"pendingRequests":[],"merge":"true"},"ports":{"prompt":null,"ignored":null,"muted":42}}`,
		`{"general":{"connectLastHost":null,"closeAction":[],"reconnect":{"auto":1,"maxIntervalSeconds":301,"giveUp":30}},"notifications":{"sessionWaiting":null,"pendingRequests":"false","merge":{}},"ports":{"prompt":0,"ignored":{},"muted":"5173"}}`,
		`{"general":{"reconnect":{"maxIntervalSeconds":30.5,"giveUp":null}}}`,
		`{"general":{"reconnect":[]}}`,
		`{"chat":{"contextRing":"half"}}`, `{"chat":{"openInChat":"true"}}`, `{"chat":{"delegationCards":"hidden"}}`, `{"chat":{"agentCards":"some"}}`, `{"chat":{"contextRing":1}}`, `{"chat":[]}`,
		`{"permissions":{"preview.open":"input","tunnel.open":null,"notify":true},"shortcuts":{"toggleLeft":"","toggleRight":42,"toggleOther":null}}`,
		`{"shortcuts":{"toggleLeft":"` + strings.Repeat("界", 65) + `"}}`,
	} {
		name := filepath.Join(t.TempDir(), "settings.json")
		file(t, name, data)
		s := openStore(t, name)
		if !s.Snapshot().Equal(Snapshot{}) {
			t.Fatalf("invalid values were not absent: %s", data)
		}
	}
}

func TestChatBarSettingsStorage(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"chat":{"bar":{"left":["turn","future-item",null,23,"","with space"],"right":["ring"],"future":{"x":1}},"future":true}}`)
	s := openStore(t, name)
	v := s.Snapshot()
	if !v.Chat.Bar.Present || !slices.Equal(v.Chat.Bar.Left, []string{"turn", "future-item"}) || !slices.Equal(v.Chat.Bar.Right, []string{"ring"}) {
		t.Fatalf("decoded bar: %+v", v.Chat.Bar)
	}
	v.Chat.Bar.Left = []string{"ttft"}
	s.Set(v)
	v.Chat.Bar.Left[0], v.Chat.Bar.Right[0] = "mutated", "mutated"
	clone := s.Snapshot()
	clone.Chat.Bar.Left[0], clone.Chat.Bar.Right[0] = "mutated", "mutated"
	closeStore(t, s)
	if got := obj(disk(t, name)["chat"]); !sameJSON(raw(got), json.RawMessage(`{"bar":{"left":["ttft"],"right":["ring"],"future":{"x":1}},"future":true}`)) {
		t.Fatalf("updated chat: %s", raw(got))
	}
	s = openStore(t, name)
	bar := s.Snapshot().Chat.Bar
	if !bar.Present || !slices.Equal(bar.Left, []string{"ttft"}) || !slices.Equal(bar.Right, []string{"ring"}) {
		t.Fatalf("round-tripped bar: %+v", bar)
	}
	s.Set(Snapshot{})
	closeStore(t, s)
	if got := obj(disk(t, name)["chat"]); !sameJSON(raw(got), json.RawMessage(`{"bar":{"future":{"x":1}},"future":true}`)) {
		t.Fatalf("reset removed unknown data: %s", raw(got))
	}
}

func TestPreviewOpenInStorage(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"preview":{"openIn":"unknown","future":true}}`)
	s := openStore(t, name)
	v := s.Snapshot()
	if v.Preview.OpenIn.Present {
		t.Fatal("accepted an unknown open location")
	}
	for _, where := range []string{"ask", "right", "center"} {
		v.Preview.OpenIn = Of(where)
		s.Set(v)
		closeStore(t, s)
		s = openStore(t, name)
		if got := s.Snapshot().Preview.OpenIn; got != v.Preview.OpenIn {
			t.Fatalf("reopened with %+v, want %q", got, where)
		}
	}
	v.Preview.OpenIn = Value[string]{}
	s.Set(v)
	closeStore(t, s)
	if got := obj(disk(t, name)["preview"]); !sameJSON(raw(got), json.RawMessage(`{"future":true}`)) {
		t.Fatalf("reset: %s", raw(got))
	}
}

func TestChatBarSettingsEmptyAndDefault(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	s := openStore(t, name)
	s.Set(Snapshot{Chat: Chat{Bar: ChatBar{Present: true, Left: []string{}, Right: []string{}}}})
	closeStore(t, s)
	if got := obj(disk(t, name)["chat"])["bar"]; !sameJSON(got, json.RawMessage(`{"left":[],"right":[]}`)) {
		t.Fatalf("empty bar on disk: %s", got)
	}
	s = openStore(t, name)
	bar := s.Snapshot().Chat.Bar
	if !bar.Present || bar.Left == nil || bar.Right == nil || len(bar.Left)+len(bar.Right) != 0 {
		t.Fatalf("empty bar decoded as %+v", bar)
	}
	s.Set(Snapshot{})
	closeStore(t, s)
	if _, present := obj(disk(t, name)["chat"])["bar"]; present {
		t.Fatal("default bar was written")
	}
}

func TestChatBarSettingsInvalidShape(t *testing.T) {
	for _, value := range []string{`null`, `false`, `[]`, `{}`, `{"right":[]}`, `{"left":[]}`, `{"left":null,"right":[]}`, `{"left":[],"right":{}}`} {
		t.Run(value, func(t *testing.T) {
			got := decode(obj(json.RawMessage(`{"chat":{"bar":` + value + `,"contextRing":"compact"}}`))).Chat
			if got.Bar.Present || got.ContextRing != Of("compact") {
				t.Fatalf("invalid bar affected settings: %+v", got)
			}
		})
	}
}

func TestSectionValidationBoundaries(t *testing.T) {
	for _, giveUp := range []string{"5m", "30m", "2h", "never"} {
		for _, interval := range []int{5, 300} {
			name := filepath.Join(t.TempDir(), "settings.json")
			v := Snapshot{General: General{MaxIntervalSeconds: Of(interval), GiveUp: Of(giveUp)}}
			s := openStore(t, name)
			s.Set(v)
			closeStore(t, s)
			if !openStore(t, name).Snapshot().Equal(v) {
				t.Fatal("valid reconnect boundary lost")
			}
		}
	}
	name := filepath.Join(t.TempDir(), "settings.json")
	pkey, skey, shortcut := "a"+strings.Repeat(".", 63), "A"+strings.Repeat("9", 63), strings.Repeat("界", 64)
	file(t, name, string(raw(map[string]any{
		"permissions": map[string]any{pkey: "auto", "a": "disabled", pkey + ".": "auto", "Upper": "auto", "a1": "auto", "": "auto"},
		"shortcuts":   map[string]any{skey: shortcut, "a": "B", skey + "9": "B", "1key": "B", "key.name": "B", "": "B"},
	})))
	s := openStore(t, name)
	want := Snapshot{Permissions: map[string]Value[string]{pkey: Of("auto"), "a": Of("disabled")}, Shortcuts: map[string]Value[string]{skey: Of(shortcut), "a": Of("B")}}
	if !s.Snapshot().Equal(want) {
		t.Fatal("key or shortcut length boundaries decoded incorrectly")
	}
	s.Set(s.Snapshot())
	closeStore(t, s)
	if !openStore(t, name).Snapshot().Equal(want) {
		t.Fatal("key or shortcut length boundaries did not round trip")
	}
}

// The old port prompt and lists (ADR-0094) are neither read nor written:
// they stay as they are, at the top and under a server, through saves.
func TestOldPortSettingsStayUnread(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	const top = `{"prompt":false,"ignored":[3000],"muted":[5173],"agentTunnelCloseSeconds":60}`
	const server = `{"quick":["claude"],"ports":{"ignored":[5432],"muted":[80]}}`
	file(t, name, `{"ports":`+top+`,"servers":{"a":`+server+`}}`)
	s := openStore(t, name)
	v := s.Snapshot()
	if v.Ports != (Ports{AgentTunnelCloseSeconds: Of(60)}) {
		t.Fatalf("ports read: %+v", v.Ports)
	}
	v.Ports.AgentTunnelCloseSeconds = Of(120)
	v.Servers = map[string]Server{"a": {Quick: []string{"shell"}}}
	s.Set(v)
	closeStore(t, s)
	fields := disk(t, name)
	if want := `{"prompt":false,"ignored":[3000],"muted":[5173],"agentTunnelCloseSeconds":120}`; !sameJSON(fields["ports"], json.RawMessage(want)) {
		t.Fatalf("top ports: %s", fields["ports"])
	}
	a := obj(obj(fields["servers"])["a"])
	if compact(a["quick"]) != `["shell"]` || !sameJSON(a["ports"], json.RawMessage(`{"ignored":[5432],"muted":[80]}`)) {
		t.Fatalf("server entry: %s", obj(fields["servers"])["a"])
	}
}

func TestSectionsPreserveUnknownFieldsAndPartialMaps(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"future":[1,true],"general":{"connectLastHost":true,"future":[2],"reconnect":{"auto":false,"future":{"x":1}}},"notifications":{"merge":true,"future":[3]},"ports":{"prompt":true,"future":[4]},"permissions":{"preview.open":"auto","notify":"disabled","future.method":"confirm","Bad-key":{"keep":5}},"shortcuts":{"toggleLeft":"Ctrl+B","Future2":"Alt+F","bad-key":{"keep":6}}}`)
	s := openStore(t, name)
	s.Set(Snapshot{
		Permissions: map[string]Value[string]{"preview.open": Of("confirm"), "notify": {}, "Bad-key": Of("auto"), "new.method": Of("disabled")},
		Shortcuts:   map[string]Value[string]{"toggleLeft": {}, "bad-key": Of("B"), "newKey": Of("Ctrl+N")},
	})
	// A later partial update must retain earlier changes, including deletions.
	s.Set(Snapshot{Permissions: map[string]Value[string]{"other.method": Of("auto")}, Shortcuts: map[string]Value[string]{"otherKey": Of("Alt+O")}})
	closeStore(t, s)
	want := `{"version":1,"future":[1,true],"general":{"future":[2],"reconnect":{"future":{"x":1}}},"notifications":{"future":[3]},"ports":{"prompt":true,"future":[4]},"permissions":{"preview.open":"confirm","future.method":"confirm","Bad-key":{"keep":5},"new.method":"disabled","other.method":"auto"},"shortcuts":{"Future2":"Alt+F","bad-key":{"keep":6},"newKey":"Ctrl+N","otherKey":"Alt+O"}}`
	if !sameJSON(raw(disk(t, name)), json.RawMessage(want)) {
		t.Fatalf("unknown fields or partial updates lost: %s", raw(disk(t, name)))
	}
}

func TestDefaultSectionsAreOmitted(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	s := openStore(t, name)
	s.Set(Snapshot{Permissions: map[string]Value[string]{"preview.open": {}}, Shortcuts: map[string]Value[string]{"toggleLeft": {}}})
	closeStore(t, s)
	if len(disk(t, name)) != 1 {
		t.Fatal("empty sections written")
	}
	s = openStore(t, name)
	s.Set(sectionOverrides())
	closeStore(t, s)
	s = openStore(t, name)
	s.Set(Snapshot{Permissions: map[string]Value[string]{"preview.open": {}, "future.method": {}}, Shortcuts: map[string]Value[string]{"toggleLeft": {}, "Future2": {}}})
	closeStore(t, s)
	if len(disk(t, name)) != 1 {
		t.Fatal("reset sections retained")
	}
}

func TestEqualCoversNewSectionFields(t *testing.T) {
	for name, change := range map[string]func(*Snapshot){
		"subagentEnabled":    func(v *Snapshot) { v.Subagents.Enabled = Of(false) },
		"subagentVisibility": func(v *Snapshot) { v.Subagents.Visibility = map[string][]string{"claude": {}} },
		"subagentKept":       func(v *Snapshot) { v.Subagents.VisibilityKept = map[string][]string{"claude": {"codex/impl"}} },
		"subagentFooter":     func(v *Snapshot) { v.Subagents.HideFooter = map[string]bool{"codex": true} },
		"subagentSystem":     func(v *Snapshot) { v.Subagents.SystemPrompt = Of("common") },
		"subagentLimit":      func(v *Snapshot) { v.Subagents.MaxRunning = Of(4) },
		"subagentClose":      func(v *Snapshot) { v.Subagents.AutoClose = Of("5m") },
		"subagentEndedTabs":  func(v *Snapshot) { v.Subagents.CloseEndedTabs = Of(false) },
		"subagentUnattended": func(v *Snapshot) { v.Subagents.Unattended = Of(false) },
		"subagentQuiet":      func(v *Snapshot) { v.Subagents.QuietRemind = Of(false) },
		"connectLastHost":    func(v *Snapshot) { v.General.ConnectLastHost = Of(false) },
		"closeAction":        func(v *Snapshot) { v.General.CloseAction = Of("quit") },
		"autoCollapse":       func(v *Snapshot) { v.General.AutoCollapseRight = Of(true) },
		"autoSplit":          func(v *Snapshot) { v.General.AutoSplit = Of("overview") },
		"statusUsage":        func(v *Snapshot) { v.General.StatusUsage = Of(false) },
		"statusUsageItems":   func(v *Snapshot) { v.UsageItems = []string{} },
		"autoReconnect":      func(v *Snapshot) { v.General.AutoReconnect = Of(false) },
		"maxInterval":        func(v *Snapshot) { v.General.MaxIntervalSeconds = Of(30) },
		"giveUp":             func(v *Snapshot) { v.General.GiveUp = Of("never") },
		"permissions":        func(v *Snapshot) { v.Permissions = map[string]Value[string]{"notify": Of("auto")} },
		"sessionWaiting":     func(v *Snapshot) { v.Notifications.SessionWaiting = Of(false) },
		"turnEnd":            func(v *Snapshot) { v.Notifications.TurnEnd = Of(false) },
		"pendingRequests":    func(v *Snapshot) { v.Notifications.PendingRequests = Of(false) },
		"merge":              func(v *Snapshot) { v.Notifications.Merge = Of(false) },
		"subagentTurnEnd":    func(v *Snapshot) { v.Notifications.SubagentTurnEnd = Of(true) },
		"agentTunnelClose":   func(v *Snapshot) { v.Ports.AgentTunnelCloseSeconds = Of(60) },
		"shortcuts":          func(v *Snapshot) { v.Shortcuts = map[string]Value[string]{"toggleLeft": Of("Ctrl+B")} },
		"autoBrowse":         func(v *Snapshot) { v.Preview.AutoBrowse = Of(false) },
		"autoChanges":        func(v *Snapshot) { v.Preview.AutoChanges = Of(false) },
		"wrap":               func(v *Snapshot) { v.Preview.Wrap = Of(true) },
		"autoZoomImage":      func(v *Snapshot) { v.Preview.AutoZoomImage = Of(true) },
		"browseTree":         func(v *Snapshot) { v.Preview.BrowseTree = Of(false) },
		"diffTree":           func(v *Snapshot) { v.Preview.DiffTree = Of(false) },
		"openIn":             func(v *Snapshot) { v.Preview.OpenIn = Of("center") },
	} {
		t.Run(name, func(t *testing.T) {
			var zero, changed Snapshot
			change(&changed)
			if zero.Equal(changed) || changed.Equal(zero) || !changed.Equal(changed.clone()) {
				t.Fatal("Equal ignored a field or rejected a clone")
			}
		})
	}
}
