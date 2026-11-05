package helper

import (
	"bytes"
	"encoding/json"
	"errors"

	"phroura/internal/proto"
)

func setupClaudeHookFile() setupHookFile {
	return setupHookFile{events: claudeHookEvents,
		owned: func(command string) bool { return bytes.Contains([]byte(command), []byte("phroura hook claude")) },
		group: json.RawMessage(`{"hooks":[{"type":"command","command":"$HOME/.phroura/bin/phroura hook claude"}]}`)}
}

// Both preview and execution use this plan. Edits contain only byte offsets
// into old; changes contain only fixed event names and our own JSON values.
func setupPlanHooks(old []byte, f setupHookFile, remove bool) ([]byte, []proto.SetupChange, error) {
	bad := errors.New(proto.SetupMessageInvalidTarget)
	root, err := scanSetupJSON(old)
	if err != nil || root.kind != '{' || !root.unique(f.strict) {
		return nil, nil, bad
	}
	if f.strict && !remove {
		for _, c := range root.children {
			if c.key != "description" && c.key != "hooks" {
				return nil, nil, setupConflict(proto.SetupMessageCodexTopLevel)
			}
		}
	}
	hooks := root.get("hooks")
	if hooks != nil && (hooks.kind != '{' || !hooks.unique(false)) {
		return nil, nil, bad
	}
	check := f
	if remove {
		check.strict = false
	}
	if hooks != nil {
		for _, event := range hooks.children {
			known := f.strict
			for _, e := range f.events {
				known = known || e.Name == event.key
			}
			if known {
				// Only checking what it holds: whose it is comes below.
				if _, _, _, err := setupHookEntries(old[event.start:event.end], check, ""); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	if remove {
		return setupRemoveHooks(old, root, hooks, f)
	}
	var changes []proto.SetupChange
	var edits []setupEdit
	expected := map[string]json.RawMessage{}
	rawRoot, _ := setupReadObject(old)
	for _, m := range rawRoot {
		expected[m.key] = m.value
	}
	var newEvents []setupJSONInsert
	hookValues := setupObject{}
	if hooks != nil {
		hookValues, _ = setupReadObject(old[hooks.start:hooks.end])
	}
	for _, event := range f.events {
		var node *jsonSpan
		if hooks != nil {
			node = hooks.get(event.Name)
		}
		pointer := "/hooks/" + setupJSONPointer(event.Name)
		if node != nil {
			entries, found, _, err := setupHookEntries(old[node.start:node.end], f, event.Matcher)
			if err != nil {
				return nil, nil, err
			}
			if found >= 0 {
				continue
			}
			group := f.groupOf(event)
			edits = append(edits, setupJSONAppend(old, node, []setupJSONInsert{{raw: group}}))
			offset := setupJSONAppendOffset(node)
			changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: setupLine(old, offset), Pointer: pointer + "/" + setupIndex(len(entries)), Text: setupJSONText(group)})
			entries = append(entries, group)
			hookValues.set(event.Name, setupJSONEncode(entries))
		} else {
			raw := append(append([]byte("["), f.groupOf(event)...), ']')
			newEvents = append(newEvents, setupJSONInsert{event.Name, raw})
			hookValues.set(event.Name, raw)
		}
	}
	if len(newEvents) > 0 {
		if hooks == nil {
			raw := hookValues.raw()
			edits = append(edits, setupJSONAppend(old, root, []setupJSONInsert{{"hooks", raw}}))
			offset := setupJSONAppendOffset(root)
			changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: setupLine(old, offset), Pointer: "/hooks", Text: setupJSONText(raw)})
		} else {
			edits = append(edits, setupJSONAppend(old, hooks, newEvents))
			offset := setupJSONAppendOffset(hooks)
			for _, v := range newEvents {
				changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: setupLine(old, offset), Pointer: "/hooks/" + setupJSONPointer(v.key), Text: setupJSONText(v.raw)})
			}
		}
	}
	if len(edits) == 0 {
		return old, changes, nil
	}
	expected["hooks"] = hookValues.raw()
	next := setupEdits(old, edits)
	if _, err := scanSetupJSON(next); err != nil || !setupJSONEqual(next, setupJSONEncode(expected)) {
		return nil, nil, bad
	}
	return next, changes, nil
}

