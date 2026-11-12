package helper

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (codexAgent) ChatTurnBefore(ctx context.Context, read func(proto.ChatTurnChange) ([]byte, bool), file proto.ChatTurnFileSpec, now *string) (*string, bool) {
	before := now
	for i := len(file.Changes) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			return nil, false
		}
		change := file.Changes[i]
		line, ok := read(change)
		if !ok || !utf8.Valid(line) {
			return nil, false
		}
		var record struct {
			Type    string `json:"type"`
			Payload struct {
				Type string `json:"type"`
				Item struct {
					Type    string                     `json:"type"`
					ID      string                     `json:"id"`
					Status  string                     `json:"status"`
					Changes map[string]json.RawMessage `json:"changes"`
				} `json:"item"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &record) != nil || record.Type != "event_msg" || record.Payload.Type != "item_completed" {
			return nil, false
		}
		item := record.Payload.Item
		pos := strings.LastIndexByte(change.ToolID, ':')
		if item.Type != "FileChange" || item.Status != "completed" || pos < 0 || change.ToolID[:pos] != item.ID || !codexPTCCommandID.MatchString(item.ID) {
			return nil, false
		}
		ordinal, err := strconv.Atoi(change.ToolID[pos+1:])
		if err != nil || ordinal < 0 || strconv.Itoa(ordinal) != change.ToolID[pos+1:] {
			return nil, false
		}
		keys := make([]string, 0, len(item.Changes))
		for key := range item.Changes {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		if ordinal >= len(keys) {
			return nil, false
		}
		key := keys[ordinal]
		var entry struct {
			Type    string  `json:"type"`
			Content *string `json:"content"`
			Diff    *string `json:"unified_diff"`
			Move    *string `json:"move_path"`
		}
		if json.Unmarshal(item.Changes[key], &entry) != nil || !(key == file.Path || entry.Type == "update" && entry.Move != nil && *entry.Move == file.Path) {
			return nil, false
		}
		switch entry.Type {
		case "add":
			before = nil
		case "delete":
			if entry.Content == nil {
				return nil, false
			}
			before = entry.Content
		case "update":
			if entry.Diff == nil || before == nil || len(*before) > maxChatTurnContent {
				return nil, false
			}
			text, ok := chatTurnReversePatch(ctx, *before, *entry.Diff)
			if !ok {
				return nil, false
			}
			before = &text
		default:
			return nil, false
		}
	}
	return before, true
}
