package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"phroura/internal/proto"
)

type setupMember struct {
	key   string
	value json.RawMessage
}

// Only the edited object levels need decoding. Raw values retain all nested
// key ordering; no map round-trip can reorder user configuration.
type setupObject []setupMember

func setupReadObject(data []byte) (setupObject, error) {
	bad := errors.New(proto.SetupMessageInvalidTarget)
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
	events []hookEvent // events given a group of ours, in order
	owned  func(command string) bool
	group  json.RawMessage // appended to an event without an owned handler (groupOf)
	// strict refuses, as conflicts, what makes the agent drop the whole
	// file (Codex): top-level keys other than description and hooks, and
	// handler types it does not know, in any event, not only ours.
	strict bool
}

func setupClaudeHooks(old []byte) ([]byte, error) { return setupMergeHooks(old, setupClaudeHookFile()) }

// groupOf is the group an event gets: group, with the event's matcher first if it has
// one.
func (f setupHookFile) groupOf(e hookEvent) json.RawMessage {
	if e.Matcher == "" {
		return f.group
	}
	return slices.Concat([]byte(`{"matcher":`), setupJSONEncode(e.Matcher), []byte(`,`), f.group[1:])
}

// ownGroup says raw is exactly the group some event of ours gets.
func (f setupHookFile) ownGroup(raw []byte) bool {
	for _, e := range f.events {
		if setupJSONEqual(raw, f.groupOf(e)) {
			return true
		}
	}
	return false
}

// setupMergeHooks appends f's group to each of its events that has no
// handler of ours, and never changes, removes or reorders what is there:
// Codex's approvals name a handler by its position and hash its content.
// Only the edited object levels are decoded, so user values keep their
// key order.
func setupMergeHooks(old []byte, f setupHookFile) ([]byte, error) {
	next, _, err := setupPlanHooks(old, f, false)
	return next, err
}

// setupHookEntries checks an event's groups and returns them with the
// position of the first handler of ours, or -1, -1: Codex's approval keys
// name it by group and handler. With a matcher, one in a group with any other is not
// ours: it would not fire as it should.
func setupHookEntries(raw json.RawMessage, f setupHookFile, matcher string) (entries []json.RawMessage, group, handler int, err error) {
	invalid := func() ([]json.RawMessage, int, int, error) {
		return nil, -1, -1, errors.New(proto.SetupMessageInvalidTarget)
	}
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return invalid()
	}
	group, handler = -1, -1
	for i, entry := range entries {
		g, err := setupReadObject(entry)
		if err != nil {
			return invalid()
		}
		var handlers []json.RawMessage
		if json.Unmarshal(g.get("hooks"), &handlers) != nil || handlers == nil {
			return invalid()
		}
		var groupMatcher string
		_ = json.Unmarshal(g.get("matcher"), &groupMatcher)
		for j, raw := range handlers {
			h, err := setupReadObject(raw)
			if err != nil {
				return invalid()
			}
			var text string
			if value := h.get("command"); value != nil {
				if json.Unmarshal(value, &text) != nil || f.strict && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
					return invalid()
				}
			}
			if f.strict {
				var kind string
				_ = json.Unmarshal(h.get("type"), &kind)
				switch kind {
				case "command", "mcp_tool", "prompt", "agent":
				default:
					return nil, -1, -1, setupConflict(proto.SetupMessageCodexHookType)
				}
			}
			if group < 0 && f.owned(text) && (matcher == "" || groupMatcher == matcher) {
				group, handler = i, j
			}
		}
	}
	return entries, group, handler, nil
}
