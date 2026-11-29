package helper

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (claudeAgent) ChatPath(name string) bool {
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	return spec.TranscriptRoot(name) != ""
}

func claudeTag(text, tag string) (string, bool) {
	_, rest, ok := strings.Cut(text, "<"+tag+">")
	if !ok {
		return "", false
	}
	body, _, ok := strings.Cut(rest, "</"+tag+">")
	return body, ok
}
func claudeChatUser(text string) []proto.ChatRow { return claudeChatUserSource(text, "") }
func claudeChatUserSource(text, origin string) []proto.ChatRow {
	original := text
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	user := func(t string) []proto.ChatRow {
		row := proto.ChatRow{Kind: proto.ChatKindUser, Text: t, Files: claudeChatFileRefs(t)}
		limitChatRowFileRefs(&row)
		return []proto.ChatRow{row}
	}
	notice := func(k, t string) []proto.ChatRow {
		return []proto.ChatRow{{Kind: proto.ChatKindNotice, Notice: k, Text: t}}
	}
	if body, ok := unwrapClaudePastedContent(text); ok {
		return user(body)
	}
	if strings.HasPrefix(text, "<bash-input>") && strings.HasSuffix(text, "</bash-input>") {
		body := text[len("<bash-input>") : len(text)-len("</bash-input>")]
		if !strings.Contains(body, "<bash-input>") && !strings.Contains(body, "</bash-input>") {
			return user("!" + body)
		}
	}
	if strings.HasPrefix(text, "<command-name>") || strings.HasPrefix(text, "<command-message>") {
		if cmd, ok := claudeTag(text, "command-name"); ok && strings.TrimSpace(cmd) != "" {
			cmd = strings.TrimSpace(cmd)
			invoke := proto.ChatInvoke{Name: claudeMCPCommandName(strings.TrimPrefix(cmd, "/"))}
			if invoke.Valid() && invoke.Name != strings.TrimPrefix(cmd, "/") {
				cmd = "/" + invoke.Name // an MCP prompt, as §6.39 lists it
			}
			args, _ := claudeTag(text, "command-args")
			if args = strings.TrimSpace(args); args != "" {
				cmd += " " + args
			}
			rows := user(cmd)
			rows[0].Invokes = appendChatRowInvoke(nil, invoke)
			return rows
		}
	}
	if origin == "human" {
		return user(original)
	}
	tags := []string{"local-command-stdout", "local-command-stderr", "bash-stdout", "bash-stderr"}
	output := false
	for _, tag := range tags {
		output = output || strings.HasPrefix(text, "<"+tag+">")
	}
	if output {
		var parts []string
		for len(text) > 0 {
			earliest := -1
			found := ""
			for _, tag := range tags {
				if i := strings.Index(text, "<"+tag+">"); i >= 0 && (earliest < 0 || i < earliest) {
					earliest = i
					found = tag
				}
			}
			if earliest < 0 {
				break
			}
			rest := text[earliest+len(found)+2:]
			body, tail, ok := strings.Cut(rest, "</"+found+">")
			if !ok {
				break
			}
			parts = append(parts, body)
			text = tail
		}
		t := strings.TrimSpace(strings.Join(parts, "\n"))
		if t != "" {
			return notice(proto.ChatNoticeCommand, t)
		}
		return nil
	}
	if claudeChatTaskPrefix(text) {
		summary, ok := claudeTag(text, "summary")
		if !ok {
			return nil
		}
		return []proto.ChatRow{claudeTaskNotice(text, summary)}
	}
	if claudeChatInterrupted(text) {
		return notice(proto.ChatNoticeInterrupted, "")
	}
	if knownClaudeHarness(text) {
		return nil
	}
	if origin != "" {
		if origin == "task-notification" {
			return notice(proto.ChatNoticeTask, text)
		}
		return notice(proto.ChatNoticeInfo, text)
	}
	return user(text)
}

var claudeChatFileLineRange = regexp.MustCompile(`#L?[0-9]+(?:-[0-9]+)?$`)

