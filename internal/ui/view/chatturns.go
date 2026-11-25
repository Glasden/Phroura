package view

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

// A Chat's list shows a turn as up to three kinds of rows (ADR-0026): what started it,
// the work between that and its reply, folded, and the reply with what came after it.
// A turn just started, nothing of it come yet, shows its line in place of its work.
// What is worked out here is pure, from the items: the view builds it, tests read it.

// chatEntryKind is what a row of a Chat's list holds.
type chatEntryKind int

const (
	// chatEntryItem is one item: a message of the user's, a reply, a notice outside a
	// turn's work.
	chatEntryItem chatEntryKind = iota
	// chatEntryWork is the work of a turn, its items from to tail.
	chatEntryWork
	// chatEntryStarted is a turn that runs with nothing of it in the record yet but
	// what started it, as the user's message just sent: its line, till its work or its
	// reply comes.
	chatEntryStarted
	// chatEntryChanges is the cards of an ended turn, the documents it wrote for the
	// user (ADR-0110 §8) and the files it changed (ADR-0039), on a row of their own
	// where the turn doesn't end in a reply to hold them.
	chatEntryChanges
	// chatEntryRecap is the recap the agent drew only in its TUI (ChatPane.Recap), at
	// the end of the list (ADR-0119).
	chatEntryRecap
)

// chatEntry is a row of a Chat's list.
type chatEntry struct {
	kind chatEntryKind
	// item is the item a chatEntryItem shows.
	item int
	// turn is the turn the row is part of, -1 for none.
	turn int
	// card says that the row, a reply that ends its turn, holds the turn's cards
	// under its text, over its copy button (ADR-0039).
	card bool
}

// chatEntryKey is a row's identity in the list: its item's key, or for a turn's
// work the key of the work's first item, told apart from that item's own row, and for
// a turn just started the key of what started it, told apart likewise.
type chatEntryKey struct {
	Work, Started, Changes, Recap bool
	ChatKey
}

// chatTurnState is how a turn stands, as the record tells it.
type chatTurnState int

const (
	// chatTurnRunning: nothing in the record says it ended.
	chatTurnRunning chatTurnState = iota
	// chatTurnDone: it ended, by its turnEnd or by another turn starting.
	chatTurnDone
	// chatTurnInterrupted: the user stopped it.
	chatTurnInterrupted
	// chatTurnFailed: its last word is an API error.
	chatTurnFailed
)

// chatTurn is a turn of the conversation, as items: start, then its work from from
// to tail, then its reply and the notices after it from tail to end.
type chatTurn struct {
	// start is the item that started it, the user's message or a task's notice, -1
	// where it started before what is loaded.
	start           int
	from, tail, end int
	state           chatTurnState
	// took is how long it went on, known if tookKnown: from its ending record, else
	// from the times of its first and last rows.
	took      time.Duration
	tookKnown bool
	// changes are the files it changed, as its card lists them: only for a turn
	// that ended, while the cards show (ADR-0039).
	changes []chatFileChange
	// artifacts are the documents it wrote for the user, a card each: only for a
	// turn that ended (ADR-0110 §8).
	artifacts []chatArtifact
}

// key is the key of the turn's work: its first item's, or what started it when it has
// no items of its own.
func (t *chatTurn) key(items []ChatItem) ChatKey {
	if t.from < t.end {
		return items[t.from].Key()
	}
	return items[t.start].Key()
}

// hasWork says that the turn did something between its start and its reply.
func (t *chatTurn) hasWork() bool { return t.from < t.tail }

// chatStartsTurn says that an item starts a turn: a message of the user's, a
// background task's notice, which the agent takes as one, or what its background
// code told it waking it (protocol §6.13).
func chatStartsTurn(it *ChatItem) bool {
	return it.Kind == proto.ChatKindUser || it.Kind == proto.ChatKindNotice && (it.Notice == proto.ChatNoticeTask || it.Notice == proto.ChatNoticeWake)
}

