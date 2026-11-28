package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

// chatContextReader extends chatReader without changing its row-only contract.
// Compaction is carried by the existing compacted notice rows.
type chatContextReader interface {
	ChatContext(line []byte) *proto.ChatContext
}

// chatRecordSelector recognizes a subagent transcript that shares the main
// transcript's layout. The file has already passed openChatFile's checks.
type chatRecordSelector interface {
	ChatSubagentRecord(f *os.File) (child chatReader, ready bool)
}

// selectChatRecord leaves a shared-layout record pending while its head
// cannot yet distinguish the two readers.
func selectChatRecord(reader chatReader, f *os.File) (chatReader, bool) {
	if selector, ok := reader.(chatRecordSelector); ok {
		child, ready := selector.ChatSubagentRecord(f)
		if child != nil {
			return child, ready
		}
		return reader, ready
	}
	return reader, true
}

type chatRecordContext struct {
	usage     *proto.ChatContext
	compacted bool
}

// Transcript numbers must be JSON integers, without exponents or fractions.
func chatNonnegativeInteger(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func chatTokenCount(raw json.RawMessage) (int, bool) {
	if !chatNonnegativeInteger(raw) {
		return 0, false
	}
	value, err := strconv.ParseUint(string(bytes.TrimSpace(raw)), 10, 64)
	if err != nil || value > proto.MaxChatContextTokens {
		return 0, false
	}
	return int(value), true
}

type chatSubscription struct {
	cancel   context.CancelFunc
	closed   chan struct{} // file closed; requests return not_found
	done     chan struct{} // worker exited; no further events
	path     string
	openCode *openCodeChat
	queue    *chatSubscriptionQueue

	searchCancel context.CancelFunc // only the request handler accesses this

	mu     sync.Mutex
	reader chatReader
	file   *os.File          // nil till a record not there yet comes (§6.13)
	branch []chatRecordRange // immutable prefix of the active branch, if the reader has a tree
	rewind *chatRewind
}

type chatBranchReader interface {
	chatReader
	chatBranchLoop(context.Context, *serveState, *proto.Request, proto.ChatSubscribeParams, *chatSubscription, os.FileInfo, string, func())
}

func (c *chatSubscription) record() (*os.File, chatReader) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.file, c.reader
}

func (c *chatSubscription) setRecord(f *os.File, reader chatReader) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.file, c.reader = f, reader
}

func (c *chatSubscription) closeRecord() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.file != nil {
		c.file.Close()
	}
}

func chatNotFound() *proto.Error {
	return proto.Errorf(proto.CodeNotFound, "chat transcript does not exist")
}

// errChatMissing: the record isn't there, nor maybe its directory, as a new session's
// before its first message. A subscription waits for it (§6.13).
var errChatMissing = errors.New("chat transcript not there yet")

// chatPoll is how often a subscription looks at its record.
const chatPoll = 250 * time.Millisecond

