package helper

import (
	"context"
	"os"
	"time"

	"phroura/internal/proto"
)

type statsLedgerFileID struct {
	Device, Inode uint64
}

// statsLedgerCursor tracks raw JSONL by complete-line offset and the identity
// of the immutable archive. Keep one cursor per month for a subscription.
type statsLedgerCursor struct {
	Archive, Raw statsLedgerFileID
	Offset       int64
}

func statsLedgerIdentity(info os.FileInfo) statsLedgerFileID {
	if info == nil {
		return statsLedgerFileID{}
	}
	device, inode := statsFileIdentity(info)
	return statsLedgerFileID{device, inode}
}

// readStatsLedgerTail returns a month's new rows in file order. Reset means
// that the caller must replace its cached rows for the month with the result.
func readStatsLedgerTail(ctx context.Context, dir *statsDirectory, kind statsLedgerKind, month time.Time, cursor statsLedgerCursor, budget *statsReadBudget, match func(proto.StatsLedgerLine) bool) ([]proto.StatsLedgerLine, statsLedgerCursor, bool, error) {
	files, err := statsMonthSnapshot(ctx, dir, statsMonthName(kind, month))
	if err != nil {
		return nil, cursor, false, err
	}
	defer files.close()

	next := statsLedgerCursor{Archive: statsLedgerIdentity(files.archiveInfo), Raw: statsLedgerIdentity(files.rawInfo)}
	full := cursor == (statsLedgerCursor{}) || cursor.Archive != next.Archive ||
		cursor.Raw != (statsLedgerFileID{}) && cursor.Raw != next.Raw ||
		files.rawInfo != nil && (cursor.Offset < 0 || cursor.Offset > files.rawInfo.Size())
	offset := cursor.Offset
	if full {
		offset = 0
	}
	var rows []proto.StatsLedgerLine
	var decoder statsLedgerRowDecoder
	visit := func(line []byte) {
		if row, ok := decoder.decode(line); ok && (match == nil || match(row)) {
			rows = append(rows, row)
		}
	}
	next.Offset, err = files.visitTail(ctx, full, offset, budget, visit)
	if err != nil {
		return nil, cursor, false, err
	}
	return rows, next, full && cursor != (statsLedgerCursor{}), nil
}