// chatMarks says that an item only tells how its turn ended, which the work's line
// says: it shows nowhere on its own.
func chatMarks(it *ChatItem) bool {
	return it.Kind == proto.ChatKindNotice && (it.Notice == proto.ChatNoticeTurnEnd || it.Notice == proto.ChatNoticeInterrupted)
}

// chatTails says that an item, at the end of a turn, shows after its work rather
// than in it: the reply, and what needs to be seen, as an API error or a recap.
func chatTails(it *ChatItem) bool {
	switch it.Kind {
	case proto.ChatKindText:
		return true
	case proto.ChatKindNotice:
		switch it.Notice {
		case proto.ChatNoticeAPIError, proto.ChatNoticeCompacted, proto.ChatNoticeCommand, proto.ChatNoticeInfo, proto.ChatNoticeSkipped,
			proto.ChatNoticeRecap:
			return true
		}
	}
	return false
}

// chatRecaps says that an item is a recap the agent wrote as the user was away
// (ADR-0119): after its turn, it says nothing of how the turn went or how long it took.
func chatRecaps(it *ChatItem) bool {
	return it.Kind == proto.ChatKindNotice && it.Notice == proto.ChatNoticeRecap
}

// chatSegments says that an item is part of a segment: a run of thinking and tool
// calls between what the agent said.
func chatSegments(it *ChatItem) bool {
	switch it.Kind {
	case proto.ChatKindThinking, proto.ChatKindToolUse, proto.ChatKindToolResult:
		return true
	}
	return false
}

// layout works out the turns and the rows of the list from the items.
func (p *ChatPane) layout() {
	p.turns, p.entries = p.turns[:0], p.entries[:0]
	n := len(p.items)
	for i := 0; i < n; {
		start := -1
		if chatStartsTurn(&p.items[i]) {
			start = i
			i++
		}
		j := i
		for j < n && !chatStartsTurn(&p.items[j]) {
			j++
		}
		p.addTurn(start, i, j, j < n)
		i = j
	}
	if p.Recap.Text != "" {
		p.entries = append(p.entries, chatEntry{kind: chatEntryRecap, turn: -1})
	}
	p.anchorDelegations()
	p.laid = true
}

