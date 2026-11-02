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

// setupHookFile is an agent's JSON hooks file as setupMergeHooks edits it:
// {"hooks": {"<event>": [{"hooks": [<handler>, ...]}, ...]}}.
type setupHookFile struct {
	agent  string      // in fixed diagnostics only
	events []hookEvent // events given a group of ours, in order
	owned  func(command string) bool
	group  json.RawMessage // appended to an event without an owned handler
	// strict refuses, as conflicts, what makes the agent drop the whole
	// file (Codex): top-level keys other than description and hooks, and
	// handler types it does not know, in any event, not only ours. It also
	// keeps the user's bytes in an event it appends to, where json.Marshal
	// would HTML-escape them.
	strict bool
}

func setupClaudeHooks(old []byte) ([]byte, error) {
	return setupMergeHooks(old, setupHookFile{
		agent: "Claude", events: claudeHookEvents,
		owned: func(command string) bool { return strings.Contains(command, "phroura hook claude") },
		group: json.RawMessage(`{"hooks":[{"type":"command","command":"$HOME/.phroura/bin/phroura hook claude"}]}`),
	})
}

// setupMergeHooks appends f's group to each of its events that has no
// handler of ours, and never changes, removes or reorders what is there:
// Codex's approvals name a handler by its position and hash its content.
// Only the edited object levels are decoded, so user values keep their
// key order.
func setupMergeHooks(old []byte, f setupHookFile) ([]byte, error) {
	if len(old) == 0 {
		// Empty existing files are invalid JSON; the caller distinguishes a
		// missing file by supplying {} (see setupFile).
		return nil, errors.New("invalid JSON settings")
	}
	root, err := setupReadObject(old)
	if err != nil {
		return nil, err
	}
	if f.strict {
		for _, member := range root {
			if member.key != "description" && member.key != "hooks" {
				return nil, setupConflict("unsupported " + f.agent + " hooks top-level key")
			}
		}
	}
	hooks := setupObject{}
	if raw := root.get("hooks"); raw != nil {
		hooks, err = setupReadObject(raw)
		if err != nil {
			return nil, err
		}
	}
	if f.strict {
		for _, member := range hooks {
			if _, _, _, err := setupHookEntries(member.value, f); err != nil {
				return nil, err
			}
		}
	}
	changed := false
	for _, hook := range f.events {
		entries := []json.RawMessage{}
		found := -1
		if raw := hooks.get(hook.Name); raw != nil {
			entries, found, _, err = setupHookEntries(raw, f)
			if err != nil {
				return nil, err
			}
		}
		if found >= 0 {
			continue
		}
		entries = append(entries, f.group)
		raw, _ := json.Marshal(entries)
		if f.strict {
			raw = []byte("[")
			for i, entry := range entries {
				if i > 0 {
					raw = append(raw, ',')
				}
				raw = append(raw, entry...)
			}
			raw = append(raw, ']')
		}
		hooks.set(hook.Name, raw)
		changed = true
	}
	if !changed {
		return old, nil
	}
	root.set("hooks", hooks.raw())
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, root.raw(), "", "  "); err != nil {
		return nil, errors.New("cannot format " + f.agent + " settings")
	}
	return append(formatted.Bytes(), '\n'), nil
}

// setupHookEntries checks an event's groups and returns them with the
// position of the first handler of ours, or -1, -1: Codex's approval keys
// name it by group and handler.
func setupHookEntries(raw json.RawMessage, f setupHookFile) (entries []json.RawMessage, group, handler int, err error) {
	invalid := func(what string) ([]json.RawMessage, int, int, error) {
		return nil, -1, -1, errors.New("invalid " + f.agent + " hook " + what)
	}
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return invalid("event array")
	}
	group, handler = -1, -1
	for i, entry := range entries {
		g, err := setupReadObject(entry)
		if err != nil {
			return invalid("group")
		}
		var handlers []json.RawMessage
		if json.Unmarshal(g.get("hooks"), &handlers) != nil || handlers == nil {
			return invalid("command array")
		}
		for j, raw := range handlers {
			h, err := setupReadObject(raw)
			if err != nil {
				return invalid("command")
			}
			var text string
			if value := h.get("command"); value != nil {
				if json.Unmarshal(value, &text) != nil || f.strict && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
					return invalid("command string")
				}
			}
			if f.strict {
				var kind string
				_ = json.Unmarshal(h.get("type"), &kind)
				switch kind {
				case "command", "mcp_tool", "prompt", "agent":
				default:
					return nil, -1, -1, setupConflict("unsupported " + f.agent + " hook type")
				}
			}
			if group < 0 && f.owned(text) {
				group, handler = i, j
			}
		}
	}
	return entries, group, handler, nil
}