func claudeChatFileRefs(text string) []string {
	var files []string
	for from := 0; from < len(text) && len(files) < proto.MaxChatRowFiles; {
		next := strings.IndexByte(text[from:], '@')
		if next < 0 {
			break
		}
		at := from + next
		from = at + 1
		if at > 0 {
			previous, _ := utf8.DecodeLastRuneInString(text[:at])
			if !unicode.IsSpace(previous) {
				continue
			}
		}
		tail := text[from:]
		file := ""
		if strings.HasPrefix(tail, `"`) {
			if quoted, _, ok := strings.Cut(tail[1:], `"`); ok {
				file = quoted
				from += len(quoted) + 2
			}
		}
		if from == at+1 {
			end := strings.IndexFunc(tail, unicode.IsSpace)
			if end < 0 {
				end = len(tail)
			}
			file = tail[:end]
			from += end
		}
		if suffix := claudeChatFileLineRange.FindStringIndex(file); suffix != nil {
			file = file[:suffix[0]]
		}
		if !strings.HasPrefix(file, "agent-") {
			files = appendChatRowFile(files, file)
		}
	}
	return files
}

func chatCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Only the tool-use branch decodes these fields; unrelated block fields must
// never discard text or tool completion records.
type claudeChatBlock struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}
type claudeChatBudget struct {
	blocks    int
	truncated bool
}

