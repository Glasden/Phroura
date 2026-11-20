package localsettings

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func serverLayer() Server {
	return Server{
		Agents:     map[string]Agent{"claude": {Command: Of("claude-wrap"), Roots: []string{"/srv/a"}}},
		Quick:      []string{"claude", "shell"},
		Presets:    []SpawnPreset{{Name: "impl", Kind: "codex", Mode: "tui", Base: "codex-sub", Level: "auto"}},
		Visibility: map[string][]string{"claude": {"codex/impl"}}, VisibilityKept: map[string][]string{"codex": {"codex/impl"}},
		Ignored: []int{5432}, Muted: []int{3000},
	}
}

func TestServersRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := openStore(t, path)
	layer := serverLayer()
	s.Set(Snapshot{Servers: map[string]Server{"ora1": layer, "ubuntu@b": {}}})
	want := s.Snapshot()
	closeStore(t, s)
	servers := obj(disk(t, path)["servers"])
	if len(servers) != 2 || compact(servers["ubuntu@b"]) != "{}" {
		t.Fatalf("servers on disk: %v", servers)
	}
	entry := obj(servers["ora1"])
	for _, k := range []string{"agents", "quick", "presets", "subagents", "ports"} {
		if _, ok := entry[k]; !ok {
			t.Fatalf("server entry lacks %q: %s", k, servers["ora1"])
		}
	}
	if sub := obj(entry["subagents"]); len(sub) != 2 {
		t.Fatalf("a server's subagents hold only the visibility lists: %s", entry["subagents"])
	}
	got := openStore(t, path).Snapshot()
	if !got.Equal(want) {
		t.Fatal("new server layers differ after reopening")
	}
	if !got.ServersRead || len(got.Servers) != 2 || !got.Servers["ora1"].Equal(Server{
		Agents: layer.Agents, Quick: layer.Quick, Presets: withOrigin(layer.Presets),
		Visibility: layer.Visibility, VisibilityKept: layer.VisibilityKept, Ignored: layer.Ignored, Muted: layer.Muted,
	}) {
		t.Fatalf("read back: %+v", got.Servers)
	}
	if b, ok := got.Servers["ubuntu@b"]; !ok || !b.Equal(Server{Agents: map[string]Agent{}}) {
		t.Fatalf("an empty server is kept as given the defaults: %+v", b)
	}
	if got.Agents["claude"].Command.Present || got.Quick != nil || got.Ports.Muted != nil {
		t.Fatal("a server's layer leaked into the top level")
	}
}

func withOrigin(presets []SpawnPreset) []SpawnPreset {
	out := make([]SpawnPreset, len(presets))
	for i, p := range presets {
		p.Origin = presetKey(p)
		out[i] = p
	}
	return out
}

func TestServersPresenceAndMigrationMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"version":1,"quick":["shell"]}`)
	s := openStore(t, path)
	if v := s.Snapshot(); v.ServersRead || v.Servers != nil {
		t.Fatal("a file without servers was read as having them")
	}
	v := s.Snapshot()
	v.Appearance.Language = Of("en")
	s.Set(v)
	closeStore(t, s)
	if _, ok := disk(t, path)["servers"]; ok {
		t.Fatal("servers written before anything asked for them")
	}
	s = openStore(t, path)
	v = s.Snapshot()
	v.ServersRead = true
	s.Set(v)
	closeStore(t, s)
	if got := compact(disk(t, path)["servers"]); got != "{}" {
		t.Fatalf("the copy's mark: %q", got)
	}
	if v := openStore(t, path).Snapshot(); !v.ServersRead || len(v.Servers) != 0 {
		t.Fatal("an empty servers object is still read as present")
	}
}

func TestServersKeepWhatTheyAreNotGiven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"version":1,"servers":{
		"a":{"quick":["claude"],"future":1,"ports":{"muted":[80],"next":true}},
		"b":{"quick":["codex"]},
		"bad key":{"quick":["pi"]},
		"c":[1]}}`)
	s := openStore(t, path)
	v := s.Snapshot()
	if _, ok := v.Servers["bad key"]; ok || len(v.Servers) != 2 {
		t.Fatalf("servers read: %v", v.Servers)
	}
	v.Servers = map[string]Server{"a": {Quick: []string{"shell"}}}
	s.Set(v)
	if got := s.Snapshot().Servers; len(got["b"].Quick) != 1 || got["b"].Quick[0] != "codex" {
		t.Fatalf("a server not given changed: %+v", got["b"])
	}
	closeStore(t, s)
	servers := obj(disk(t, path)["servers"])
	a := obj(servers["a"])
	if compact(a["future"]) != "1" || compact(a["quick"]) != `["shell"]` || compact(obj(a["ports"])["next"]) != "true" {
		t.Fatalf("unknown fields of an entry: %s", servers["a"])
	}
	if _, ok := obj(a["ports"])["muted"]; ok {
		t.Fatal("an absent list stayed")
	}
	if compact(obj(servers["bad key"])["quick"]) != `["pi"]` || compact(servers["c"]) != "[1]" {
		t.Fatal("entries it cannot read were not kept as they were")
	}
}

func TestServersKeepUnchangedEntryBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const unchanged = `{"ports": { "muted": [3000, 3000] },
  "agents":{"newkind" : ["future",  true]},"presets":[]}`
	const future = `{"z": [ 1,  2 ], "a": "\u003c"}`
	file(t, path, `{"servers":{"a":{"quick":["claude"],"future":`+future+`},"b":`+unchanged+`}}`)
	s := openStore(t, path)
	v := s.Snapshot()
	v.Servers["a"] = Server{Quick: []string{"shell"}}
	s.Set(v) // B is included in the update and is equal to its saved value.
	closeStore(t, s)

	entries := obj(disk(t, path)["servers"])
	if got := string(entries["b"]); got != unchanged {
		t.Errorf("unchanged server bytes = %q, want %q", got, unchanged)
	}
	a := obj(entries["a"])
	if got := string(a["future"]); got != future {
		t.Errorf("unknown field bytes = %q, want %q", got, future)
	}
	if !sameJSON(a["quick"], json.RawMessage(`["shell"]`)) {
		t.Fatalf("edited quick list = %s", a["quick"])
	}
}

func TestAgentsKeepNonObjectKinds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const agents = `{"claude":{"command":"old"},"future":[ "next",  2 ],"nullKind":null,"scalarKind":42}`
	file(t, path, `{"agents":`+agents+`,"servers":{"a":{"agents":`+agents+`}}}`)
	s := openStore(t, path)
	want := s.Snapshot()
	for _, got := range []map[string]Agent{want.Agents, want.Servers["a"].Agents} {
		if len(got) != 1 || got["claude"].Command != Of("old") {
			t.Fatalf("read non-object agent settings: %+v", got)
		}
	}

	// Given a value, a kind takes it in place of what was no object; given
	// none, what was there stays.
	updates := map[string]Agent{"claude": {Command: Of("new")}, "nullKind": {Command: Of("set")}, "scalarKind": {}}
	s.Set(Snapshot{Agents: updates, Servers: map[string]Server{"a": {Agents: updates}}})
	want = s.Snapshot()
	closeStore(t, s)
	fields := disk(t, path)
	entry := obj(obj(fields["servers"])["a"])
	for _, got := range []object{obj(fields["agents"]), obj(entry["agents"])} {
		original := obj(json.RawMessage(agents))
		for _, kind := range []string{"future", "scalarKind"} {
			if !bytes.Equal(got[kind], original[kind]) {
				t.Errorf("%s bytes = %q, want %q", kind, got[kind], original[kind])
			}
		}
		if string(obj(got["nullKind"])["command"]) != `"set"` {
			t.Fatalf("a value given for a kind that was null was not written: %s", got["nullKind"])
		}
		if string(obj(got["claude"])["command"]) != `"new"` {
			t.Fatalf("agent command was not updated: %s", got["claude"])
		}
	}
	if !openStore(t, path).Snapshot().Equal(want) {
		t.Fatal("agent settings differ after reopening")
	}
}

