package helper

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const turnsScanBytes int64 = 4 << 20

type turnsSubscription struct {
	req          *proto.Request
	steps, ready bool
	last         map[string]proto.PaneTurns // only the last successfully delivered values
}

type turnsState struct {
	mu         sync.Mutex // serializes handlers with the tmux polling worker
	snapshot   proto.TmuxSnapshot
	snapshotAt time.Time
	sub        *turnsSubscription
	records    map[string]*turnsRecord
}

type turnsRecord struct {
	skipFirst    bool
	forward      chatForward
	rewind       *chatRewind
	identity     string
	size, cursor int64
	rows         []proto.ChatRow
	partial      bool
	lastAt       string
	summaries    map[bool][]proto.Turn // shared by panes, keyed by idle
}

// turnsReader observes timestamps even on records the Chat row adapter skips.
// File layout, opening, complete-line scanning and row limits remain Chat's.
type turnsReader struct {
	chatReader
	at string
}

func (r *turnsReader) ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	return r.ChatRecordAtPath("", line)
}

func (r *turnsReader) ChatRecordAtPath(record string, line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel) {
	var header struct {
		Timestamp json.RawMessage `json:"timestamp"`
	}
	r.at = ""
	if timer, ok := r.chatReader.(chatRecordTimer); ok {
		r.at = timer.ChatRecordTime(line)
	} else if json.Unmarshal(line, &header) == nil {
		r.at = chatRecordAt(header.Timestamp)
	}
	rows, meta, model := readChatRecord(r.chatReader, record, line)
	// A recap is transcript history outside any turn. Its timestamp still
	// contributes to the record's LastAt.
	rows = slices.DeleteFunc(rows, func(row proto.ChatRow) bool { return row.Notice == proto.ChatNoticeRecap })
	return rows, meta, model
}

// Keep only the fields summary calculation uses; large patches, tool inputs and
// outputs do not accumulate in the summary cache. The first result line is
// retained solely for completedScript's Codex wrapper check.
func turnsRetain(r proto.ChatRow) proto.ChatRow {
	switch r.Kind {
	case proto.ChatKindUser:
		r.Text = strings.Clone(turnsCut(strings.Join(strings.Fields(r.Text), " "), 200))
	case proto.ChatKindText:
		r.Text = strings.Clone(turnsCut(r.Text, 600))
	case proto.ChatKindNotice:
		if r.Notice == proto.ChatNoticeAPIError {
			r.Text = strings.Clone(turnsCut(r.Text, 300))
		} else {
			r.Text = ""
		}
	case proto.ChatKindToolResult:
		if r.Text == "Script completed" || strings.HasPrefix(r.Text, "Script completed\n") {
			r.Text = "Script completed"
		} else {
			r.Text = ""
		}
	default:
		r.Text = ""
	}
	r.Patch, r.Task, r.Artifact = "", nil, nil
	return r
}

func (r *turnsRecord) trim() {
	starts := 0
	for i := len(r.rows) - 1; i >= 0; i-- {
		if !turnsStarts(r.rows[i]) {
			continue
		}
		starts++
		if starts == turnsKeep {
			if i > 0 {
				r.rows = append([]proto.ChatRow(nil), r.rows[i:]...)
			}
			r.partial = false
			break
		}
	}
	r.summaries = nil
}

