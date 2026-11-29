package helper

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (codexAgent) ChatPath(name string) bool {
	spec, _ := proto.LookupAgent(proto.AgentCodex)
	return spec.TranscriptRoot(name) != ""
}

// Both history modes have raw model messages, including injected context. Only
// the display events identify user input, and each mode persists its own set.
func (codexAgent) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	var record struct {
		Type      string          `json:"type"`
		Timestamp json.RawMessage `json:"timestamp"`
		Payload   json.RawMessage `json:"payload"`
		Ordinal   *uint64         `json:"ordinal"`
	}
	if json.Unmarshal(line, &record) != nil {
		return nil, nil, nil
	}
	var rows []proto.ChatRow
	var model *proto.ChatModel
	switch record.Type {
	case "session_meta":
		return nil, codexChatMeta(record.Payload), nil
	case "turn_context":
		var context struct {
			Model  json.RawMessage `json:"model"`
			Effort json.RawMessage `json:"effort"`
		}
		if json.Unmarshal(record.Payload, &context) != nil {
			return nil, nil, nil
		}
		return nil, nil, codexChatModel(context.Model, context.Effort, "")
	case "event_msg":
		rows, model = codexChatEvent(record.Payload)
	case "response_item":
		if row := codexChatTool(record.Payload, record.Ordinal != nil); row.Kind != "" {
			rows = []proto.ChatRow{row}
		}
	case "compacted":
		rows = []proto.ChatRow{{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted}}
	}
	if len(rows) > 0 {
		at := chatRecordAt(record.Timestamp)
		for i := range rows {
			rows[i].At = at
		}
	}
	return rows, nil, model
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

func codexChatModel(id, effort json.RawMessage, tier string) *proto.ChatModel {
	var model proto.ChatModel
	if utf8.Valid(id) {
		_ = json.Unmarshal(id, &model.ID)
		if !(proto.ChatModel{ID: model.ID}).Valid() {
			model.ID = ""
		}
	}
	_ = json.Unmarshal(effort, &model.Effort)
	if !proto.ValidCodexChatEffort(model.Effort) {
		model.Effort = ""
	}
	switch tier {
	case "default":
		model.Speed = proto.ChatSpeedStandard
	case proto.ChatSpeedPriority, proto.ChatSpeedUltrafast:
		model.Speed = tier
	}
	if !model.Valid() {
		return nil
	}
	return &model
}