func TestSetKeepsOmittedAgentKinds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"agents":{"claude":{"command":"top-old"}},"servers":{"a":{"agents":{"claude":{"command":"server-old"}}}}}`)
	s := openStore(t, path)
	s.Set(Snapshot{
		Agents:  map[string]Agent{"codex": {Command: Of("top-new")}},
		Servers: map[string]Server{"a": {Agents: map[string]Agent{"codex": {Command: Of("server-new")}}}},
	})
	s.Set(Snapshot{Servers: map[string]Server{"a": {Quick: []string{"shell"}}}})
	want := s.Snapshot()
	if want.Agents["claude"].Command != Of("top-old") || want.Agents["codex"].Command != Of("top-new") {
		t.Fatalf("top-level snapshot lost omitted agents: %+v", want.Agents)
	}
	a := want.Servers["a"]
	if a.Agents["claude"].Command != Of("server-old") || a.Agents["codex"].Command != Of("server-new") {
		t.Fatalf("server snapshot lost omitted agents: %+v", a.Agents)
	}
	closeStore(t, s)
	if !openStore(t, path).Snapshot().Equal(want) {
		t.Fatal("snapshot differs after reopening")
	}
}

func TestServersKeepExplicitEmptyLists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const empty = `{"quick":[],"presets":[],"ports":{"ignored":[],"muted":[]},"agents":{"claude":{"roots":[]}}}`
	file(t, path, `{"servers":{"a":{"quick":["claude"]},"b":`+empty+`}}`)
	s := openStore(t, path)
	check := func(s *Store) Server {
		t.Helper()
		b := s.Snapshot().Servers["b"]
		if !b.Equal(Server{
			Agents: map[string]Agent{"claude": {Command: b.Agents["claude"].Command, Roots: []string{}}},
			Quick:  []string{}, Presets: []SpawnPreset{}, Ignored: []int{}, Muted: []int{},
		}) {
			t.Fatalf("explicit empty lists lost: %+v", b)
		}
		return b
	}
	original := check(s)
	s.Set(Snapshot{Servers: map[string]Server{"a": {Quick: []string{"shell"}}}})
	want := s.Snapshot()
	closeStore(t, s)
	s = openStore(t, path)
	if !s.Snapshot().Equal(want) || !check(s).Equal(original) {
		t.Fatal("changing a different server changed the empty lists")
	}

	b := check(s)
	b.Agents["claude"] = Agent{Command: Of("wrapper"), Roots: []string{}}
	s.Set(Snapshot{Servers: map[string]Server{"b": b}})
	want = s.Snapshot()
	closeStore(t, s)
	s = openStore(t, path)
	if !s.Snapshot().Equal(want) || !check(s).Equal(b) {
		t.Fatal("rewriting the server changed the empty lists")
	}

	s.Set(Snapshot{Servers: map[string]Server{"a": {Presets: []SpawnPreset{}}}})
	want = s.Snapshot()
	closeStore(t, s)
	got := openStore(t, path).Snapshot()
	if !got.Equal(want) || got.Servers["a"].Presets == nil || len(got.Servers["a"].Presets) != 0 {
		t.Fatal("writing a new empty presets list lost its presence")
	}
}

func TestServerPresetsNilKeepsThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := openStore(t, path)
	s.Set(Snapshot{Servers: map[string]Server{"a": serverLayer()}})
	s.Set(Snapshot{Servers: map[string]Server{"a": {Quick: []string{}}}})
	got := s.Snapshot().Servers["a"]
	if len(got.Presets) != 1 || got.Quick == nil || len(got.Quick) != 0 {
		t.Fatalf("nil presets are no edit, [] quick clears: %+v", got)
	}
}

func TestServerPresetRenamePreservesOriginAcrossSets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const future = `{"values": [ true,  1 ]}`
	file(t, path, `{"servers":{"a":{"presets":[{"kind":"codex","mode":"exec","name":"old","future":`+future+`}]}}}`)
	s := openStore(t, path)
	for _, name := range []string{"new", "newer"} {
		v := s.Snapshot()
		v.Servers["a"].Presets[0].Name = name
		s.Set(v)
	}
	want := s.Snapshot()
	closeStore(t, s)
	fields := obj(obj(disk(t, path)["servers"])["a"])
	var entries []object
	if err := json.Unmarshal(fields["presets"], &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || string(entries[0]["name"]) != `"newer"` || string(entries[0]["future"]) != future {
		t.Fatalf("renamed preset lost its unknown fields: %s", fields["presets"])
	}
	if !openStore(t, path).Snapshot().Equal(want) {
		t.Fatal("renamed preset differs after reopening")
	}
}

func TestTopServer(t *testing.T) {
	var v Snapshot
	layer := serverLayer()
	v.SetTopServer(layer)
	layer.Quick[0] = "mutated"
	if v.Quick[0] != "claude" || v.Subagents.Visibility["claude"][0] != "codex/impl" || v.Ports.Muted[0] != 3000 {
		t.Fatalf("SetTopServer: %+v", v)
	}
	if !v.TopServer().Equal(serverLayer()) {
		t.Fatal("TopServer is not what SetTopServer put")
	}
	got := v.TopServer()
	got.Agents["claude"] = Agent{}
	if v.Agents["claude"].Command.V != "claude-wrap" {
		t.Fatal("TopServer shares its maps")
	}
}

func TestValidServerKey(t *testing.T) {
	for k, want := range map[string]bool{"ora1": true, "ubuntu@host:2222": true, "": false, "a b": false, "a\nb": false, string([]byte{0xff}): false} {
		if ValidServerKey(k) != want {
			t.Errorf("ValidServerKey(%q) != %v", k, want)
		}
	}
	var long [256]byte
	for i := range long {
		long[i] = 'a'
	}
	if ValidServerKey(string(long[:])) {
		t.Error("a key past 255 bytes")
	}
}

func compact(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}

// Two presets alike but for their names and unknown fields swap names: each
// unknown field goes with the preset it was read with, at the top level and
// in a server's layer.
func TestPresetSwapKeepsUnknownFieldsWithTheirPreset(t *testing.T) {
	const presets = `[{"kind":"codex","mode":"exec","name":"a","future":1},{"kind":"codex","mode":"exec","name":"b","future":2}]`
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"presets":`+presets+`,"servers":{"s":{"presets":`+presets+`}}}`)
	s := openStore(t, path)
	v := s.Snapshot()
	swap := func(p []SpawnPreset) []SpawnPreset {
		p = slices.Clone(p)
		p[0].Name, p[1].Name = "b", "a"
		p[0], p[1] = p[1], p[0]
		return p
	}
	v.Presets = swap(v.Presets)
	layer := v.Servers["s"]
	layer.Presets = swap(layer.Presets)
	v.Servers = map[string]Server{"s": layer}
	s.Set(v)
	// Changed again after the swap, from the snapshot: the identities hold.
	v = s.Snapshot()
	v.Presets[0].Description = "changed"
	layer = v.Servers["s"]
	layer.Presets[0].Description = "changed"
	v.Servers = map[string]Server{"s": layer}
	s.Set(v)
	closeStore(t, s)
	fields := disk(t, path)
	for _, raw := range []json.RawMessage{fields["presets"], obj(obj(fields["servers"])["s"])["presets"]} {
		var entries []object
		if err := json.Unmarshal(raw, &entries); err != nil {
			t.Fatal(err)
		}
		future := map[string]string{}
		for _, e := range entries {
			future[string(e["name"])] = string(e["future"])
		}
		if future[`"a"`] != "2" || future[`"b"`] != "1" {
			t.Fatalf("unknown fields after the swap: %s", raw)
		}
	}
}