// addTurn adds the turn of start (-1 for none) with the items from to end, the rows
// that show it, and says whether another turn follows it.
func (p *ChatPane) addTurn(start, from, end int, followed bool) {
	items := p.items
	tail := end
	for tail > from && (chatTails(&items[tail-1]) || chatMarks(&items[tail-1])) {
		tail--
	}
	t := chatTurn{start: start, from: from, tail: tail, end: end}
	var took *float64
	// last is the last item that isn't a turnEnd, which says whether it failed;
	// lastAt the last that says when it was written.
	last, lastAt := -1, time.Time{}
	for k := from; k < end; k++ {
		it := &items[k]
		if chatRecaps(it) {
			continue
		}
		if at := chatAt(it); !at.IsZero() {
			lastAt = at
		}
		switch {
		case it.Kind == proto.ChatKindNotice && it.Notice == proto.ChatNoticeTurnEnd:
			if t.state == chatTurnRunning || t.state == chatTurnFailed {
				t.state = chatTurnDone
			}
			if t.state != chatTurnInterrupted || took == nil {
				took = it.DurationMs
			}
		case it.Kind == proto.ChatKindNotice && it.Notice == proto.ChatNoticeInterrupted:
			t.state = chatTurnInterrupted
			if it.DurationMs != nil {
				took = it.DurationMs
			}
			last = k
		default:
			last = k
		}
	}
	if last >= 0 && items[last].Kind == proto.ChatKindNotice && items[last].Notice == proto.ChatNoticeAPIError && t.state != chatTurnInterrupted {
		t.state = chatTurnFailed
		if items[last].DurationMs != nil {
			took = items[last].DurationMs
		}
	}
	if start >= 0 && p.interrupted[items[start].Key()] {
		if chatHasReply(items[tail:end]) {
			delete(p.interrupted, items[start].Key())
		} else if t.state == chatTurnRunning {
			t.state = chatTurnInterrupted
		}
	}
	// byOver: only that nothing writes the record any more says the turn ended.
	byOver := false
	switch {
	case t.state != chatTurnRunning:
	case followed:
		t.state = chatTurnDone
	case p.over:
		t.state, byOver = p.overAs, true
	}
	switch {
	case took != nil && *took >= 0:
		t.took, t.tookKnown = time.Duration(*took*float64(time.Millisecond)), true
	case t.state != chatTurnRunning && from < end:
		first := start
		if first < 0 {
			first = from
		}
		if a := chatAt(&items[first]); !a.IsZero() && !lastAt.IsZero() && !lastAt.Before(a) {
			t.took, t.tookKnown = lastAt.Sub(a), true
		}
	}
	if p.cards && t.state != chatTurnRunning {
		t.changes = p.changesIn(from, end)
	}
	if t.state != chatTurnRunning && !(byOver && p.overUnsure) {
		t.artifacts = p.artifactsIn(from, end)
	}
	turn := len(p.turns)
	p.turns = append(p.turns, t)
	if start >= 0 {
		p.entries = append(p.entries, chatEntry{kind: chatEntryItem, item: start, turn: turn})
	}
	if t.hasWork() || t.state == chatTurnInterrupted || t.state == chatTurnFailed && took != nil {
		p.entries = append(p.entries, chatEntry{kind: chatEntryWork, turn: turn})
	}
	if t.state == chatTurnRunning && start >= 0 && from == end {
		p.entries = append(p.entries, chatEntry{kind: chatEntryStarted, turn: turn})
	}
	for k := tail; k < end; k++ {
		if !chatMarks(&items[k]) {
			p.entries = append(p.entries, chatEntry{kind: chatEntryItem, item: k, turn: turn})
		}
	}
	if len(t.changes) == 0 && len(t.artifacts) == 0 {
		return
	}
	// Under the reply, as close to its text as Claude desktop has it; on a row of its
	// own after what ends the turn otherwise. Either way before a recap written after
	// it, as the user was away.
	at := len(p.entries)
	for at > 0 && p.entries[at-1].turn == turn && p.entries[at-1].kind == chatEntryItem && chatRecaps(&items[p.entries[at-1].item]) {
		at--
	}
	if at > 0 {
		if last := &p.entries[at-1]; last.turn == turn && last.kind == chatEntryItem && last.item >= tail && items[last.item].Kind == proto.ChatKindText {
			last.card = true
			return
		}
	}
	p.entries = slices.Insert(p.entries, at, chatEntry{kind: chatEntryChanges, turn: turn})
}

// chatFileChange is a file a turn changed, as its card lists it (ADR-0039): its
// path, as the record has it, and the lines the turn added and took away, counted
// says whether any of its calls told them; refs are the results of the calls that
// changed it, in the record's order, which the right pane's "last turn" works
// from (ADR-0040).
type chatFileChange struct {
	path           string
	added, removed int
	counted        bool
	refs           []proto.ChatTurnChange
}

// chatChanges says that a call changes files: what a turn's card counts. What an
// agent writes in its own directory, its plans and drafts, isn't the workspace's
// (ADR-0090 §6).
func chatChanges(it *ChatItem) bool {
	k := chatToolKindOf(it.Tool)
	return it.Kind == proto.ChatKindToolUse && (k == chatToolEdit || k == chatToolWrite) && !it.Script && !it.AgentDir
}

// chatArtifact is a document a turn wrote for the user (ADR-0110 §8): where it is,
// what the agent last said of it, and whether it asked for the user's review.
type chatArtifact struct {
	path, summary string
	feedback      bool
}