// One budget covers all arrays in a transcript record, including tool results.
// Reuse the RawMessage storage rather than materializing an unbounded slice.
func (b *claudeChatBudget) walk(raw json.RawMessage, visit func(string, json.RawMessage)) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return true
	}
	if raw[0] != '[' {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return false
	}
	var block json.RawMessage
	for dec.More() {
		if b.blocks >= proto.MaxChatLineBlocks {
			b.truncated = true
			return true
		}
		b.blocks++
		if dec.Decode(&block) != nil {
			return false
		}
		var header struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(block, &header) != nil {
			continue
		}
		visit(header.Type, block)
	}
	_, err := dec.Token()
	return err == nil
}
func claudeChatString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	var text string
	err := json.Unmarshal(raw, &text)
	return text, err == nil
}
func claudeChatMessage(raw json.RawMessage) (json.RawMessage, bool) {
	var message struct {
		Content json.RawMessage `json:"content"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &message) != nil {
		return nil, false
	}
	return message.Content, true
}
func claudeChatOrigin(raw json.RawMessage) string {
	var origin struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &origin) != nil {
		return ""
	}
	return origin.Kind
}
func chatRecordAt(raw json.RawMessage) string {
	text, ok := claudeChatString(raw)
	if !ok {
		return ""
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return ""
	}
	if len(text) > 128 {
		return at.Format(time.RFC3339Nano)
	}
	return text
}

// ChatRows preserves the row-only adapter entry point for callers.
func (a claudeAgent) ChatRows(line []byte) []proto.ChatRow {
	rows, _, _ := a.ChatRecord(line)
	return rows
}

// Mapping is based on both role and origin (ADR-0023). Each branch decodes
// only its own fields; a malformed block never discards neighboring blocks.
func (claudeAgent) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	return claudeChatRecord(line, false)
}

// claudeChatRecord maps one record of a conversation, or with sidechain one of a
// subagent's own record: each file holds the one kind, and a line of the other
// in it is not its own.
func claudeChatRecord(line []byte, sidechain bool) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	var header struct {
		Type        string          `json:"type"`
		IsSidechain bool            `json:"isSidechain"`
		CWD         json.RawMessage `json:"cwd"`
		GitBranch   json.RawMessage `json:"gitBranch"`
		QuerySource json.RawMessage `json:"querySource"`
	}
	if json.Unmarshal(line, &header) != nil || header.IsSidechain != sidechain {
		return nil, nil, nil
	}
	// Decode only these small fields; invalid metadata must not discard rows.
	var meta *proto.ChatMeta
	cwd, cwdOK := claudeChatString(header.CWD)
	branch, branchOK := claudeChatString(header.GitBranch)
	if cwdOK && (len(header.GitBranch) == 0 || branchOK && header.GitBranch[0] == '"') && utf8.Valid(header.CWD) && utf8.Valid(header.GitBranch) {
		if value, ok := proto.ChatMetaOf(cwd, branch); ok {
			meta = &value
		}
	}
	var model *proto.ChatModel
	var rows []proto.ChatRow
	var timestamp json.RawMessage
	budget := &claudeChatBudget{}
	notice := func(kind, text string) {
		rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: kind, Text: text})
	}
	switch header.Type {
	case "api-request":
		if claudeModelText(header.QuerySource) == "repl_main_thread" {
			var request struct {
				Params json.RawMessage `json:"params"`
			}
			if json.Unmarshal(line, &request) == nil {
				model = claudeRequestModel(request.Params)
			}
		}
	case "assistant":
		var l struct {
			Timestamp          json.RawMessage `json:"timestamp"`
			Message            json.RawMessage `json:"message"`
			IsAPIErrorMessage  bool            `json:"isApiErrorMessage"`
			ThinkingDurationMs *float64        `json:"thinkingDurationMs"`
			IsVirtual          bool            `json:"isVirtual"`
		}
		if json.Unmarshal(line, &l) != nil {
			return nil, meta, model
		}
		timestamp = l.Timestamp
		content, ok := claudeChatMessage(l.Message)
		if !ok {
			return nil, meta, model
		}
		var apiText strings.Builder
		if !budget.walk(content, func(kind string, raw json.RawMessage) {
			switch kind {
			case "text":
				var b struct {
					Text string `json:"text"`
				}
				if json.Unmarshal(raw, &b) != nil {
					return
				}
				if l.IsAPIErrorMessage {
					apiText.WriteString(b.Text)
					return
				}
				if t := strings.TrimSpace(b.Text); t != "" && t != "(no content)" {
					rows = append(rows, proto.ChatRow{Kind: proto.ChatKindText, Text: b.Text})
				}
			case "thinking":
				if l.IsAPIErrorMessage {
					return
				}
				var b struct {
					Thinking string `json:"thinking"`
				}
				if json.Unmarshal(raw, &b) != nil || strings.TrimSpace(b.Thinking) == "" {
					return
				}
				r := proto.ChatRow{Kind: proto.ChatKindThinking, Text: b.Thinking, DurationMs: l.ThinkingDurationMs}
				if l.ThinkingDurationMs != nil && *l.ThinkingDurationMs < 200 && utf8.RuneCountInString(b.Thinking) < 400 {
					r.Kind = proto.ChatKindText
					r.FromThinking = true
					r.DurationMs = nil
				}
				rows = append(rows, r)
			case "tool_use":
				if l.IsAPIErrorMessage {
					return
				}
				var b claudeChatBlock
				if json.Unmarshal(raw, &b) == nil {
					rows = append(rows, claudeChatCodeModeTool(claudeChatTool(b), l.IsVirtual))
				}
			}
		}) {
			return nil, meta, model
		}
		if l.IsAPIErrorMessage {
			notice(proto.ChatNoticeAPIError, apiText.String())
		}
	case "user":
		var l struct {
			Timestamp                 json.RawMessage `json:"timestamp"`
			Message                   json.RawMessage `json:"message"`
			Origin                    json.RawMessage `json:"origin"`
			ImagePasteIDs             json.RawMessage `json:"imagePasteIds"`
			ToolUseResult             json.RawMessage `json:"toolUseResult"`
			InterruptedMessageID      string          `json:"interruptedMessageId"`
			TurnOrigin                string          `json:"turnOrigin"`
			IsMeta                    bool            `json:"isMeta"`
			IsCompactSummary          bool            `json:"isCompactSummary"`
			IsVisibleInTranscriptOnly bool            `json:"isVisibleInTranscriptOnly"`
			IsVirtual                 bool            `json:"isVirtual"`
		}
		if json.Unmarshal(line, &l) != nil {
			return nil, meta, model
		}
		timestamp = l.Timestamp
		if l.InterruptedMessageID != "" {
			notice(proto.ChatNoticeInterrupted, "")
			break
		}
		// Code Mode: what the background code told woke the agent, idle, to a turn of
		// its own. The events follow as an attachment, which one delivered mid-turn is
		// too (protocol §6.13).
		if l.IsMeta && l.TurnOrigin == "system" {
			notice(proto.ChatNoticeWake, "")
			break
		}
		content, ok := claudeChatMessage(l.Message)
		if !ok {
			return nil, meta, model
		}
		ref := claudeChatResultRef(l.ToolUseResult)
		text, images, results, ok := claudeChatUserContent(content, budget, func(r proto.ChatRow) {
			r.Ref = ref
			rows = append(rows, r)
		})
		if !ok {
			return nil, meta, model
		}
		if results == 1 && !budget.truncated {
			for i := range rows {
				if rows[i].Kind == proto.ChatKindToolResult {
					claudeChatResultPatch(l.ToolUseResult, &rows[i])
					if l.IsVirtual && rows[i].Text == "" && !rows[i].Error {
						rows[i].Text, rows[i].Truncated = claudeChatVirtualResult(l.ToolUseResult)
					}
				}
			}
		}
		if images > 0 {
			var ids []int
			if json.Unmarshal(l.ImagePasteIDs, &ids) == nil {
				text = claudeChatImagePrefix(text, ids)
			}
		}
		if utf8.Valid(content) {
			model = claudeCommandModel(text)
		}
		if !l.IsMeta && !l.IsCompactSummary && !l.IsVisibleInTranscriptOnly {
			rows = append(rows, claudeChatUserImages(text, images, claudeChatOrigin(l.Origin))...)
		}
	case "attachment":
		var l struct {
			Timestamp  json.RawMessage `json:"timestamp"`
			Attachment json.RawMessage `json:"attachment"`
		}
		if json.Unmarshal(line, &l) != nil {
			return nil, meta, model
		}
		timestamp = l.Timestamp
		var aHeader struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(l.Attachment, &aHeader) != nil {
			return nil, meta, model
		}
		model = claudeAttachmentModel(aHeader.Type, l.Attachment)
		if aHeader.Type != "queued_command" {
			return nil, meta, model
		}
		var a struct {
			CommandMode string          `json:"commandMode"`
			Origin      json.RawMessage `json:"origin"`
			Prompt      json.RawMessage `json:"prompt"`
		}
		if json.Unmarshal(l.Attachment, &a) != nil || a.CommandMode != "prompt" && a.CommandMode != "task-notification" {
			return nil, meta, model
		}
		origin := claudeChatOrigin(a.Origin)
		if origin == "" && a.CommandMode == "task-notification" {
			origin = "task-notification"
		}
		text, images, _, ok := claudeChatUserContent(a.Prompt, budget, nil)
		if !ok {
			return nil, meta, model
		}
		rows = claudeChatUserImages(text, images, origin)
	case "system":
		var l struct {
			Timestamp  json.RawMessage `json:"timestamp"`
			Subtype    string          `json:"subtype"`
			Content    json.RawMessage `json:"content"`
			DurationMs json.RawMessage `json:"durationMs"`
		}
		if json.Unmarshal(line, &l) != nil {
			return nil, meta, model
		}
		timestamp = l.Timestamp
		switch l.Subtype {
		case "away_summary":
			if sidechain {
				break
			}
			text, ok := claudeChatString(l.Content)
			if !ok {
				break
			}
			text = strings.TrimSpace(text)
			if i := strings.LastIndex(text, " ("); i >= 0 && strings.HasSuffix(text[i:], "recaps in /config)") {
				text = strings.TrimSpace(text[:i])
			}
			if text != "" {
				notice(proto.ChatNoticeRecap, text)
			}
		case "compact_boundary":
			notice(proto.ChatNoticeCompacted, "")
		case "turn_duration":
			var duration *float64
			if len(l.DurationMs) > 0 && json.Unmarshal(l.DurationMs, &duration) != nil {
				return nil, meta, model
			}
			notice(proto.ChatNoticeTurnEnd, "")
			rows[0].DurationMs = duration
		case "local_command", "informational":
			text, ok := claudeChatString(l.Content)
			if !ok {
				return nil, meta, model
			}
			if l.Subtype == "local_command" {
				if utf8.Valid(l.Content) {
					model = claudeCommandModel(text)
				}
				rows = claudeChatUser(text)
			} else {
				notice(proto.ChatNoticeInfo, text)
			}
		}
	default:
		return nil, meta, model
	}
	at := chatRecordAt(timestamp)
	for i := range rows {
		rows[i].At = at
		if rows[i].Patch != "" {
			// Reserve space for the offset/index assigned by chatRecordSized. Drop
			// the whole patch before its shared limiter has to shorten text.
			encoded, _ := json.Marshal(rows[i])
			if len(encoded)+64 > proto.MaxChatRowBytes {
				rows[i].Patch = ""
			}
		}
	}
	if budget.truncated && len(rows) > 0 {
		rows[len(rows)-1].Truncated = true
	}
	return rows, meta, model
}
func claudeChatResultRef(raw json.RawMessage) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	taskType, _ := claudeChatString(fields["taskType"])
	run, _ := claudeChatString(fields["runId"])
	if taskType == "local_workflow" && proto.ValidChatAgentID(run) {
		return run
	}
	background, _ := claudeChatString(fields["backgroundTaskId"])
	if proto.ValidChatAgentID(background) {
		return background
	}
	return ""
}

func claudeChatUserContent(raw json.RawMessage, budget *claudeChatBudget, toolResult func(proto.ChatRow)) (string, int, int, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		text, ok := claudeChatString(raw)
		return text, 0, 0, ok
	}
	var text strings.Builder
	images, results := 0, 0
	ok := budget.walk(raw, func(kind string, block json.RawMessage) {
		switch kind {
		case "text":
			var b struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(block, &b) == nil {
				text.WriteString(b.Text)
			}
		case "image":
			images++
		case "tool_result":
			results++
			if toolResult == nil {
				return
			}
			var b struct {
				ToolUseID string          `json:"tool_use_id"`
				IsError   bool            `json:"is_error"`
				Content   json.RawMessage `json:"content"`
			}
			if json.Unmarshal(block, &b) != nil {
				return
			}
			result, images, ok := claudeChatResult(b.Content, budget)
			if ok {
				toolResult(proto.ChatRow{Kind: proto.ChatKindToolResult, ToolID: chatCut(b.ToolUseID, proto.MaxChatToolBytes), Error: b.IsError, Text: result, Images: images})
			}
		}
	})
	return text.String(), images, results, ok
}
func claudeChatResult(raw json.RawMessage, budget *claudeChatBudget) (string, int, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		text, ok := claudeChatString(raw)
		return text, 0, ok
	}
	var text strings.Builder
	parts, images := 0, 0
	ok := budget.walk(raw, func(kind string, block json.RawMessage) {
		value := ""
		switch kind {
		case "text":
			var b struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(block, &b) != nil {
				return
			}
			value = b.Text
		case "image":
			value = "[image]"
			if _, ok := claudeChatImageSource(block); ok {
				images++
			}
		default:
			return
		}
		if parts > 0 {
			text.WriteByte('\n')
		}
		parts++
		text.WriteString(value)
	})
	return text.String(), images, ok
}

// Patch text is all-or-nothing. Keep counting after the builder fills up.
type claudeChatPatch struct {
	text    strings.Builder
	invalid bool
}

func (p *claudeChatPatch) write(text string) {
	if p.invalid {
		return
	}
	if len(text) > proto.MaxChatPatchBytes-p.text.Len() {
		p.invalid = true
		p.text.Reset()
		return
	}
	p.text.WriteString(text)
}

func (p *claudeChatPatch) header(oldStart, oldLines, newStart, newLines int) {
	if p.text.Len() > 0 {
		p.write("\n")
	}
	p.write("@@ -" + strconv.Itoa(oldStart) + "," + strconv.Itoa(oldLines) + " +" + strconv.Itoa(newStart) + "," + strconv.Itoa(newLines) + " @@")
}

func claudeChatPatchInt(raw json.RawMessage) (int, bool) {
	var value *int
	if json.Unmarshal(raw, &value) != nil || value == nil || *value < 0 {
		return 0, false
	}
	return *value, true
}

// The result object has large unrelated fields (notably originalFile). Decode
// only the patch, and decode content separately only for file creation.
func claudeChatResultPatch(raw json.RawMessage, row *proto.ChatRow) {
	var result struct {
		Type            json.RawMessage `json:"type"`
		StructuredPatch json.RawMessage `json:"structuredPatch"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return
	}
	patch := bytes.TrimSpace(result.StructuredPatch)
	if len(patch) == 0 || patch[0] != '[' {
		return
	}
	dec := json.NewDecoder(bytes.NewReader(patch))
	if _, err := dec.Token(); err != nil {
		return
	}
	added, removed := 0, 0
	var out claudeChatPatch
	if !dec.More() {
		if kind, _ := claudeChatString(result.Type); kind == "create" {
			var create struct {
				Content *string `json:"content"`
			}
			if json.Unmarshal(raw, &create) != nil || create.Content == nil {
				return
			}
			chatContentPatch(*create.Content, false, row)
			return
		}
	}
	var hunkRaw json.RawMessage
	for dec.More() {
		if dec.Decode(&hunkRaw) != nil {
			return
		}
		var hunk struct {
			OldStart json.RawMessage `json:"oldStart"`
			OldLines json.RawMessage `json:"oldLines"`
			NewStart json.RawMessage `json:"newStart"`
			NewLines json.RawMessage `json:"newLines"`
			Lines    json.RawMessage `json:"lines"`
		}
		if json.Unmarshal(hunkRaw, &hunk) != nil {
			out.invalid = true
			continue
		}
		oldStart, oldStartOK := claudeChatPatchInt(hunk.OldStart)
		oldLines, oldLinesOK := claudeChatPatchInt(hunk.OldLines)
		newStart, newStartOK := claudeChatPatchInt(hunk.NewStart)
		newLines, newLinesOK := claudeChatPatchInt(hunk.NewLines)
		if !oldStartOK || !oldLinesOK || !newStartOK || !newLinesOK {
			out.invalid = true
		}
		out.header(oldStart, oldLines, newStart, newLines)
		lines := bytes.TrimSpace(hunk.Lines)
		if len(lines) == 0 || lines[0] != '[' {
			out.invalid = true
			continue
		}
		lineDec := json.NewDecoder(bytes.NewReader(lines))
		if _, err := lineDec.Token(); err != nil {
			out.invalid = true
			continue
		}
		var lineRaw json.RawMessage
		for lineDec.More() {
			if lineDec.Decode(&lineRaw) != nil {
				out.invalid = true
				break
			}
			if len(lineRaw) == 0 || lineRaw[0] != '"' {
				out.invalid = true
				continue
			}
			line, ok := claudeChatString(lineRaw)
			if !ok {
				out.invalid = true
				continue
			}
			if strings.HasPrefix(line, "+") {
				added++
			} else if strings.HasPrefix(line, "-") {
				removed++
			}
			out.write("\n")
			out.write(line)
		}
	}
	if _, err := dec.Token(); err != nil {
		return
	}
	row.Added, row.Removed = &added, &removed
	if !out.invalid {
		row.Patch = out.text.String()
	}
}

