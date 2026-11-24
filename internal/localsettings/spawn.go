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
	return (p.Model == "" || proto.ValidPresetModel(p.Model)) &&
		(p.Effort == "" || proto.ValidPresetEffort(p.Effort)) &&
		(p.Permission == "" || presetPermission.MatchString(p.Permission)) &&
		slices.Contains([]string{"", "standard", "fast", "ultrafast"}, p.Tier) &&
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

func presetsEqual(a, b []SpawnPreset) bool {
	return (a == nil) == (b == nil) && slices.EqualFunc(a, b, func(a, b SpawnPreset) bool {
		a.Origin, b.Origin = "", ""
		return a == b
	})
}

// A preset's Origin, once Set has settled it, is its identity in the file
// as it was opened: the key of the entry whose unknown fields it carries,
// or "" for a new one, which carries none. A caller may leave it "" for a
// preset it edits under the same key: it keeps the identity that preset
// had. A rename must give it, or the renamed preset is a new one.

// presetKeys are the keys of the presets the file has in raw.
func presetKeys(raw json.RawMessage) map[string]bool {
	keys := map[string]bool{}
	for _, p := range decodePresets(raw) {
		keys[presetKey(p)] = true
	}
	return keys
}

// resolveOrigins is updates with each preset's identity settled: the one
// given; for one given none, the one the preset under its key had before,
// unless a preset in updates gives that identity itself. Only presets that
// will be written have one; it is one of opened, the keys the list had in
// the file as it was opened; and it goes to one preset at most, the first
// that has it.
func resolveOrigins(updates, previous []SpawnPreset, opened map[string]bool) []SpawnPreset {
	if updates == nil {
		return nil
	}
	out := slices.Clone(updates)
	given := map[string]bool{}
	for i, p := range out {
		switch {
		case !p.valid() || !opened[p.Origin]:
			out[i].Origin = ""
		case p.Origin != "":
			given[p.Origin] = true
		}
	}
	before := map[string]string{}
	for _, p := range previous {
		if p.valid() {
			before[presetKey(p)] = p.Origin
		}
	}
	for i, p := range out {
		if o := before[presetKey(p)]; p.Origin == "" && p.valid() && !given[o] {
			out[i].Origin = o
		}
	}
	held := map[string]bool{}
	for i, p := range out {
		if p.Origin != "" && held[p.Origin] {
			out[i].Origin = ""
		}
		held[p.Origin] = true
	}
	return out
}

// RebasePresets is presets taken from another server's layer, or the top
// level's, to be one server's: each takes the identity of own's preset under
// the same key, or none. Identities name entries of one list in the file;
// what is copied is the known fields (ADR-0086).
func RebasePresets(presets, own []SpawnPreset) []SpawnPreset {
	if presets == nil {
		return nil
	}
	origins := map[string]string{}
	for _, p := range own {
		origins[presetKey(p)] = p.Origin
	}
	out := slices.Clone(presets)
	for i, p := range out {
		out[i].Origin = origins[presetKey(p)]
	}
	return out
}

// samePresets compares presets with their identities, an absent list apart
// from an empty one.
func samePresets(a, b []SpawnPreset) bool { return (a == nil) == (b == nil) && slices.Equal(a, b) }

// setOrigins gives the presets read back from what is written the
// identities resolved settled for them.
func setOrigins(saved, resolved []SpawnPreset) {
	origins := map[string]string{}
	for _, p := range resolved {
		if p.valid() {
			origins[presetKey(p)] = p.Origin
		}
	}
	for i, p := range saved {
		if o, ok := origins[presetKey(p)]; ok {
			saved[i].Origin = o
		}
	}
}

// mergePresets keeps unknown fields on matching entries and preserves invalid
// or future entries verbatim. An absent list means no edits to local presets.
// current are the presets as written now, with their identities: the same
// values under the same identities need no writing.
func mergePresets(fields object, presets []SpawnPreset, original json.RawMessage, current []SpawnPreset) {
	if presets == nil || samePresets(presets, current) {
		return
	}
	out := mergePresetEntries(original, presets, 2)
	delete(fields, "presets")
	if len(out) > 0 {
		fields["presets"] = rawArray(out, 1)
	}
}

func mergePresetEntries(data json.RawMessage, presets []SpawnPreset, depth int) []json.RawMessage {
	var original []json.RawMessage
	_ = json.Unmarshal(data, &original)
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
	// An entry takes what was read under its identity, settled by Set; a
	// new one ("") takes nothing, whatever the file had under its key.
	for _, p := range presets {
		if !p.valid() {
			continue
		}
		m := object{}
		if p.Origin != "" && byKey[p.Origin] != nil {
			m = byKey[p.Origin]
		}
		for _, k := range []string{"command", "resume", "description", "level", "base", "model", "effort", "tier", "permission", "system", "args", "disabled", "split"} {
			delete(m, k)
		}
		for k, v := range obj(raw(p)) {
			m[k] = v
		}
		out = append(out, rawObject(m, depth))
	}
	return out
}
