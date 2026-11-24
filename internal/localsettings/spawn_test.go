package localsettings

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSpawnPresetsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	file(t, path, `{"version":1,"future":true,"presets":[{"name":"impl","kind":"codex","mode":"exec","command":"local > out","resume":"local resume {id}","level":"auto","futureField":{"nested":1}},{"name":"impl","kind":"claude","mode":"exec","command":"other"},{"name":"broken","kind":"codex","mode":"invalid","command":"bad","keep":true},42]}`)
	s := openStore(t, path)
	v := s.Snapshot()
	if len(v.Presets) != 2 || v.Presets[0].Level != "auto" || v.Presets[0].Resume != "local resume {id}" {
		t.Fatal("valid presets lost or invalid preset accepted")
	}
	cloned := s.Snapshot()
	cloned.Presets[0].Command = "mutated"
	if s.Snapshot().Presets[0].Command == "mutated" || v.Equal(cloned) {
		t.Fatal("preset slices alias or equality ignores presets")
	}
	v.Presets[0].Command = "edited > out"
	s.Set(v)
	closeStore(t, s)
	fields := disk(t, path)
	var entries []object
	// Invalid scalar stays in the file; inspect raw entries individually.
	var raws []json.RawMessage
	_ = json.Unmarshal(fields["presets"], &raws)
	for _, raw := range raws {
		var entry object
		if json.Unmarshal(raw, &entry) == nil && entry != nil {
			entries = append(entries, entry)
		}
	}
	if len(raws) != 4 || string(fields["future"]) != "true" {
		t.Fatal("invalid or future settings disappeared")
	}
	found := false
	for _, entry := range entries {
		if string(entry["command"]) == `"edited > out"` {
			found = entry["futureField"] != nil
		}
	}
	if !found {
		t.Fatal("unknown preset field lost on edit")
	}
	reopened := openStore(t, path)
	if len(reopened.Snapshot().Presets) != 2 {
		t.Fatal("round trip changed preset count")
	}
	// Settings projections without an editor must preserve presets.
	reopened.Set(Snapshot{Quick: []string{}})
	closeStore(t, reopened)
	again := openStore(t, path)
	if len(again.Snapshot().Presets) != 2 {
		t.Fatal("unrelated settings save erased presets")
	}
}
func TestSpawnPresetValidation(t *testing.T) {
	for _, raw := range []string{
		`{"name":"bad name","kind":"codex","mode":"exec","command":"x"}`,
		`{"name":"x","kind":"unknown","mode":"exec","command":"x"}`,
		`{"name":"x","kind":"codex","mode":"exec","command":"x\ny"}`,
		`{"name":"x","kind":"codex","mode":"exec","command":"x","level":"input"}`,
		`{"name":"x","kind":"codex","mode":"exec","command":"x","resume":"x\ny"}`,
	} {
		if got := decodePresets(json.RawMessage("[" + raw + "]")); len(got) != 0 {
			t.Fatal("invalid preset accepted")
		}
	}
}

