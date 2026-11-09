package helper

import (
	"bytes"
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

var codexChatPath = regexp.MustCompile(`^/.+/sessions/[0-9]{4}/[0-9]{2}/[0-9]{2}/rollout-[^/]+\.jsonl$`)

func (codexAgent) ChatPath(name string) bool {
	return path.Clean(name) == name && !strings.ContainsRune(name, 0) && codexChatPath.MatchString(name)
}

// Both history modes have raw model messages, including injected context. Only
// the display events identify user input, and each mode persists its own set.
func (codexAgent) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	var record struct {
		Type      string          `json:"type"`
		Timestamp json.RawMessage `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil {
		return nil, nil, nil
	}
	var row proto.ChatRow
	switch record.Type {
	case "session_meta":
		return nil, codexChatMeta(record.Payload), nil
	case "event_msg":
		row = codexChatEvent(record.Payload)
	case "response_item":
		row = codexChatTool(record.Payload)
	case "compacted":
		row = proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted}
	}
	if row.Kind == "" {
		return nil, nil, nil
	}
	row.At = chatRecordAt(record.Timestamp)
	return []proto.ChatRow{row}, nil, nil
}

func codexChatMeta(payload json.RawMessage) *proto.ChatMeta {
	var fields struct {
		CWD json.RawMessage `json:"cwd"`
		Git struct {
			Branch json.RawMessage `json:"branch"`
		} `json:"git"`
	}
	if json.Unmarshal(payload, &fields) != nil || !utf8.Valid(fields.CWD) || !utf8.Valid(fields.Git.Branch) {
		return nil
	}
	var cwd, branch string
	if json.Unmarshal(fields.CWD, &cwd) != nil || len(fields.Git.Branch) > 0 && json.Unmarshal(fields.Git.Branch, &branch) != nil {
		return nil
	}
	if meta, ok := proto.ChatMetaOf(cwd, branch); ok {
		return &meta
	}
	return nil
}

func codexChatEvent(payload json.RawMessage) proto.ChatRow {
	var event struct {
		Type        string          `json:"type"`
		Message     string          `json:"message"`
		Text        string          `json:"text"`
		Images      json.RawMessage `json:"images"`
		LocalImages json.RawMessage `json:"local_images"`
		Item        json.RawMessage `json:"item"`
		Duration    json.RawMessage `json:"duration_ms"`
		Error       json.RawMessage `json:"error"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return proto.ChatRow{}
	}
	switch event.Type {
	case "item_completed":
		return codexChatCompletedItem(event.Item)
	case "user_message":
		row := proto.ChatRow{Kind: proto.ChatKindUser, Text: event.Message}
		budget := proto.MaxChatLineBlocks
		countImage := func(part json.RawMessage) {
			if len(part) > 0 && part[0] == '"' {
				row.Images++
			}
		}
		remoteCut := codexChatArray(event.Images, &budget, countImage)
		localCut := codexChatArray(event.LocalImages, &budget, countImage)
		row.Truncated = remoteCut || localCut
		return codexChatVisibleText(row)
	case "agent_message":
		return codexChatVisibleText(proto.ChatRow{Kind: proto.ChatKindText, Text: event.Message})
	case "agent_reasoning":
		return codexChatVisibleText(proto.ChatRow{Kind: proto.ChatKindThinking, Text: event.Text})
	case "task_complete", "turn_complete":
		row := proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: codexChatDuration(event.Duration)}
		if len(event.Error) > 0 && event.Error[0] == '{' {
			var failure struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(event.Error, &failure)
			row.Notice, row.Text = proto.ChatNoticeAPIError, failure.Message
		}
		return row
	case "turn_aborted":
		return proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted, DurationMs: codexChatDuration(event.Duration)}
	}
	return proto.ChatRow{}
}

func codexChatDuration(raw json.RawMessage) *float64 {
	var ms *float64
	if json.Unmarshal(raw, &ms) == nil && ms != nil && *ms >= 0 && *ms < float64(1<<63)/float64(time.Millisecond) {
		return ms
	}
	return nil
}