// artifactsIn are the documents the calls of the items from to end wrote for the
// user, in the order they first did: each call that did, whose result says it did.
// A document written more than once is one, with the last summary told and asking
// for review if any of the calls did.
func (p *ChatPane) artifactsIn(from, end int) []chatArtifact {
	var out []chatArtifact
	at := map[string]int{}
	for k := from; k < end; k++ {
		it := &p.items[k]
		a := it.Artifact
		if it.Kind != proto.ChatKindToolUse || a == nil || !a.Valid() || it.Result == nil || it.Result.Error {
			continue
		}
		i, ok := at[a.Path]
		if !ok {
			i = len(out)
			at[a.Path] = i
			out = append(out, chatArtifact{path: a.Path})
		}
		if a.Summary != "" {
			out[i].summary = a.Summary
		}
		out[i].feedback = out[i].feedback || a.Feedback
	}
	return out
}

// changesIn are the files the calls of the items from to end changed, in the order
// they first did: each call whose result says it did, by its file, its lines added
// up. What changed files by a command isn't in the record as such, nor here.
func (p *ChatPane) changesIn(from, end int) []chatFileChange {
	var out []chatFileChange
	at := map[string]int{}
	for k := from; k < end; k++ {
		it := &p.items[k]
		if !chatChanges(it) || it.Summary == "" || it.Result == nil || it.Result.Error {
			continue
		}
		i, ok := at[it.Summary]
		if !ok {
			i = len(out)
			at[it.Summary] = i
			out = append(out, chatFileChange{path: it.Summary})
		}
		if r := it.Result; r.ToolID != "" {
			out[i].refs = append(out[i].refs, proto.ChatTurnChange{Offset: r.Offset, ToolID: r.ToolID})
		}
		if r := it.Result; r.Added != nil && r.Removed != nil {
			out[i].added += *r.Added
			out[i].removed += *r.Removed
			out[i].counted = true
		}
	}
	return out
}

// lastCard is the latest turn that ends in a card of changes, -1 for none: the one
// whose card opens the right pane's "last turn" (ADR-0040).
func (p *ChatPane) lastCard() int {
	for i := len(p.turns) - 1; i >= 0; i-- {
		if len(p.turns[i].changes) > 0 {
			return i
		}
	}
	return -1
}

// ChatLastTurn is the turn of a Chat's latest card of changes, as the right pane's
// "last turn" compares it (ADR-0040): the turn's key, and its files, each with the
// results of the calls that changed it in the record's order. Paths are absolute
// and clean: one the record gives from where the agent works is of that directory,
// and one that is neither is left out.
type ChatLastTurn struct {
	Key   ChatKey
	Files []proto.ChatTurnFileSpec
}

// LastTurnKey is the key of the turn of the latest card, false while there is
// none: what tells LastTurn's turn from another without working it out. A card
// is of a turn that ended, whose files stay as they are.
func (p *ChatPane) LastTurnKey() (ChatKey, bool) {
	p.laidOut()
	ti := p.lastCard()
	if ti < 0 {
		return ChatKey{}, false
	}
	return p.turns[ti].key(p.items), true
}

// LastTurn is the turn of the latest card, false while there is none: the cards
// are off, or no turn that ended changed files.
func (p *ChatPane) LastTurn() (ChatLastTurn, bool) {
	p.laidOut()
	ti := p.lastCard()
	if ti < 0 {
		return ChatLastTurn{}, false
	}
	tr := &p.turns[ti]
	out := ChatLastTurn{Key: tr.key(p.items)}
	// A file the record names two ways is one file, its calls in the record's
	// order.
	at := map[string]int{}
	for _, f := range tr.changes {
		name := f.path
		if !path.IsAbs(name) {
			if p.Dir == "" {
				continue
			}
			name = path.Join(p.Dir, name)
		}
		name = path.Clean(name)
		if len(f.refs) == 0 {
			continue
		}
		i, ok := at[name]
		if !ok {
			i = len(out.Files)
			at[name] = i
			out.Files = append(out.Files, proto.ChatTurnFileSpec{Path: name})
		}
		out.Files[i].Changes = append(out.Files[i].Changes, f.refs...)
	}
	for i := range out.Files {
		slices.SortStableFunc(out.Files[i].Changes, func(x, y proto.ChatTurnChange) int { return cmp.Compare(x.Offset, y.Offset) })
	}
	return out, len(out.Files) > 0
}