func claudeChatUserImages(text string, images int, origin string) []proto.ChatRow {
	rows := claudeChatUserSource(text, origin)
	if len(rows) == 0 && strings.TrimSpace(text) == "" && images > 0 {
		if origin == "" || origin == "human" {
			rows = []proto.ChatRow{{Kind: proto.ChatKindUser}}
		}
	}
	if len(rows) > 0 && rows[0].Kind == proto.ChatKindUser {
		rows[0].Images = images
	}
	return rows
}
func claudeChatSummaryKey(tool string) string {
	switch tool {
	case "Bash":
		return "command"
	case "Read", "Write", "Edit":
		return "file_path"
	case "NotebookEdit":
		return "notebook_path"
	case "Grep", "Glob":
		return "pattern"
	case "WebFetch":
		return "url"
	case "WebSearch", "ToolSearch":
		return "query"
	case "Agent", "Task":
		return "description"
	case "Skill":
		return "skill"
	}
	return ""
}
func chatSummary(value string) string {
	for len(value) > 0 {
		line, tail, more := strings.Cut(value, "\n")
		line = strings.TrimSpace(line)
		if line != "" {
			return chatFoldSpace(line, proto.MaxChatSummaryChars)
		}
		if !more {
			break
		}
		value = tail
	}
	return ""
}

