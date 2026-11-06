package localsettings

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
)

// SpawnPreset is one local launch preset, keyed by (Kind, Name).
type SpawnPreset struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Mode        string `json:"mode"`
	Command     string `json:"command,omitempty"`
	Resume      string `json:"resume,omitempty"`
	Description string `json:"description,omitempty"`
	Level       string `json:"level,omitempty"`
	Base        string `json:"base,omitempty"`
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Tier        string `json:"tier,omitempty"`
	Permission  string `json:"permission,omitempty"`
	System      string `json:"system,omitempty"`
	Args        string `json:"args,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	Split       string `json:"split,omitempty"`
	// Origin is the key this entry was read under, which a rename keeps: what only
	// a hand or a later version wrote in the file goes with it. Not stored.
	Origin string `json:"-"`
}

var presetModel = regexp.MustCompile(`^[A-Za-z0-9._:/@\[\]-]{1,128}$`)
var presetEffort = regexp.MustCompile(`^[a-z]{1,16}$`)
var presetPermission = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func validSystem(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && len(s) <= proto.MaxSpawnSystemBytes
}

func (p SpawnPreset) valid() bool {
	if !proto.ValidSpawnName(p.Name) || !proto.KnownAgent(p.Kind) ||
		(p.Mode != proto.SpawnModeExec && p.Mode != proto.SpawnModeTUI) ||
		!slices.Contains([]string{"", "auto", "confirm", "disabled"}, p.Level) {
		return false
	}
	for _, line := range []string{p.Command, p.Resume, p.Base, p.Args} {
		if line != "" && !proto.ValidInputLine(line) {
			return false
		}
	}
	return (p.Model == "" || presetModel.MatchString(p.Model)) &&
		(p.Effort == "" || presetEffort.MatchString(p.Effort)) &&
		(p.Permission == "" || presetPermission.MatchString(p.Permission)) &&
		slices.Contains([]string{"", "standard", "fast"}, p.Tier) &&
		slices.Contains([]string{"", "skip", "join"}, p.Split) && validSystem(p.System)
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
		p.Origin = presetKey(p)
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
	// An entry takes what was read under its origin; a new one under a key another
	// has left takes nothing of it.
	moved := map[string]bool{}
	for _, p := range presets {
		if p.Origin != "" && p.Origin != presetKey(p) {
			moved[p.Origin] = true
		}
	}
	for _, p := range presets {
		if !p.valid() {
			continue
		}
		from := p.Origin
		if from == "" && !moved[presetKey(p)] {
			from = presetKey(p)
		}
		m := byKey[from]
		if m == nil {
			m = object{}
		}
		for _, k := range []string{"command", "resume", "description", "level", "base", "model", "effort", "tier", "permission", "system", "args", "disabled", "split"} {
			delete(m, k)
		}
		for k, v := range obj(raw(p)) {
			m[k] = v
		}
		out = append(out, raw(m))
	}
	delete(fields, "presets")
	if len(out) > 0 {
		fields["presets"] = raw(out)
	}
}
