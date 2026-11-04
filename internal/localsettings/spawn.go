package localsettings

import (
	"encoding/json"
	"slices"

	"phroura/internal/proto"
)

// SpawnPreset is one local launch preset, keyed by (Kind, Name).
type SpawnPreset struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Mode        string `json:"mode"`
	Command     string `json:"command"`
	Resume      string `json:"resume"`
	Description string `json:"description"`
	Level       string `json:"level,omitempty"`
}

func (p SpawnPreset) valid() bool {
	return proto.ValidSpawnName(p.Name) && proto.KnownAgent(p.Kind) &&
		(p.Mode == proto.SpawnModeExec || p.Mode == proto.SpawnModeTUI) && p.Command != "" && proto.ValidInputLine(p.Command) &&
		(p.Resume == "" || proto.ValidInputLine(p.Resume)) && (p.Level == "" || slices.Contains([]string{"auto", "confirm", "disabled"}, p.Level))
}
func presetKey(p SpawnPreset) string { return p.Kind + "/" + p.Name }
func decodePresets(raw json.RawMessage) []SpawnPreset {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return nil
	}
	out := []SpawnPreset{}
	for _, entry := range entries {
		var p SpawnPreset
		if json.Unmarshal(entry, &p) != nil || !p.valid() {
			continue
		}
		i := slices.IndexFunc(out, func(old SpawnPreset) bool { return presetKey(old) == presetKey(p) })
		if i >= 0 {
			out[i] = p
		} else {
			out = append(out, p)
		}
	}
	return out
}

// mergePresets keeps unknown fields on matching entries and preserves invalid
// or future entries verbatim. An absent list means no edits to local presets.
func mergePresets(fields object, presets []SpawnPreset) {
	if presets == nil {
		return
	}
	var original []json.RawMessage
	_ = json.Unmarshal(fields["presets"], &original)
	byKey := map[string]object{}
	out := []json.RawMessage{}
	for _, entry := range original {
		var p SpawnPreset
		if json.Unmarshal(entry, &p) != nil || !p.valid() {
			out = append(out, entry)
			continue
		}
		byKey[presetKey(p)] = obj(entry)
	}
	for _, p := range presets {
		if !p.valid() {
			continue
		}
		m := byKey[presetKey(p)]
		if m == nil {
			m = object{}
		}
		for k, v := range obj(raw(p)) {
			m[k] = v
		}
		if p.Level == "" {
			delete(m, "level")
		}
		out = append(out, raw(m))
	}
	fields["presets"] = raw(out)
}
