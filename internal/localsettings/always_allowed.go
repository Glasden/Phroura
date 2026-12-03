package localsettings

import (
	"encoding/json"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

// AlwaysAllowed remembers a confirmation for every verified session on an
// SSH alias (ADR-0136).
type AlwaysAllowed struct {
	Host   string `json:"host"`
	Method string `json:"method"`
	Key    string `json:"key"`
}

// Valid reports whether this version can use the grant.
func (g AlwaysAllowed) Valid() bool {
	if !validGrantHost(g.Host) || g.Key == "" || len(g.Key) > 4096 ||
		!utf8.ValidString(g.Key) || strings.ContainsFunc(g.Key, unicode.IsControl) {
		return false
	}
	switch g.Method {
	case proto.MethodPreviewOpen, proto.MethodPreviewScreenshot, proto.MethodTunnelOpen,
		proto.MethodBrowserAttach, proto.MethodBrowserNavigate:
		return true
	case proto.MethodFileDownload:
		return path.IsAbs(g.Key) && path.Clean(g.Key) == g.Key
	default:
		return false
	}
}

func decodeAlwaysAllowedEntry(entry json.RawMessage) (AlwaysAllowed, bool) {
	// Require all three keys and reject extras, which could narrow a grant in
	// another version. Reading the map also honors the last of repeated keys.
	fields := readObject(entry)
	if !utf8.Valid(entry) || len(fields) != 3 || !pairedJSONSurrogates(entry) {
		return AlwaysAllowed{}, false
	}
	host := read[string](fields, "host", nil)
	method := read[string](fields, "method", nil)
	key := read[string](fields, "key", nil)
	g := AlwaysAllowed{Host: host.V, Method: method.V, Key: key.V}
	return g, host.Present && method.Present && key.Present && g.Valid()
}

// pairedJSONSurrogates checks syntactically valid JSON before any decoded
// value is used. encoding/json would replace an unpaired surrogate with U+FFFD,
// which could grant a different host or path.
func pairedJSONSurrogates(data []byte) bool {
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		i++
		if data[i] != 'u' {
			continue
		}
		code, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
		i += 4
		switch {
		case code >= 0xDC00 && code <= 0xDFFF:
			return false
		case code >= 0xD800 && code <= 0xDBFF:
			if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
				return false
			}
			low, _ := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
			if low < 0xDC00 || low > 0xDFFF {
				return false
			}
			i += 6
		}
	}
	return true
}

func decodeAlwaysAllowed(data json.RawMessage) []AlwaysAllowed {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	var out []AlwaysAllowed
	seen := make(map[AlwaysAllowed]bool)
	for _, entry := range entries {
		if g, ok := decodeAlwaysAllowedEntry(entry); ok && !seen[g] {
			out = append(out, g)
			seen[g] = true
		}
	}
	return out
}

// mergeAlwaysAllowed preserves unreadable entries verbatim, as with spawn
// places. Only recognized grants belong to the editable list.
func mergeAlwaysAllowed(fields object, grants []AlwaysAllowed) {
	var original []json.RawMessage
	_ = json.Unmarshal(fields["alwaysAllowed"], &original)
	var out []json.RawMessage
	for _, entry := range original {
		if _, ok := decodeAlwaysAllowedEntry(entry); !ok {
			out = append(out, entry)
		}
	}
	seen := make(map[AlwaysAllowed]bool)
	for _, g := range grants {
		if g.Valid() && !seen[g] {
			out = append(out, rawObject(obj(raw(g)), 2))
			seen[g] = true
		}
	}
	delete(fields, "alwaysAllowed")
	if len(out) > 0 {
		fields["alwaysAllowed"] = rawArray(out, 1)
	}
}
