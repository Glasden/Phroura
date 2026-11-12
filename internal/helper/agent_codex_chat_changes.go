package helper

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
)

func codexChatFileRows(raw json.RawMessage) []proto.ChatRow {
	var item struct {
		ID      string                     `json:"id"`
		Changes map[string]json.RawMessage `json:"changes"`
		Status  string                     `json:"status"`
		Stderr  string                     `json:"stderr"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &item) != nil || !codexPTCCommandID.MatchString(item.ID) {
		return nil
	}
	keys := make([]string, 0, len(item.Changes))
	for key := range item.Changes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var rows []proto.ChatRow
	for i, key := range keys {
		// Invalid keys still occupy their ordinal in the sorted object.
		if _, ok := proto.ChatMetaOf(key, ""); !ok {
			continue
		}
		var change struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
			Diff    json.RawMessage `json:"unified_diff"`
			Move    json.RawMessage `json:"move_path"`
		}
		if json.Unmarshal(item.Changes[key], &change) != nil {
			continue
		}
		var content, diff, move *string
		if json.Unmarshal(change.Content, &content) != nil {
			content = nil
		}
		if json.Unmarshal(change.Diff, &diff) != nil {
			diff = nil
		}
		if json.Unmarshal(change.Move, &move) != nil {
			move = nil
		}
		name := key
		if change.Type == "update" && move != nil && *move != "" {
			name = *move
			if _, ok := proto.ChatMetaOf(name, ""); !ok {
				continue
			}
		}
		id := item.ID + ":" + strconv.Itoa(i)
		result := proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: id, Error: item.Status != "completed"}
		if result.Error {
			result.Text = item.Stderr
		}
		switch change.Type {
		case "add", "delete":
			if content != nil {
				chatContentPatch(*content, change.Type == "delete", &result)
			}
		case "update":
			if diff != nil {
				added, removed := 0, 0
				var patch claudeChatPatch
				// SplitAfter preserves the hunk text, including its final newline.
				for line := range strings.SplitAfterSeq(*diff, "\n") {
					if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "+++") {
						continue
					}
					if strings.HasPrefix(line, "+") {
						added++
					} else if strings.HasPrefix(line, "-") {
						removed++
					}
					patch.write(line)
				}
				result.Added, result.Removed = &added, &removed
				if !patch.invalid {
					result.Patch = patch.text.String()
				}
			}
		default:
			continue
		}
		rows = append(rows, proto.ChatRow{Kind: proto.ChatKindToolUse, ToolID: id, Tool: "apply_patch", Summary: name, Text: name, Nested: true}, result)
		if len(rows) >= proto.MaxChatLineBlocks {
			if i < len(keys)-1 {
				rows[len(rows)-1].Truncated = true
			}
			break
		}
	}
	return rows
}

func codexChatImageRows(raw json.RawMessage) []proto.ChatRow {
	var item struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if json.Unmarshal(raw, &item) != nil || !codexPTCCommandID.MatchString(item.ID) {
		return nil
	}
	name := item.Path
	if u, err := url.Parse(name); err == nil && strings.HasPrefix(name, "file://") && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") && u.RawQuery == "" && u.Fragment == "" {
		if _, ok := proto.ChatMetaOf(u.Path, ""); ok {
			name = u.Path
		}
	}
	if _, ok := proto.ChatMetaOf(name, ""); !ok {
		name = chatSummary(name)
	}
	return []proto.ChatRow{
		{Kind: proto.ChatKindToolUse, ToolID: item.ID, Tool: "view_image", Summary: name, Text: name, Nested: true},
		{Kind: proto.ChatKindToolResult, ToolID: item.ID},
	}
}