func chatFoldSpace(text string, limit int) string {
	var out strings.Builder
	space := false
	for _, r := range text {
		if limit == 0 {
			break
		}
		if unicode.IsSpace(r) {
			space = out.Len() > 0
			continue
		}
		if space {
			out.WriteByte(' ')
			limit--
			space = false
			if limit == 0 {
				break
			}
		}
		out.WriteRune(r)
		limit--
	}
	return out.String()
}

func claudeChatTool(b claudeChatBlock) proto.ChatRow {
	r := proto.ChatRow{Kind: proto.ChatKindToolUse, ToolID: chatCut(b.ID, proto.MaxChatToolBytes), Tool: chatCut(b.Name, proto.MaxChatToolBytes)}
	raw := bytes.TrimSpace(b.Input)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return r
	}
	// Decode metadata independently so it survives input text truncation and
	// appears regardless of the order of the tool's input fields.
	var title struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(raw, &title) == nil {
		r.Title = chatSummary(title.Description)
	}
	if b.Name == "Bash" {
		var input struct {
			Command json.RawMessage `json:"command"`
		}
		if json.Unmarshal(raw, &input) == nil {
			if command, ok := claudeChatString(input.Command); ok {
				r.Summary = chatSummary(command)
				r.Text = chatCut(command, proto.MaxChatTextBytes)
				r.Truncated = len(r.Text) < len(command)
			}
		}
		return r
	}
	if b.Name == "ExitPlanMode" {
		var input struct {
			Plan json.RawMessage `json:"plan"`
		}
		if json.Unmarshal(raw, &input) == nil {
			if plan, ok := claudeChatString(input.Plan); ok && plan != "" {
				r.Text = chatCut(plan, proto.MaxChatTextBytes)
				r.Truncated = len(r.Text) < len(plan)
				return r
			}
		}
	}
	// Code Mode's code, as Bash's command: the rest of its input is its title and
	// how long it may run (protocol §6.13).
	if b.Name == "REPL" {
		var input struct {
			Code json.RawMessage `json:"code"`
		}
		if json.Unmarshal(raw, &input) == nil && len(input.Code) > 0 && input.Code[0] == '"' {
			if code, ok := claudeChatString(input.Code); ok {
				r.Text = chatCut(code, proto.MaxChatTextBytes)
				r.Truncated = len(r.Text) < len(code)
				return r
			}
		}
	}
	if b.Name == "Write" {
		var input struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(raw, &input) == nil && len(input.Content) > 0 && input.Content[0] == '"' {
			if content, ok := claudeChatString(input.Content); ok {
				n := len(content)
				r.Bytes = &n
			}
		}
	}
	var text strings.Builder
	write := func(s string) {
		available := proto.MaxChatTextBytes - text.Len()
		if len(s) > available {
			s = chatCut(s, available)
			r.Truncated = true
		}
		text.WriteString(s)
	}
	compact := func(v []byte) string {
		var out bytes.Buffer
		if json.Compact(&out, v) == nil {
			return out.String()
		}
		return ""
	}
	if raw[0] != '{' {
		write(compact(raw))
		r.Text = text.String()
		return r
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return r
	}
	summaryKey := claudeChatSummaryKey(b.Name)
	var value json.RawMessage
	fields := 0
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			break
		}
		key, ok := token.(string)
		if !ok || dec.Decode(&value) != nil {
			break
		}
		stringValue := ""
		isString := len(value) > 0 && value[0] == '"' && json.Unmarshal(value, &stringValue) == nil
		if key == summaryKey && summaryKey != "" && isString {
			r.Summary = chatSummary(stringValue)
		}
		if fields > 0 {
			write("\n")
		}
		fields++
		write(key)
		write(": ")
		if isString {
			write(stringValue)
		} else {
			write(compact(value))
		}
		if r.Truncated || text.Len() >= proto.MaxChatTextBytes {
			r.Truncated = r.Truncated || dec.More()
			break
		}
	}
	r.Text = text.String()
	return r
}

