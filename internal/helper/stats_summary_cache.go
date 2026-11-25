package helper

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"time"

	"phroura/internal/proto"
)

const (
	statsSummaryCacheIdle = 10 * time.Minute
	// Bound decoded rows and merged rows independently, about 550 and 520
	// bytes a row. Two months of a busy account, records and OTel, fit: the
	// 30-day view spans two. A request over the cache limit still gets the
	// entire result within the normal read budget.
	maxStatsSummaryCachedRows   = 500_000
	maxStatsSummaryMergedRows   = 300_000
	maxStatsSummaryCachedMonths = 32
	maxStatsSummaryCachedSpans  = 4
	statsSummaryTailBytes       = 4 << 10
)

type statsSummaryFile struct {
	id    statsLedgerFileID
	size  int64
	mtime time.Time
}

func statsSummaryFileOf(info os.FileInfo) statsSummaryFile {
	if info == nil {
		return statsSummaryFile{}
	}
	return statsSummaryFile{statsLedgerIdentity(info), info.Size(), info.ModTime()}
}

type statsSummaryMonthKey struct {
	month time.Time
	kind  statsLedgerKind
}

type statsSummaryMonth struct {
	raw, archive statsSummaryFile
	offset       int64
	digest       [sha256.Size]byte
	rows         []proto.StatsLedgerLine
}

type statsSummarySpan struct {
	first, last time.Time
}

func (s statsSummarySpan) contains(month time.Time) bool {
	return !month.Before(s.first) && month.Before(s.last)
}

type statsSummaryMerged struct {
	readAt, usedAt time.Time
	rows           []statsMergedRequest
	prices         []statsRowPrice
	table          *statsSummaryPrices
}

type statsSummaryLedger struct {
	months map[statsSummaryMonthKey]statsSummaryMonth
	merged map[statsSummarySpan]*statsSummaryMerged
}

func (q *statsSummaryQueue) readLedger(ctx context.Context, dir *statsDirectory, from, to time.Time, maxAge time.Duration, table *statsSummaryPrices) ([]statsMergedRequest, []statsRowPrice, []proto.StatsGap, error) {
	q.mu.Lock()
	old := q.ledger
	q.mu.Unlock()
	if old == nil {
		old = &statsSummaryLedger{}
	}
	// Stage new checkpoints, merge invalidations and pricing before publishing
	// any changes. Existing entries can still be read if a later file fails.
	cache := &statsSummaryLedger{months: maps.Clone(old.months), merged: maps.Clone(old.merged)}
	if cache.months == nil {
		cache.months = make(map[statsSummaryMonthKey]statsSummaryMonth)
		cache.merged = make(map[statsSummarySpan]*statsSummaryMerged)
	}
	first, last := statsMergedLedgerRange(from, to)
	span := statsSummarySpan{first, last}
	budget := &statsReadBudget{Left: proto.MaxStatsSummaryReadBytes}
	var entry statsSummaryMerged
	if previous := cache.merged[span]; previous != nil {
		entry = *previous
	}
	if maxAge <= 0 || entry.readAt.IsZero() || time.Since(entry.readAt) >= maxAge {
		// Freshness counts from the first file checked: a row appended while
		// the later ones are read may be missing.
		checked := time.Now()
		for month := first; month.Before(last); month = month.AddDate(0, 1, 0) {
			for _, kind := range [...]statsLedgerKind{statsRecords, statsOTel} {
				key := statsSummaryMonthKey{month, kind}
				next, changed, err := readStatsSummaryMonth(ctx, dir, key, cache.months[key], budget)
				if err != nil {
					return nil, nil, nil, err
				}
				if changed {
					if next.raw == (statsSummaryFile{}) && next.archive == (statsSummaryFile{}) {
						delete(cache.months, key)
					} else {
						cache.months[key] = next
					}
					cache.invalidate(month)
				}
			}
		}
		if cache.merged[span] == nil {
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, err
			}
			entry = statsSummaryMerged{rows: cache.merge(span)}
		}
		// A maxAge hit refreshes retention but cannot extend its own freshness.
		entry.readAt = checked
	}
	if entry.table != table {
		prices, err := priceStatsSummary(ctx, entry.rows, table, old.merged)
		if err != nil {
			return nil, nil, nil, err
		}
		entry.table, entry.prices = table, prices
	}
	gaps, err := readStatsGaps(ctx, dir, from, to, budget)
	if err != nil {
		return nil, nil, nil, err
	}
	entry.usedAt = time.Now()
	cache.merged[span] = &entry
	cache.trim(span)

	q.mu.Lock()
	defer q.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	q.keepLedger(cache)
	start, end := statsMergedSlice(entry.rows, from, to)
	return entry.rows[start:end], entry.prices[start:end], gaps, nil
}