// A preset's identity across saves made from the snapshot, at the top level
// and in a server's layer: renamed, then changed with no origin given; two
// swapped and swapped back; renamed while a new one takes the old name.
func TestPresetIdentityAcrossSaves(t *testing.T) {
	type step func(p []SpawnPreset) []SpawnPreset
	for _, tc := range []struct {
		name    string
		presets string
		steps   []step
		want    map[string]string // future by name; "" for none
	}{
		{"renamed, then no origin", `[{"kind":"codex","mode":"exec","name":"a","future":1}]`, []step{
			func(p []SpawnPreset) []SpawnPreset { p[0].Name = "c"; return p },
			func(p []SpawnPreset) []SpawnPreset { p[0].Description, p[0].Origin = "changed", ""; return p },
		}, map[string]string{"c": "1"}},
		{"swapped", `[{"kind":"codex","mode":"exec","name":"a","future":1},{"kind":"codex","mode":"exec","name":"b","future":2}]`, []step{
			func(p []SpawnPreset) []SpawnPreset {
				p[0].Name, p[1].Name = "b", "a"
				p[0], p[1] = p[1], p[0]
				return p
			},
		}, map[string]string{"a": "2", "b": "1"}},
		{"removed and written, then a new one under its name", `[{"kind":"codex","mode":"exec","name":"a","future":1}]`, []step{
			func(p []SpawnPreset) []SpawnPreset { return p[:0] },
			func(p []SpawnPreset) []SpawnPreset {
				return append(p, SpawnPreset{Kind: "codex", Mode: "exec", Name: "a"})
			},
		}, map[string]string{"a": ""}},
		{"renamed with a new one under the old name, then removed", `[{"kind":"codex","mode":"exec","name":"a","future":1}]`, []step{
			func(p []SpawnPreset) []SpawnPreset {
				p[0].Name = "c"
				return append(p, SpawnPreset{Kind: "codex", Mode: "exec", Name: "a"})
			},
			func(p []SpawnPreset) []SpawnPreset {
				return slices.DeleteFunc(p, func(p SpawnPreset) bool { return p.Name == "c" })
			},
		}, map[string]string{"a": ""}},
		{"renamed back, a new one under the name it left", `[{"kind":"codex","mode":"exec","name":"a","future":1}]`, []step{
			func(p []SpawnPreset) []SpawnPreset { p[0].Name = "c"; return p },
			func(p []SpawnPreset) []SpawnPreset {
				p[0].Name = "a"
				// First in the list: an identity goes to the first that has
				// it, so only its being given keeps it from this one.
				return append([]SpawnPreset{{Kind: "codex", Mode: "exec", Name: "c"}}, p...)
			},
		}, map[string]string{"a": "1", "c": ""}},
		{"swapped back", `[{"kind":"codex","mode":"exec","name":"a","future":1},{"kind":"codex","mode":"exec","name":"b","future":2}]`, []step{
			func(p []SpawnPreset) []SpawnPreset {
				p[0].Name, p[1].Name = "b", "a"
				p[0], p[1] = p[1], p[0]
				return p
			},
			func(p []SpawnPreset) []SpawnPreset {
				p[0].Name, p[1].Name = "b", "a"
				p[0], p[1] = p[1], p[0]
				return p
			},
		}, map[string]string{"a": "1", "b": "2"}},
		{"renamed, new under the old name", `[{"kind":"codex","mode":"exec","name":"a","future":1}]`, []step{
			func(p []SpawnPreset) []SpawnPreset {
				p[0].Name = "c"
				return append(p, SpawnPreset{Kind: "codex", Mode: "exec", Name: "a"})
			},
			func(p []SpawnPreset) []SpawnPreset {
				for i := range p {
					if p[i].Name == "a" {
						p[i].Description = "changed"
					}
				}
				return p
			},
		}, map[string]string{"c": "1", "a": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			file(t, path, `{"presets":`+tc.presets+`,"servers":{"s":{"presets":`+tc.presets+`}}}`)
			s := openStore(t, path)
			for _, step := range tc.steps {
				v := s.Snapshot()
				v.Presets = step(slices.Clone(v.Presets))
				layer := v.Servers["s"]
				layer.Presets = step(slices.Clone(layer.Presets))
				v.Servers = map[string]Server{"s": layer}
				s.Set(v)
			}
			closeStore(t, s)
			fields := disk(t, path)
			for _, raw := range []json.RawMessage{fields["presets"], obj(obj(fields["servers"])["s"])["presets"]} {
				var entries []object
				if err := json.Unmarshal(raw, &entries); err != nil {
					t.Fatal(err)
				}
				got := map[string]string{}
				for _, e := range entries {
					var name string
					_ = json.Unmarshal(e["name"], &name)
					got[name] = string(e["future"])
				}
				for name, want := range tc.want {
					if got[name] != want {
						t.Errorf("%s: future %q, want %q (%s)", name, got[name], want, raw)
					}
				}
			}
		})
	}
}