func turnsReadInitial(ctx context.Context, f *os.File, reader chatReader, size int64) (*turnsRecord, error) {
	r := &turnsRecord{}
	if steps, ok := reader.(chatStepReader); ok {
		r.rewind = &chatRewind{}
		// The index stops at the last complete line, even with a partial tail.
		if err := r.rewind.scan(ctx, f, steps, size); err != nil {
			return nil, err
		}
	}
	if err := r.readTail(ctx, f, reader, size); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *turnsRecord) readTail(ctx context.Context, f *os.File, reader chatReader, size int64) error {
	floor := max(int64(0), size-turnsScanBytes)
	reverse := chatReverse{f: f, floor: floor}
	var end int64
	var validity chatRecordValidity
	if r.rewind != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		end = max(floor, r.rewind.end)
		validity = r.rewind.invalid
	} else {
		var err error
		end, err = reverse.previous(ctx, size+1)
		if err != nil {
			return err
		}
	}
	*r = turnsRecord{size: size, cursor: end, identity: r.identity, rewind: r.rewind}
	if end == floor && floor > 0 {
		// No complete line occurs within the bounded tail. The fragment is
		// skipped when its newline arrives, but the rewind index needs its start.
		if r.rewind != nil {
			r.cursor = r.rewind.end
		}
		r.partial, r.skipFirst = true, true
		r.forward = chatForward{pending: true, start: r.cursor, scanned: size}
		r.rows = []proto.ChatRow{{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeSkipped}}
		return nil
	}
	a := &turnsReader{chatReader: reader}
	cursor, starts := end, 0
	var groups [][]proto.ChatRow
	for cursor > floor && starts < turnsKeep {
		start, err := reverse.previous(ctx, cursor)
		if err != nil {
			return err
		}
		if start == floor && floor > 0 {
			boundary, err := chatBoundary(f, floor, size)
			if err != nil {
				return err
			}
			if !boundary {
				r.partial = true
				break
			}
		}
		if !validity.valid(start) {
			cursor = start
			continue
		}
		rows, err := chatRecord(f, a, start, cursor)
		if err != nil {
			return err
		}
		if r.lastAt == "" {
			r.lastAt = a.at
		}
		for i := range rows {
			rows[i] = turnsRetain(rows[i])
			if turnsStarts(rows[i]) {
				starts++
			}
		}
		groups = append(groups, rows)
		cursor = start
	}
	if cursor > 0 && starts < turnsKeep {
		r.partial = true
	}
	for i := len(groups) - 1; i >= 0; i-- {
		r.rows = append(r.rows, groups[i]...)
	}
	// A visible prefix with no starting row is a partial turn even at byte 0:
	// truncated/imported transcripts can begin in the middle of a turn.
	if len(r.rows) > 0 && !turnsStarts(r.rows[0]) {
		r.partial = true
	}
	if len(r.rows) == 0 && r.partial {
		// Preserve this otherwise empty partial turn when a later user row
		// begins the next one. This placeholder contributes no steps or text.
		r.rows = []proto.ChatRow{{Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeSkipped}}
	}
	r.trim()
	return nil
}

func (r *turnsRecord) append(ctx context.Context, f *os.File, reader chatReader, size int64) error {
	r.forward.f = f
	a := &turnsReader{chatReader: reader}
	var steps chatStepScan
	if r.rewind != nil {
		steps.reader = reader.(chatStepReader)
	}
	rewound := false
	for r.cursor < size {
		next, err := r.forward.next(ctx, r.cursor, size)
		if err != nil {
			return err
		}
		if next == r.cursor {
			break
		}
		if r.rewind != nil {
			step, user, numbered, err := steps.step(&r.forward, r.cursor, next)
			if err != nil {
				return err
			}
			if r.rewind.append(r.cursor, next, step, user, numbered) {
				rewound = true
			}
		}
		if r.skipFirst || rewound {
			r.skipFirst = false
			r.cursor = next
			continue
		}
		rows, err := chatRecord(f, a, r.cursor, next)
		if err != nil {
			return err
		}
		if a.at != "" {
			r.lastAt = a.at
		}
		starts := false
		for _, row := range rows {
			r.rows = append(r.rows, turnsRetain(row))
			starts = starts || turnsStarts(row)
		}
		r.cursor = next
		if starts {
			r.trim()
		}
		if len(rows) > 0 {
			r.summaries = nil
		}
	}
	if rewound {
		// The index now covers the entire batch, including any later rewinds.
		return r.readTail(ctx, f, reader, size)
	}
	r.size = size
	return nil
}

func (s *serveState) turnsSnapshot(ctx context.Context, steps bool) []proto.PaneTurns {
	out := []proto.PaneTurns{}
	used := map[string]*turnsRecord{}
	seen := map[string]bool{}
	for _, session := range s.turns.snapshot.Sessions {
		for _, window := range session.Windows {
			for _, pane := range window.Panes {
				a := pane.Agent
				if a == nil || a.TranscriptPath == "" {
					continue
				}
				spec, ok := proto.LookupAgent(a.Kind)
				reader, supported := lookupAdapter(a.Kind).(chatReader)
				// Branched Chat readers expose the selected branch in chat.subscribe.
				if !ok || !spec.Chat || spec.ChatTree || !supported || !reader.ChatPath(a.TranscriptPath) {
					continue
				}
				key := a.Kind + "\x00" + a.TranscriptPath
				r := used[key]
				if !seen[key] {
					seen[key] = true
					r = s.turnsRead(ctx, key, a.TranscriptPath, reader)
					if r != nil {
						used[key] = r
					}
				}
				if r == nil {
					continue
				}
				idle := a.State == proto.StateIdle
				if r.summaries == nil {
					r.summaries = map[bool][]proto.Turn{}
				}
				turns, ok := r.summaries[idle]
				if !ok {
					turns = turnsSummarize(r.rows, r.partial, idle)
					r.summaries[idle] = turns
				}
				out = append(out, proto.PaneTurns{Pane: pane.ID, Agent: a.Kind, Path: a.TranscriptPath, LastAt: r.lastAt, Turns: turnsProject(turns, steps)})
			}
		}
	}
	s.turns.records = used // discard records no longer represented in the snapshot
	return out
}

