package helper

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

const agyIndexReadLimit = 16 << 20

type agyAgentCall struct {
	step int64
	tool string
	name string
}

type agyAgentResult struct {
	child     string
	swarm     string
	status    string
	at        string
	task      string
	errorText string
	log       agyWorkflowLog
}

type agyTaskNotice struct {
	state, at, errorText string
}

type agyIndexedStep struct {
	step   int64
	calls  []agyAgentCall
	result *agyAgentResult
	task   string
	notice agyTaskNotice
}

type agyAgentsIndex struct {
	info    os.FileInfo
	lines   agyLineCursor
	records []agyIndexedStep
	highest int64
	main    bool
	headSet bool
	dirty   bool

	children  map[string]agySubagentLaunch
	swarmAdds map[string]int64
	firstAdd  string
	workflows []agyIndexedWorkflow
	notices   map[string]agyTaskNotice
}

type agySubagentLaunch struct {
	step int64
	at   string
}

type agyIndexedWorkflow struct {
	agyAgentCall
	agyAgentResult
}

func (c *agyAgentsCache) index(env Env, record, id string) *agyAgentsIndex {
	c.seenIndexes[record] = true
	info := agyOwnedFile(env, record)
	if info == nil {
		delete(c.indexes, record)
		return nil
	}
	index := c.indexes[record]
	if index != nil && sameSteerFile(index.info, info) && index.lines.offset == info.Size() {
		return index
	}
	f, info, _, err := openChatFile(record, env)
	if err != nil {
		delete(c.indexes, record)
		return nil
	}
	defer f.Close()
	if index == nil || !os.SameFile(index.info, info) || info.Size() < index.info.Size() {
		index = &agyAgentsIndex{highest: -1}
		c.indexes[record] = index
	}
	index.info = info
	end := index.lines.offset + min(info.Size()-index.lines.offset, agyIndexReadLimit)
	if index.lines.read(context.Background(), f, end, func(_ int64, piece []byte, complete bool) {
		line, ok := index.lines.appendPart(piece, complete, proto.MaxChatLineBytes)
		if complete && !index.headSet {
			index.headSet = true
			index.main = ok && agyRecordHeader(line).kind == "USER_INPUT"
		}
		if ok {
			index.line(id, line)
		}
	}) != nil {
		delete(c.indexes, record)
		return nil
	}
	if index.dirty {
		index.rebuild()
	}
	return index
}

func (idx *agyAgentsIndex) line(id string, line []byte) {
	if !agyJSONLine(line) {
		return
	}
	step, user, numbered := (agyAgent{}).ChatStep(line)
	if !numbered {
		step = -1
	}
	if numbered && user && step <= idx.highest {
		idx.records = slices.DeleteFunc(idx.records, func(record agyIndexedStep) bool { return record.step >= step })
		idx.dirty, idx.highest = true, step
	}
	idx.highest = max(idx.highest, step)
	var row struct {
		Kind    string        `json:"type"`
		Status  string        `json:"status"`
		At      string        `json:"created_at"`
		Content string        `json:"content"`
		Calls   []agyChatCall `json:"tool_calls"`
	}
	if json.Unmarshal(line, &row) != nil {
		return
	}
	part := agyIndexedStep{step: step}
	switch {
	case numbered && row.Kind == "PLANNER_RESPONSE":
		for i, call := range row.Calls {
			if step > math.MaxInt64-1-int64(i) {
				break
			}
			if indexed, ok := agyIndexCall(step+1+int64(i), call); ok {
				part.calls = append(part.calls, indexed)
			}
		}
	case numbered && row.Kind == "GENERIC":
		part.result = agyIndexResult(id, step, row.Status, agyAgentTimestamp(row.At), agyResultText(row.Content))
	case row.Kind == "SYSTEM_MESSAGE":
		part.task, part.notice = agyIndexTaskNotice(id, row.Content)
	}
	if len(part.calls) > 0 || part.result != nil || part.task != "" {
		idx.records = append(idx.records, part)
		idx.dirty = true
	}
}

