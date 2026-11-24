package helper

import (
	"context"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

type transcriptSearchLimits struct {
	bytes int64
	time  time.Duration
	now   func() time.Time
}

func (l transcriptSearchLimits) defaults() transcriptSearchLimits {
	if l.bytes == 0 {
		l.bytes = 64 << 20
	}
	if l.time == 0 {
		l.time = 2 * time.Second
	}
	if l.now == nil {
		l.now = time.Now
	}
	return l
}

func (s *serveState) chatSearch(ctx context.Context, req *proto.Request, p proto.ChatSearchParams) (any, error) {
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
	if _, branch := reader.(chatBranchReader); c.openCode != nil || branch {
		return nil, proto.Errorf(proto.CodeUnsupported, "chat search requires a linear transcript")
	}
	if c.searchCancel != nil {
		c.searchCancel()
	}
	if f == nil {
		return proto.ChatSearchResult{Hits: []proto.ChatSearchHit{}}, nil
	}
	info, err := f.Stat()
	if err != nil {
		return nil, chatNotFound()
	}
	searchCtx, cancel := context.WithCancel(ctx)
	c.searchCancel = cancel
	limits := s.chatSearchLimits.defaults()
	return s.deferSearch(searchCtx, cancel, req, func() (any, error) {
		end, err := chatSearchEnd(searchCtx, f, info.Size(), p.Before)
		if err != nil {
			return nil, err
		}
		search := newTranscriptSearch(f, reader, p.Text, p.Scope)
		if _, stepped := reader.(chatStepReader); stepped && end > 0 {
			// Through the last complete record, not only through end: a rewind
			// after end takes lines before it back too. Only what the subscription
			// has not read yet is read for this; a newer search or unsubscribe
			// stops it, and the time for the search itself starts after it, so
			// that each page moves on (§6.28).
			search.validity, err = c.recordValidity(searchCtx, f, info.Size())
			if err != nil {
				return nil, chatNotFound()
			}
		}
		deadline := limits.now().Add(limits.time)
		result, err := search.transcript(searchCtx, end, p.HitLimit(), limits.bytes, func() bool {
			return !limits.now().Before(deadline)
		}, true)
		if err != nil {
			return nil, chatNotFound()
		}
		return result, nil
	})
}

func (s *serveState) deferSearch(ctx context.Context, cancel context.CancelFunc, req *proto.Request, search func() (any, error)) (any, error) {
	reply := req.Defer()
	if !s.worker(ctx, func() {
		defer cancel()
		var result any
		var err error
		if ctx.Err() == nil {
			result, err = search()
		}
		if ctx.Err() != nil {
			result, err = nil, proto.Errorf(proto.CodeCancelled, "search cancelled")
		}
		reply(result, err)
	}) {
		cancel()
		return nil, proto.ErrClosed
	}
	return nil, nil
}

func chatSearchEnd(ctx context.Context, f *os.File, size int64, before *int64) (int64, error) {
	position := size
	if before != nil {
		position = *before
	}
	boundary, err := chatBoundary(f, position, size)
	if err != nil {
		return 0, chatNotFound()
	}
	if boundary {
		return position, nil
	}
	if before != nil {
		return 0, proto.Errorf(proto.CodeInvalidParams, "invalid chat search position")
	}
	end, err := chatLastComplete(ctx, f, size)
	if err != nil {
		return 0, chatNotFound()
	}
	return end, nil
}

type transcriptSearch struct {
	reader    chatReader
	exact     *regexp.Regexp
	all       bool
	prefilter searchPrefilter
	reverse   chatReverse
	raw       []byte
	validity  chatRecordValidity
}

func newTranscriptSearch(f *os.File, reader chatReader, text, scope string) transcriptSearch {
	all := scope == proto.ChatSearchAll
	return transcriptSearch{
		reader: reader, all: all,
		exact:     regexp.MustCompile("(?i:" + regexp.QuoteMeta(text) + ")"),
		prefilter: newSearchPrefilter(reader, text, all),
		reverse:   chatReverse{f: f},
	}
}

// A bounded chat page keeps whole records. Session summaries take the first
// four hits even if they come from one record, using the fourth for "more".
func (s *transcriptSearch) transcript(ctx context.Context, end int64, limit int, byteLimit int64, expired func() bool, wholeRecords bool) (proto.ChatSearchResult, error) {
	result := proto.ChatSearchResult{Hits: []proto.ChatSearchHit{}, Start: end, End: end}
	if byteLimit > 0 {
		s.reverse.floor = max(0, end-byteLimit)
	}
	for len(result.Hits) < limit && result.Start > s.reverse.floor && (expired == nil || !expired()) {
		start, err := s.reverse.previous(ctx, result.Start)
		if err != nil {
			return result, err
		}
		if start == s.reverse.floor && start != 0 {
			boundary, err := chatBoundary(s.reverse.f, start, end)
			if err != nil {
				return result, err
			}
			if !boundary {
				if result.Start != end {
					break
				}
				// An oversized first record must still advance the cursor.
				s.reverse.floor = 0
				start, err = s.reverse.previous(ctx, result.Start)
				if err != nil {
					return result, err
				}
			}
		}
		remaining := limit - len(result.Hits)
		inspect := remaining
		if wholeRecords && result.Start != end {
			inspect++
		}
		hits, err := s.recordHits(ctx, start, result.Start, inspect)
		if err != nil {
			return result, err
		}
		if wholeRecords && len(hits) > remaining && result.Start != end {
			break
		}
		result.Hits = append(result.Hits, hits[:min(len(hits), remaining)]...)
		result.Start = start
		if byteLimit > 0 && end-start >= byteLimit {
			break
		}
	}
	return result, nil
}

func (s *transcriptSearch) recordHits(ctx context.Context, start, end int64, limit int) ([]proto.ChatSearchHit, error) {
	size := end - start - 1 // the final newline is outside the JSON value
	if size == 0 || size > proto.MaxChatLineBytes || !s.validity.valid(start) {
		return nil, nil
	}
	if len(s.prefilter.needle) > 0 {
		var raw []byte
		if start >= s.reverse.base && end-1 <= s.reverse.base+int64(len(s.reverse.buf)) {
			raw = s.reverse.buf[start-s.reverse.base : end-1-s.reverse.base]
		} else {
			if cap(s.raw) < int(size) {
				s.raw = make([]byte, size)
			}
			raw = s.raw[:size]
			if _, err := s.reverse.f.ReadAt(raw, start); err != nil {
				return nil, err
			}
		}
		if !s.prefilter.possible(raw) {
			return nil, nil
		}
	}
	rows, _, _, _, _, err := chatRecordSized(s.reverse.f, s.reader, start, end)
	if err != nil {
		return nil, err
	}
	var hits []proto.ChatSearchHit
	for i := len(rows) - 1; i >= 0 && len(hits) < limit; i-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if hit, ok := s.rowHit(rows[i]); ok {
			hits = append(hits, hit)
		}
	}
	return hits, nil
}

