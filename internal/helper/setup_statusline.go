package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"phroura/internal/proto"
)

func setupClaudeStatusline(old []byte) ([]byte, error) {
	next, _, err := setupStatuslinePlan(old, false)
	return next, err
}

func setupStatuslineValue() []byte {
	return setupObject{
		{"type", setupJSONEncode("command")},
		{"command", setupJSONEncode(proto.ClaudeStatuslineCommand)},
	}.raw()
}

// Plans expose only our fixed text, never the user's status line command.
func setupStatuslinePlan(old []byte, remove bool) ([]byte, []proto.SetupChange, error) {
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
		value := setupStatuslineValue()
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
			valid = kindValue == "command" && commandValue != ""
		}
		if !valid {
			if remove {
				return old, nil, nil
			}
			return nil, nil, setupConflict(proto.SetupMessageStatuslineConflict)
		}
		inner, wrapped := proto.ClaudeStatuslineWrapped(commandValue)
		if remove && commandValue == proto.ClaudeStatuslineCommand {
			change = setupJSONChange(old, status, "/statusLine", proto.SetupOpDelete)
			if len(status.children) != 2 {
				change.Op, change.Reason = proto.SetupOpKeep, proto.SetupKeepModified
				return old, []proto.SetupChange{change}, nil
			}
			change.Text = setupJSONText(setupStatuslineValue())
			edits = setupJSONDeleteEdits(root, map[*jsonSpan]bool{status: true})
			for i, m := range expected {
				if m.key == "statusLine" {
					expected = append(expected[:i], expected[i+1:]...)
					break
				}
			}
		} else {
			if remove && !wrapped || !remove && (wrapped || strings.Contains(commandValue, "phroura statusline")) {
				return old, nil, nil
			}
			op, value := proto.SetupOpWrap, proto.ClaudeStatuslinePrefix+commandValue+proto.ClaudeStatuslineSuffix
			if remove {
				op, value = proto.SetupOpUnwrap, inner
			}
			change = proto.SetupChange{Op: op, Line: setupLine(old, command.start), Pointer: "/statusLine/command", Text: proto.ClaudeStatuslinePrefix, Suffix: proto.ClaudeStatuslineSuffix}
			edits = []setupEdit{setupJSONStringEnds(old, command, proto.ClaudeStatuslinePrefix, proto.ClaudeStatuslineSuffix, value, remove)}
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
