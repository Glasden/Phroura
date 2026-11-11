package helper

import (
	"errors"

	"phroura/internal/proto"
)

// Plan each owned member independently, preserving every other byte. Removal
// never takes an enabledPlugins entry belonging to another marketplace.
func setupPluginPlan(old []byte, home string, remove bool) ([]byte, []proto.SetupChange, error) {
	bad := errors.New(proto.SetupMessageInvalidTarget)
	root, err := scanSetupJSON(old)
	if err != nil || root.kind != '{' || !root.unique(false) {
		return nil, nil, bad
	}
	marketplace := setupJSONEncode(proto.ClaudePluginMarketplace(home))
	type item struct {
		object, key string
		value       []byte
	}
	items := []item{{proto.ClaudeMarketplaces, proto.ClaudeMarketplaceKey, marketplace}, {proto.ClaudeEnabledPlugins, proto.ClaudeEnabledPluginKey, []byte("true")}}
	for _, item := range items {
		obj := root.get(item.object)
		if obj != nil && (obj.kind != '{' || !obj.unique(true)) {
			return nil, nil, bad
		}
	}
	marketObject := root.get(proto.ClaudeMarketplaces)
	market := marketObject.get(proto.ClaudeMarketplaceKey)
	ours := market == nil || setupJSONEqual(old[market.start:market.end], marketplace)
	enabled := root.get(proto.ClaudeEnabledPlugins).get(proto.ClaudeEnabledPluginKey)
	if enabled != nil && string(old[enabled.start:enabled.end]) != "true" && string(old[enabled.start:enabled.end]) != "false" {
		return nil, nil, bad
	}
	if !remove {
		if !ours {
			return nil, nil, setupConflict(proto.SetupMessagePluginTaken)
		}
		if enabled != nil && string(old[enabled.start:enabled.end]) == "false" {
			return nil, nil, setupConflict(proto.SetupMessagePluginOff)
		}
	}
	expected, _ := setupReadObject(old)
	var edits []setupEdit
	var changes []proto.SetupChange
	var top []setupJSONInsert
	for _, item := range items {
		obj := root.get(item.object)
		value := obj.get(item.key)
		pointer := "/" + item.object + "/" + item.key
		if remove {
			if value == nil || !ours {
				continue
			}
			edits = append(edits, setupJSONDeleteEdits(obj, map[*jsonSpan]bool{value: true})...)
			change := setupJSONChange(old, value, pointer, proto.SetupOpDelete)
			// false is also removable, but the protocol permits only true or an
			// omitted text in a deletion preview. Never copy its old value.
			if item.object == proto.ClaudeMarketplaces {
				change.Text = setupJSONText(item.value)
			}
			changes = append(changes, change)
			object, _ := setupReadObject(old[obj.start:obj.end])
			object = setupPluginDelete(object, item.key)
			expected.set(item.object, object.raw())
		} else if value == nil {
			insert := setupJSONInsert{item.key, item.value}
			text := item.value
			if obj == nil {
				text = setupObject{{item.key, item.value}}.raw()
				pointer = "/" + item.object
				top = append(top, setupJSONInsert{item.object, text})
				expected.set(item.object, text)
			} else {
				edits = append(edits, setupJSONAppend(old, obj, []setupJSONInsert{insert}))
				object, _ := setupReadObject(old[obj.start:obj.end])
				object.set(item.key, item.value)
				expected.set(item.object, object.raw())
			}
			container := obj
			if container == nil {
				container = root
			}
			changes = append(changes, proto.SetupChange{Op: proto.SetupOpInsert, Line: setupLine(old, setupJSONAppendOffset(container)), Pointer: pointer, Text: setupJSONText(text)})
		}
	}
	if len(top) > 0 {
		edits = append(edits, setupJSONAppend(old, root, top))
	}
	next := setupEdits(old, edits)
	if _, err := scanSetupJSON(next); err != nil || !setupJSONEqual(next, expected.raw()) {
		return nil, nil, bad
	}
	return next, changes, nil
}

func setupPluginDelete(object setupObject, key string) setupObject {
	for i, member := range object {
		if member.key == key {
			return append(object[:i], object[i+1:]...)
		}
	}
	return object
}
