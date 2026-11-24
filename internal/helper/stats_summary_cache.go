package helper

import (
	"context"
	"maps"
	"os"
	"time"

	"phroura/internal/proto"
)

const statsSummaryCacheIdle = 10 * time.Minute

type statsSummaryFile struct {
	device, inode uint64
	size          int64
	mtime         time.Time
}

type statsSummaryLedger struct {
	from, to time.Time
	files    map[string]statsSummaryFile
	merged   []statsMergedRequest
	gaps     []proto.StatsGap
}

func (q *statsSummaryQueue) readLedger(ctx context.Context, dir *statsDirectory, from, to time.Time) ([]statsMergedRequest, []proto.StatsGap, error) {
	before, beforeErr := statsSummaryFiles(ctx, dir, from, to)
	q.mu.Lock()
	entry := q.ledger
	if beforeErr == nil && entry != nil && entry.from.Equal(from) && entry.to.Equal(to) && maps.Equal(entry.files, before) {
		q.keepLedger(entry)
		q.mu.Unlock()
		return entry.merged, entry.gaps, nil
	}
	q.keepLedger(nil)
	q.mu.Unlock()

	budget := &statsReadBudget{Left: proto.MaxStatsSummaryReadBytes}
	merged, err := readMergedStatsLedger(ctx, dir, from, to, budget)
	if err != nil {
		return nil, nil, err
	}
	gaps, err := readStatsGaps(ctx, dir, from, to, budget)
	if err != nil {
		return nil, nil, err
	}
	if beforeErr == nil {
		// A scan or compaction can run while the snapshots are being read.
		// Cache only when all inputs were stable across the read.
		after, err := statsSummaryFiles(ctx, dir, from, to)
		if err == nil && maps.Equal(before, after) {
			q.mu.Lock()
			q.keepLedger(&statsSummaryLedger{from: from, to: to, files: after, merged: merged, gaps: gaps})
			q.mu.Unlock()
		}
	}
	return merged, gaps, nil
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

func statsSummaryFiles(ctx context.Context, dir *statsDirectory, from, to time.Time) (map[string]statsSummaryFile, error) {
	first, last := statsMergedLedgerRange(from, to)
	files := make(map[string]statsSummaryFile)
	err := dir.locked(ctx, func() error {
		for _, span := range []struct {
			kind     statsLedgerKind
			from, to time.Time
		}{
			{statsRecords, first, last},
			{statsOTel, first, last},
			{statsCoverage, statsMonthStart(from.Add(-statsCoverageMax)), to},
		} {
			for month := span.from; month.Before(span.to); month = month.AddDate(0, 1, 0) {
				base := statsMonthName(span.kind, month)
				for _, name := range [...]string{base, base + ".gz"} {
					f, err := dir.open(name, false)
					if os.IsNotExist(err) {
						continue
					}
					if err != nil {
						return err
					}
					info, err := f.Stat()
					f.Close()
					if err != nil {
						return err
					}
					dev, ino := statsFileIdentity(info)
					files[name] = statsSummaryFile{dev, ino, info.Size(), info.ModTime()}
				}
			}
		}
		return ctx.Err()
	})
	return files, err
}