// SetCards has the list end the turns that changed files in a card of their changes,
// or not, as the settings say, which the view gives it each frame: its rows are laid out
// again as that changes.
func (p *ChatPane) SetCards(on bool) {
	if p.cards != on {
		p.cards, p.laid = on, false
	}
}

// setOver says that whatever wrote the record is over, and how its last turn ended,
// as a subagent's is once the agent says so of it: its record ends with no word
// that its turn did, and the turn would show as at work for good. The view gives it
// each frame.
func (p *ChatPane) setOver(over bool, as chatTurnState) {
	if p.over != over || p.overAs != as {
		p.over, p.overAs, p.laid = over, as, false
	}
}

// setOverUnsure says that over is a guess, as for a subagent the snapshots don't
// know: a turn it alone ends shows as ended, with no cards of documents that may yet
// be written (ADR-0110 §8).
func (p *ChatPane) setOverUnsure(unsure bool) {
	if p.overUnsure != unsure {
		p.overUnsure, p.laid = unsure, false
	}
}

func chatHasReply(items []ChatItem) bool {
	for i := range items {
		if items[i].Kind == proto.ChatKindText || items[i].Kind == proto.ChatKindNotice && items[i].Notice == proto.ChatNoticeAPIError {
			return true
		}
	}
	return false
}

func chatUserTurn(p *ChatPane, t *chatTurn) bool {
	return t.start >= 0 && p.items[t.start].Kind == proto.ChatKindUser
}

func (p *ChatPane) markOpenUserTurnInterrupted() {
	p.laidOut()
	if len(p.turns) == 0 {
		return
	}
	p.markTurnInterrupted(len(p.turns) - 1)
}

// markTailTurnInterrupted marks the first turn that started after the idle transition
// that came ahead of it (NoteTurnInterrupted): rows of a later turn can come with its
// own, whose state has not come yet.
func (p *ChatPane) markTailTurnInterrupted() {
	p.laidOut()
	if len(p.turns) == 0 {
		return
	}
	p.markTurnInterrupted(min(p.tailAfter, len(p.turns)-1))
}

// markTurnInterrupted marks turn i, which the user started and nothing in the record
// says ended: the last one still running, or one before it with no reply nor word of
// how it ended.
func (p *ChatPane) markTurnInterrupted(i int) {
	t := &p.turns[i]
	if !chatUserTurn(p, t) || chatHasReply(p.items[t.tail:t.end]) {
		return
	}
	if i == len(p.turns)-1 {
		if t.state != chatTurnRunning {
			return
		}
	} else {
		for k := t.from; k < t.end; k++ {
			if it := &p.items[k]; it.Kind == proto.ChatKindNotice &&
				(it.Notice == proto.ChatNoticeTurnEnd || it.Notice == proto.ChatNoticeInterrupted || it.Notice == proto.ChatNoticeAPIError) {
				return
			}
		}
	}
	if p.interrupted == nil {
		p.interrupted = map[ChatKey]bool{}
	}
	key := p.items[t.start].Key()
	p.recentInterrupted, p.hasRecentInterrupted = key, true
	if !p.interrupted[key] {
		p.interrupted[key] = true
		p.laid = false
	}
}

// HasPendingInterrupt reports whether an idle transition without turnEnd is waiting
// for the turn's first row to arrive, as on the initial subscription reset of a new
// conversation (ADR-0062, ADR-0090 §3).
func (p *ChatPane) HasPendingInterrupt() bool {
	return p.tailInterrupted
}

