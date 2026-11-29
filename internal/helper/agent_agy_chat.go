package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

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
	close := "</" + tag + ">"
	end := strings.Index(body, close)
	if tag == "SYSTEM_MESSAGE" {
		// A reply or tool output can quote the closing tag.
		end = strings.LastIndex(body, close)
	}
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(body[:end])
}

type agyChatCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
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
	Calls    []agyChatCall   `json:"tool_calls"`
}

var agyExitCode = regexp.MustCompile(`^Command exited with code (-?[0-9]+)(?:\.|$|\s)`)
var agyLineChanges = regexp.MustCompile(`\(\+([0-9]+)/-([0-9]+) lines\)`)
var agyUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var agyTaskSender = regexp.MustCompile(`/task-([0-9]+)$`)

func (a agyAgent) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	return a.ChatRecordAtPath("", line)
}

func (agyAgent) ChatRecordAtPath(record string, line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	return agyChatRows(line, record, false), nil, nil
}

func agyChatRows(line []byte, record string, subagent bool) []proto.ChatRow {
	var r agyChatRecord
	if json.Unmarshal(line, &r) != nil {
		return nil
	}
	var rows []proto.ChatRow
	switch r.Type {
	case "USER_INPUT":
		text, images := agyEnvelope(r.Content, "USER_REQUEST"), agyChatImages(r.Media, nil)
		text = strings.TrimSuffix(text, agyWorkflowAgentSuffix)
		row := proto.ChatRow{Kind: proto.ChatKindUser, Text: text, Images: images}
		agyChatUserRefs(r.Content, &row)
		if text != "" || images > 0 || len(row.Invokes) > 0 || len(row.Files) > 0 {
			rows = append(rows, row)
		}
	case "PLANNER_RESPONSE":
		// The reader has already checked the transcript's layout.
		conversation, ok := strings.CutSuffix(record, "/.system_generated/logs/transcript_full.jsonl")
		if !ok {
			conversation = ""
		}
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
				rows = append(rows, agyChatTool(conversation, call.Name, call.Args, "s"+strconv.FormatInt(r.Step+1+int64(i), 10)))
			}
		}
		if strings.TrimSpace(r.Content) != "" && len(r.Calls) == 0 {
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd})
		}
	case "GENERIC":
		text := agyResultText(r.Content)
		row := proto.ChatRow{
			Kind: proto.ChatKindToolResult, ToolID: "s" + strconv.FormatInt(r.Step, 10), Text: text,
			Error: r.Status == "ERROR" || r.Status == "INVALID", Images: agyChatImages(r.Media, nil),
		}
		if agyWorkflowResultRef(text) {
			row.Ref = row.ToolID
		}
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
		if row, ok := agyChatNotice(r.Content, subagent); ok {
			rows = append(rows, row)
		}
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
	return rows
}

func agyChatUserRefs(content string, row *proto.ChatRow) {
	_, request, _ := strings.Cut(content, "<USER_REQUEST>")
	_, afterRequest, _ := strings.Cut(request, "</USER_REQUEST>")
	_, metadata, _ := strings.Cut(afterRequest, "<ADDITIONAL_METADATA>")
	metadata, _, closed := strings.Cut(metadata, "</ADDITIONAL_METADATA>")
	if !closed {
		return
	}
	for metadata != "" && (len(row.Invokes) < proto.MaxChatRowInvokes || len(row.Files) < proto.MaxChatRowFiles) {
		line, rest, _ := strings.Cut(metadata, "\n")
		line, crlf := strings.CutSuffix(line, "\r")
		dir := strings.HasSuffix(line, " is a [Directory]:")
		if dir || strings.HasSuffix(line, " is a [File]:") {
			file, next, _ := strings.Cut(rest, "\n")
			if crlf {
				file = strings.TrimSuffix(file, "\r")
			}
			if path.IsAbs(file) {
				rest = next
				if dir && !strings.HasSuffix(file, "/") {
					file += "/"
				}
				row.Files = appendChatRowFile(row.Files, file)
			}
		} else if start := strings.Index(line, "<SKILL>"); start >= 0 {
			// The expanded skill can contain arbitrary text, including file markers.
			body, next, closed := strings.Cut(metadata[start+len("<SKILL>"):], "</SKILL>")
			if !closed {
				break
			}
			rest = next
			if header, ok := strings.CutPrefix(body, "The user has explicitly invoked the ("); ok {
				if name, _, ok := strings.Cut(header, ") skill"); ok {
					row.Invokes = appendChatRowInvoke(row.Invokes, proto.ChatInvoke{Name: name})
				}
			}
		}
		metadata = rest
	}
	limitChatRowFileRefs(row)
}

func agyResultText(text string) string {
	for strings.HasPrefix(text, "Created At: ") || strings.HasPrefix(text, "Completed At: ") {
		_, text, _ = strings.Cut(text, "\n")
	}
	return text
}