// Only the leading chips named by this record are image placeholders. A user
// can write the same text elsewhere without asking us to remove it.
func claudeChatImagePrefix(text string, ids []int) string {
	for strings.HasPrefix(text, "[Image #") {
		number, tail, ok := strings.Cut(text[len("[Image #"):], "]")
		if !ok || number == "" || strings.ContainsFunc(number, func(r rune) bool { return r < '0' || r > '9' }) {
			break
		}
		id, err := strconv.Atoi(number)
		if err != nil || !slices.Contains(ids, id) {
			break
		}
		text = strings.TrimPrefix(tail, " ")
	}
	return text
}

// ChatContext reads usage independently of display blocks and their optional types.
// Bad usage must never discard the message's rows, metadata, or model settings.
func (claudeAgent) ChatContext(line []byte) *proto.ChatContext {
	var record struct {
		Type      string          `json:"type"`
		Sidechain json.RawMessage `json:"isSidechain"`
		Unmetered json.RawMessage `json:"isUnmetered"`
		Message   json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "assistant" || bytes.Equal(bytes.TrimSpace(record.Sidechain), []byte("true")) || bytes.Equal(bytes.TrimSpace(record.Unmetered), []byte("true")) {
		return nil
	}
	var message struct {
		Model json.RawMessage `json:"model"`
		Usage json.RawMessage `json:"usage"`
	}
	if json.Unmarshal(record.Message, &message) != nil || claudeModelText(message.Model) == "<synthetic>" {
		return nil
	}
	var usage map[string]json.RawMessage
	if json.Unmarshal(message.Usage, &usage) != nil || usage == nil {
		return nil
	}
	var iterations []json.RawMessage
	if json.Unmarshal(usage["iterations"], &iterations) == nil {
		for i := len(iterations) - 1; i >= 0; i-- {
			var iteration map[string]json.RawMessage
			_ = json.Unmarshal(iterations[i], &iteration)
			kind := claudeModelText(iteration["type"])
			if kind == "advisor_message" || kind == "compaction" {
				continue
			}
			if kind == "message" || kind == "fallback_message" {
				if value, ok := claudeContextUsage(iteration, true); ok {
					return value
				}
			}
			break
		}
	}
	value, _ := claudeContextUsage(usage, false)
	return value
}

// The bool validates the counter shapes, not the sum's protocol range. A valid
// iteration replaces the top level even when its sum cannot be reported.
func claudeContextUsage(usage map[string]json.RawMessage, required bool) (*proto.ChatContext, bool) {
	used := 0
	bounded := true
	for _, field := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		raw := usage[field]
		if len(raw) == 0 && !required {
			continue
		}
		if !chatNonnegativeInteger(raw) {
			return nil, false
		}
		if field == "output_tokens" {
			continue
		}
		n, ok := chatTokenCount(raw)
		if !ok || n > proto.MaxChatContextTokens-used {
			bounded = false
		} else {
			used += n
		}
	}
	if !bounded {
		return nil, true
	}
	return &proto.ChatContext{Used: used}, true
}
