package localsettings

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SpawnPlace allows a repository (including worktrees), or one exact directory,
// on the connection's SSH alias (ADR-0066).
type SpawnPlace struct {
	Host string `json:"host"`
	Repo string `json:"repo,omitempty"`
	Dir  string `json:"dir,omitempty"`
}

func (p SpawnPlace) valid() bool {
	if !validGrantHost(p.Host) || (p.Repo == "") == (p.Dir == "") {
		return false
	}
	dir := p.Repo
	if dir == "" {
		dir = p.Dir
	}
	return len(dir) <= 4096 && utf8.ValidString(dir) && path.IsAbs(dir) &&
		path.Clean(dir) == dir && !strings.ContainsRune(dir, 0)
}

func validGrantHost(host string) bool {
	return len(host) > 0 && len(host) <= 255 && utf8.ValidString(host) &&
		!strings.ContainsFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func decodeSpawnPlace(entry json.RawMessage) (SpawnPlace, bool) {
	var fields object
	// Exactly two keys, host and exactly one path, so no future narrowing
	// fields can be silently discarded and turn into a broader permission.
	if !utf8.Valid(entry) || json.Unmarshal(entry, &fields) != nil || len(fields) != 2 {
		return SpawnPlace{}, false
	}
	// Each value is read from the map, which holds a repeated key's last value:
	// decoding the entry again would keep an earlier string past a later null.
	text := func(k string) (string, bool) {
		var s *string
		if raw, ok := fields[k]; !ok || json.Unmarshal(raw, &s) != nil || s == nil {
			return "", false
		}
		return *s, true
	}
	host, ok := text("host")
	p := SpawnPlace{Host: host}
	switch {
	case !ok:
	case fields["repo"] != nil:
		p.Repo, ok = text("repo")
	case fields["dir"] != nil:
		p.Dir, ok = text("dir")
	default:
		ok = false
	}
	if !ok || !p.valid() {
		return SpawnPlace{}, false
	}
	return p, true
}

func decodeSpawnPlaces(data json.RawMessage) []SpawnPlace {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	var out []SpawnPlace
	for _, entry := range entries {
		if p, ok := decodeSpawnPlace(entry); ok && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// mergeSpawnPlaces preserves entries this version cannot understand verbatim;
// only recognized permissions belong to the editable list.
func mergeSpawnPlaces(fields object, places []SpawnPlace) {
	var original []json.RawMessage
	_ = json.Unmarshal(fields["allowedPlaces"], &original)
	var out []json.RawMessage
	for _, entry := range original {
		if _, ok := decodeSpawnPlace(entry); !ok {
			out = append(out, entry)
		}
	}
	var seen []SpawnPlace
	for _, p := range places {
		if p.valid() && !slices.Contains(seen, p) {
			out = append(out, rawObject(obj(raw(p)), 3))
			seen = append(seen, p)
		}
	}
	delete(fields, "allowedPlaces")
	if len(out) > 0 {
		fields["allowedPlaces"] = rawArray(out, 2)
	}
}
