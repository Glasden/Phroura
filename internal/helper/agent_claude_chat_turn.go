package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (claudeAgent) ChatTurnBefore(ctx context.Context, read func(proto.ChatTurnChange) ([]byte, bool), file proto.ChatTurnFileSpec, _ *string) (*string, bool) {
	if ctx.Err() != nil || len(file.Changes) == 0 {
		return nil, false
	}
	line, ok := read(file.Changes[0])
	if !ok || !utf8.Valid(line) {
		return nil, false
	}
	var record struct {
		Type    string `json:"type"`
		Message struct {
			Content []json.RawMessage `json:"content"`
		} `json:"message"`
		Result struct {
			Path     string          `json:"filePath"`
			Original json.RawMessage `json:"originalFile"`
		} `json:"toolUseResult"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "user" || record.Result.Path != file.Path {
		return nil, false
	}
	count, matched := 0, false
	for _, raw := range record.Message.Content {
		var block struct {
			Type string `json:"type"`
			ID   string `json:"tool_use_id"`
		}
		if json.Unmarshal(raw, &block) != nil {
			return nil, false
		}
		if block.Type == "tool_result" {
			count++
			matched = block.ID == file.Changes[0].ToolID
		}
	}
	if count != 1 || !matched {
		return nil, false
	}
	raw := bytes.TrimSpace(record.Result.Original)
	if bytes.Equal(raw, []byte("null")) {
		return nil, true
	}
	var text string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &text) != nil {
		return nil, false
	}
	return &text, true
}