func agyIndexCall(step int64, call agyChatCall) (agyAgentCall, bool) {
	out := agyAgentCall{step: step, tool: call.Name}
	switch call.Name {
	case "invoke_subagent":
		return out, true
	case "run_workflow":
		var args struct{ Description string }
		_ = json.Unmarshal(call.Args, &args)
		out.name = args.Description
		return out, true
	case "swarm":
		var args struct{ Action string }
		return out, json.Unmarshal(call.Args, &args) == nil && args.Action == "add"
	default:
		return out, false
	}
}

var agyInvokedChild = regexp.MustCompile(`"conversationId"[[:space:]]*:[[:space:]]*"([0-9a-f-]{36})"`)
var agyTaskFile = regexp.MustCompile(`^task-[0-9]+$`)

const agyBackgroundTaskPrefix = "Tool is running as a background task with task id: "

func agyWorkflowResultRef(text string) bool {
	first, _, _ := strings.Cut(text, "\n")
	return strings.HasPrefix(first, `Workflow "`) ||
		strings.HasPrefix(first, agyBackgroundTaskPrefix) ||
		strings.HasPrefix(first, "Encountered error in ") && strings.Contains(first, " execution: workflow execution failed")
}

func agyWorkflowError(text, prefix string) string {
	return strings.Clone(chatCut(strings.TrimPrefix(agyFirstLine(text), prefix), proto.MaxChatAgentNoteBytes))
}

func agyIndexResult(id string, step int64, status, at, text string) *agyAgentResult {
	r := agyAgentResult{status: status, at: at}
	if found := agyInvokedChild.FindStringSubmatch(text); found != nil && agyUUID.MatchString(found[1]) {
		r.child = strings.Clone(found[1])
	}
	if strings.HasPrefix(text, "{") {
		var added struct {
			ID string `json:"conversation_id"`
		}
		if json.Unmarshal([]byte(text), &added) == nil && proto.ValidChatAgentID(added.ID) {
			r.swarm = added.ID
		}
	}
	switch {
	case status == "DONE" && strings.HasPrefix(text, `Workflow "`):
		_, log, _ := strings.Cut(text, "\nLogs:\n")
		r.log = agyParseWorkflowLog(log)
		return &r
	case status == "ERROR" && agyWorkflowResultRef(text):
		r.errorText = agyWorkflowError(text, "Encountered error in step execution: ")
		return &r
	case status == "RUNNING":
		name, found := strings.CutPrefix(agyFirstLine(text), agyBackgroundTaskPrefix+id+"/")
		if found && agyTaskFile.MatchString(name) {
			taskStep, err := strconv.ParseInt(strings.TrimPrefix(name, "task-"), 10, 64)
			if err == nil && taskStep == step {
				r.task = strings.Clone(name)
				return &r
			}
		}
	}
	if r.child != "" || r.swarm != "" {
		return &r
	}
	return nil
}

func agyIndexTaskNotice(id, content string) (string, agyTaskNotice) {
	body := agyEnvelope(content, "SYSTEM_MESSAGE")
	if body == "" {
		body = content
	}
	first, result, _ := strings.Cut(body, "\n")
	if !strings.HasPrefix(first, "[Message] ") {
		return "", agyTaskNotice{}
	}
	header, title, ok := strings.Cut(first, " content=")
	if !ok {
		return "", agyTaskNotice{}
	}
	var task, at string
	for _, field := range strings.Fields(header) {
		if sender, ok := strings.CutPrefix(field, "sender="+id+"/"); ok {
			task = sender
		}
		if timestamp, ok := strings.CutPrefix(field, "timestamp="); ok {
			at = agyAgentTimestamp(timestamp)
		}
	}
	if !agyTaskFile.MatchString(task) {
		return "", agyTaskNotice{}
	}
	notice := agyTaskNotice{at: at}
	switch {
	case strings.HasSuffix(title, " finished with result:"):
		notice.state = proto.ChatAgentDone
	case strings.HasSuffix(title, " was canceled with result:"):
		notice.state = proto.ChatAgentStopped
	case strings.HasSuffix(title, " failed with result:"):
		notice.state = proto.ChatAgentFailed
		result, _, _ = strings.Cut(result, "\nLog: file://")
		if strings.HasPrefix(result, "Log: file://") {
			result = ""
		}
		if strings.Contains(result, agyWorkflowTrajectoryMissing) {
			notice.state = proto.ChatAgentInterrupted
		} else {
			notice.errorText = agyWorkflowError(result, "Encountered error in tool execution: ")
		}
	default:
		return "", agyTaskNotice{}
	}
	return strings.Clone(task), notice
}