func (s *serveState) turnsRead(ctx context.Context, key, name string, reader chatReader) *turnsRecord {
	f, info, identity, err := openChatFile(name, s.cli.env)
	if err != nil {
		return nil
	}
	defer f.Close()
	r := s.turns.records[key]
	if r == nil || r.identity != identity || info.Size() < r.size {
		r, err = turnsReadInitial(ctx, f, reader, info.Size())
		if err == nil {
			r.identity = identity
		}
	} else if info.Size() != r.size {
		err = r.append(ctx, f, reader, info.Size())
	}
	if err != nil {
		return nil
	}
	return r
}

func turnsBaseline(panes []proto.PaneTurns) map[string]proto.PaneTurns {
	out := make(map[string]proto.PaneTurns, len(panes))
	for _, p := range panes {
		out[p.Pane] = p
	}
	return out
}

func turnsDiff(last map[string]proto.PaneTurns, panes []proto.PaneTurns, steps bool) proto.TurnsChangedParams {
	change := proto.TurnsChangedParams{Panes: []proto.PaneTurns{}, Gone: []string{}}
	next := turnsBaseline(panes)
	for _, p := range panes {
		old, ok := last[p.Pane]
		compare := p
		// §6.22's background mode must not wake on every tool timestamp.
		// Keep lastAt accurate in delivered snapshots but ignore it for diffing.
		if !steps {
			old.LastAt, compare.LastAt = "", ""
		}
		if !ok || !reflect.DeepEqual(old, compare) {
			change.Panes = append(change.Panes, p)
		}
	}
	for id, old := range last {
		p, ok := next[id]
		if !ok || p.Path != old.Path || p.Agent != old.Agent {
			change.Gone = append(change.Gone, id)
		}
	}
	sort.Strings(change.Gone)
	return change
}

func (s *serveState) turnsSubscribe(ctx context.Context, req *proto.Request, p proto.TurnsSubscribeParams) proto.TurnsSubscribeResult {
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	panes := s.turnsSnapshot(ctx, p.Steps)
	sub := &turnsSubscription{req: req, steps: p.Steps, last: turnsBaseline(panes)}
	s.turns.sub = sub
	req.AfterReply(func() {
		s.turns.mu.Lock()
		defer s.turns.mu.Unlock()
		if s.turns.sub == sub {
			sub.ready = true
		}
	})
	return proto.TurnsSubscribeResult{Panes: panes}
}

func (s *serveState) turnsUnsubscribe() proto.TurnsUnsubscribeResult {
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	s.turns.sub, s.turns.records = nil, nil
	return proto.TurnsUnsubscribeResult{}
}

// Called for every successful tmux poll, including unchanged tmux snapshots.
// No independent polling worker is started for turns subscriptions.
func (s *serveState) updateTurns(ctx context.Context, snapshot proto.TmuxSnapshot) {
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	s.turns.snapshot = snapshot
	s.turns.snapshotAt = time.Now()
	sub := s.turns.sub
	if sub == nil {
		return
	}
	panes := s.turnsSnapshot(ctx, sub.steps)
	if !sub.ready || ctx.Err() != nil {
		return
	}
	change := turnsDiff(sub.last, panes, sub.steps)
	if len(change.Panes) == 0 && len(change.Gone) == 0 {
		return
	}
	if sub.req.Notify(proto.NotifyTurnsChanged, change) != nil {
		return
	}
	for _, id := range change.Gone {
		delete(sub.last, id)
	}
	for _, p := range change.Panes {
		sub.last[p.Pane] = p
	}
}