func codexChatCompletedItem(payload json.RawMessage) proto.ChatRow {
	var item struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Summary json.RawMessage `json:"summary_text"`
	}
	if json.Unmarshal(payload, &item) != nil {
		return proto.ChatRow{}
	}
	var row proto.ChatRow
	switch item.Type {
	case "UserMessage":
		row = codexChatContent(item.Content, proto.ChatKindUser, "text")
	case "AgentMessage":
		row = codexChatContent(item.Content, proto.ChatKindText, "Text")
	case "Reasoning":
		var text strings.Builder
		budget := proto.MaxChatLineBlocks
		cut := codexChatArray(item.Summary, &budget, func(part json.RawMessage) {
			var value string
			if json.Unmarshal(part, &value) == nil && strings.TrimSpace(value) != "" {
				if text.Len() > 0 {
					text.WriteString("\n\n")
				}
				text.WriteString(value)
			}
		})
		row = proto.ChatRow{Kind: proto.ChatKindThinking, Text: text.String(), Truncated: cut}
	}
	return codexChatVisibleText(row)
}

func codexChatVisibleText(row proto.ChatRow) proto.ChatRow {
	if strings.TrimSpace(row.Text) == "" && row.Images == 0 {
		return proto.ChatRow{}
	}
	return row
}

func codexChatContent(raw json.RawMessage, kind, textType string) proto.ChatRow {
	row := proto.ChatRow{Kind: kind}
	var text strings.Builder
	budget := proto.MaxChatLineBlocks
	row.Truncated = codexChatArray(raw, &budget, func(part json.RawMessage) {
		var block struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(part, &block) != nil {
			return
		}
		switch block.Type {
		case textType:
			if kind == proto.ChatKindToolResult && text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(block.Text)
		case "image", "local_image":
			if kind == proto.ChatKindUser {
				row.Images++
			}
		}
	})
	row.Text = text.String()
	return row
}

// Walk only the permitted number of blocks, without allocating a slice for a
// large array. The enclosing record has already passed JSON validation.
func codexChatArray(raw json.RawMessage, budget *int, visit func(json.RawMessage)) (truncated bool) {
	if len(raw) == 0 || raw[0] != '[' {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return false
	}
	var part json.RawMessage
	for dec.More() {
		if *budget == 0 {
			return true
		}
		if dec.Decode(&part) != nil {
			return false
		}
		*budget--
		visit(part)
	}
	return false
}

func codexChatTool(payload json.RawMessage) proto.ChatRow {
	var tool struct {
		Type      string          `json:"type"`
		CallID    string          `json:"call_id"`
		Name      string          `json:"name"`
		Arguments string          `json:"arguments"`
		Input     string          `json:"input"`
		Output    json.RawMessage `json:"output"`
	}
	if json.Unmarshal(payload, &tool) != nil || tool.CallID == "" || len(tool.CallID) > proto.MaxChatToolBytes {
		return proto.ChatRow{}
	}
	switch tool.Type {
	case "function_call", "custom_tool_call":
		if tool.Name == "" {
			return proto.ChatRow{}
		}
		row := proto.ChatRow{Kind: proto.ChatKindToolUse, ToolID: tool.CallID, Tool: chatCut(tool.Name, proto.MaxChatToolBytes)}
		if tool.Type == "custom_tool_call" {
			row.Text = tool.Input
			return row
		}
		row.Text = tool.Arguments
		if tool.Name == "exec_command" {
			var args struct {
				Cmd string `json:"cmd"`
			}
			if json.Unmarshal([]byte(tool.Arguments), &args) == nil && args.Cmd != "" {
				row.Summary = chatSummary(args.Cmd)
				row.Text = args.Cmd
			}
		}
		return row
	case "function_call_output", "custom_tool_call_output":
		if len(tool.Output) == 0 {
			return proto.ChatRow{}
		}
		if tool.Output[0] == '[' {
			row := codexChatContent(tool.Output, proto.ChatKindToolResult, "input_text")
			row.ToolID = tool.CallID
			return row
		}
		var text string
		if tool.Output[0] == '"' && json.Unmarshal(tool.Output, &text) == nil {
			return proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: tool.CallID, Text: text}
		}
	}
	return proto.ChatRow{}
}