func (agyAgent) ChatContext(line []byte) *proto.ChatContext {
	var r struct {
		Type      string          `json:"type"`
		Input     json.RawMessage `json:"input_tokens"`
		CacheRead json.RawMessage `json:"cache_read_tokens"`
		Output    json.RawMessage `json:"output_tokens"`
	}
	if json.Unmarshal(line, &r) != nil || r.Type != "PLANNER_RESPONSE" {
		return nil
	}
	if r.Input == nil && r.CacheRead == nil && r.Output == nil {
		return nil
	}
	used := 0
	for _, raw := range []json.RawMessage{r.Input, r.CacheRead, r.Output} {
		if raw == nil {
			continue
		}
		n, ok := chatTokenCount(raw)
		if !ok || n > proto.MaxChatContextTokens-used {
			return nil
		}
		used += n
	}
	return &proto.ChatContext{Used: used}
}

// agyChatNotice maps a SYSTEM_MESSAGE. ok is false for what agy says only to its
// models: its reminders, and its word to the execution model that a review is due
// (ADR-0112).
func agyChatNotice(content string, subagent bool) (row proto.ChatRow, ok bool) {
	body := agyEnvelope(content, "SYSTEM_MESSAGE")
	if body == "" {
		body = content
	}
	switch {
	case strings.HasPrefix(body, "Reminder: "), strings.HasPrefix(body, "[plan review due] "):
		return proto.ChatRow{}, false
	case strings.HasPrefix(body, "[plan review] "):
		return agyHandoff(proto.ChatNoticeToPlanner, body, "report"), true
	case strings.HasPrefix(body, "Plan mode is off: "):
		return agyHandoff(proto.ChatNoticeToExecutor, body, "plan"), true
	}
	row = proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInfo, Text: body}
	first, rest, _ := strings.Cut(body, "\n")
	if !strings.HasPrefix(first, "[Message] ") {
		return row, true
	}
	header, text, found := strings.Cut(first, " content=")
	if !found {
		return row, true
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
			row.Ref = row.ToolID
			result, _, _ := strings.Cut(rest, "\n")
			row.Text = text
			if result != "" {
				row.Text += "\n" + result
			}
			row.Text = chatCut(row.Text, proto.MaxChatTextBytes)
			row.Task = agyBackgroundTask(text, rest)
		}
	} else if agyUUID.MatchString(sender) {
		if subagent {
			return proto.ChatRow{Kind: proto.ChatKindUser, Text: row.Text}, true
		}
		row.Notice, row.Ref = proto.ChatNoticeTask, sender
		row.Task = agyTaskResult("", row.Text)
	} else if sender == "system" && strings.HasPrefix(row.Text, "[swarm] ") {
		row.Notice = proto.ChatNoticeWake
	}
	return row, true
}

// agyHandoff is a handoff between agy Orchestrator's two models (ADR-0112): what
// the one handing over wrote, which agy puts between a line <tag> and the last line
// </tag>, around it its own word to the model taking over. Without them, no text.
func agyHandoff(notice, body, tag string) proto.ChatRow {
	row := proto.ChatRow{Kind: proto.ChatKindNotice, Notice: notice}
	open, close := "\n<"+tag+">\n", "\n</"+tag+">"
	start := strings.Index(body, open)
	if start < 0 {
		return row
	}
	inner := body[start+len(open):]
	end := strings.LastIndex(inner, close)
	if end < 0 {
		return row
	}
	text := strings.TrimSpace(inner[:end])
	row.Text = chatCut(text, proto.MaxChatTextBytes)
	row.Truncated = len(row.Text) < len(text)
	return row
}

func agyBackgroundTask(first, result string) *proto.ChatTask {
	if strings.HasPrefix(result, "Log: file://") {
		result = ""
	} else {
		result, _, _ = strings.Cut(result, "\nLog: file://")
	}
	status := ""
	switch {
	case strings.HasSuffix(first, " finished with result:"):
		status = "completed"
		if strings.HasPrefix(result, `Workflow "`) {
			if _, output, ok := strings.Cut(result, "\nOutput:\n"); ok {
				result = output
			} else if strings.HasSuffix(result, "\nOutput:") {
				result = ""
			}
		}
	case strings.HasSuffix(first, " failed with result:"):
		status = "failed"
		result = strings.TrimPrefix(result, "Encountered error in tool execution: ")
	case strings.HasSuffix(first, " was canceled with result:"):
		status = "killed"
	}
	return agyTaskResult(status, result)
}

func agyTaskResult(status, result string) *proto.ChatTask {
	// Task blocks allow only newlines and tabs among control characters.
	result = claudeTaskPlain(result)
	cut := chatCut(result, proto.MaxChatTaskResult)
	return &proto.ChatTask{Status: status, Result: cut, ResultTruncated: len(cut) < len(result)}
}

