package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

type setupMember struct {
	key   string
	value json.RawMessage
}

// Only the edited object levels need decoding. Raw values retain all nested
// key ordering; no map round-trip can reorder user configuration.
type setupObject []setupMember

func setupReadObject(data []byte) (setupObject, error) {
	bad := errors.New("invalid JSON object or duplicate keys in settings")
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, bad
	}
	obj := setupObject{}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return nil, bad
		}
		seen[key] = true
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, bad
		}
		obj = append(obj, setupMember{key, value})
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return nil, bad
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, bad
	}
	return obj, nil
}

func (o setupObject) get(key string) json.RawMessage {
	for _, m := range o {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

func (o *setupObject) set(key string, value json.RawMessage) {
	for i := range *o {
		if (*o)[i].key == key {
			(*o)[i].value = value
			return
		}
	}
	*o = append(*o, setupMember{key, value})
}

func (o setupObject) raw() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(m.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

var setupClaudeEvents = []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "Notification", "Stop", "SessionEnd"}

func setupClaudeHooks(old []byte) ([]byte, error) {
	input := old
	if len(input) == 0 {
		// Empty existing files are invalid JSON; the caller distinguishes a
		// missing file by supplying {} (see setupFile).
		return nil, errors.New("invalid JSON settings")
	}
	root, err := setupReadObject(input)
	if err != nil {
		return nil, err
	}
	hooks := setupObject{}
	if raw := root.get("hooks"); raw != nil {
		hooks, err = setupReadObject(raw)
		if err != nil {
			return nil, err
		}
	}
	changed := false
	for _, event := range setupClaudeEvents {
		entries := []json.RawMessage{}
		if raw := hooks.get(event); raw != nil {
			if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
				return nil, errors.New("invalid Claude hook event array")
			}
		}
		found := false
		for _, entry := range entries {
			group, err := setupReadObject(entry)
			if err != nil {
				return nil, errors.New("invalid Claude hook group")
			}
			var commands []json.RawMessage
			if json.Unmarshal(group.get("hooks"), &commands) != nil || commands == nil {
				return nil, errors.New("invalid Claude hook command array")
			}
			for _, raw := range commands {
				command, err := setupReadObject(raw)
				if err != nil {
					return nil, errors.New("invalid Claude hook command")
				}
				var text string
				if value := command.get("command"); value != nil {
					if json.Unmarshal(value, &text) != nil {
						return nil, errors.New("invalid Claude hook command string")
					}
				}
				found = found || strings.Contains(text, "phroura hook claude")
			}
		}
		if found {
			continue
		}
		entries = append(entries, json.RawMessage(`{"hooks":[{"type":"command","command":"$HOME/.phroura/bin/phroura hook claude"}]}`))
		raw, _ := json.Marshal(entries)
		hooks.set(event, raw)
		changed = true
	}
	if !changed {
		return old, nil
	}
	root.set("hooks", hooks.raw())
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, root.raw(), "", "  "); err != nil {
		return nil, errors.New("cannot format Claude settings")
	}
	return append(formatted.Bytes(), '\n'), nil
}