// RestorePendingInterrupt carries a pre-record pending interrupt across the initial
// subscription reset: if rows are already present it marks the open trailing user
// turn immediately, otherwise it keeps waiting for Append.
func (p *ChatPane) RestorePendingInterrupt() {
	if len(p.rows) == 0 {
		p.tailInterrupted = true
		return
	}
	p.tailInterrupted = false
	p.markTailTurnInterrupted()
}

// NoteTurnInterrupted marks an unfinished trailing user turn as interrupted when an
// agent whose record writes neither turnEnd nor interrupted returns from running to
// idle without turnEnd (ADR-0090 §3). If no running turn is in the record yet (for
// example, running -> idle arrived ahead of the new turn's USER_INPUT row), it waits
// for the next turn-starting row in Append or the initial subscription Reset.
func (p *ChatPane) NoteTurnInterrupted() {
	p.laidOut()
	if len(p.turns) > 0 && p.turns[len(p.turns)-1].state == chatTurnRunning {
		p.tailInterrupted = false
		p.markOpenUserTurnInterrupted()
		return
	}
	p.hasRecentInterrupted = false
	p.tailInterrupted, p.tailAfter = true, len(p.turns)
}

// ClearTurnInterrupted drops a pending interrupt mark. When a new turn starts
// (turnEnd == false), it also retires recentInterrupted so a future Stop hook cannot
// unmark an earlier interrupted turn. When a Stop hook arrives (turnEnd == true), it
// unmarks only the turn interrupted in the same idle transition.
func (p *ChatPane) ClearTurnInterrupted(turnEnd bool) {
	p.tailInterrupted = false
	if !turnEnd {
		p.hasRecentInterrupted = false
		return
	}
	if !p.hasRecentInterrupted {
		return
	}
	key := p.recentInterrupted
	p.recentInterrupted, p.hasRecentInterrupted = ChatKey{}, false
	p.laidOut()
	if n := len(p.turns); n == 0 || p.turns[n-1].start < 0 || p.items[p.turns[n-1].start].Key() != key {
		// A turn began after it, whose state did not come: the Stop is that one's.
		return
	}
	if p.interrupted[key] {
		delete(p.interrupted, key)
		p.laid = false
	}
}

// chatImageRef is an image a segment (ADR-0039) or a message of the user's
// (ADR-0041) shows: which, what the call that read it said it was, "" where nothing
// did, and whether the user sent it.
type chatImageRef struct {
	key   ChatImageKey
	label string
	user  bool
}

// segmentImages are the images the results of the items from to to carry, in their
// order. One a reading call returned is named by what it read. Codex's come back on
// the script that looked at them: they take the paths it looked at, in order, where
// there are as many of them as there are such images, and no names otherwise.
func (p *ChatPane) segmentImages(from, to int) []chatImageRef {
	var refs []chatImageRef
	var looked []string
	unnamed := []int{}
	for k := from; k < to; k++ {
		it := &p.items[k]
		res := it.Result
		if it.Kind == proto.ChatKindToolResult {
			res = &it.ChatRow
		}
		// Only Codex's: a call Claude's code made reads text as well as images.
		if it.Kind == proto.ChatKindToolUse && it.Nested && it.Tool == "view_image" {
			looked = append(looked, it.Summary)
		}
		if res == nil || res.Images <= 0 || res.ToolID == "" {
			continue
		}
		label := ""
		if it.Kind == proto.ChatKindToolUse && !it.Script && chatToolKindOf(it.Tool) == chatToolRead {
			label = it.Summary
		}
		for n := range min(res.Images, chatImagesMost) {
			if label == "" {
				unnamed = append(unnamed, len(refs))
			}
			refs = append(refs, chatImageRef{key: ChatImageKey{Offset: res.Offset, ToolID: res.ToolID, N: n}, label: label})
		}
	}
	if len(looked) == len(unnamed) {
		for i, r := range unnamed {
			refs[r].label = looked[i]
		}
	}
	return refs
}