func readStatsSummaryMonth(ctx context.Context, dir *statsDirectory, key statsSummaryMonthKey, old statsSummaryMonth, budget *statsReadBudget) (statsSummaryMonth, bool, error) {
	files, err := statsMonthSnapshot(ctx, dir, statsMonthName(key.kind, key.month))
	if err != nil {
		return old, false, err
	}
	defer files.close()
	next := statsSummaryMonth{
		raw:     statsSummaryFileOf(files.rawInfo),
		archive: statsSummaryFileOf(files.archiveInfo),
	}
	same := next.raw == old.raw && next.archive == old.archive
	grown := next.archive == old.archive && next.raw.id == old.raw.id && next.raw.size > old.raw.size
	if same || grown {
		digest, err := statsSummaryTailDigest(files.raw, old.offset, budget)
		if err != nil {
			return old, false, err
		}
		if digest == old.digest {
			if same {
				return old, false, nil
			}
			next.rows, next.offset = old.rows, old.offset
		} else {
			grown = false
		}
	}
	var added []proto.StatsLedgerLine
	var decoder statsLedgerRowDecoder
	next.offset, err = files.visitTail(ctx, !grown, next.offset, budget, func(line []byte) {
		if row, ok := decoder.decode(line); ok {
			added = append(added, row)
		}
	})
	if err == nil {
		next.digest, err = statsSummaryTailDigest(files.raw, next.offset, budget)
	}
	if err != nil {
		return old, false, err
	}
	if err := ctx.Err(); err != nil {
		return old, false, err
	}
	if next.rows == nil {
		next.rows = added
	} else {
		next.rows = append(next.rows, added...)
	}
	return next, true, nil
}

func statsSummaryTailDigest(f *os.File, offset int64, budget *statsReadBudget) ([sha256.Size]byte, error) {
	if offset == 0 {
		return [sha256.Size]byte{}, nil
	}
	var buf [statsSummaryTailBytes]byte
	n := min(int64(len(buf)), offset)
	if err := budget.take(n); err != nil {
		return [sha256.Size]byte{}, err
	}
	if _, err := f.ReadAt(buf[:n], offset-n); err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(buf[:n]), nil
}

func (c *statsSummaryLedger) merge(span statsSummarySpan) []statsMergedRequest {
	count := func(kind statsLedgerKind) int {
		n := 0
		for month := span.first; month.Before(span.last); month = month.AddDate(0, 1, 0) {
			n += len(c.months[statsSummaryMonthKey{month, kind}].rows)
		}
		return n
	}
	records := func(yield func(statsExtractedRequest) bool) {
		for month := span.first; month.Before(span.last); month = month.AddDate(0, 1, 0) {
			for _, row := range c.months[statsSummaryMonthKey{month, statsRecords}].rows {
				if span.contains(sessionTime(row.End)) && !yield(statsExtractedRequest{StatsLedgerLine: row}) {
					return
				}
			}
		}
	}
	otel := make([]proto.StatsLedgerLine, 0, count(statsOTel))
	for month := span.first; month.Before(span.last); month = month.AddDate(0, 1, 0) {
		for _, row := range c.months[statsSummaryMonthKey{month, statsOTel}].rows {
			if span.contains(sessionTime(row.End)) {
				otel = append(otel, row)
			}
		}
	}
	rows := mergeStatsLedgerRows(records, count(statsRecords), otel)
	// The merge reserves room for every record and OTel row, and the rows
	// that match fold into one: trim counts what is kept, so keep no more.
	if cap(rows) > len(rows)+len(rows)/8 {
		rows = slices.Clone(rows)
	}
	return rows
}

