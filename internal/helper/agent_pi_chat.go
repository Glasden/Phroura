package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"phroura/internal/proto"
)

func (piAgent) ChatPath(name string) bool {
	return piChatPath(name)
}

func (piAgent) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	var entry struct {
		Type      string          `json:"type"`
		Timestamp json.RawMessage `json:"timestamp"`
		CWD       string          `json:"cwd"`
		Message   json.RawMessage `json:"message"`
		Summary   string          `json:"summary"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return nil, nil, nil
	}
	if entry.Type == "session" {
		if meta, ok := proto.ChatMetaOf(entry.CWD, ""); ok {
			return nil, &meta, nil
		}
	}
	var rows []proto.ChatRow
	switch entry.Type {
	case "message":
		rows = piChatMessage(entry.Message)
	case "compaction":
		rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted})
	case "branch_summary":
		if entry.Summary != "" {
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInfo, Text: entry.Summary})
		}
	}
	at := chatRecordAt(entry.Timestamp)
	for i := range rows {
		rows[i].At = at
	}
	return rows, nil, nil
}

type piChatBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func piChatBlocks(content json.RawMessage) []piChatBlock {
	content = bytes.TrimSpace(content)
	if len(content) == 0 {
		return nil
	}
	if content[0] == '"' {
		var text string
		if json.Unmarshal(content, &text) == nil {
			return []piChatBlock{{Type: "text", Text: text}}
		}
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(content))
	if open, err := d.Token(); err != nil || open != json.Delim('[') {
		return nil
	}
	var blocks []piChatBlock
	for i := 0; i < proto.MaxChatLineBlocks && d.More(); i++ {
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			break
		}
		var block piChatBlock
		if json.Unmarshal(raw, &block) == nil {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func piChatText(blocks []piChatBlock) string {
	var parts []string
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				parts = append(parts, block.Text)
			}
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return strings.Join(parts, "\n")
}

func piChatToolID(id string) bool {
	return id != "" && len(id) <= 512 && !strings.ContainsFunc(id, unicode.IsControl)
}

func piChatMessage(raw json.RawMessage) []proto.ChatRow {
	var message struct {
		Role         string          `json:"role"`
		Content      json.RawMessage `json:"content"`
		ToolID       string          `json:"toolCallId"`
		IsError      bool            `json:"isError"`
		StopReason   string          `json:"stopReason"`
		ErrorMessage string          `json:"errorMessage"`
	}
	if json.Unmarshal(raw, &message) != nil {
		return nil
	}
	switch message.Role {
	case "user":
		if text := piChatText(piChatBlocks(message.Content)); text != "" {
			return []proto.ChatRow{{Kind: proto.ChatKindUser, Text: text}}
		}
	case "assistant":
		rows := piChatAssistant(piChatBlocks(message.Content))
		switch message.StopReason {
		case "stop", "length":
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd})
		case "aborted":
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted})
		case "error":
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeAPIError, Text: message.ErrorMessage})
		}
		if len(rows) > proto.MaxChatLineBlocks {
			rows[proto.MaxChatLineBlocks-1] = rows[len(rows)-1]
			rows[proto.MaxChatLineBlocks-1].Truncated = true
			rows = rows[:proto.MaxChatLineBlocks]
		}
		return rows
	case "toolResult":
		if piChatToolID(message.ToolID) {
			return []proto.ChatRow{{Kind: proto.ChatKindToolResult, ToolID: message.ToolID, Text: piChatText(piChatBlocks(message.Content)), Error: message.IsError}}
		}
	}
	return nil
}

func piChatAssistant(blocks []piChatBlock) []proto.ChatRow {
	var rows []proto.ChatRow
	for _, block := range blocks {
		switch block.Type {
		case "text":
			if block.Text != "" {
				rows = append(rows, proto.ChatRow{Kind: proto.ChatKindText, Text: block.Text})
			}
		case "thinking":
			if block.Thinking != "" {
				rows = append(rows, proto.ChatRow{Kind: proto.ChatKindThinking, Text: block.Thinking})
			}
		case "toolCall":
			name := chatCut(block.Name, proto.MaxChatToolBytes)
			if name == "" || !piChatToolID(block.ID) {
				continue
			}
			text := string(block.Arguments)
			var args struct {
				Command string `json:"command"`
				Path    string `json:"path"`
			}
			_ = json.Unmarshal(block.Arguments, &args)
			summary := chatSummary(args.Path)
			if name == "bash" && args.Command != "" {
				text, summary = args.Command, chatSummary(args.Command)
			}
			rows = append(rows, proto.ChatRow{Kind: proto.ChatKindToolUse, ToolID: block.ID, Tool: name, Summary: summary, Text: text})
		}
	}
	return rows
}

const (
	maxPiChatEntries = 256 << 10
	maxPiChatBytes   = 512 << 20
	maxPiChatPrefix  = 64 << 10
)

type piChatNode struct {
	span   chatRecordRange
	parent *piChatNode
}

// Pi appends parents before children. Keep only offsets and links, with no
// message payload resident between pages. The subscription owns this index.
type piChatTree struct {
	forward chatForward
	entries map[string]*piChatNode
	last    *piChatNode
	count   int
	end     int64
	legacy  bool
	header  chatRecordRange
	meta    *proto.ChatMeta
	scratch []byte
}

type piChatEntry struct {
	Type     string `json:"type"`
	Version  int    `json:"version"`
	ID       string `json:"id"`
	ParentID string `json:"parentId"`
}

func (tree *piChatTree) read(ctx context.Context, size int64) error {
	if size > maxPiChatBytes {
		return errors.New("pi transcript exceeds the branch index limit")
	}
	for tree.end < size {
		next, err := tree.forward.next(ctx, tree.end, size)
		if err != nil || next == tree.end {
			return err
		}
		span := chatRecordRange{tree.end, next}
		tree.end = next
		length := min(next-span.start-1, maxPiChatPrefix)
		if cap(tree.scratch) < int(length) {
			tree.scratch = make([]byte, maxPiChatPrefix)
		}
		line := tree.scratch[:length]
		if _, err := tree.forward.f.ReadAt(line, span.start); err != nil {
			return err
		}
		var entry piChatEntry
		if int64(len(line)) != next-span.start-1 || json.Unmarshal(line, &entry) != nil {
			entry = piChatEntryPrefix(line)
		}
		if span.start == 0 {
			if entry.Type == "session" && proto.ValidAgentSessionID(entry.ID) {
				tree.header = span
				tree.legacy = entry.Version <= 1
				_, tree.meta, _ = (piAgent{}).ChatRecord(line)
			}
			continue
		}
		if tree.header.end == 0 || entry.Type == "" || entry.Type == "session" {
			continue
		}
		if !tree.legacy && (!proto.ValidAgentSessionID(entry.ID) || tree.entries[entry.ID] != nil || entry.ParentID != "" && !proto.ValidAgentSessionID(entry.ParentID)) {
			continue
		}
		if tree.count >= maxPiChatEntries {
			return errors.New("pi transcript exceeds the branch index limit")
		}
		parent := tree.entries[entry.ParentID]
		if tree.legacy {
			parent = tree.last
		}
		tree.last = &piChatNode{span: span, parent: parent}
		tree.count++
		if !tree.legacy {
			tree.entries[entry.ID] = tree.last
		}
	}
	return nil
}

// Pi writes the link before the payload. Recognizing it in the prefix keeps a
// large message (for example one with an image) from breaking the ancestry.
func piChatEntryPrefix(line []byte) piChatEntry {
	d := json.NewDecoder(bytes.NewReader(line))
	if open, err := d.Token(); err != nil || open != json.Delim('{') {
		return piChatEntry{}
	}
	var entry piChatEntry
	var parent bool
	for d.More() {
		key, err := d.Token()
		if err != nil {
			break
		}
		switch key {
		case "type":
			err = d.Decode(&entry.Type)
		case "id":
			err = d.Decode(&entry.ID)
		case "parentId":
			err = d.Decode(&entry.ParentID)
			parent = true
		default:
			var ignored json.RawMessage
			err = d.Decode(&ignored)
		}
		if err != nil {
			break
		}
		if entry.Type != "" && entry.ID != "" && parent {
			return entry
		}
	}
	return piChatEntry{}
}

// Entries in a branch have increasing file offsets. Both paging and appends
// skip unrelated branches, even if those branches are larger than a scan page.
func chatBackwardBranch(ctx context.Context, f *os.File, reader chatReader, branch []chatRecordRange, before int64, limit int) (proto.ChatHistoryResult, *proto.ChatMeta, *proto.ChatModel, *proto.ChatContext, error) {
	i := sort.Search(len(branch), func(i int) bool { return branch[i].end > before })
	return chatBackwardRecords(ctx, f, reader, before, limit, func(context.Context, int64) (chatRecordRange, error) {
		if i == 0 {
			return chatRecordRange{}, nil
		}
		i--
		return branch[i], nil
	})
}

func piChatSuffix(next, previous *piChatNode) ([]chatRecordRange, bool) {
	var spans []chatRecordRange
	for next != nil && next != previous {
		spans = append(spans, next.span)
		next = next.parent
	}
	slices.Reverse(spans)
	return spans, next == previous
}

func (a piAgent) chatBranchLoop(ctx context.Context, s *serveState, req *proto.Request, p proto.ChatSubscribeParams, c *chatSubscription, initial os.FileInfo, identity string, finish func()) {
	f, _ := c.record()
	tree := piChatTree{forward: chatForward{f: f}, entries: make(map[string]*piChatNode)}
	var selected *piChatNode
	var branch []chatRecordRange
	var emitted int64
	initialized, live := false, false
	leaf := ""
	defer func() {
		finish()
		if ctx.Err() == nil {
			req.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Start: emitted, End: emitted, Rows: []proto.ChatRow{}, Ended: true})
		}
	}()
	currentSize := initial.Size()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		info, err := f.Stat()
		current, lerr := os.Lstat(p.Path)
		if err != nil || lerr != nil || !os.SameFile(initial, current) || info.Size() < currentSize {
			return
		}
		currentSize = info.Size()
		if err := tree.read(ctx, currentSize); err != nil {
			return
		}
		if p.Session != "" {
			if value, ok := s.piChatLeaf(ctx, p.Session, p.Path); ok {
				leaf, live = value, true
			}
		}
		next := piChatTarget(&tree, live, leaf, selected, initialized)
		if tree.end > 0 && tree.header.end == 0 {
			return
		}
		if tree.header.end > 0 && (!initialized || selected != next) {
			suffix, extends := piChatSuffix(next, selected)
			if !initialized || !extends {
				branch = append([]chatRecordRange{tree.header}, suffix...)
				end := branch[len(branch)-1].end
				result, _, _, _, err := chatBackwardBranch(ctx, f, a, branch, end, p.Limit())
				if err != nil {
					return
				}
				params := proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Reset: true, File: identity, Start: result.Start, End: end, Rows: result.Rows, Meta: tree.meta}
				c.mu.Lock()
				c.branch = branch
				err = req.Notify(proto.NotifyChatRows, params)
				c.mu.Unlock()
				if err != nil {
					return
				}
				emitted = end
			} else {
				branch = append(branch, suffix...)
				if !a.piChatAppend(ctx, req, p, c, f, branch, suffix, &emitted) {
					return
				}
			}
			selected, initialized = next, true
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// piChatTarget is the entry whose branch the Chat shows: the pane's leaf when it
// is known, the last entry written otherwise. Pi can advance its in-memory leaf
// before it appends the entry, and the leaf can be newer than what was read.
// Then the branch stays as it was; before the first page, there is none, and
// the last entry read stands in: the next read finds the leaf, normally below it.
// Going back to the root instead would send the whole branch as one append.
func piChatTarget(tree *piChatTree, live bool, leaf string, selected *piChatNode, initialized bool) *piChatNode {
	if !live || tree.legacy {
		return tree.last
	}
	next := tree.entries[leaf]
	if leaf != "" && next == nil {
		if !initialized {
			return tree.last
		}
		return selected
	}
	return next
}

func (a piAgent) piChatAppend(ctx context.Context, req *proto.Request, p proto.ChatSubscribeParams, c *chatSubscription, f *os.File, branch, suffix []chatRecordRange, emitted *int64) bool {
	c.mu.Lock()
	c.branch = branch
	c.mu.Unlock()
	var rows []proto.ChatRow
	size := 2
	var end int64
	flush := func() bool {
		if len(rows) == 0 {
			return true
		}
		if req.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Start: *emitted, End: end, Rows: rows}) != nil {
			return false
		}
		*emitted = end
		rows, size = nil, 2
		return true
	}
	for _, span := range suffix {
		if ctx.Err() != nil {
			return false
		}
		group, _, _, _, n, err := chatRecordSized(f, a, span.start, span.end)
		if err != nil || len(rows) > 0 && size+n > chatBatchTargetBytes && !flush() {
			return false
		}
		rows = append(rows, group...)
		size += n
		end = span.end
	}
	return flush()
}