// Only handlers access the map; a worker publishes its exit by closing done.
func (s *serveState) pruneChats() {
	for id, c := range s.chats {
		select {
		case <-c.done:
			delete(s.chats, id)
		default:
		}
	}
}
func (s *serveState) chatSubscribe(ctx context.Context, req *proto.Request, p proto.ChatSubscribeParams) (any, error) {
	s.pruneChats()
	if old := s.chats[p.SubscriptionID]; old != nil {
		select {
		case <-old.closed:
			<-old.done
			delete(s.chats, p.SubscriptionID)
		default:
			return nil, proto.Errorf(proto.CodeInvalidParams, "chat subscription already exists")
		}
	}
	if proto.AgentChatAPI(p.Agent) {
		return s.subscribeOpenCode(ctx, req, p)
	}
	spec, ok := proto.LookupAgent(p.Agent)
	a, supported := lookupAdapter(p.Agent).(chatReader)
	if !ok || !spec.Chat || !supported {
		return nil, proto.Errorf(proto.CodeUnsupported, "agent does not support chat")
	}
	if !a.ChatPath(p.Path) {
		// A subagent's own record, if the agent keeps such: its reader takes the
		// place of the conversation's for this subscription.
		subagents, ok := a.(chatSubagentReader)
		if !ok || !subagents.ChatSubagentReader().ChatPath(p.Path) {
			return nil, chatNotFound()
		}
		a = subagents.ChatSubagentReader()
	}
	if len(s.chats) >= proto.MaxChatSubscriptions {
		return nil, proto.Errorf(proto.CodeTooLarge, "too many chat subscriptions")
	}
	f, info, identity, err := openChatFile(p.Path, s.cli.env)
	missing := errors.Is(err, errChatMissing)
	if err != nil && !missing {
		return nil, err
	}
	if f != nil {
		reader, ready := selectChatRecord(a, f)
		if ready {
			a = reader
		} else {
			f.Close()
			f, missing = nil, true
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &chatSubscription{
		cancel: cancel, closed: make(chan struct{}), done: make(chan struct{}),
		file: f, reader: a, path: p.Path, queue: newChatSubscriptionQueue(p, spec),
	}
	if s.chats == nil {
		s.chats = map[string]*chatSubscription{}
	}
	s.chats[p.SubscriptionID] = c
	ready := make(chan struct{})
	req.AfterReply(func() { close(ready) })
	if !s.worker(ctx, func() {
		var once sync.Once
		finish := func() { once.Do(func() { c.closeRecord(); close(c.closed) }) }
		defer close(c.done)
		defer cancel()
		defer finish()
		defer c.queue.stop()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		p, info, identity := p, info, identity
		if missing {
			var ok bool
			if info, identity, ok = s.chatWait(ctx, req, p, c, finish); !ok {
				return
			}
			// The empty reset dropped what the terminal had: from the start.
			p.After, p.File = nil, ""
		}
		_, selected := c.record()
		if reader, ok := selected.(chatBranchReader); ok {
			reader.chatBranchLoop(ctx, s, req, p, c, info, identity, finish)
		} else {
			s.chatLoop(ctx, req, p, c, info, identity, finish)
		}
	}) {
		cancel()
		c.closeRecord()
		close(c.closed)
		close(c.done)
		delete(s.chats, p.SubscriptionID)
		return nil, proto.ErrClosed
	}
	return struct{}{}, nil
}
func (s *serveState) chatUnsubscribe(id string) (any, error) {
	s.pruneChats()
	c := s.chats[id]
	if c == nil {
		return nil, chatNotFound()
	}
	if c.searchCancel != nil {
		c.searchCancel()
	}
	select {
	case <-c.closed:
		<-c.done
		delete(s.chats, id)
		return nil, chatNotFound()
	default:
	}
	c.cancel()
	<-c.done
	delete(s.chats, id)
	return struct{}{}, nil
}
func (s *serveState) chatHistory(ctx context.Context, p proto.ChatHistoryParams) (any, error) {
	s.pruneChats()
	c := s.chats[p.SubscriptionID]
	if c == nil {
		return nil, chatNotFound()
	}
	select {
	case <-c.closed:
		return nil, chatNotFound()
	default:
	}
	f, reader := c.record()
	_, branch := reader.(chatBranchReader)
	if p.After != nil && (c.openCode != nil || branch) {
		return nil, proto.Errorf(proto.CodeUnsupported, "forward chat history requires a linear transcript")
	}
	if c.openCode != nil {
		return c.openCode.history(ctx, p.Before, p.Limit())
	}
	position := p.Before
	if p.After != nil {
		position = *p.After
	}
	if f == nil {
		// Not there yet: an empty file.
		if position != 0 {
			return nil, proto.Errorf(proto.CodeInvalidParams, "invalid chat history position")
		}
		return proto.ChatHistoryResult{End: p.After, Rows: []proto.ChatRow{}}, nil
	}
	info, err := f.Stat()
	if err != nil {
		return nil, chatNotFound()
	}
	boundary, err := chatBoundary(f, position, info.Size())
	if err != nil {
		return nil, chatNotFound()
	}
	if !boundary {
		return nil, proto.Errorf(proto.CodeInvalidParams, "invalid chat history position")
	}
	var result proto.ChatHistoryResult
	var validity chatRecordValidity
	if p.After == nil && position > 0 || p.After != nil && position < info.Size() {
		validity, err = c.recordValidity(ctx, f, info.Size())
		if err != nil {
			return nil, chatNotFound()
		}
	}
	if p.After != nil {
		if len(validity) == 0 {
			result, err = chatHistoryForward(ctx, f, reader, position, info.Size(), p.Limit())
		} else {
			result, err = chatHistoryForwardFiltered(ctx, f, reader, position, info.Size(), p.Limit(), validity)
		}
	} else if branch {
		c.mu.Lock()
		branch := c.branch
		c.mu.Unlock()
		result, _, _, _, err = chatBackwardBranch(ctx, f, reader, branch, p.Before, p.Limit())
	} else {
		result, _, _, _, err = chatBackwardFiltered(ctx, f, reader, p.Before, p.Limit(), validity, nil)
	}
	if err != nil {
		return nil, chatNotFound()
	}
	return result, nil
}

func chatHistoryForward(ctx context.Context, f *os.File, a chatReader, start, size int64, limit int) (proto.ChatHistoryResult, error) {
	return chatHistoryForwardFiltered(ctx, f, a, start, size, limit, nil)
}

func chatHistoryForwardFiltered(ctx context.Context, f *os.File, a chatReader, start, size int64, limit int, validity chatRecordValidity) (proto.ChatHistoryResult, error) {
	cursor := start
	result := proto.ChatHistoryResult{Start: start, End: &cursor, Rows: []proto.ChatRow{}}
	forward := chatForward{f: f}
	encoded := 2 // array brackets
	for cursor-start < proto.MaxChatScanBytes && len(result.Rows) < limit {
		end, err := forward.next(ctx, cursor, size)
		if err != nil || end == cursor {
			return result, err
		}
		if !validity.valid(cursor) {
			cursor = end
			continue
		}
		rows, _, _, _, rowBytes, err := chatRecordSized(f, a, cursor, end)
		if err != nil {
			return result, err
		}
		if len(rows) > 0 {
			if len(result.Rows) > 0 && (len(result.Rows)+len(rows) > limit || encoded+rowBytes-1 > proto.MaxChatRowsBytes) {
				break
			}
			result.Rows = append(result.Rows, rows...)
			encoded += rowBytes - 1
		}
		cursor = end
	}
	return result, nil
}

// chatWait waits for a record that isn't there yet (§6.13): an empty reset says so, and
// the record is opened, by the rules of any, as it comes. False: the subscription ended,
// what it came to not a record or the terminal gone.
func (s *serveState) chatWait(ctx context.Context, req *proto.Request, p proto.ChatSubscribeParams, c *chatSubscription, finish func()) (os.FileInfo, string, bool) {
	c.queue.refresh(ctx, s, p, 0)
	if c.queue.notify(req, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Reset: true, Rows: []proto.ChatRow{}},
		c.queue.change(ctx, s, p, true, false)) != nil {
		return nil, "", false
	}
	ticker := time.NewTicker(chatPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, "", false
		case <-ticker.C:
		case <-c.queue.screenTick():
		}
		f, info, identity, err := openChatFile(p.Path, s.cli.env)
		_, reader := c.record()
		if f != nil {
			var ready bool
			reader, ready = selectChatRecord(reader, f)
			if !ready {
				f.Close()
				err = errChatMissing
			}
		}
		switch {
		case errors.Is(err, errChatMissing):
			c.queue.refresh(ctx, s, p, 0)
			if change := c.queue.change(ctx, s, p, false, false); !change.empty() {
				if c.queue.notify(req, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Rows: []proto.ChatRow{}}, change) != nil {
					return nil, "", false
				}
			}
			continue
		case err != nil:
			// The ID goes first, as chatLoop's: a call after the event finds it gone.
			finish()
			req.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Rows: []proto.ChatRow{}, Ended: true})
			return nil, "", false
		}
		c.setRecord(f, reader)
		return info, identity, true
	}
}
func chatBoundary(f *os.File, pos, size int64) (bool, error) {
	if pos < 0 || pos > size {
		return false, nil
	}
	if pos == 0 {
		return true, nil
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], pos-1); err != nil {
		return false, err
	}
	return b[0] == '\n', nil
}