func setupRemoveHooks(old []byte, root, hooks *jsonSpan, f setupHookFile) ([]byte, []proto.SetupChange, error) {
	if hooks == nil {
		return old, nil, nil
	}
	groupNode, _ := scanSetupJSON(f.group)
	handler := groupNode.get("hooks").children[0]
	ownHandler := f.group[handler.start:handler.end]
	deleted := map[*jsonSpan]bool{}
	reasons := map[*jsonSpan]string{}
	for _, event := range f.events {
		arr := hooks.get(event.Name)
		if arr == nil {
			continue
		}
		if f.strict {
			group := f.groupOf(event)
			tail := len(arr.children)
			for tail > 0 && setupJSONEqual(old[arr.children[tail-1].start:arr.children[tail-1].end], group) {
				tail--
				deleted[arr.children[tail]] = true
			}
			for _, g := range arr.children[:tail] {
				if setupJSONEqual(old[g.start:g.end], group) {
					reasons[g] = proto.SetupKeepPosition
					continue
				}
				// Another matcher's group holds what the user wrote, whatever it runs.
				if event.Matcher != "" {
					m := g.get("matcher")
					if m == nil || !setupJSONEqual(old[m.start:m.end], setupJSONEncode(event.Matcher)) {
						continue
					}
				}
				hs := g.get("hooks")
				for _, h := range hs.children {
					if setupJSONEqual(old[h.start:h.end], ownHandler) {
						reasons[g] = proto.SetupKeepShared
						break
					}
				}
			}
		} else {
			for _, g := range arr.children {
				hs := g.get("hooks")
				count := 0
				for _, h := range hs.children {
					if setupJSONEqual(old[h.start:h.end], ownHandler) {
						deleted[h] = true
						count++
					}
				}
				if count > 0 && count == len(hs.children) {
					deleted[g] = true
				}
			}
		}
		all := len(arr.children) > 0
		for _, g := range arr.children {
			all = all && deleted[g]
		}
		if all {
			deleted[arr] = true
		}
	}
	all := len(hooks.children) > 0
	for _, e := range hooks.children {
		all = all && deleted[e]
	}
	if all && !f.strict {
		deleted[hooks] = true
	}
	var edits []setupEdit
	var changes []proto.SetupChange
	var walk func(*jsonSpan, string)
	walk = func(n *jsonSpan, pointer string) {
		edits = append(edits, setupJSONDeleteEdits(n, deleted)...)
		for i, c := range n.children {
			part := setupIndex(i)
			if n.kind == '{' {
				part = setupJSONPointer(c.key)
			}
			p := pointer + "/" + part
			if deleted[c] {
				ch := setupJSONChange(old, c, p, proto.SetupOpDelete)
				if setupOwnedHookValue(old[c.start:c.end], f, ownHandler) {
					ch.Text = setupJSONText(old[c.start:c.end])
				}
				changes = append(changes, ch)
			} else if reason := reasons[c]; reason != "" {
				ch := setupJSONChange(old, c, p, proto.SetupOpKeep)
				ch.Reason = reason
				changes = append(changes, ch)
			} else if c.kind == '{' || c.kind == '[' {
				walk(c, p)
			}
		}
	}
	walk(root, "")
	next := setupEdits(old, edits)
	// Derive the expected JSON value from the original tree and deletion set,
	// independently of separator byte ranges.
	var value func(*jsonSpan) any
	value = func(n *jsonSpan) any {
		if n.kind == '{' {
			obj := map[string]any{}
			for _, c := range n.children {
				if !deleted[c] {
					obj[c.key] = value(c)
				}
			}
			return obj
		}
		if n.kind == '[' {
			arr := []any{}
			for _, c := range n.children {
				if !deleted[c] {
					arr = append(arr, value(c))
				}
			}
			return arr
		}
		var v any
		d := json.NewDecoder(bytes.NewReader(old[n.start:n.end]))
		d.UseNumber()
		_ = d.Decode(&v)
		return v
	}
	if _, err := scanSetupJSON(next); err != nil || !setupJSONEqual(next, setupJSONEncode(value(root))) {
		return nil, nil, errors.New(proto.SetupMessageInvalidTarget)
	}
	return next, changes, nil
}

// A cascading deletion can cover metadata belonging to the user. Only show
// text when the complete deleted subtree consists of our frozen schema.
func setupOwnedHookValue(raw []byte, f setupHookFile, handler []byte) bool {
	if setupJSONEqual(raw, handler) || f.ownGroup(raw) {
		return true
	}
	n, err := scanSetupJSON(raw)
	if err != nil {
		return false
	}
	if n.kind == '[' {
		if len(n.children) == 0 {
			return false
		}
		for _, c := range n.children {
			if !f.ownGroup(raw[c.start:c.end]) {
				return false
			}
		}
		return true
	}
	if n.kind == '{' {
		if len(n.children) == 1 && n.children[0].key == "hooks" {
			return setupOwnedHookValue(raw[n.children[0].start:n.children[0].end], f, handler)
		}
		if len(n.children) == 0 {
			return false
		}
		for _, c := range n.children {
			known := false
			for _, e := range f.events {
				known = known || c.key == e.Name
			}
			if !known || !setupOwnedHookValue(raw[c.start:c.end], f, handler) {
				return false
			}
		}
		return true
	}
	return false
}
