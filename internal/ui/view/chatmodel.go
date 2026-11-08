package view

import (
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

// ChatKey is what a row of a Chat is: where its record lies in the file, and which
// of that record's rows it is (protocol §6.13). It stays as older rows load.
type ChatKey struct {
	Offset int64
	Index  int
}

// ChatItem is what a row of a Chat's list shows: a row of the record, and for a tool
// call its result once that came.
type ChatItem struct {
	proto.ChatRow
	Result *proto.ChatRow
}

// Key is the item's identity in its list.
func (i *ChatItem) Key() ChatKey { return ChatKey{i.Offset, i.Index} }

// ChatPhase is how far a Chat got with its record.
type ChatPhase int

const (
	// ChatLoading: nothing has come from the server yet.
	ChatLoading ChatPhase = iota
	// ChatLive: it shows what the record holds.
	ChatLive
	// ChatGone: the record could not be read, and the terminal is what is left.
	ChatGone
)

// ChatPrompt is where the agent's prompt is on its screen, as the app last found it
// (ADR-0023): the Chat shows those rows of the terminal itself, for the user to answer
// in. Rows count from the top of the screen, from 0.
type ChatPrompt struct {
	// Open says that the rows First to Last show. A prompt the app can't tell is
	// open too, with all of the screen.
	Open        bool
	First, Last int
	// Since is when it came: the pointer does nothing on it before Since and
	// chatPromptArm (DESIGN §3.2 rule 8), as a click there answers. Another Since is
	// another prompt, which the user has not gone into.
	Since time.Time
}

// ChatPane is a session's Chat (ADR-0023). The app fills it from the server on the UI
// thread, and the view keeps its place and what is open in it. Nothing of it reaches
// the disk (AGENTS.md invariant 3).
type ChatPane struct {
	// Available: the agent told its record (a hook), so Chat can show. On: it shows
	// in place of the terminal, as the user chose.
	Available, On bool
	Phase         ChatPhase
	// More says that older rows lie before what is loaded, and Paging that they
	// are on their way.
	More, Paging bool
	// Activity is when something last came from the agent, for the status line.
	Activity time.Time
	// Prompt is the agent's prompt on the screen, while the session waits.
	Prompt ChatPrompt
	// promptFocus says that the keyboard was in the prompt as it last showed, to
	// come back to the list as it goes; promptEnter that the list took Enter, which
	// goes into the prompt. promptIn says that the user went in, by Enter or a click,
	// to the prompt that came at promptAt: till then the prompt's terminal takes no
	// input at all, Tab passing it by.
	promptFocus, promptEnter, promptIn bool
	promptAt                           time.Time

	items []ChatItem
	// rows is all that was loaded, as the record has it, and tools where the items
	// hold each tool call.
	rows  []proto.ChatRow
	tools map[string]int

	list ui.ListState
	// replies: what the list keeps of the replies it has shown.
	replies map[ChatKey]*chatReplyView
	open    map[ChatKey]bool
	// copied and copiedPart: the copy button that last copied, as of copiedAt.
	copied     ChatKey
	copiedPart int
	copiedAt   time.Time
	// linkOpen: the link linkURL, to linkHost, waits for the user's word (§3.2 rule 7).
	linkURL, linkHost string
	linkOpen          bool
}

// Items are the rows the list shows, for tests and the app.
func (p *ChatPane) Items() []ChatItem { return p.items }

// Rows are what is loaded, as the record has it.
func (p *ChatPane) Rows() []proto.ChatRow { return p.rows }

// chatRowClean makes a row of an agent's record safe to show (§3.2 rule 7): all of
// its text comes from the agent and what it read.
func chatRowClean(r proto.ChatRow) proto.ChatRow {
	r.Text = textsafe.Reading(r.Text)
	r.Tool = textsafe.Line(r.Tool, proto.MaxChatToolBytes)
	r.Summary = textsafe.Line(r.Summary, proto.MaxChatSummaryChars)
	return r
}

// chatRowShows says whether a row gets a place in the list. What this version doesn't
// know it skips (protocol §6.13), as a turn's end with nothing to say about it.
func chatRowShows(r *proto.ChatRow) bool {
	switch r.Kind {
	case proto.ChatKindUser, proto.ChatKindText, proto.ChatKindThinking, proto.ChatKindToolUse, proto.ChatKindToolResult:
		return true
	case proto.ChatKindNotice:
		switch r.Notice {
		case proto.ChatNoticeTurnEnd:
			return r.DurationMs != nil
		case proto.ChatNoticeInterrupted, proto.ChatNoticeCompacted, proto.ChatNoticeSkipped:
			return true
		case proto.ChatNoticeAPIError, proto.ChatNoticeCommand, proto.ChatNoticeTask, proto.ChatNoticeInfo:
			return r.Text != ""
		}
	}
	return false
}

// add puts r at the end of the items: a result into its call, if that is loaded.
func (p *ChatPane) add(r *proto.ChatRow) {
	if !chatRowShows(r) {
		return
	}
	if r.Kind == proto.ChatKindToolResult {
		if i, ok := p.tools[r.ToolID]; ok && r.ToolID != "" && p.items[i].Result == nil {
			p.items[i].Result = r
			return
		}
	}
	if r.Kind == proto.ChatKindToolUse && r.ToolID != "" {
		if p.tools == nil {
			p.tools = map[string]int{}
		}
		p.tools[r.ToolID] = len(p.items)
	}
	p.items = append(p.items, ChatItem{ChatRow: *r})
}

// rebuild works the items out anew from the rows.
func (p *ChatPane) rebuild() {
	p.items, p.tools = p.items[:0], nil
	for i := range p.rows {
		p.add(&p.rows[i])
	}
}

// Reset replaces what the pane holds with rows, the end of the record.
func (p *ChatPane) Reset(rows []proto.ChatRow) {
	p.rows = make([]proto.ChatRow, len(rows))
	for i, r := range rows {
		p.rows[i] = chatRowClean(r)
	}
	p.items, p.replies = nil, nil
	p.rebuild()
}

// Clear forgets what the pane holds of a record, for another to take its place: the
// same offsets in that one are other rows, and none of them was opened.
func (p *ChatPane) Clear() {
	p.Reset(nil)
	p.open, p.copied, p.copiedPart, p.copiedAt = nil, ChatKey{}, 0, time.Time{}
}

// Append adds rows that came after all there is.
func (p *ChatPane) Append(rows []proto.ChatRow) {
	for _, r := range rows {
		c := chatRowClean(r)
		p.rows = append(p.rows, c)
		p.add(&c)
	}
}

// Prepend adds rows that lie before all there is, from a page of history. A result
// shown alone goes into its call as the call arrives, so that the items are worked
// out anew. The list keeps its place by the items' keys.
func (p *ChatPane) Prepend(rows []proto.ChatRow) {
	if len(rows) == 0 {
		return
	}
	first := int64(-1)
	if len(p.rows) > 0 {
		first = p.rows[0].Offset
	}
	merged := make([]proto.ChatRow, 0, len(rows)+len(p.rows))
	for _, r := range rows {
		if first < 0 || r.Offset < first {
			merged = append(merged, chatRowClean(r))
		}
	}
	p.rows = append(merged, p.rows...)
	p.rebuild()
}