const chatWindow = 256 << 10

// Keep routine live updates small. A single complete record may exceed this
// target and still uses the protocol's full MaxChatRowsBytes allowance.
const chatBatchTargetBytes = 64 << 10

// Reverse reads use a fixed ReadAt window, retaining complete line boundaries
// even when a line crosses the scan budget or the window size.
type chatReverse struct {
	// floor bounds optional consumers (turns.subscribe) without splitting a line.
	floor int64
	f     *os.File
	buf   []byte
	base  int64
}

func (r *chatReverse) previous(ctx context.Context, end int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pos := end - 1 // the terminating newline belongs to this record
	for pos > r.floor {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		target := pos - 1
		if r.buf == nil || target < r.base || target >= r.base+int64(len(r.buf)) {
			r.base = max(r.floor, pos-chatWindow)
			if cap(r.buf) < chatWindow {
				r.buf = make([]byte, chatWindow)
			}
			r.buf = r.buf[:pos-r.base]
			if _, err := r.f.ReadAt(r.buf, r.base); err != nil {
				return 0, err
			}
		}
		upto := int(pos - r.base)
		from := int(max(r.floor-r.base, 0))
		if i := bytes.LastIndexByte(r.buf[from:upto], '\n'); i >= 0 {
			return r.base + int64(from+i) + 1, nil
		}
		pos = r.base
	}
	return r.floor, nil
}

// completeRange stops at the scan floor without treating a fragment cut by
// that floor as a record.
func (r *chatReverse) completeRange(ctx context.Context, end int64) (chatRecordRange, error) {
	if end <= r.floor {
		return chatRecordRange{}, nil
	}
	start, err := r.previous(ctx, end)
	if err != nil {
		return chatRecordRange{}, err
	}
	if start == r.floor && start > 0 {
		boundary, err := chatBoundary(r.f, start, end)
		if err != nil || !boundary {
			return chatRecordRange{}, err
		}
	}
	return chatRecordRange{start, end}, nil
}
func chatLastComplete(ctx context.Context, f *os.File, size int64) (int64, error) {
	if size == 0 {
		return 0, nil
	}
	r := chatReverse{f: f}
	// previous searches before end-1; size+1 includes the last byte.
	start, err := r.previous(ctx, size+1)
	return start, err
}
func chatRecord(f *os.File, a chatReader, start, end int64) ([]proto.ChatRow, error) {
	rows, _, _, _, _, err := chatRecordSized(f, a, start, end)
	return rows, err
}

// Carry the sizes already measured while enforcing per-row limits into batch
// assembly. Re-marshaling every row here and again at each batch is costly.
func chatRecordSized(f *os.File, a chatReader, start, end int64) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel, chatRecordContext, int, error) {
	return chatRecordSizedQueue(f, a, start, end, nil)
}

func readChatRecord(a chatReader, record string, line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	if reader, ok := a.(chatRecordPathReader); ok && record != "" {
		return reader.ChatRecordAtPath(record, line)
	}
	return a.ChatRecord(line)
}