// chatImagesMost is the most images one result shows: more than any tool returns,
// fewer than a record could claim.
const chatImagesMost = 64

// chatAt is when an item's row was written, zero when the record didn't say.
func chatAt(it *ChatItem) time.Time {
	t, err := time.Parse(time.RFC3339Nano, it.At)
	if err != nil {
		return time.Time{}
	}
	return t
}

// entryKey is the key of row i of the list.
func (p *ChatPane) entryKey(i int) chatEntryKey {
	e := &p.entries[i]
	switch e.kind {
	case chatEntryWork:
		return chatEntryKey{Work: true, ChatKey: p.turns[e.turn].key(p.items)}
	case chatEntryStarted:
		return chatEntryKey{Started: true, ChatKey: p.items[p.turns[e.turn].start].Key()}
	case chatEntryChanges:
		return chatEntryKey{Changes: true, ChatKey: p.turns[e.turn].key(p.items)}
	case chatEntryRecap:
		return chatEntryKey{Recap: true}
	}
	return chatEntryKey{ChatKey: p.items[e.item].Key()}
}

// chatWorkPart is a part of a turn's work as its line opens: something the agent
// said, a notice, or a segment of thinking and tool calls, the items from to to.
type chatWorkPart struct {
	segment  bool
	from, to int
}

// workParts are the parts of a turn's work, in order.
func (p *ChatPane) workParts(t *chatTurn) []chatWorkPart {
	var parts []chatWorkPart
	for k := t.from; k < t.tail; {
		it := &p.items[k]
		switch {
		case chatMarks(it):
			k++
		case chatSegments(it):
			j := k
			for j < t.tail && (chatSegments(&p.items[j]) || chatMarks(&p.items[j])) {
				j++
			}
			parts = append(parts, chatWorkPart{segment: true, from: k, to: j})
			k = j
		default:
			parts = append(parts, chatWorkPart{from: k, to: k + 1})
			k++
		}
	}
	return parts
}

// chatToolKind is what a tool call does, by the tool's name, for the line of its
// segment and its own (ADR-0026). Each record keeps the agent's tool names;
// one this doesn't know is chatToolOther, shown by its name.
type chatToolKind int

const (
	chatToolOther chatToolKind = iota
	chatToolRun
	chatToolRead
	chatToolWrite
	chatToolEdit
	chatToolSearch
	chatToolWeb
	chatToolAgent
	chatToolTodo
	chatToolSkill
	chatToolMCP
	chatToolWorkflow
	chatToolKinds
)

// chatToolKindOf is the kind of a tool by its name.
func chatToolKindOf(tool string) chatToolKind {
	switch tool {
	case "Bash", "BashOutput", "KillShell", "KillBash", "PowerShell", "Monitor", "exec_command", "run_command":
		return chatToolRun
	case "Read", "NotebookRead", "view_image", "read_file", "view_file":
		return chatToolRead
	case "Write", "write_file", "write_to_file":
		return chatToolWrite
	case "Edit", "MultiEdit", "NotebookEdit", "apply_patch", "edit_file", "replace_file_content", "multi_replace_file_content":
		return chatToolEdit
	case "Grep", "Glob", "LS", "WebSearch", "ToolSearch", "tool_search":
		return chatToolSearch
	case "WebFetch":
		return chatToolWeb
	case "Agent", "Task", "spawn_agent":
		return chatToolAgent
	case "TodoWrite", "TodoRead", "update_plan":
		return chatToolTodo
	case "Skill":
		return chatToolSkill
	case "Workflow":
		return chatToolWorkflow
	}
	if strings.HasPrefix(tool, "mcp__") {
		return chatToolMCP
	}
	return chatToolOther
}

// files says that a kind of tool works on files, which its count counts once each.
func (k chatToolKind) files() bool {
	return k == chatToolRead || k == chatToolWrite || k == chatToolEdit
}

