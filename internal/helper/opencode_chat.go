package helper

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	openCodeChatPage   = 20
	openCodeChatBudget = 30 << 10 // per message; one page fits on channel B
	openCodeChatOrigin = 1 << 40  // leave room to number older pages
	openCodeChatFrame  = 80 * time.Millisecond
)

type openCodePartKey struct {
	message, kind string
	ordinal       int
}

type openCodePartText struct {
	text  string
	final bool
}

// openCodeChat holds a page of projected messages and the live-only text that
// has arrived since they were projected. History accesses only the cursor map.
type openCodeChat struct {
	client *openCodeClient
	id     string

	mu      sync.Mutex
	cursors map[int64]string

	state    string
	base     int64
	messages []openCodeMessage
	parts    map[openCodePartKey]openCodePartText
}

func (s *serveState) subscribeOpenCode(ctx context.Context, req *proto.Request, p proto.ChatSubscribeParams) (any, error) {
	if len(s.chats) >= proto.MaxChatSubscriptions {
		return nil, proto.Errorf(proto.CodeTooLarge, "too many chat subscriptions")
	}
	pane, reason, err := s.openCodePane(ctx, p.Session, p.AgentSessionID, true)
	if err != nil || reason != "" {
		return nil, proto.Errorf(proto.CodeNotReady, "OpenCode session is not currently attached")
	}
	ctx, cancel := context.WithCancel(ctx)
	chat := &openCodeChat{client: pane.client, id: p.AgentSessionID, state: pane.state,
		cursors: make(map[int64]string), parts: make(map[openCodePartKey]openCodePartText)}
	c := &chatSubscription{cancel: cancel, closed: make(chan struct{}), done: make(chan struct{}), openCode: chat}
	if s.chats == nil {
		s.chats = make(map[string]*chatSubscription)
	}
	s.chats[p.SubscriptionID] = c
	ready := make(chan struct{})
	req.AfterReply(func() { close(ready) })
	if !s.worker(ctx, func() {
		defer close(c.done)
		defer close(c.closed)
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		chat.watch(ctx, req, p)
		if ctx.Err() == nil {
			_ = req.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Rows: []proto.ChatRow{}, Ended: true})
		}
	}) {
		cancel()
		delete(s.chats, p.SubscriptionID)
		return nil, proto.ErrClosed
	}
	return struct{}{}, nil
}

func (s *serveState) openCodeAction(ctx context.Context, tmuxSession, id, text string, interrupt bool) (bool, string, error) {
	initial, lock, busy, err := s.beginChatAction(ctx, tmuxSession)
	if err != nil {
		return false, "", err
	}
	if busy {
		return false, proto.ChatReasonBusy, nil
	}
	defer lock.Close()
	pane, reason, err := s.openCodePane(ctx, tmuxSession, id, false)
	if err != nil || reason != "" {
		return false, reason, err
	}
	if initial.paneID != pane.paneID || initial.pid != pane.panePID {
		return false, proto.ChatReasonChanged, nil
	}
	if pane.state == proto.StateWaiting {
		return false, proto.ChatReadyWaiting, nil
	}
	active, err := pane.client.active(ctx, id)
	if err != nil {
		return false, proto.ChatReasonUnknown, nil
	}
	if interrupt {
		if !active {
			return false, proto.ChatReadyIdle, nil
		}
		sent, err := pane.client.interrupt(ctx, id)
		if err != nil || !sent {
			return false, proto.ChatReasonUnknown, nil
		}
		return true, "", nil
	}
	if active {
		return false, proto.ChatReadyRunning, nil
	}
	if pane.modelBridge {
		if current := s.openCodeModelSnapshot(ctx, pane, id, true); current.Reason != "" {
			return false, current.Reason, nil
		}
	}
	if err := pane.client.prompt(ctx, id, text); err != nil {
		return false, proto.ChatReasonUnknown, nil
	}
	s.recordChatInput(initial.pid)
	return true, "", nil
}