func chatRecordSizedQueue(f *os.File, a chatReader, start, end int64, readQueue func([]byte)) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel, chatRecordContext, int, error) {
	if end-start-1 > proto.MaxChatLineBytes {
		rows := []proto.ChatRow{{Offset: start, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeSkipped}}
		return rows, nil, nil, chatRecordContext{}, chatRowsSize(rows), nil
	}
	b := make([]byte, end-start-1)
	if len(b) > 0 {
		if _, err := f.ReadAt(b, start); err != nil {
			return nil, nil, nil, chatRecordContext{}, 0, err
		}
	}
	if readQueue != nil {
		readQueue(b)
	}
	rows, meta, model := readChatRecord(a, f.Name(), b)
	var context chatRecordContext
	if reader, ok := a.(chatContextReader); ok {
		context.usage = reader.ChatContext(b)
	}
	for _, row := range rows {
		if row.Kind == proto.ChatKindNotice && row.Notice == proto.ChatNoticeCompacted {
			context.compacted = true
			break
		}
	}
	limited := make([]proto.ChatRow, 0, min(len(rows), proto.MaxChatLineBlocks))
	size := 2
	lastSize := 0
	for i, row := range rows {
		row.Offset = start
		row.Index = i
		row, n := limitChatRowSized(row)
		extra := n
		if len(limited) > 0 {
			extra++
		}
		if size+extra > proto.MaxChatRowsBytes-64 {
			if len(limited) > 0 {
				last := limited[len(limited)-1]
				last.Truncated = true
				last, n = limitChatRowSized(last)
				limited[len(limited)-1] = last
				size += n - lastSize
			}
			break
		}
		limited = append(limited, row)
		size += extra
		lastSize = n
	}
	return limited, meta, model, context, size, nil
}
func limitChatRow(row proto.ChatRow) proto.ChatRow {
	row, _ = limitChatRowSized(row)
	return row
}
func limitChatRowSized(row proto.ChatRow) (proto.ChatRow, int) {
	row.Text = strings.ToValidUTF8(row.Text, "�")
	if len(row.Text) > proto.MaxChatTextBytes {
		row.Text = chatCut(row.Text, proto.MaxChatTextBytes)
		row.Truncated = true
	}
	for {
		encoded, _ := json.Marshal(row)
		if len(encoded) <= proto.MaxChatRowBytes {
			return row, len(encoded)
		}
		if row.Patch != "" {
			row.Patch = ""
			continue
		}
		row.Truncated = true
		if row.Text == "" {
			// Adapters bound every other field. One that does not must not spin here.
			row = proto.ChatRow{Kind: row.Kind, At: row.At, Truncated: true}
			encoded, _ = json.Marshal(row)
			return row, len(encoded)
		}
		row.Text = chatCut(row.Text, max(0, len(row.Text)*(proto.MaxChatRowBytes-1024)/len(encoded)))
	}
}

func chatRowsSize(rows []proto.ChatRow) int { b, _ := json.Marshal(rows); return len(b) }

type chatRecordRange struct{ start, end int64 }

func chatBackward(ctx context.Context, f *os.File, a chatReader, before int64, limit int) (proto.ChatHistoryResult, *proto.ChatMeta, *proto.ChatModel, *proto.ChatContext, error) {
	return chatBackwardFiltered(ctx, f, a, before, limit, nil, nil)
}

func chatBackwardFiltered(ctx context.Context, f *os.File, a chatReader, before int64, limit int,
	validity chatRecordValidity, suggestion *chatSuggestionBack) (proto.ChatHistoryResult, *proto.ChatMeta, *proto.ChatModel, *proto.ChatContext, error) {
	reverse := chatReverse{f: f}
	return chatBackwardFilteredRecords(ctx, f, a, before, limit, func(ctx context.Context, cursor int64, lookbackOnly bool) (chatRecordRange, error) {
		if lookbackOnly {
			reverse.floor = max(0, before-suggestion.budget)
		}
		return reverse.completeRange(ctx, cursor)
	}, validity, suggestion)
}

func chatBackwardRecords(ctx context.Context, f *os.File, a chatReader, before int64, limit int, previous func(context.Context, int64) (chatRecordRange, error)) (proto.ChatHistoryResult, *proto.ChatMeta, *proto.ChatModel, *proto.ChatContext, error) {
	return chatBackwardFilteredRecords(ctx, f, a, before, limit, func(ctx context.Context, cursor int64, _ bool) (chatRecordRange, error) {
		return previous(ctx, cursor)
	}, nil, nil)
}

func chatBackwardFilteredRecords(ctx context.Context, f *os.File, a chatReader, before int64, limit int,
	previous func(context.Context, int64, bool) (chatRecordRange, error), validity chatRecordValidity, suggestion *chatSuggestionBack) (proto.ChatHistoryResult, *proto.ChatMeta, *proto.ChatModel, *proto.ChatContext, error) {
	result := proto.ChatHistoryResult{Start: before, Rows: []proto.ChatRow{}}
	var meta *proto.ChatMeta
	var back chatModelBack
	var usage *proto.ChatContext
	contextFound := false
	cursor := before
	scanned := int64(0)
	count, size := 0, 2
	var groups [][]proto.ChatRow
	pageComplete := false
	for cursor > 0 && scanned < proto.MaxChatScanBytes &&
		(!pageComplete || suggestion != nil && !suggestion.done && scanned < suggestion.budget) {
		if err := ctx.Err(); err != nil {
			return result, meta, nil, usage, err
		}
		record, err := previous(ctx, cursor, pageComplete)
		if err != nil {
			return result, meta, nil, usage, err
		}
		if record.end == 0 {
			if suggestion == nil {
				result.Start = 0
			}
			break
		}
		scanned += record.end - record.start
		cursor = record.start
		if !validity.valid(record.start) {
			if !pageComplete {
				result.Start = record.start
			}
			continue
		}
		rows, recordMeta, recordModel, recordContext, encodedSize, err := chatRecordSized(f, a, record.start, record.end)
		if err != nil {
			return result, meta, nil, usage, err
		}
		if suggestion != nil && scanned <= suggestion.budget {
			suggestion.observe(rows)
		}
		if pageComplete {
			continue
		}
		n := 0
		if len(rows) > 0 {
			n = encodedSize - 1
		}
		if count > 0 && (count+len(rows) > limit || size+n > proto.MaxChatRowsBytes) {
			pageComplete = true
			continue
		}
		// The first usage or compaction seen backwards decides this reset's usage.
		if !contextFound && (recordContext.compacted || recordContext.usage != nil) {
			contextFound = true
			if !recordContext.compacted {
				usage = recordContext.usage
			}
		}
		back.see(recordModel)
		if meta == nil {
			meta = recordMeta
		}
		if len(rows) > 0 {
			groups = append(groups, rows)
		}
		count += len(rows)
		size += n
		result.Start = record.start
		pageComplete = count >= limit
	}
	if suggestion != nil {
		suggestion.finish(cursor == 0 && suggestion.budget > 0 && scanned <= suggestion.budget)
	}
	for i := len(groups) - 1; i >= 0; i-- {
		result.Rows = append(result.Rows, groups[i]...)
	}
	return result, meta, back.result(), usage, nil
}

