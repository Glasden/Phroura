package helper

import (
	"context"
	"os"

	"phroura/internal/proto"
)

type chatSuggestionOutcome struct {
	size, cursor             int64
	examined, known, blocked bool
}

// chatSuggestionBack reads the latest turn, newest records first. An
// interruption wins over an API error within the same turn.
type chatSuggestionBack struct {
	done, known, apiError bool
	budget                int64 // reset lookback after locating the last complete record
}

func (b *chatSuggestionBack) observe(rows []proto.ChatRow) {
	for i := len(rows) - 1; i >= 0 && !b.done; i-- {
		row := rows[i]
		switch {
		case row.Notice == proto.ChatNoticeSkipped:
			b.done = true
		case turnsStarts(row):
			b.done, b.known = true, true
		case row.Notice == proto.ChatNoticeInterrupted:
			b.done, b.known, b.apiError = true, true, false
		case row.Notice == proto.ChatNoticeAPIError:
			b.apiError = true
		case !b.apiError && (row.Kind == proto.ChatKindText || row.Kind == proto.ChatKindThinking || row.Kind == proto.ChatKindToolUse):
			b.done, b.known = true, true
		}
	}
}

func (b *chatSuggestionBack) finish(atStart bool) {
	if atStart && !b.done {
		b.done, b.known = true, true
	}
}

func (q *chatSubscriptionQueue) hasSuggestion() bool {
	return q != nil && q.suggest != nil
}

func (q *chatSubscriptionQueue) saveSuggestionOutcome(size, cursor int64, back *chatSuggestionBack) {
	q.suggestionOutcome = chatSuggestionOutcome{
		size: size, cursor: cursor, examined: true, known: back.known, blocked: !back.known || back.apiError,
	}
}

// For replay, the live suggestion belongs to the end of the file, even when
// the event carries only older rows. If the batch reached the complete tail,
// reuse its decoded rows and look behind it only with the remaining budget.
func (q *chatSubscriptionQueue) refreshSuggestionOutcome(ctx context.Context, f *os.File, reader chatReader,
	size, cursor, batchStart, budget int64, atTail bool, rows []proto.ChatRow) error {
	if !q.hasSuggestion() {
		return nil
	}
	last := q.suggestionOutcome
	if last.examined && last.size == size && (last.known || last.cursor == cursor) {
		return nil
	}
	back := chatSuggestionBack{}
	before := size
	if atTail {
		back.observe(rows)
		before = batchStart
	}
	reverse := chatReverse{f: f, floor: max(0, before-budget)}
	if !atTail && budget > 0 {
		// Skip the incomplete last record within the same bounded range.
		end, err := reverse.previous(ctx, size+1)
		if err != nil {
			return err
		}
		before = end
	}
	for !back.done && before > reverse.floor {
		record, err := reverse.completeRange(ctx, before)
		if err != nil {
			return err
		}
		if record.end == 0 {
			break
		}
		group, err := chatRecord(f, reader, record.start, record.end)
		if err != nil {
			return err
		}
		back.observe(group)
		before = record.start
	}
	back.finish(before == 0)
	q.saveSuggestionOutcome(size, cursor, &back)
	return nil
}