func (c *openCodeChat) watch(ctx context.Context, req *proto.Request, p proto.ChatSubscribeParams) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan openCodeEvent, 64)
	go func() {
		defer close(events)
		_ = c.client.events(ctx, func(event openCodeEvent) error {
			select {
			case events <- event:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	// Consume the connection marker before taking the first snapshot. Subsequent
	// events wait in the channel while the initial snapshot is loading.
	select {
	case event := <-events:
		if event.Type != "server.connected" {
			return
		}
	case <-ctx.Done():
		return
	}
	active, err := c.client.active(ctx, c.id)
	if err != nil {
		return
	}
	if !active {
		c.state = proto.StateIdle
	} else if c.state != proto.StateWaiting {
		c.state = proto.StateRunning
	}
	var meta *proto.ChatMeta
	if session, err := c.client.session(ctx, c.id); err == nil {
		if m, ok := proto.ChatMetaOf(session.Location.Directory, ""); ok {
			meta = &m
		}
	}
	limit := min(p.Limit(), openCodeChatPage)
	reset, start, err := c.refresh(ctx, limit)
	if err != nil || !reset {
		return
	}
	rows := c.rows()
	end := c.end()
	if req.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, Reset: true, File: c.id, Start: start, End: end, Rows: rows, State: c.state, Meta: meta}) != nil {
		return
	}
	lastState := c.state
	dirtyRows, dirtyPage := false, false
	frame := time.NewTicker(openCodeChatFrame)
	defer frame.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Data.SessionID == c.id || event.Data.Form.SessionID == c.id {
				if event.Type == "session.deleted" {
					return
				}
				reload, changed := c.apply(event)
				dirtyRows, dirtyPage = dirtyRows || changed, dirtyPage || reload
			}
		case <-frame.C:
			if !dirtyRows && !dirtyPage && c.state == lastState {
				continue
			}
			reset = false
			if dirtyPage {
				reset, start, err = c.refresh(ctx, limit)
				if err != nil {
					return
				}
			}
			next, nextEnd := c.rows(), c.end()
			update := proto.ChatRowsParams{SubscriptionID: p.SubscriptionID, File: c.id, State: c.state, End: nextEnd}
			if reset {
				update.Reset, update.Start, update.Rows, update.Meta = true, start, next, meta
			} else {
				previous := openCodeRowsFrom(rows, c.base)
				update.Start = min(nextEnd, openCodeRowsChanged(previous, next, end))
				update.Replace, update.Rows = true, openCodeRowsFrom(next, update.Start)
			}
			if reset || len(update.Rows) != 0 || update.Start != nextEnd || end != nextEnd || c.state != lastState {
				if req.Notify(proto.NotifyChatRows, update) != nil {
					return
				}
			}
			rows, end, lastState = next, nextEnd, c.state
			dirtyRows, dirtyPage = false, false
		}
	}
}

func (c *openCodeChat) end() int64 { return c.base + int64(len(c.messages)) }

func (c *openCodeChat) refresh(ctx context.Context, limit int) (reset bool, start int64, err error) {
	page, err := c.client.messages(ctx, c.id, "", limit)
	if err != nil {
		return false, 0, err
	}
	slices.Reverse(page.Messages)
	reset = c.base == 0
	if !reset && len(page.Messages) != 0 && len(c.messages) != 0 {
		first := page.Messages[0].ID
		i := slices.IndexFunc(c.messages, func(m openCodeMessage) bool { return m.ID == first })
		if i < 0 {
			reset = true
		} else {
			c.base += int64(i)
		}
	}
	if reset {
		c.base = openCodeChatOrigin
		c.mu.Lock()
		clear(c.cursors)
		if page.NextCursor != "" {
			start = c.base
			c.cursors[start] = page.NextCursor
		}
		c.mu.Unlock()
	}
	c.messages = page.Messages
	for key := range c.parts {
		if !slices.ContainsFunc(c.messages, func(m openCodeMessage) bool { return m.ID == key.message && m.Time.Completed == 0 }) {
			delete(c.parts, key)
		}
	}
	return reset, start, nil
}

func (c *openCodeChat) history(ctx context.Context, before int64, limit int) (proto.ChatHistoryResult, error) {
	out := proto.ChatHistoryResult{Rows: []proto.ChatRow{}}
	if before == 0 {
		return out, nil
	}
	c.mu.Lock()
	cursor := c.cursors[before]
	c.mu.Unlock()
	if cursor == "" {
		return out, proto.Errorf(proto.CodeInvalidParams, "invalid OpenCode history position")
	}
	page, err := c.client.messages(ctx, c.id, cursor, min(limit, openCodeChatPage))
	if err != nil {
		return out, proto.Errorf(proto.CodeNotReady, "OpenCode history is unavailable")
	}
	slices.Reverse(page.Messages)
	base := before - int64(len(page.Messages))
	for i, m := range page.Messages {
		out.Rows = append(out.Rows, openCodeRows(m, base+int64(i), nil)...)
	}
	if page.NextCursor != "" && base < before {
		out.Start = base
		c.mu.Lock()
		c.cursors[base] = page.NextCursor
		c.mu.Unlock()
	}
	return out, nil
}