// chatModelBack folds model settings scanning backwards, to what chatModelMerge
// gives reading the same records forwards.
type chatModelBack struct {
	model  *proto.ChatModel // fields found so far, newer than the next record
	window chatWindowBack
}

func (b *chatModelBack) see(m *proto.ChatModel) {
	b.window.see(m)
	if m == nil {
		return
	}
	// The window goes by its own rule: it belongs to the model in effect when it
	// was written.
	other := *m
	other.Window = 0
	if other.Valid() {
		b.model = chatModelMerge(&other, b.model)
	}
}

func (b *chatModelBack) result() *proto.ChatModel {
	w := b.window.result()
	if b.model == nil && w == 0 {
		return nil
	}
	var m proto.ChatModel
	if b.model != nil {
		m = *b.model
	}
	m.Window = w
	return &m
}

// chatWindowBack decides, scanning backwards, which window the newest model has.
// A window is the model's in effect when it was written (Codex writes it at the
// start of a turn, before that turn's model), so one written before the model
// changed is dropped, as chatModelMerge drops it going forwards (§6.13).
type chatWindowBack struct {
	value, pending int
	newestID       string
	changed        bool // an ID newer than the pending window differs from newestID
	done           bool
}

// see takes the records newest first. A record's own window and ID go together.
func (w *chatWindowBack) see(m *proto.ChatModel) {
	if m == nil || w.done {
		return
	}
	if m.Window != 0 && w.pending == 0 {
		switch {
		case w.newestID == "":
			w.value, w.done = m.Window, true
			return
		case w.changed:
			w.done = true
			return
		default:
			w.pending = m.Window
		}
	}
	if m.ID == "" {
		return
	}
	if w.pending != 0 {
		if !w.changed && m.ID == w.newestID {
			w.value = w.pending
		}
		w.done = true
		return
	}
	if w.newestID == "" {
		w.newestID = m.ID
	} else if m.ID != w.newestID {
		w.changed = true
	}
}

// result: a window older than every ID in the range stands, as no model change
// is known after it.
func (w *chatWindowBack) result() int {
	if !w.done && w.pending != 0 {
		return w.pending
	}
	return w.value
}

// Find the next newline without retaining an oversized record. ReadAt keeps
// history requests independent of the worker's cursor.
type chatForward struct {
	f       *os.File
	buf     []byte
	base    int64
	pending bool
	start   int64 // start of the incomplete record
	scanned int64 // all bytes before this have been checked for a newline
}

func (r *chatForward) next(ctx context.Context, start, size int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	pos := start
	if r.pending && r.start == start && r.scanned <= size {
		pos = r.scanned
	}
	r.pending = false
	for pos < size {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		if r.buf == nil || pos < r.base || pos >= r.base+int64(len(r.buf)) {
			r.base = pos
			if cap(r.buf) < chatWindow {
				r.buf = make([]byte, chatWindow)
			} else {
				r.buf = r.buf[:chatWindow]
			}
			n, err := r.f.ReadAt(r.buf[:min(int64(len(r.buf)), size-pos)], pos)
			r.buf = r.buf[:n]
			if err != nil && err != io.EOF {
				return start, err
			}
			if n == 0 {
				break
			}
		}
		end := min(int64(len(r.buf)), size-r.base)
		if i := bytes.IndexByte(r.buf[pos-r.base:end], '\n'); i >= 0 {
			return pos + int64(i) + 1, nil
		}
		pos = r.base + end
	}
	r.pending = true
	r.start = start
	r.scanned = pos
	return start, nil
}

const maxChatRowsWithSnapshotsBytes = 960 << 10

func (q *chatSubscriptionQueue) notifyChatRows(req *proto.Request, event proto.ChatRowsParams, change chatSubscriptionValues) error {
	if event.Agents != nil || event.Delegations != nil {
		event.Queue, event.Suggestion, event.Recap = change.queue, change.suggestion, change.recap
		params, err := json.Marshal(event)
		if err != nil {
			return err
		}
		const envelopeBytes = len(`{"jsonrpc":"2.0","method":"` + proto.NotifyChatRows + `","params":}`)
		if len(params)+envelopeBytes > maxChatRowsWithSnapshotsBytes {
			return q.notifySeparateSnapshots(req, event, change)
		}
	}
	return q.notify(req, event, change)
}

