package localsettings

import (
	"encoding/json"
	"path/filepath"
	"testing"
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
		`{"name":"x","kind":"codex","mode":"exec","command":""}`,
		`{"name":"x","kind":"codex","mode":"exec","command":"x","level":"input"}`,
		`{"name":"x","kind":"codex","mode":"exec","command":"x","resume":"x\ny"}`,
	} {
		if got := decodePresets(json.RawMessage("[" + raw + "]")); len(got) != 0 {
			t.Fatal("invalid preset accepted")
		}
	}
}