// chatMCPName splits an MCP tool's name, mcp__server__tool, into its server and tool.
func chatMCPName(tool string) (server, name string) {
	rest := strings.TrimPrefix(tool, "mcp__")
	if i := strings.Index(rest, "__"); i > 0 {
		return rest[:i], rest[i+2:]
	}
	return rest, ""
}

// chatSegmentCount is how many of a kind of tool call a segment holds.
type chatSegmentCount struct {
	kind chatToolKind
	n    int
}

// chatSegmentSum is what a segment's line says of it.
type chatSegmentSum struct {
	// counts are its tool calls by kind, in the order each kind first came; files
	// count once each.
	counts []chatSegmentCount
	// thought is how long its thinking took, known if thoughtKnown; thinking says
	// that it has any.
	thought      time.Duration
	thoughtKnown bool
	thinking     bool
	// failed counts the calls whose result is an error.
	failed int
	// hideScripts omits successful wrappers when the segment has the calls they made.
	hideScripts bool
}

// completedScript identifies a successful wrapper that can be omitted. Codex's says
// in its output that the script completed. Claude's REPL and Poll return while the
// code goes on in the background, and code that fails comes as a call of its own
// (protocol §6.13): any result that isn't an error will do.
func (it *ChatItem) completedScript() bool {
	if !it.Script || it.Result == nil || it.Result.Error {
		return false
	}
	if it.Tool == "REPL" || it.Tool == "Poll" {
		return true
	}
	first, _, _ := strings.Cut(it.Result.Text, "\n")
	return first == "Script completed"
}

// segmentSum works out what the line of the segment from to to says.
func (p *ChatPane) segmentSum(from, to int) chatSegmentSum {
	var s chatSegmentSum
	for k := from; k < to; k++ {
		if p.items[k].Command || p.items[k].Nested {
			s.hideScripts = true
			break
		}
	}
	seen := map[chatToolKind]map[string]bool{}
	at := map[chatToolKind]int{}
	for k := from; k < to; k++ {
		it := &p.items[k]
		if s.hideScripts && it.completedScript() {
			continue
		}
		switch it.Kind {
		case proto.ChatKindThinking:
			s.thinking = true
			if it.DurationMs != nil && *it.DurationMs >= 0 {
				s.thought += time.Duration(*it.DurationMs * float64(time.Millisecond))
				s.thoughtKnown = true
			}
		case proto.ChatKindToolUse:
			if it.Result != nil && it.Result.Error {
				s.failed++
			}
			kind := chatToolKindOf(it.Tool)
			if kind.files() {
				if seen[kind] == nil {
					seen[kind] = map[string]bool{}
				}
				if f := it.Summary; f != "" && seen[kind][f] {
					continue
				} else {
					seen[kind][f] = true
				}
			}
			i, ok := at[kind]
			if !ok {
				i = len(s.counts)
				at[kind] = i
				s.counts = append(s.counts, chatSegmentCount{kind: kind})
			}
			s.counts[i].n++
		case proto.ChatKindToolResult:
			if it.Error {
				s.failed++
			}
		}
	}
	return s
}

// chatShortPath writes a path of the server's from the agent's directory, or from
// "~", as a line of the work reads best: what the agent works on is mostly under
// where it works.
func chatShortPath(p, dir, home string) string {
	if !path.IsAbs(p) {
		return p
	}
	clean := path.Clean(p)
	if dir != "" && dir != "/" && strings.HasPrefix(clean, dir+"/") {
		return clean[len(dir)+1:]
	}
	if home != "" && home != "/" && (clean == home || strings.HasPrefix(clean, home+"/")) {
		return "~" + clean[len(home):]
	}
	return p
}

// chatFirstLine is the first line of s with text in it, for a line of the work that
// tells of thinking: the record's thinking has no title of its own (ADR-0026).
func chatFirstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}