// The agent readers also return a zero value when their sources cannot be
// read. Only a readable empty snapshot can replace the client's old state.
func chatEmptyAgentsReadable(reader chatAgentsReader, record string, cache *chatAgentsCache) bool {
	switch reader.(type) {
	case claudeAgent:
		dir := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents")
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		for _, entry := range entries {
			name, agent := strings.CutPrefix(entry.Name(), "agent-")
			id, meta := strings.CutSuffix(name, ".meta.json")
			if agent && meta && validClaudeAgentFileID(id) {
				return false
			}
		}
		workflows, err := os.ReadDir(path.Join(dir, "workflows"))
		return (err == nil || os.IsNotExist(err)) && !slices.ContainsFunc(workflows, func(entry os.DirEntry) bool {
			return entry.IsDir() && validClaudeWorkflowRun(entry.Name())
		})
	case agyAgent:
		idx := cache.agy.indexes[record]
		if idx == nil || !idx.main || len(idx.workflows) != 0 {
			return false
		}
		sys := path.Dir(path.Dir(record))
		var entries []os.DirEntry
		dir, err := openDirectory(path.Join(sys, "subagents"))
		if err == nil {
			entries, err = dir.ReadDir(agyAgentDirectoryLimit)
			dir.Close()
			// EOF confirms the whole directory fit in the reader's budget.
			if err != io.EOF {
				return false
			}
		} else if !os.IsNotExist(err) {
			return false
		}
		if slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			return ok && agyUUID.MatchString(id)
		}) {
			return false
		}
		config := path.Join(sys, "swarm", "swarm.json")
		if _, err := os.Lstat(config); os.IsNotExist(err) {
			return true
		}
		value, _ := cache.agy.files[config].value.(agySwarmConfig)
		return value.Backend != "" && value.Backend != "local"
	default:
		return true
	}
}

