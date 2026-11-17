package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"phroura/internal/proto"
)

func setupAgentStatuslineValue(spec proto.StatuslineSpec) []byte {
	return setupObject{
		{"type", setupJSONEncode("command")},
		{"command", setupJSONEncode(spec.Command)},
	}.raw()
}

func setupAgentStatuslinePlan(old []byte, remove bool, spec proto.StatuslineSpec) ([]byte, []proto.SetupChange, error) {
	bad := errors.New(proto.SetupMessageInvalidTarget)
	root, err := scanSetupJSON(old)
	if err != nil || root.kind != '{' || !root.unique(false) {
		return nil, nil, bad
	}
	status := root.get("statusLine")
	if status != nil && !status.unique(false) {
		return nil, nil, bad
	}
	expected, _ := setupReadObject(old)
	var edits []setupEdit
	var change proto.SetupChange
	if status == nil {
		if remove {
			return old, nil, nil
		}
		value := setupAgentStatuslineValue(spec)
		edits = []setupEdit{setupJSONAppend(old, root, []setupJSONInsert{{"statusLine", value}})}
		expected.set("statusLine", value)
		change = proto.SetupChange{Op: proto.SetupOpInsert, Line: setupLine(old, setupJSONAppendOffset(root)), Pointer: "/statusLine", Text: setupJSONText(value)}
	} else {
		kind, command := status.get("type"), status.get("command")
		var kindValue, commandValue string
		valid := status.kind == '{' && kind != nil && kind.kind == '"' && command != nil && command.kind == '"'
		if valid {
			_ = json.Unmarshal(old[kind.start:kind.end], &kindValue)
			_ = json.Unmarshal(old[command.start:command.end], &commandValue)
			valid = kindValue == "command" && commandValue != "" || spec.EmptyValues && kindValue == "" && commandValue == ""
			if spec.EmptyValues {
				enabled := status.get("enabled")
				if enabled != nil && string(old[enabled.start:enabled.end]) == "false" {
					valid = false
				}
			}
		}
		if !valid {
			if remove {
				return old, nil, nil
			}
			return nil, nil, setupConflict(proto.SetupMessageStatuslineConflict)
		}
		if spec.EmptyValues && ((!remove && kindValue == "" && commandValue == "") || (remove && commandValue == spec.Command && len(status.children) != 2)) {
			return setupStatuslineEmptyValues(old, kind, command, spec, remove)
		}
		inner, wrapped := spec.Wrapped(commandValue)
		if remove && commandValue == spec.Command {
			change = setupJSONChange(old, status, "/statusLine", proto.SetupOpDelete)
			if len(status.children) != 2 {
				change.Op, change.Reason = proto.SetupOpKeep, proto.SetupKeepModified
				return old, []proto.SetupChange{change}, nil
			}
			change.Text = setupJSONText(setupAgentStatuslineValue(spec))
			edits = setupJSONDeleteEdits(root, map[*jsonSpan]bool{status: true})
			for i, m := range expected {
				if m.key == "statusLine" {
					expected = append(expected[:i], expected[i+1:]...)
					break
				}
			}
		} else {
			if remove && !wrapped && spec.EmptyValues {
				// The user's own command and the empty default are not ours to mention.
				if !strings.Contains(commandValue, "phroura statusline") {
					return old, nil, nil
				}
				change := setupJSONChange(old, status, "/statusLine", proto.SetupOpKeep)
				change.Reason = proto.SetupKeepModified
				return old, []proto.SetupChange{change}, nil
			}
			if remove && !wrapped || !remove && (wrapped || commandValue == spec.Command || spec.UserMerged && strings.Contains(commandValue, "phroura statusline")) {
				return old, nil, nil
			}
			op, value := proto.SetupOpWrap, spec.Prefix+commandValue+spec.Suffix
			if remove {
				op, value = proto.SetupOpUnwrap, inner
			}
			change = proto.SetupChange{Op: op, Line: setupLine(old, command.start), Pointer: "/statusLine/command", Text: spec.Prefix, Suffix: spec.Suffix}
			edits = []setupEdit{setupJSONStringEnds(old, command, spec.Prefix, spec.Suffix, value, remove)}
			statusValue, _ := setupReadObject(old[status.start:status.end])
			statusValue.set("command", setupJSONEncode(value))
			expected.set("statusLine", statusValue.raw())
		}
	}
	next := setupEdits(old, edits)
	if _, err := scanSetupJSON(next); err != nil || !setupJSONEqual(next, expected.raw()) {
		return nil, nil, bad
	}
	return next, []proto.SetupChange{change}, nil
}

// Keep the original string token's encoded contents intact. An equivalent but
// differently escaped wrapper can only be removed by reencoding this one value.
func setupJSONStringEnds(old []byte, n *jsonSpan, prefix, suffix, value string, remove bool) setupEdit {
	p, s := setupJSONEncode(prefix), setupJSONEncode(suffix)
	p, s = p[1:len(p)-1], s[1:len(s)-1]
	raw := old[n.start+1 : n.end-1]
	var text []byte
	if !remove {
		text = append(text, p...)
		text = append(text, raw...)
		text = append(text, s...)
	} else if bytes.HasPrefix(raw, p) && bytes.HasSuffix(raw, s) {
		text = bytes.Clone(raw[len(p) : len(raw)-len(s)])
	} else {
		encoded := setupJSONEncode(value)
		text = encoded[1 : len(encoded)-1]
	}
	return setupEdit{n.start + 1, n.end - 1, text}
}

// The empty pair is wrapped rather than replaced so plans contain only fixed text.
func setupStatuslineEmptyValues(old []byte, kind, command *jsonSpan, spec proto.StatuslineSpec, remove bool) ([]byte, []proto.SetupChange, error) {
	var edits []setupEdit
	var changes []proto.SetupChange
	for _, item := range []struct {
		node      *jsonSpan
		key, text string
	}{{kind, "type", "command"}, {command, "command", spec.Command}} {
		value, op := item.text, proto.SetupOpWrap
		if remove {
			value, op = "", proto.SetupOpUnwrap
		}
		edits = append(edits, setupJSONStringEnds(old, item.node, item.text, "", value, remove))
		changes = append(changes, proto.SetupChange{Op: op, Line: setupLine(old, item.node.start), Pointer: "/statusLine/" + item.key, Text: item.text})
	}
	return setupEdits(old, edits), changes, nil
}

func setupStatuslineTarget(kind string) setupTarget {
	spec, _ := proto.LookupAgent(kind)
	name, _ := spec.SetupFileOf(proto.SetupStatusline)
	plan := func(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
		return setupAgentStatuslinePlan(old, remove, spec.Statusline)
	}
	return setupTarget{Kind: proto.SetupStatusline, Name: name, Optional: true, Missing: []byte("{}"), Plan: plan,
		Transform: func(old []byte) ([]byte, error) { next, _, err := plan(old, false); return next, err }}
}