func (s *transcriptSearch) rowHit(row proto.ChatRow) (proto.ChatSearchHit, bool) {
	fields := []string{row.Text}
	switch row.Kind {
	case proto.ChatKindUser, proto.ChatKindText:
	case proto.ChatKindToolUse, proto.ChatKindThinking, proto.ChatKindToolResult:
		if !s.all {
			return proto.ChatSearchHit{}, false
		}
		if row.Kind == proto.ChatKindToolUse {
			fields = []string{row.Title, row.Summary, row.Text}
		}
	default:
		return proto.ChatSearchHit{}, false
	}
	for _, field := range fields {
		if match := s.exact.FindStringIndex(field); match != nil {
			hit := searchExcerpt(field, match[0], match[1])
			hit.Offset, hit.Index, hit.At, hit.Kind = row.Offset, row.Index, row.At, row.Kind
			if row.Kind == proto.ChatKindToolUse {
				hit.Tool = row.Tool
			}
			return hit, true
		}
	}
	return proto.ChatSearchHit{}, false
}

func searchExcerpt(field string, start, end int) proto.ChatSearchHit {
	left, right := start, end
	for i := 0; i < 40 && left > 0; i++ {
		_, n := utf8.DecodeLastRuneInString(field[:left])
		left -= n
	}
	for i := 0; i < 80 && right < len(field); i++ {
		_, n := utf8.DecodeRuneInString(field[right:])
		right += n
	}
	hit := proto.ChatSearchHit{
		Before: collapseSearchSpace(field[left:start]),
		Match:  collapseSearchSpace(field[start:end]),
		After:  collapseSearchSpace(field[end:right]),
	}
	if left > 0 {
		hit.Before = "…" + hit.Before
	}
	if right < len(field) {
		hit.After += "…"
	}
	return hit
}

func collapseSearchSpace(text string) string {
	var b strings.Builder
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
			}
			space = true
		} else {
			b.WriteRune(r)
			space = false
		}
	}
	return b.String()
}