func codexChatEvent(payload json.RawMessage) ([]proto.ChatRow, *proto.ChatModel) {
	var event struct {
		Type        string          `json:"type"`
		Message     string          `json:"message"`
		Text        string          `json:"text"`
		Images      json.RawMessage `json:"images"`
		LocalImages json.RawMessage `json:"local_images"`
		Item        json.RawMessage `json:"item"`
		Duration    json.RawMessage `json:"duration_ms"`
		Error       json.RawMessage `json:"error"`
		Settings    json.RawMessage `json:"thread_settings"`
		Info        json.RawMessage `json:"info"`
		Window      json.RawMessage `json:"model_context_window"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return nil, nil
	}
	var row proto.ChatRow
	switch event.Type {
	case "token_count", "task_started":
		raw := event.Window
		if event.Type == "token_count" {
			var info struct {
				Window json.RawMessage `json:"model_context_window"`
			}
			if json.Unmarshal(event.Info, &info) != nil {
				return nil, nil
			}
			raw = info.Window
		}
		if window, ok := chatTokenCount(raw); ok && window > 0 {
			return nil, &proto.ChatModel{Window: window}
		}
		return nil, nil
	case "thread_settings_applied":
		var settings struct {
			Model       json.RawMessage `json:"model"`
			Effort      json.RawMessage `json:"reasoning_effort"`
			ServiceTier json.RawMessage `json:"service_tier"`
		}
		if json.Unmarshal(event.Settings, &settings) != nil {
			return nil, nil
		}
		var tier string
		_ = json.Unmarshal(settings.ServiceTier, &tier)
		return nil, codexChatModel(settings.Model, settings.Effort, tier)
	case "item_completed":
		return codexChatCompletedItem(event.Item), nil
	case "user_message":
		row = proto.ChatRow{Kind: proto.ChatKindUser, Text: event.Message}
		budget := proto.MaxChatLineBlocks
		countImage := func(part json.RawMessage) {
			if len(part) > 0 && part[0] == '"' {
				row.Images++
			}
		}
		remoteCut := codexChatArray(event.Images, &budget, countImage)
		localCut := codexChatArray(event.LocalImages, &budget, countImage)
		row.Truncated = remoteCut || localCut
		row = codexChatVisibleText(row)
	case "agent_message":
		row = codexChatVisibleText(proto.ChatRow{Kind: proto.ChatKindText, Text: event.Message})
	case "agent_reasoning":
		row = codexChatVisibleText(proto.ChatRow{Kind: proto.ChatKindThinking, Text: event.Text})
	case "task_complete", "turn_complete":
		row = proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: codexChatDuration(event.Duration)}
		if len(event.Error) > 0 && event.Error[0] == '{' {
			var failure struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(event.Error, &failure)
			row.Notice, row.Text = proto.ChatNoticeAPIError, failure.Message
		}
	case "turn_aborted":
		row = proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted, DurationMs: codexChatDuration(event.Duration)}
	}
	if row.Kind == "" {
		return nil, nil
	}
	return []proto.ChatRow{row}, nil
}

func codexChatDuration(raw json.RawMessage) *float64 {
	var ms *float64
	if json.Unmarshal(raw, &ms) == nil && ms != nil && *ms >= 0 && *ms < float64(1<<63)/float64(time.Millisecond) {
		return ms
	}
	return nil
}

func codexChatCompletedItem(payload json.RawMessage) []proto.ChatRow {
	var item struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Summary json.RawMessage `json:"summary_text"`
	}
	if json.Unmarshal(payload, &item) != nil {
		return nil
	}
	var row proto.ChatRow
	switch item.Type {
	case "UserMessage":
		row = codexChatContent(item.Content, proto.ChatKindUser, "text")
	case "AgentMessage":
		row = codexChatContent(item.Content, proto.ChatKindText, "Text")
	case "FileChange":
		return codexChatFileRows(payload)
	case "ImageView":
		return codexChatImageRows(payload)
	case "CommandExecution":
		return codexChatCommandRows(payload)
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
	if row = codexChatVisibleText(row); row.Kind == "" {
		return nil
	}
	return []proto.ChatRow{row}
}

func codexChatVisibleText(row proto.ChatRow) proto.ChatRow {
	if strings.TrimSpace(row.Text) == "" && row.Images == 0 && len(row.Invokes) == 0 {
		return proto.ChatRow{}
	}
	return row
}

func codexChatContent(raw json.RawMessage, kind, textType string) proto.ChatRow {
	row := proto.ChatRow{Kind: kind}
	var text strings.Builder
	type userTextBlock struct {
		text     string
		elements json.RawMessage
	}
	var userText []userTextBlock
	budget := proto.MaxChatLineBlocks
	row.Truncated = codexChatArray(raw, &budget, func(part json.RawMessage) {
		var block struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			Elements json.RawMessage `json:"text_elements"`
			Name     json.RawMessage `json:"name"`
		}
		if json.Unmarshal(part, &block) != nil {
			return
		}
		switch block.Type {
		case textType:
			if kind == proto.ChatKindUser {
				userText = append(userText, userTextBlock{block.Text, block.Elements})
				return
			}
			if kind == proto.ChatKindToolResult && text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(block.Text)
		case "input_image":
			if kind == proto.ChatKindToolResult {
				if _, ok := codexChatImageURL(part); ok {
					row.Images++
				}
			}
		case "image", "local_image":
			if kind == proto.ChatKindUser {
				row.Images++
			}
		case "skill":
			if kind == proto.ChatKindUser && len(row.Invokes) < proto.MaxChatRowInvokes && utf8.Valid(block.Name) {
				var name string
				if json.Unmarshal(block.Name, &name) == nil {
					row.Invokes = appendChatRowInvoke(row.Invokes, proto.ChatInvoke{Name: name, Prefix: proto.ChatSkillPrefix})
				}
			}
		}
	})
	imagesLeft := row.Images
	for _, block := range userText {
		text.WriteString(codexChatStripImageLabels(block.text, block.elements, &imagesLeft))
	}
	row.Text = text.String()
	return row
}

var codexChatImageLabel = regexp.MustCompile(`^\[Image #[1-9][0-9]*\]$`)

// Codex annotates generated image labels with byte ranges. Leave literal labels
// and text from older records without those annotations intact.
func codexChatStripImageLabels(text string, elements json.RawMessage, imagesLeft *int) string {
	if *imagesLeft == 0 || len(elements) == 0 {
		return text
	}
	var clean strings.Builder
	from, budget := 0, proto.MaxChatLineBlocks
	codexChatArray(elements, &budget, func(part json.RawMessage) {
		if *imagesLeft == 0 {
			return
		}
		var element struct {
			Range struct{ Start, End int } `json:"byte_range"`
			Label string                   `json:"placeholder"`
		}
		if json.Unmarshal(part, &element) != nil {
			return
		}
		start, end := element.Range.Start, element.Range.End
		if start < from || end <= start || end > len(text) || text[start:end] != element.Label || !codexChatImageLabel.MatchString(element.Label) {
			return
		}
		clean.WriteString(text[from:start])
		from = end
		last, _ := utf8.DecodeLastRuneInString(clean.String())
		if from < len(text) && text[from] == ' ' && (clean.Len() == 0 || unicode.IsSpace(last)) {
			from++
		}
		*imagesLeft--
	})
	if from == 0 {
		return text
	}
	clean.WriteString(text[from:])
	return clean.String()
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

func codexChatTool(payload json.RawMessage, paginated bool) proto.ChatRow {
	var tool struct {
		Type      string           `json:"type"`
		CallID    string           `json:"call_id"`
		Name      string           `json:"name"`
		Namespace *json.RawMessage `json:"namespace"`
		Arguments string           `json:"arguments"`
		Input     string           `json:"input"`
		Output    json.RawMessage  `json:"output"`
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
		defaultNamespace := tool.Namespace == nil || string(*tool.Namespace) == `""`
		if tool.Type == "custom_tool_call" {
			row.Text = tool.Input
			if tool.Name == "exec" && defaultNamespace {
				row.Script = codexPTCLabel(&row) && paginated
			}
			return row
		}
		row.Text = tool.Arguments
		if tool.Name == "wait" && defaultNamespace && paginated {
			row.Script = codexPTCWait(tool.Arguments)
		}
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

func (codexAgent) ChatContext(line []byte) *proto.ChatContext {
	var record struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "event_msg" {
		return nil
	}
	var event struct {
		Type string          `json:"type"`
		Info json.RawMessage `json:"info"`
	}
	if json.Unmarshal(record.Payload, &event) != nil || event.Type != "token_count" {
		return nil
	}
	var info struct {
		LastUsage json.RawMessage `json:"last_token_usage"`
	}
	if json.Unmarshal(event.Info, &info) != nil {
		return nil
	}
	var usage struct {
		Total json.RawMessage `json:"total_tokens"`
	}
	if json.Unmarshal(info.LastUsage, &usage) != nil {
		return nil
	}
	if used, ok := chatTokenCount(usage.Total); ok {
		return &proto.ChatContext{Used: used}
	}
	return nil
}