func (s *serveState) chatLoop(ctx context.Context, req *proto.Request, p proto.ChatSubscribeParams, c *chatSubscription, initial os.FileInfo, identity string, finish func()) {
	f, selected := c.record()
	cursor, emitted := int64(0), int64(0)
	var meta, emittedMeta *proto.ChatMeta
	var model, emittedModel *proto.ChatModel
	var usage, emittedUsage *proto.ChatContext
	// Native background files have an independent clock and cursor. A snapshot
	// event never consumes invisible records or changes metadata emission.
	reader, hasAgents := selected.(chatAgentsReader)
	agentsCache := chatAgentsCache{ctx: ctx}
	var agents, sentAgents *proto.ChatAgents
	var delegationsCache chatDelegationsCache
	var delegations, sentDelegations *proto.ChatDelegations
	conversation := ""
	if reader, ok := selected.(chatConversationReader); ok {
		if id, main := reader.ChatConversation(p.Path); main {
			conversation = id
		}
	}
	type snapshots struct {
		agents      *proto.ChatAgents
		delegations *proto.ChatDelegations
	}
	emptyAgents := proto.ChatAgents{}
	emptyDelegations := proto.ChatDelegations{Rounds: []proto.ChatDelegation{}}
	readSnapshots := func() snapshots {
		var value snapshots
		if hasAgents {
			current := reader.ChatAgents(s.cli.env, p.Path, &agentsCache)
			if !current.Empty() || chatEmptyAgentsReadable(reader, p.Path, &agentsCache) {
				current = limitAgentsSnapshot(current)
				if current.Valid() {
					if current.Empty() {
						current = emptyAgents
					}
					value.agents = &current
				}
			}
		}
		if conversation != "" {
			current := readChatDelegations(s.cli.env, conversation, &delegationsCache)
			if delegationsCache.readable {
				value.delegations = &current
			}
		}
		return value
	}
	var nextSnapshotRead time.Time
	var pendingSnapshots chan snapshots
	snapshotsInitialized := false
	refreshSnapshots := func(waitForFirst bool) {
		if s.cli == nil || !hasAgents && conversation == "" {
			return
		}
		var value snapshots
		if pendingSnapshots != nil {
			select {
			case value = <-pendingSnapshots:
				pendingSnapshots = nil
			default:
				return
			}
		} else {
			if time.Now().Before(nextSnapshotRead) {
				return
			}
			nextSnapshotRead = time.Now().Add(time.Second)
			if snapshotsInitialized || !waitForFirst {
				// Read both snapshots together away from the record loop. Slow disk
				// reads cannot stall chat rows, and simultaneous changes share an event.
				pendingSnapshots = make(chan snapshots, 1)
				snapshotsInitialized = true
				ready := pendingSnapshots
				go func() { ready <- readSnapshots() }()
				return
			}
			value = readSnapshots()
			snapshotsInitialized = true
		}
		agents, delegations = value.agents, value.delegations
	}
	withSnapshots := func(event proto.ChatRowsParams) proto.ChatRowsParams {
		if agents != nil {
			if event.Reset {
				if !agents.Empty() {
					event.Agents = agents
				}
			} else if !reflect.DeepEqual(agents, sentAgents) {
				event.Agents = agents
			}
		}
		if delegations != nil {
			if event.Reset {
				if !delegations.Empty() {
					event.Delegations = delegations
				}
			} else {
				event.Delegations = chatDelegationsChanged(*delegations, sentDelegations)
			}
		}
		return event
	}
	notify := func(event proto.ChatRowsParams, change chatSubscriptionValues) error {
		if err := c.queue.notifyChatRows(req, event, change); err != nil {
			return err
		}
		if event.Reset {
			// A reset without snapshots establishes an empty baseline. A resume
			// starts with no baseline, so its first readable value always goes out.
			sentAgents, sentDelegations = &emptyAgents, &emptyDelegations
		}
		if event.Agents != nil {
			sentAgents = event.Agents
		}
		if event.Delegations != nil {
			sentDelegations = event.Delegations
		}
		return nil
	}
	// Any non-cancellation exit ends the subscription, including an I/O error
	// while preparing reset or reading a later batch. Invalidate the ID first.
	defer func() {
		finish()
		if ctx.Err() == nil {
			req.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Start: emitted, End: emitted, Rows: []proto.ChatRow{}, Ended: true})
		}
	}()
	// Tests drive the loop without a CLI, as for agents above.
	var env Env
	if s.cli != nil {
		env = s.cli.env
	}
	if err := c.queue.rebuild(env, f, initial.Size()); err != nil {
		return
	}
	boundary := false
	if p.After != nil {
		boundary, _ = chatBoundary(f, *p.After, initial.Size())
	}
	reset := p.After == nil || p.File != identity || !boundary
	end := int64(0)
	if reset {
		var err error
		end, err = chatLastComplete(ctx, f, initial.Size())
		if err != nil {
			return
		}
	} else {
		end = *p.After
	}
	var steps chatStepScan
	var rewind *chatRewind
	if reader, ok := selected.(chatStepReader); ok {
		steps.reader = reader
		rewind = &chatRewind{}
		if err := rewind.scan(ctx, f, reader, end); err != nil {
			return
		}
		c.mu.Lock()
		c.rewind = rewind
		c.mu.Unlock()
	}
	var metaPoll chatMetaPoll
	if reader, ok := selected.(chatServeMetaReader); ok && s.cli != nil {
		metaPoll.read = reader.ChatServeMeta(p.Path, f)
		defer metaPoll.stop()
	}
	sendReset := func(end, size int64, rewound bool) bool {
		var validity chatRecordValidity
		if rewind != nil {
			validity = rewind.invalid
		}
		var suggestion *chatSuggestionBack
		if c.queue.hasSuggestion() {
			budget := int64(proto.MaxChatScanBytes)
			if !rewound {
				// Locating the complete-record boundary already scanned the
				// unfinished suffix. Charge it to the same lookback budget.
				budget = max(0, budget-(size-end))
			}
			suggestion = &chatSuggestionBack{budget: budget}
		}
		result, resetMeta, resetModel, resetUsage, err := chatBackwardFiltered(ctx, f, selected, end, p.Limit(), validity, suggestion)
		if err != nil {
			return false
		}
		if suggestion != nil {
			c.queue.saveSuggestionOutcome(size, end, suggestion)
		}
		if value, checked := metaPoll.refresh(ctx, s, p.Session, true); checked {
			resetMeta = value
		}
		refreshSnapshots(true)
		c.queue.refresh(ctx, s, p, size)
		event := proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Reset: true, File: identity, Start: result.Start, End: end,
			Rows: result.Rows, Meta: resetMeta, Model: resetModel, Context: resetUsage}
		if notify(withSnapshots(event), c.queue.change(ctx, s, p, true, rewound)) != nil {
			return false
		}
		cursor, emitted = end, end
		meta, emittedMeta = resetMeta, resetMeta
		model, emittedModel = resetModel, resetModel
		usage, emittedUsage = resetUsage, resetUsage
		return true
	}
	if reset {
		if !sendReset(end, initial.Size(), false) {
			return
		}
	} else {
		cursor, emitted = end, end
	}
	ticker := time.NewTicker(chatPoll)
	defer ticker.Stop()
	previousSize := initial.Size()
	forward := chatForward{f: f}
	type pendingRecord struct {
		end     int64
		rows    []proto.ChatRow
		meta    *proto.ChatMeta
		model   *proto.ChatModel
		context chatRecordContext
		queue   chatQueueRecordOp
		size    int
	}
	var pending *pendingRecord
