package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"phroura/internal/proto"
)

func (agyAgent) SetupTargets(_ string, _ setupEnv) []setupTarget {
	return []setupTarget{
		{Kind: proto.SetupHooks, Name: "config/hooks.json", Missing: []byte("{}"), Plan: setupAgyHooksPlan,
			Transform: func(old []byte) ([]byte, error) { next, _, err := setupAgyHooksPlan(old, false); return next, err }},
		{Kind: proto.SetupDocs, Name: "config/skills/phroura/SKILL.md", DeleteFile: true,
			Transform: func([]byte) ([]byte, error) { return setupSkill, nil }},
		setupStatuslineTarget(proto.AgentAgy),
	}
}

// Only nonempty objects of event arrays whose every handler has our command
// are recognizable older versions. Unknown members, especially enabled, stay put.
func agyHooksManaged(data []byte, n *jsonSpan) bool {
	if n.kind != '{' || len(n.children) == 0 {
		return false
	}
	for _, event := range n.children {
		if event.kind != '[' || len(event.children) == 0 {
			return false
		}
		for _, handler := range event.children {
			if handler.kind != '{' {
				return false
			}
			command := handler.get("command")
			if command == nil || command.kind != '"' {
				return false
			}
			var value string
			if json.Unmarshal(data[command.start:command.end], &value) != nil || !strings.Contains(value, "phroura hook agy") {
				return false
			}
		}
	}
	return true
}

func setupAgyHooksPlan(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
	data := bytes.TrimPrefix(old, utf8BOM)
	root, err := scanSetupJSON(data)
	if err != nil || root.kind != '{' || !root.unique(true) {
		return nil, nil, errors.New(proto.SetupMessageInvalidTarget)
	}
	current := []byte(proto.AgyHooksValue)
	entry := root.get("phroura")
	var edits []setupEdit
	var changes []proto.SetupChange
	if entry == nil {
		if remove {
			return old, nil, nil
		}
		edit := setupJSONAppend(data, root, []setupJSONInsert{{key: "phroura", raw: current}})
		edits = append(edits, edit)
		changes = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: setupLine(data, edit.start), Pointer: "/phroura", Text: setupJSONText(current)}}
	} else {
		equal := setupJSONEqual(data[entry.start:entry.end], current)
		managed := equal || agyHooksManaged(data, entry)
		if remove {
			change := setupJSONChange(data, entry, "/phroura", proto.SetupOpDelete)
			if !managed {
				change.Op, change.Reason = proto.SetupOpKeep, proto.SetupKeepModified
				return old, []proto.SetupChange{change}, nil
			}
			// Only current, owned text may appear in a report; never old/user values.
			if equal {
				change.Text = setupJSONText(current)
			}
			changes = []proto.SetupChange{change}
			edits = setupJSONDeleteEdits(root, map[*jsonSpan]bool{entry: true})
		} else {
			if equal {
				return old, nil, nil
			}
			if !managed {
				return nil, nil, setupConflict(proto.SetupMessageNamedHooksConflict)
			}
			change := setupJSONChange(data, entry, "/phroura", proto.SetupOpReplace)
			change.Text = setupJSONText(current)
			changes = []proto.SetupChange{change}
			n, _ := scanSetupJSON(current)
			text := renderSetupJSON(current, n, setupIndent(data, entry.member), "  ", setupNewline(data), bytes.Contains(data[entry.start:entry.end], []byte("\n")))
			edits = []setupEdit{{entry.start, entry.end, text}}
		}
	}
	next := setupEdits(data, edits)
	if bytes.HasPrefix(old, utf8BOM) {
		next = append(bytes.Clone(utf8BOM), next...)
	}
	return next, changes, nil
}