// A Set that changes nothing writes nothing.
func TestSetUnchangedDoesNotWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"version":1,"presets":[{"kind":"codex","mode":"exec","name":"a","future":1}],"servers":{"s":{"agents":{"claude":{"command":"x"}}}}}`)
	s := openStore(t, path)
	s.Set(s.Snapshot())
	s.mu.Lock()
	dirty := s.dirty
	s.mu.Unlock()
	if dirty {
		t.Fatal("an unchanged Set is waiting to be written")
	}
	closeStore(t, s)
}

// What Set takes of the identities given: a preset that is not written
// takes none, and one the file did not have when opened is no identity.
func TestSetOriginsGiven(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	const presets = `[{"kind":"codex","mode":"exec","name":"a","future":1}]`
	file(t, path, `{"presets":`+presets+`,"servers":{"s":{"presets":`+presets+`}}}`)
	s := openStore(t, path)
	edit := func(p []SpawnPreset) []SpawnPreset {
		p = slices.Clone(p)
		p[0].Description = "changed"
		bad := SpawnPreset{Kind: "codex", Mode: "invalid", Name: "c", Origin: "codex/a"}
		ghost := SpawnPreset{Kind: "codex", Mode: "exec", Name: "b", Origin: "codex/not-in-file"}
		return append([]SpawnPreset{bad, ghost}, p...)
	}
	v := s.Snapshot()
	v.Presets = edit(v.Presets)
	v.Servers = map[string]Server{"s": {Presets: edit(v.Servers["s"].Presets)}}
	s.Set(v)
	for _, list := range [][]SpawnPreset{s.Snapshot().Presets, s.Snapshot().Servers["s"].Presets} {
		for _, p := range list {
			if want := map[string]string{"a": "codex/a", "b": ""}[p.Name]; p.Origin != want {
				t.Errorf("%s has identity %q, want %q", p.Name, p.Origin, want)
			}
		}
	}
	closeStore(t, s)
	fields := disk(t, path)
	for _, raw := range []json.RawMessage{fields["presets"], obj(obj(fields["servers"])["s"])["presets"]} {
		if !strings.Contains(string(raw), `"future"`) {
			t.Errorf("a lost its field: %s", raw)
		}
	}
}
