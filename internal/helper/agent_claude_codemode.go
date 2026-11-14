package helper

import (
	"encoding/json"
	"strings"

	"phroura/internal/proto"
)

// Claude Code's Code Mode (protocol §6.13, 2.1.325): Claude writes JavaScript, the
// REPL tool runs it, and each tool call the code makes is written to the record
// again as a call and result of its own, marked isVirtual.

// claudeChatCodeModeTool marks a call as Code Mode's: one its code made is nested;
// the code itself, and the call that waits for code running in the background, are
// scripts, which the terminal omits once it shows what they did.
func claudeChatCodeModeTool(r proto.ChatRow, virtual bool) proto.ChatRow {
	switch {
	case virtual:
		r.Nested = true
	case r.Tool == "REPL" || r.Tool == "Poll":
		r.Script = true
	}
	return r
}

// claudeChatVirtualResult is the text of a call the code made that succeeded: its
// tool_result holds nothing then, and the record's toolUseResult has what it gave,
// by the tool's shape. A shape not known here has no text.
func claudeChatVirtualResult(raw json.RawMessage) (string, bool) {
	var result struct {
		Type      json.RawMessage `json:"type"`
		Stdout    json.RawMessage `json:"stdout"`
		Stderr    json.RawMessage `json:"stderr"`
		File      json.RawMessage `json:"file"`
		Mode      json.RawMessage `json:"mode"`
		Content   json.RawMessage `json:"content"`
		Filenames json.RawMessage `json:"filenames"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return "", false
	}
	text := ""
	kind, _ := claudeChatVirtualString(result.Type)
	_, grep := claudeChatVirtualString(result.Mode)
	if stdout, ok := claudeChatVirtualString(result.Stdout); ok {
		// Bash.
		text = stdout
		if stderr, _ := claudeChatVirtualString(result.Stderr); stderr != "" {
			if text != "" {
				text += "\n"
			}
			text += stderr
		}
	} else if kind == "text" {
		// Read.
		var file struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(result.File, &file) == nil {
			text, _ = claudeChatVirtualString(file.Content)
		}
	} else if kind == "image" {
		// Read of an image, which comes back on the REPL's own result.
		text = "[image]"
	} else if content, ok := claudeChatVirtualString(result.Content); ok && grep {
		// Grep, as content or counts.
		text = content
	} else {
		// Grep's files, and Glob's.
		var names []json.RawMessage
		if json.Unmarshal(result.Filenames, &names) == nil {
			var b strings.Builder
			for _, raw := range names {
				name, ok := claudeChatVirtualString(raw)
				if !ok {
					continue
				}
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(name)
				if b.Len() > proto.MaxChatTextBytes {
					break
				}
			}
			text = b.String()
		}
	}
	cut := chatCut(text, proto.MaxChatTextBytes)
	return cut, len(cut) < len(text)
}

// claudeChatVirtualString is a field that is a JSON string: not one missing or null.
func claudeChatVirtualString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	return claudeChatString(raw)
}
