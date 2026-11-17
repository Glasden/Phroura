package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

func (a agyAgent) ChatPath(name string) bool {
	spec, _ := proto.LookupAgent(a.Kind())
	return spec.TranscriptRoot(name) != ""
}

// ChatRecordTime also observes timestamps on steps which produce no Chat rows.
func (agyAgent) ChatRecordTime(line []byte) string {
	var record struct {
		At json.RawMessage `json:"created_at"`
	}
	if json.Unmarshal(line, &record) != nil {
		return ""
	}
	return chatRecordAt(record.At)
}

func agyEnvelope(content, tag string) string {
	// The explanatory SYSTEM_MESSAGE prefix itself mentions the opening tag.
	// Prefer its own line for that envelope; user requests start at the first tag.
	open := "<" + tag + ">"
	start := strings.Index(content, open)
	if tag == "SYSTEM_MESSAGE" {
		if ownLine := strings.Index(content, "\n"+open); ownLine >= 0 {
			start = ownLine + 1
		}
	}
	if start < 0 {
		return ""
	}
	body := content[start+len(open):]
	body, _, ok := strings.Cut(body, "</"+tag+">")
	if !ok {
		return ""
	}
	return strings.TrimSpace(body)
}

type agyChatRecord struct {
	Step     int64           `json:"step_index"`
	Type     string          `json:"type"`
	Status   string          `json:"status"`
	At       json.RawMessage `json:"created_at"`
	Content  string          `json:"content"`
	Thinking string          `json:"thinking"`
	Error    string          `json:"error"`
	Media    json.RawMessage `json:"media"`
	Calls    []struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"tool_calls"`
}

var agyExitCode = regexp.MustCompile(`^Command exited with code (-?[0-9]+)(?:\.|$|\s)`)
var agyLineChanges = regexp.MustCompile(`\(\+([0-9]+)/-([0-9]+) lines\)`)
var agyUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var agyTaskSender = regexp.MustCompile(`/task-([0-9]+)$`)

func (agyAgent) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	var r agyChatRecord
	if json.Unmarshal(line, &r) != nil {
		return nil, nil, nil
	}
	var rows []proto.ChatRow
	switch r.Type {
	case "USER_INPUT":
		text, images := agyEnvelope(r.Content, "USER_REQUEST"), agyChatImages(r.Media, nil)
		if text != "" || images > 0 {
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindUser, Text: text, Images: images})
		}
	case "PLANNER_RESPONSE":
		if r.Thinking != "" {
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindThinking, Text: r.Thinking})
		}
		if r.Content != "" {
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindText, Text: r.Content})
		}
		for i, call := range r.Calls {
			if len(rows) == proto.MaxChatLineBlocks {
				rows[len(rows)-1].Truncated = true
				break
			}
			if call.Name != "" {
				rows = append(rows, agyChatTool(call.Name, call.Args, "s"+strconv.FormatInt(r.Step+1+int64(i), 10)))
			}
		}
		if strings.TrimSpace(r.Content) != "" && len(r.Calls) == 0 {
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd})
		}
	case "GENERIC":
		text := r.Content
		for strings.HasPrefix(text, "Created At: ") || strings.HasPrefix(text, "Completed At: ") {
			_, tail, more := strings.Cut(text, "\n")
			text = tail
			if !more {
				break
			}
		}
		row := proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: "s" + strconv.FormatInt(r.Step, 10), Text: text, Error: r.Status == "ERROR" || r.Status == "INVALID"}
		if m := agyExitCode.FindStringSubmatch(text); m != nil {
			n, err := strconv.ParseInt(m[1], 10, 64)
			row.Error = row.Error || err != nil || n != 0
		}
		if m := agyLineChanges.FindStringSubmatch(text); m != nil {
			a, e1 := strconv.Atoi(m[1])
			d, e2 := strconv.Atoi(m[2])
			if e1 == nil && e2 == nil {
				row.Added, row.Removed = &a, &d
			}
		}
		rows = append(rows, row)
	case "SYSTEM_MESSAGE":
		rows = append(rows, agyChatNotice(r.Content))
	case "ERROR_MESSAGE":
		text := r.Error
		if text == "" {
			text = strings.TrimPrefix(r.Content, "Error: ")
		}
		rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeAPIError, Text: text})
	case "CHECKPOINT":
		rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted})
	}
	at := chatRecordAt(r.At)
	for i := range rows {
		rows[i].At = at
	}
	return rows, nil, nil
}

func agyChatNotice(content string) proto.ChatRow {
	body := agyEnvelope(content, "SYSTEM_MESSAGE")
	if body == "" {
		body = content
	}
	row := proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInfo, Text: body}
	first, rest, _ := strings.Cut(body, "\n")
	if !strings.HasPrefix(first, "[Message] ") {
		return row
	}
	header, text, ok := strings.Cut(first, " content=")
	if !ok {
		return row
	}
	sender := ""
	for _, field := range strings.Fields(header) {
		if value, found := strings.CutPrefix(field, "sender="); found {
			sender = value
			break
		}
	}
	row.Text = text
	if rest != "" {
		row.Text += "\n" + rest
	}
	if match := agyTaskSender.FindStringSubmatch(sender); match != nil {
		n, err := strconv.ParseUint(match[1], 10, 63)
		if err == nil {
			row.Notice, row.ToolID = proto.ChatNoticeTask, "s"+strconv.FormatUint(n, 10)
			result, _, _ := strings.Cut(rest, "\n")
			row.Text = text
			if result != "" {
				row.Text += "\n" + result
			}
			row.Text = chatCut(row.Text, proto.MaxChatTextBytes)
		}
	} else if agyUUID.MatchString(sender) {
		row.Notice = proto.ChatNoticeWake
	}
	return row
}

func agyChatTool(name string, raw json.RawMessage, id string) proto.ChatRow {
	row := proto.ChatRow{Kind: proto.ChatKindToolUse, ToolID: id, Tool: chatCut(name, proto.MaxChatToolBytes)}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return row
	}
	get := func(keys ...string) (string, bool) {
		for _, key := range keys {
			var value string
			if b, ok := args[key]; ok && json.Unmarshal(b, &value) == nil && !bytes.Equal(b, []byte("null")) {
				return value, true
			}
		}
		return "", false
	}
	title, _ := get("toolSummary")
	row.Title = chatSummary(title)
	var summary string
	switch name {
	case "read_file", "view_file":
		summary, _ = get("Path", "AbsolutePath")
	case "write_file", "write_to_file":
		summary, _ = get("Path", "TargetFile")
		if value, ok := get("Content", "CodeContent"); ok {
			n := len(value)
			row.Bytes = &n
		}
	case "edit_file", "replace_file_content", "multi_replace_file_content":
		summary, _ = get("Path", "TargetFile")
	case "run_command":
		command, _ := get("CommandLine")
		summary, _, _ = strings.Cut(command, "\n")
	}
	row.Summary = chatSummary(summary)
	// Preserve the record's parameter order and native value types.
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return row
	}
	var text strings.Builder
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			break
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			break
		}
		var s string
		if len(value) > 0 && value[0] == '"' {
			_ = json.Unmarshal(value, &s)
		} else {
			var compact bytes.Buffer
			_ = json.Compact(&compact, value)
			s = compact.String()
		}
		field := key.(string) + ": " + s
		if text.Len() > 0 {
			field = "\n" + field
		}
		available := proto.MaxChatTextBytes - text.Len()
		if len(field) > available {
			field = chatCut(field, available)
			row.Truncated = true
		}
		text.WriteString(field)
		if row.Truncated || text.Len() >= proto.MaxChatTextBytes {
			row.Truncated = row.Truncated || dec.More()
			break
		}
	}
	row.Text = text.String()
	return row
}

// agyChatImages walks the media of a user's message that the Chat shows as its
// images (ADR-0063): those of the types the terminal decodes, in order. agy takes
// others too (BMP, TIFF, SVG), which are not counted.
func agyChatImages(media json.RawMessage, visit func(uri string)) int {
	var items []json.RawMessage
	if len(media) == 0 || json.Unmarshal(media, &items) != nil {
		return 0
	}
	n := 0
	for _, raw := range items {
		if n == proto.MaxChatAttachments {
			break
		}
		var item struct {
			Type string  `json:"mime_type"`
			URI  *string `json:"uri"`
		}
		if json.Unmarshal(raw, &item) != nil || item.URI == nil || !proto.ChatImageType(strings.ToLower(item.Type)) {
			continue
		}
		if visit != nil {
			visit(*item.URI)
		}
		n++
	}
	return n
}

// ChatImage has nothing to give: agy's tool results carry no images in the Chat.
func (agyAgent) ChatImage([]byte, string, int) (string, []byte, *proto.Error) {
	return "", nil, chatImageMissing()
}

// ChatUserImage reads the copy agy keeps of an image the user sent, in the
// conversation's .user_uploaded directory, as Codex's local images are read.
func (agyAgent) ChatUserImage(ctx context.Context, line []byte, image int, from int64) (proto.ChatImageResult, *proto.Error) {
	var r agyChatRecord
	if ctx.Err() != nil || image < 0 || json.Unmarshal(line, &r) != nil || r.Type != "USER_INPUT" {
		return proto.ChatImageResult{}, chatImageMissing()
	}
	selected, found := "", false
	agyChatImages(r.Media, func(uri string) {
		if image == 0 {
			selected, found = uri, true
		}
		image--
	})
	if !found || path.Base(path.Dir(selected)) != ".user_uploaded" {
		return proto.ChatImageResult{}, chatImageMissing()
	}
	return chatLocalImage(ctx, selected, from)
}