func TestSpawnStructuredAndClearedFields(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	file(t, name, `{"presets":[{"name":"a","kind":"claude","mode":"tui","command":"old","resume":"old {id}","description":"raw\ntext","base":"wrapper","model":"opus[1m]","effort":"high","tier":"fast","permission":"auto","system":"line\nnext","args":"--verbose","disabled":true,"split":"skip","level":"confirm","future":42},{"name":"raw","kind":"codex","mode":"exec","command":"unchanged > out","resume":"unchanged {id}","future":[true]},{"name":"future","kind":"claude","mode":"tui","model":"bad model","untouched":true}]}`)
	s := openStore(t, name)
	v := s.Snapshot()
	if len(v.Presets) != 2 || v.Presets[0].System != "line\nnext" || !v.Presets[0].Disabled {
		t.Fatal("structured fields lost")
	}
	rawEntry := v.Presets[1]
	s.Set(v)
	closeStore(t, s)
	s = openStore(t, name)
	if !s.Snapshot().Equal(v) {
		t.Fatal("structured round trip failed")
	}
	v.Presets[0] = SpawnPreset{Name: "a", Kind: "claude", Mode: "tui"}
	s.Set(v)
	closeStore(t, s)
	fields := disk(t, name)
	var entries []json.RawMessage
	_ = json.Unmarshal(fields["presets"], &entries)
	if len(entries) != 3 {
		t.Fatal("invalid entry lost")
	}
	for _, entry := range entries {
		m := obj(entry)
		switch string(m["name"]) {
		case `"a"`:
			if len(m) != 4 || string(m["future"]) != "42" {
				t.Fatalf("cleared keys retained: %s", entry)
			}
		case `"raw"`:
			var got SpawnPreset
			_ = json.Unmarshal(entry, &got)
			got.Origin = rawEntry.Origin
			if got != rawEntry || m["future"] == nil {
				t.Fatal("raw entry changed")
			}
		case `"future"`:
			if m["untouched"] == nil {
				t.Fatal("invalid entry changed")
			}
		}
	}
	s = openStore(t, name)
	s.Set(Snapshot{Presets: []SpawnPreset{}})
	closeStore(t, s)
	_ = json.Unmarshal(disk(t, name)["presets"], &entries)
	if len(entries) != 1 || obj(entries[0])["untouched"] == nil {
		t.Fatal("invalid entry not retained on clearing")
	}
	fields = object{}
	mergePresets(fields, []SpawnPreset{}, nil, nil)
	if fields["presets"] != nil {
		t.Fatal("empty presets key written")
	}
}

func TestSpawnStructuredValidation(t *testing.T) {
	base := SpawnPreset{Name: "worker", Kind: "claude", Mode: "tui"}
	for _, tc := range []struct {
		name  string
		edit  func(*SpawnPreset)
		valid bool
	}{
		{"empty", func(*SpawnPreset) {}, true},
		{"structured", func(p *SpawnPreset) {
			p.Base, p.Model, p.Effort, p.Tier, p.Permission, p.System, p.Args, p.Disabled, p.Split = "wrapper", "org/model@v:[1m]-x", "xhigh", "standard", "read-only", "多行\n正文", "--extra", true, "join"
		}, true},
		{"model128", func(p *SpawnPreset) { p.Model = strings.Repeat("m", 128) }, true},
		{"effort16", func(p *SpawnPreset) { p.Effort = strings.Repeat("a", 16) }, true},
		{"permission32", func(p *SpawnPreset) { p.Permission = strings.Repeat("a", 32) }, true},
		{"systemMax", func(p *SpawnPreset) { p.System = strings.Repeat("a", proto.MaxSpawnSystemBytes) }, true},
		{"descriptionUnchecked", func(p *SpawnPreset) { p.Description = "a\n\x00b" }, true},
		{"baseLine", func(p *SpawnPreset) { p.Base = "a\nb" }, false},
		{"argsLine", func(p *SpawnPreset) { p.Args = "a\tb" }, false},
		{"model129", func(p *SpawnPreset) { p.Model = strings.Repeat("m", 129) }, false},
		{"modelQuote", func(p *SpawnPreset) { p.Model = "a'b" }, false},
		{"modelSlash", func(p *SpawnPreset) { p.Model = `a\b` }, false},
		{"modelSpace", func(p *SpawnPreset) { p.Model = "a b" }, false},
		{"effort17", func(p *SpawnPreset) { p.Effort = strings.Repeat("a", 17) }, false},
		{"effortUpper", func(p *SpawnPreset) { p.Effort = "HIGH" }, false},
		{"permission33", func(p *SpawnPreset) { p.Permission = strings.Repeat("a", 33) }, false},
		{"permissionSpace", func(p *SpawnPreset) { p.Permission = "a b" }, false},
		{"tier", func(p *SpawnPreset) { p.Tier = "priority" }, false},
		{"tierUltrafast", func(p *SpawnPreset) { p.Tier = "ultrafast" }, true},
		{"split", func(p *SpawnPreset) { p.Split = "other" }, false},
		{"systemLong", func(p *SpawnPreset) { p.System = strings.Repeat("a", proto.MaxSpawnSystemBytes+1) }, false},
		{"systemNUL", func(p *SpawnPreset) { p.System = "a\x00b" }, false},
		{"systemUTF8", func(p *SpawnPreset) { p.System = string([]byte{0xff}) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			tc.edit(&p)
			if p.valid() != tc.valid {
				t.Fatalf("valid() = %v, want %v", p.valid(), tc.valid)
			}
			if tc.valid {
				fields := object{}
				mergePresets(fields, []SpawnPreset{p}, nil, nil)
				p.Origin = presetKey(p)
				if got := decodePresets(fields["presets"]); len(got) != 1 || got[0] != p {
					t.Fatal("structured round trip changed fields")
				}
			}
		})
	}
}