func (idx *agyAgentsIndex) rebuild() {
	idx.dirty = false
	idx.children, idx.swarmAdds = make(map[string]agySubagentLaunch), make(map[string]int64)
	idx.workflows, idx.firstAdd = nil, ""
	idx.notices = make(map[string]agyTaskNotice)
	calls := make(map[int64]agyAgentCall)
	for _, row := range idx.records {
		for _, call := range row.calls {
			calls[call.step] = call
		}
	}
	for _, row := range idx.records {
		if row.task != "" {
			idx.notices[row.task] = row.notice
		}
		if row.result == nil {
			continue
		}
		call := calls[row.step]
		switch call.tool {
		case "invoke_subagent":
			if _, seen := idx.children[row.result.child]; !seen && row.result.child != "" {
				idx.children[row.result.child] = agySubagentLaunch{step: row.step, at: row.result.at}
			}
		case "swarm":
			if _, seen := idx.swarmAdds[row.result.swarm]; !seen && row.result.swarm != "" {
				idx.swarmAdds[row.result.swarm] = row.step
			}
		case "run_workflow":
			if row.result.task != "" || row.result.errorText != "" || row.result.log.available {
				idx.workflows = append(idx.workflows, agyIndexedWorkflow{call, *row.result})
			}
		}
	}
	if len(idx.swarmAdds) > 0 {
		first := int64(math.MaxInt64)
		for _, step := range idx.swarmAdds {
			first = min(first, step)
		}
		idx.firstAdd = agyAgentTool(first)
	}
	slices.SortStableFunc(idx.workflows, func(a, b agyIndexedWorkflow) int {
		return cmpAgyStep(a.step, b.step)
	})
}

func cmpAgyStep(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func agyAgentTool(step int64) string { return "s" + strconv.FormatInt(step, 10) }

func agyAgentTimestamp(timestamp string) string {
	at, _ := time.Parse(time.RFC3339Nano, timestamp)
	return proto.ChatAgentTime(at)
}

// agyMessages returns the first message by timestamp, including messages from
// other senders: only that message can link the child to the tool that made it.
func (c *agyAgentsCache) agyMessages(env Env, sys, parent string) string {
	dir := path.Join(sys, "messages")
	entries := agyAgentDirectory(dir)
	type message struct {
		Timestamp time.Time
		Source    struct {
			Tool struct {
				Conversation string `json:"conversationId"`
				Step         *int64 `json:"stepIndex"`
			}
		} `json:"sourceMetadata"`
	}
	var first message
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".json"); !ok || !agyUUID.MatchString(name) {
			continue
		}
		file := path.Join(dir, entry.Name())
		item, _ := agyCachedFile(c, env, file, func() message {
			return agyReadObject[message](env, file, agyAgentFileLimit)
		})
		if !item.Timestamp.IsZero() && (first.Timestamp.IsZero() || item.Timestamp.Before(first.Timestamp)) {
			first = item
		}
	}
	tool := first.Source.Tool
	if tool.Conversation == parent && tool.Step != nil && *tool.Step >= 0 {
		return agyAgentTool(*tool.Step)
	}
	return ""
}