func agyChatTool(conversation, name string, raw json.RawMessage, id string) proto.ChatRow {
	row := proto.ChatRow{Kind: proto.ChatKindToolUse, ToolID: id, Tool: chatCut(name, proto.MaxChatToolBytes)}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil {
		return row
	}
	get := func(keys ...string) (string, json.RawMessage) {
		for _, key := range keys {
			var value string
			if b, ok := args[key]; ok && json.Unmarshal(b, &value) == nil && !bytes.Equal(b, []byte("null")) {
				return value, b
			}
		}
		return "", nil
	}
	title, _ := get("toolSummary")
	row.Title = chatSummary(title)
	var summary string
	var target json.RawMessage
	switch name {
	case "read_file", "view_file":
		summary, _ = get("Path", "AbsolutePath")
	case "write_file", "write_to_file":
		summary, target = get("Path", "TargetFile")
		if value, content := get("Content", "CodeContent"); content != nil {
			n := len(value)
			row.Bytes = &n
		}
	case "edit_file", "replace_file_content", "multi_replace_file_content":
		summary, target = get("Path", "TargetFile")
	case "run_command":
		command, _ := get("CommandLine")
		summary, _, _ = strings.Cut(command, "\n")
	}
	row.Summary = chatSummary(summary)
	if target != nil && conversation != "" && path.IsAbs(summary) && path.Clean(summary) == summary {
		row.AgentDir = strings.HasPrefix(summary, path.Dir(conversation)+"/")
		// Use the original path, before the display summary folds or cuts it.
		if utf8.Valid(target) {
			row.Artifact = agyChatArtifact(conversation, summary, args["ArtifactMetadata"])
		}
	}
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

func agyChatArtifact(conversation, target string, raw json.RawMessage) *proto.ChatArtifact {
	var metadata map[string]json.RawMessage
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &metadata)
	}
	// An explicit UserFacing false says it isn't for the user, wherever it lies;
	// a hidden file or agy's own note on a document never is.
	private := string(metadata["UserFacing"]) == "false"
	name := path.Base(target)
	if private || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".metadata.json") {
		return nil
	}
	if metadata == nil && path.Dir(target) != conversation {
		return nil
	}
	var summary string
	_ = json.Unmarshal(metadata["Summary"], &summary)
	artifact := &proto.ChatArtifact{
		Path:     target,
		Summary:  chatFoldSpace(summary, proto.MaxChatArtifactSummary),
		Feedback: string(metadata["RequestFeedback"]) == "true",
	}
	if !artifact.Valid() {
		return nil
	}
	return artifact
}

// agyChatImages walks the media the Chat shows as images (ADR-0063 and ADR-0090):
// those of the types the terminal decodes, in order. agy takes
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

type agyToolResult struct {
	Step    *int64          `json:"step_index"`
	Type    string          `json:"type"`
	Status  string          `json:"status"`
	Content string          `json:"content"`
	Media   json.RawMessage `json:"media"`
}

func agyReadToolResult(line []byte, toolID string) (agyToolResult, bool) {
	var result agyToolResult
	if json.Unmarshal(line, &result) != nil || result.Type != "GENERIC" || result.Step == nil || *result.Step < 0 {
		return agyToolResult{}, false
	}
	return result, toolID == "s"+strconv.FormatInt(*result.Step, 10)
}

var agyToolMediaName = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._-]{0,254}$`)

// ChatImage satisfies chatImageReader; tool images are read through ChatToolFileImage.
func (agyAgent) ChatImage([]byte, string, int) (string, []byte, *proto.Error) {
	return "", nil, chatImageMissing()
}

func (a agyAgent) ChatToolFileImage(ctx context.Context, env Env, record string, line []byte, toolID string, image int, from int64) (proto.ChatImageResult, *proto.Error) {
	missing := proto.ChatImageResult{}
	if ctx.Err() != nil || image < 0 || !a.ChatPath(record) {
		return missing, chatImageMissing()
	}
	r, ok := agyReadToolResult(line, toolID)
	if !ok {
		return missing, chatImageMissing()
	}
	var selected string
	agyChatImages(r.Media, func(uri string) {
		if image == 0 {
			selected = strings.TrimPrefix(uri, "file://")
		}
		image--
	})
	if !path.IsAbs(selected) || path.Clean(selected) != selected {
		return missing, chatImageMissing()
	}
	name := path.Base(selected)
	media := path.Dir(selected)
	logs := path.Dir(media)
	system := path.Dir(logs)
	conversation := path.Dir(path.Dir(path.Dir(record)))
	if !agyToolMediaName.MatchString(name) || path.Base(media) != "media" || path.Base(logs) != "logs" ||
		path.Base(system) != ".system_generated" || path.Base(path.Dir(system)) != path.Base(conversation) {
		return missing, chatImageMissing()
	}
	// agy can write a path under a different HOME. Only the leaf is opened,
	// relative to the subscribed record, with chat's ownership and nofollow checks.
	f, info, _, err := openChatFile(path.Join(path.Dir(record), "media", name), env)
	if err != nil {
		return missing, chatImageMissing()
	}
	defer f.Close()
	return chatFileImageChunk(ctx, f, info.Size(), from)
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