tail:
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		info, err := f.Stat()
		current, lerr := os.Lstat(p.Path)
		if err != nil || lerr != nil || !os.SameFile(initial, current) || info.Size() < previousSize {
			return
		}
		previousSize = info.Size()
		c.queue.refresh(ctx, s, p, info.Size())
		rows := []proto.ChatRow{}
		batchBytes := 2
		batchStart := cursor
		scanned := int64(0)
		for cursor < info.Size() && scanned < proto.MaxChatScanBytes {
			var record pendingRecord
			if pending != nil {
				record = *pending
				pending = nil
			} else {
				next, err := forward.next(ctx, cursor, info.Size())
				if err != nil {
					return
				}
				if next == cursor {
					break
				}
				if rewind != nil {
					step, user, numbered, err := steps.step(&forward, cursor, next)
					if err != nil {
						return
					}
					c.mu.Lock()
					rewound := rewind.append(cursor, next, step, user, numbered)
					c.mu.Unlock()
					if rewound {
						if !sendReset(next, info.Size(), true) {
							return
						}
						continue tail
					}
				}
				var readQueue func([]byte)
				if queue := c.queue.recordQueue(cursor); queue != nil {
					readQueue = func(line []byte) { record.queue = queue.decode(line) }
				}
				group, recordMeta, recordModel, recordContext, encodedSize, err := chatRecordSizedQueue(f, selected, cursor, next, readQueue)
				if err != nil {
					return
				}
				record.end, record.rows, record.meta, record.model = next, group, recordMeta, recordModel
				record.context, record.size = recordContext, encodedSize
			}
			next, group := record.end, record.rows
			n := 0
			if len(group) > 0 {
				n = record.size - 1
			}
			if len(rows) > 0 && batchBytes+n > chatBatchTargetBytes {
				pending = &record
				break
			}
			model = chatModelMerge(model, record.model)
			if record.context.compacted {
				usage, emittedUsage = nil, nil
			}
			if record.context.usage != nil {
				usage = record.context.usage
			}
			if record.meta != nil {
				meta = record.meta
			}
			if record.queue.op != "" {
				if queue := c.queue.recordQueue(cursor); queue != nil {
					queue.apply(record.queue)
				}
			}
			rows = append(rows, group...)
			batchBytes += n
			scanned += next - cursor
			cursor = next
		}
		if value, checked := metaPoll.refresh(ctx, s, p.Session, false); checked {
			meta = value
		}
		// Compare with the last emitted value only after consuming the batch;
		// a pending record belongs to the next event, including its metadata.
		var changedMeta *proto.ChatMeta
		if meta != nil && (emittedMeta == nil || *meta != *emittedMeta) {
			changedMeta = meta
		}
		var changedModel *proto.ChatModel
		if !chatModelEqual(model, emittedModel) {
			changedModel = model
		}
		var changedUsage *proto.ChatContext
		if usage != nil && (emittedUsage == nil || *usage != *emittedUsage) {
			changedUsage = usage
		}
		incomplete := forward.pending && forward.start == cursor && forward.scanned == info.Size()
		spent := scanned
		if pending != nil {
			spent += pending.end - cursor
		}
		if incomplete {
			spent += info.Size() - cursor
		}
		atTail := scanned <= proto.MaxChatScanBytes && (cursor == info.Size() || incomplete)
		if err := c.queue.refreshSuggestionOutcome(ctx, f, selected, info.Size(), cursor, batchStart,
			max(0, proto.MaxChatScanBytes-spent), atTail, rows); err != nil {
			return
		}
		change := c.queue.change(ctx, s, p, false, false)
		refreshSnapshots(false)
		recordChanged := len(rows) > 0 || changedMeta != nil || changedModel != nil || changedUsage != nil
		if len(rows) == 0 && c.queue.screenOnly(change) && (recordChanged || c.queue.standalone(change)) {
			if c.queue.notify(req, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Start: emitted, End: emitted, Rows: rows}, change) != nil {
				return
			}
			change = chatSubscriptionValues{}
		}
		if recordChanged || c.queue.standalone(change) {
			event := proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Start: emitted, End: cursor, Rows: rows,
				Meta: changedMeta, Model: changedModel, Context: changedUsage}
			if notify(withSnapshots(event), change) != nil {
				return
			}
			change = chatSubscriptionValues{}
			emitted = cursor
			if changedMeta != nil {
				emittedMeta = changedMeta
			}
			emittedModel = model
			emittedUsage = usage
		}
		event := withSnapshots(proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Start: emitted, End: emitted, Rows: []proto.ChatRow{}})
		if event.Agents != nil || event.Delegations != nil {
			if notify(event, change) != nil {
				return
			}
		}
		if scanned >= proto.MaxChatScanBytes || len(rows) > 0 && cursor < info.Size() {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-c.queue.screenTick():
		case <-metaPoll.tick():
		}
	}
}

// Updates are partial. Return a new value so the last emitted snapshot and a
// pending record cannot be changed while later records are merged.
func chatModelMerge(current, update *proto.ChatModel) *proto.ChatModel {
	if update == nil {
		return current
	}
	var merged proto.ChatModel
	if current != nil {
		merged = *current
	}
	if update.ID != "" {
		// A window is of one model: another model's ID without one leaves it unknown.
		if merged.ID != "" && update.ID != merged.ID && update.Window == 0 {
			merged.Window = 0
		}
		merged.ID = update.ID
	}
	if update.Name != "" {
		merged.Name = update.Name
	}
	if update.Window != 0 {
		merged.Window = update.Window
	}
	if update.Effort != "" {
		merged.Effort = update.Effort
	}
	if update.Ultracode != nil {
		merged.Ultracode = update.Ultracode
	}
	if update.Speed != "" {
		merged.Speed = update.Speed
	}
	return &merged
}

func chatModelEqual(a, b *proto.ChatModel) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.Name == b.Name && a.Effort == b.Effort && a.Window == b.Window && a.Speed == b.Speed &&
		(a.Ultracode == nil && b.Ultracode == nil || a.Ultracode != nil && b.Ultracode != nil && *a.Ultracode == *b.Ultracode)
}

// Creation/deletion share Claude's newline counting and bounded patch builder.
func chatContentPatch(content string, deleted bool, row *proto.ChatRow) {
	count := strings.Count(content, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		count++
	}
	added, removed := count, 0
	var patch claudeChatPatch
	prefix := "+"
	if deleted {
		added, removed, prefix = 0, count, "-"
	}
	row.Added, row.Removed = &added, &removed
	if deleted && count == 0 {
		return
	}
	if deleted {
		patch.header(1, count, 0, 0)
	} else {
		patch.header(0, 0, 1, count)
	}
	for content != "" {
		line, tail, _ := strings.Cut(content, "\n")
		patch.write("\n" + prefix)
		patch.write(line)
		content = tail
	}
	if !patch.invalid {
		row.Patch = patch.text.String()
	}
}