// Fields only a hand or a later version wrote stay with the preset they were on,
// however many saves later and whatever else changed; a new preset takes none,
// even under the key another has left. Every save merges from the file as opened.
func TestPresetRenameKeepsUnknownFields(t *testing.T) {
	entries := func(t *testing.T, path string) map[string]object {
		t.Helper()
		var raws []json.RawMessage
		if err := json.Unmarshal(disk(t, path)["presets"], &raws); err != nil {
			t.Fatal(err)
		}
		out := map[string]object{}
		for _, raw := range raws {
			var entry object
			if err := json.Unmarshal(raw, &entry); err != nil {
				t.Fatal(err)
			}
			var name string
			_ = json.Unmarshal(entry["name"], &name)
			out[name] = entry
		}
		return out
	}
	added := func(name string) SpawnPreset { return SpawnPreset{Name: name, Kind: "codex", Mode: "exec"} }
	const original = `{"presets":[{"name":"a","kind":"codex","mode":"exec","futureField":{"keep":true}},{"name":"other","kind":"claude","mode":"exec","futureField":{"keep":true}}]}`
	for _, tc := range []struct {
		name  string
		saves []func(*[]SpawnPreset)
		keeps []string
		fresh []string
	}{
		{"rename", []func(*[]SpawnPreset){func(p *[]SpawnPreset) { (*p)[0].Name = "b" }}, []string{"b"}, nil},
		{"rename, then a new one", []func(*[]SpawnPreset){
			func(p *[]SpawnPreset) { (*p)[0].Name = "b" },
			func(p *[]SpawnPreset) { *p = append(*p, added("c")) },
		}, []string{"b"}, []string{"c"}},
		{"renamed twice", []func(*[]SpawnPreset){
			func(p *[]SpawnPreset) { (*p)[0].Name = "b" },
			func(p *[]SpawnPreset) { (*p)[0].Name = "c" },
		}, []string{"c"}, nil},
		{"a new one under the old name", []func(*[]SpawnPreset){func(p *[]SpawnPreset) {
			(*p)[0].Name = "b"
			*p = append(*p, added("a"))
		}}, []string{"b"}, []string{"a"}},
		{"removed, and an unrelated one added", []func(*[]SpawnPreset){func(p *[]SpawnPreset) {
			*p = append((*p)[1:], added("b"))
		}}, nil, []string{"b"}},
		{"removed, then an unrelated one added", []func(*[]SpawnPreset){
			func(p *[]SpawnPreset) { *p = (*p)[1:] },
			func(p *[]SpawnPreset) { *p = append(*p, added("b")) },
		}, nil, []string{"b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			file(t, path, original)
			s := openStore(t, path)
			for _, save := range tc.saves {
				v := s.Snapshot()
				save(&v.Presets)
				s.Set(v)
			}
			closeStore(t, s)
			got := entries(t, path)
			for _, name := range append(tc.keeps, "other") {
				var field struct{ Keep bool }
				if json.Unmarshal(got[name]["futureField"], &field) != nil || !field.Keep {
					t.Errorf("%s lost its field: %v", name, got[name])
				}
			}
			for _, name := range tc.fresh {
				entry, ok := got[name]
				if _, has := entry["futureField"]; !ok || has {
					t.Errorf("%s took a field it should not have: %v", name, entry)
				}
			}
		})
	}
}