func (c *openCodeChat) apply(event openCodeEvent) (reload, changed bool) {
	switch event.Type {
	case "session.text.delta", "session.reasoning.delta", "session.text.ended", "session.reasoning.ended":
		kind := "text"
		if strings.HasPrefix(event.Type, "session.reasoning.") {
			kind = "reasoning"
		}
		key := openCodePartKey{message: event.Data.AssistantMessageID, kind: kind, ordinal: event.Data.Ordinal}
		part := c.parts[key]
		if strings.HasSuffix(event.Type, ".ended") {
			c.parts[key] = openCodePartText{text: openCodeClip(event.Data.Text, openCodeChatBudget), final: true}
			return true, true
		}
		if !part.final && len(part.text) < openCodeChatBudget {
			part.text = openCodeClip(part.text+event.Data.Delta, openCodeChatBudget)
			c.parts[key] = part
		}
		return false, true
	case "session.execution.started", "session.step.started":
		c.state = proto.StateRunning
	case "session.execution.succeeded", "session.execution.failed", "session.execution.interrupted", "session.idle":
		c.state = proto.StateIdle
	case "session.status":
		switch event.Data.Status.Type {
		case "running", "retry":
			if c.state != proto.StateWaiting {
				c.state = proto.StateRunning
			}
		case "idle":
			c.state = proto.StateIdle
		}
	case "permission.asked", "form.created":
		c.state = proto.StateWaiting
	case "permission.replied", "form.replied", "form.cancelled":
		c.state = proto.StateRunning
	}
	return true, false
}

func (c *openCodeChat) rows() []proto.ChatRow {
	rows := []proto.ChatRow{}
	for i, message := range c.messages {
		rows = append(rows, openCodeRows(message, c.base+int64(i), c.parts)...)
	}
	return rows
}

func openCodeRows(message openCodeMessage, offset int64, parts map[openCodePartKey]openCodePartText) []proto.ChatRow {
	var rows []proto.ChatRow
	remaining := openCodeChatBudget - 2 // array brackets
	var at string
	if message.Time.Created > 0 {
		at = time.UnixMilli(message.Time.Created).UTC().Format(time.RFC3339Nano)
	}
	add := func(kind, text, tool, toolID string) {
		row := proto.ChatRow{Offset: offset, Index: len(rows), At: at, Kind: kind, Tool: tool, ToolID: toolID}
		room := remaining - chatRowsSize([]proto.ChatRow{row}) - 32 // text field and truncation marker
		if room < 0 {
			return
		}
		row.Text = openCodeClip(text, room)
		if chatRowsSize([]proto.ChatRow{row}) > remaining-20 {
			// A fully escaped byte consumes at most six bytes in JSON.
			row.Text = openCodeClip(row.Text, room/6)
		}
		row.Truncated = len(row.Text) < len(text)
		remaining -= chatRowsSize([]proto.ChatRow{row}) - 1
		rows = append(rows, row)
	}
	switch message.Type {
	case "user":
		add(proto.ChatKindUser, message.Text, "", "")
	case "assistant":
		ordinals := map[string]int{}
		for _, content := range message.Content {
			switch content.Type {
			case "text", "reasoning":
				ord := ordinals[content.Type]
				ordinals[content.Type]++
				text := content.Text
				if text == "" && message.Time.Completed == 0 {
					text = parts[openCodePartKey{message: message.ID, kind: content.Type, ordinal: ord}].text
				}
				kind := proto.ChatKindText
				if content.Type == "reasoning" {
					kind = proto.ChatKindThinking
				}
				if text != "" {
					add(kind, text, "", "")
				}
			case "tool":
				toolID := fmt.Sprintf("%s/%s", message.ID, content.ID)
				add(proto.ChatKindToolUse, string(content.State.Input), content.Name, toolID)
				var output []string
				for _, part := range content.State.Content {
					if part.Type == "text" {
						output = append(output, part.Text)
					}
				}
				if content.State.Error.Message != "" {
					output = append(output, content.State.Error.Message)
				}
				if len(output) > 0 {
					add(proto.ChatKindToolResult, strings.Join(output, "\n"), content.Name, toolID)
				}
			}
		}
	}
	return rows
}

func openCodeClip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

func openCodeRowsFrom(rows []proto.ChatRow, start int64) []proto.ChatRow {
	i, _ := slices.BinarySearchFunc(rows, start, func(row proto.ChatRow, offset int64) int {
		switch {
		case row.Offset < offset:
			return -1
		case row.Offset > offset:
			return 1
		default:
			return 0
		}
	})
	return rows[i:]
}

// openCodeRowSame compares rows by content: they hold slices since ADR-0131.
func openCodeRowSame(a, b proto.ChatRow) bool { return reflect.DeepEqual(a, b) }

func openCodeRowsChanged(old, next []proto.ChatRow, end int64) int64 {
	for i, row := range old {
		if i == len(next) {
			return row.Offset
		}
		if !openCodeRowSame(row, next[i]) {
			return min(row.Offset, next[i].Offset)
		}
	}
	if len(next) > len(old) {
		return min(end, next[len(old)].Offset)
	}
	return end
}
