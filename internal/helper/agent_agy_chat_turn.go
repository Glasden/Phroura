package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

func (agyAgent) ChatTurnBefore(ctx context.Context, record *chatTurnRecord, file proto.ChatTurnFileSpec, now *string) (*string, bool) {
	if len(file.Changes) == 0 || chatTurnLarge(now, maxChatTurnContent) {
		return nil, false
	}
	needsPreviousWrite := false
	for i := len(file.Changes) - 1; i >= 0; i-- {
		change := file.Changes[i]
		line, ok := record.line(ctx, change)
		if !ok {
			return nil, false
		}
		result, ok := agyReadToolResult(line, change.ToolID)
		if !ok || result.Status != "DONE" {
			return nil, false
		}
		end := change.Offset + int64(len(line)) + 1
		call := agyFindTurnCall(ctx, record, change.Offset, end, *result.Step)
		var args map[string]json.RawMessage
		if json.Unmarshal(call.Args, &args) != nil {
			return nil, false
		}
		pathKey := "Path"
		if _, exists := args[pathKey]; !exists {
			pathKey = "TargetFile"
		}
		if name := agyTurnString(args[pathKey]); name == nil || *name != file.Path {
			return nil, false
		}

		switch call.Name {
		case "write_file", "write_to_file":
			key := "Content"
			if call.Name == "write_to_file" {
				key = "CodeContent"
			}
			content := agyTurnString(args[key])
			if content == nil || (!needsPreviousWrite && (now == nil || *now != *content)) {
				return nil, false
			}
			// An overwrite's old content must be established by the preceding
			// write. In that case this loop can directly undo that write next.
			needsPreviousWrite = bytes.Equal(args["Overwrite"], []byte("true"))
			now = nil
		default:
			if needsPreviousWrite || now == nil {
				return nil, false
			}
			now, ok = agyUndoTurnEdit(call.Name, args, agyResultText(result.Content), *now)
			if !ok {
				return nil, false
			}
		}
	}
	return now, !needsPreviousWrite
}

// agyFindTurnCall finds the call whose result is step: in the planner response
// p with p+1+i = step, looked for before the result and then after it (agy can
// write a result before its call). A user's message ends the looking that way:
// past it is another turn, or one a /rewind took back, whose steps can be the
// same numbers (ADR-0106).
func agyFindTurnCall(ctx context.Context, record *chatTurnRecord, start, end, step int64) agyChatCall {
	var call agyChatCall
	found := false
	look := func(line []byte) bool {
		// Keys exactly as agy writes them, as the rewind table reads them.
		var fields map[string]json.RawMessage
		if json.Unmarshal(line, &fields) != nil {
			return true
		}
		var kind string
		_ = json.Unmarshal(fields["type"], &kind)
		if kind == "USER_INPUT" {
			return false
		}
		var calls []agyChatCall
		if kind != "PLANNER_RESPONSE" || !chatNonnegativeInteger(fields["step_index"]) || json.Unmarshal(fields["tool_calls"], &calls) != nil {
			return true
		}
		planner, err := strconv.ParseInt(string(bytes.TrimSpace(fields["step_index"])), 10, 64)
		if err != nil || planner >= step {
			return true
		}
		if index := step - planner - 1; index < int64(len(calls)) {
			call, found = calls[index], true
			return false
		}
		return true
	}
	record.before(ctx, start, look)
	if !found {
		record.after(ctx, end, look)
	}
	return call
}

func agyTurnString(raw json.RawMessage) *string {
	var s *string
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	return s
}

var agyEditReplacements = regexp.MustCompile(`^Made ([0-9]+) replacements?\b`)

func agyUndoTurnEdit(tool string, args map[string]json.RawMessage, result, text string) (*string, bool) {
	switch tool {
	case "edit_file":
		match := agyEditReplacements.FindStringSubmatch(result)
		if match == nil {
			return nil, false
		}
		n, err := strconv.Atoi(match[1])
		if err != nil {
			return nil, false
		}
		return agyUndoTurnReplacement(text, agyTurnString(args["Target"]), agyTurnString(args["Replacement"]), n)
	case "replace_file_content":
		if bytes.Equal(args["AllowMultiple"], []byte("true")) {
			return nil, false
		}
		return agyUndoTurnReplacement(text, agyTurnString(args["TargetContent"]), agyTurnString(args["ReplacementContent"]), 1)
	case "multi_replace_file_content":
		var chunks []struct {
			Target      *string `json:"TargetContent"`
			Replacement *string `json:"ReplacementContent"`
		}
		if json.Unmarshal(args["ReplacementChunks"], &chunks) != nil || chunks == nil {
			return nil, false
		}
		for i := len(chunks) - 1; i >= 0; i-- {
			restored, ok := agyUndoTurnReplacement(text, chunks[i].Target, chunks[i].Replacement, 1)
			if !ok {
				return nil, false
			}
			text = *restored
		}
		return &text, true
	default:
		return nil, false
	}
}

// agyOccurrences counts where sub starts in s, overlapping ones too, up to
// limit+1: past limit the count is not needed.
func agyOccurrences(s, sub string, limit int) int {
	n := 0
	for i := strings.Index(s, sub); i >= 0 && n <= limit; n++ {
		j := strings.Index(s[i+1:], sub)
		if j < 0 {
			return n + 1
		}
		i += 1 + j
	}
	return n
}

// agyUndoTurnReplacement puts target back for the n replacements in text. Only
// when replacement starts at exactly n places, none overlapping, do those places
// stand for the replaced ones: "aa" made of "X" in "aX" is once in "aaa" by
// strings.Count, at two places, and undoing either could be wrong.
func agyUndoTurnReplacement(text string, target, replacement *string, n int) (*string, bool) {
	if len(text) > maxChatTurnContent || target == nil || replacement == nil || *replacement == "" || agyOccurrences(text, *replacement, n) != n || strings.Count(text, *replacement) != n {
		return nil, false
	}
	size := int64(len(text)) + int64(n)*int64(len(*target)-len(*replacement))
	if size <= maxChatTurnContent {
		old := strings.ReplaceAll(text, *replacement, *target)
		return &old, true
	}
	// Keep the bounded old side that turn comparisons use for large files.
	// Building the whole string could multiply the size of the transcript.
	const limit = maxChatTurnContent + 1
	var oldPrefix strings.Builder
	oldPrefix.Grow(limit)
	appendPrefix := func(s string) {
		oldPrefix.WriteString(s[:min(len(s), limit-oldPrefix.Len())])
	}
	for range n {
		if oldPrefix.Len() == limit {
			break
		}
		var before string
		before, text, _ = strings.Cut(text, *replacement)
		appendPrefix(before)
		appendPrefix(*target)
	}
	appendPrefix(text)
	old := oldPrefix.String()
	return &old, true
}