func (c *statsSummaryLedger) invalidate(month time.Time) {
	for span := range c.merged {
		if span.contains(month) {
			delete(c.merged, span)
		}
	}
}

// trim keeps the cache within its bounds, evicting what keep, the span
// just read, does not use first: its months and merge are what the next
// query on the page reuses.
func (c *statsSummaryLedger) trim(keep statsSummarySpan) {
	kept := func(in bool) int {
		if in {
			return 1
		}
		return 0
	}
	monthCounts := make(map[time.Time]int)
	rows := 0
	for key, month := range c.months {
		monthCounts[key.month] += len(month.rows)
		rows += len(month.rows)
	}
	if rows > maxStatsSummaryCachedRows || len(monthCounts) > maxStatsSummaryCachedMonths {
		months := slices.SortedFunc(maps.Keys(monthCounts), func(a, b time.Time) int {
			return cmp.Or(cmp.Compare(kept(keep.contains(a)), kept(keep.contains(b))), a.Compare(b))
		})
		for _, month := range months {
			rows -= monthCounts[month]
			delete(monthCounts, month)
			delete(c.months, statsSummaryMonthKey{month, statsRecords})
			delete(c.months, statsSummaryMonthKey{month, statsOTel})
			c.invalidate(month)
			if rows <= maxStatsSummaryCachedRows && len(monthCounts) <= maxStatsSummaryCachedMonths {
				break
			}
		}
	}
	rows = 0
	for _, entry := range c.merged {
		rows += len(entry.rows)
	}
	if rows > maxStatsSummaryMergedRows || len(c.merged) > maxStatsSummaryCachedSpans {
		spans := slices.SortedFunc(maps.Keys(c.merged), func(a, b statsSummarySpan) int {
			return cmp.Or(cmp.Compare(kept(a == keep), kept(b == keep)), c.merged[a].usedAt.Compare(c.merged[b].usedAt), a.first.Compare(b.first), a.last.Compare(b.last))
		})
		for _, span := range spans {
			rows -= len(c.merged[span].rows)
			delete(c.merged, span)
			if rows <= maxStatsSummaryMergedRows && len(c.merged) <= maxStatsSummaryCachedSpans {
				break
			}
		}
	}
}

func (q *statsSummaryQueue) clearLedger() {
	q.mu.Lock()
	q.keepLedger(nil)
	q.mu.Unlock()
}

// keepLedger requires q.mu. Checking the timer identity prevents a retired
// timer that already started from clearing a more recently used entry.
func (q *statsSummaryQueue) keepLedger(entry *statsSummaryLedger) {
	if q.ledgerTimer != nil {
		q.ledgerTimer.Stop()
		q.ledgerTimer = nil
	}
	q.ledger = entry
	if entry != nil {
		var timer *time.Timer
		timer = time.AfterFunc(statsSummaryCacheIdle, func() {
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.ledgerTimer == timer {
				q.ledger, q.ledgerTimer = nil, nil
			}
		})
		q.ledgerTimer = timer
	}
}

type statsSummaryCursor struct {
	file      statsSummaryFile
	scannedAt string
}

func (q *statsSummaryQueue) scannedAt(dir *statsDirectory) string {
	f, err := dir.open(path.Base(proto.StatsCursorFile), false)
	if err != nil {
		q.cursor = statsSummaryCursor{}
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	file := statsSummaryFileOf(info)
	if q.cursor.file == file {
		return q.cursor.scannedAt
	}
	var result proto.StatsScanResult
	data, err := io.ReadAll(io.LimitReader(f, statsCursorLimit+1))
	if err == nil {
		var cursor statsScanCursor
		if len(data) <= statsCursorLimit && json.Unmarshal(data, &cursor) == nil {
			result.ScannedAt = cursor.ScannedAt
			if result.Validate() != nil {
				result.ScannedAt = ""
			}
		}
		q.cursor = statsSummaryCursor{file, result.ScannedAt}
	}
	return result.ScannedAt
}
