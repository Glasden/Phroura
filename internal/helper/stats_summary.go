package helper

import (
	"cmp"
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"phroura/internal/proto"
)

type statsSummaryJob struct {
	params proto.StatsSummaryParams
	reply  func(any, error)
}

type statsSummaryQueue struct {
	mu      sync.Mutex
	pending []statsSummaryJob
	running bool
}

func (s *serveState) statsSummary(ctx context.Context, req *proto.Request, p proto.StatsSummaryParams) (any, error) {
	q := &s.statsSummaries
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.running {
		if !s.worker(ctx, func() { s.drainStatsSummaries(ctx) }) {
			return nil, proto.ErrClosed
		}
		q.running = true
	}
	q.pending = append(q.pending, statsSummaryJob{p, req.Defer()})
	return nil, nil
}

func (s *serveState) drainStatsSummaries(ctx context.Context) {
	q := &s.statsSummaries
	for {
		q.mu.Lock()
		if len(q.pending) == 0 || ctx.Err() != nil {
			q.pending, q.running = nil, false
			q.mu.Unlock()
			return
		}
		job := q.pending[0]
		q.pending[0] = statsSummaryJob{}
		q.pending = q.pending[1:]
		q.mu.Unlock()
		result, err := s.readStatsSummary(ctx, job.params)
		job.reply(result, err)
	}
}

func (s *serveState) readStatsSummary(ctx context.Context, p proto.StatsSummaryParams) (proto.StatsSummaryResult, error) {
	result := proto.StatsSummaryResult{}
	scanned := s.cli.requestStatsScan(ctx)
	if err := ctx.Err(); err != nil {
		return result, err
	}

	var merged []statsMergedRequest
	from, to := sessionTime(p.From), sessionTime(p.To)
	dir, err := s.cli.openStatsDir(false)
	switch {
	case err == nil:
		defer dir.Close()
		budget := &statsReadBudget{Left: proto.MaxStatsSummaryReadBytes}
		merged, err = readMergedStatsLedger(ctx, dir, from, to, budget)
		if err == nil {
			result.Gaps, err = readStatsGaps(ctx, dir, from, to, budget)
		}
		if err != nil {
			return result, statsSummaryReadError(err)
		}
		if scanned == "" {
			if cursor, err := readStatsCursor(dir); err == nil {
				completed := proto.StatsScanResult{ScannedAt: cursor.ScannedAt}
				if completed.Validate() == nil {
					scanned = completed.ScannedAt
				}
			}
		}
	case os.IsNotExist(err), errors.Is(err, errors.ErrUnsupported):
		result.Gaps = []proto.StatsGap{{
			From: from.UTC().Format(time.RFC3339Nano), To: to.UTC().Format(time.RFC3339Nano),
		}}
	default:
		return result, statsSummaryReadError(err)
	}
	result.ScannedAt = scanned
	home, err := s.cli.env.homeDir()
	prices := statsBuiltinPrices
	if err == nil {
		prices, result.PriceFileError = loadStatsPrices(home)
	}
	result.Rows, result.Mismatched, err = groupStatsSummary(ctx, merged, p, prices)
	return result, err
}

func (c *cli) requestStatsScan(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, statsScanTimeout)
	defer cancel()
	conn, _, err := c.connectStats(ctx)
	if err != nil {
		return ""
	}
	defer conn.Close()
	closeOnTimeout := context.AfterFunc(ctx, func() { conn.Close() })
	defer closeOnTimeout()
	var result proto.StatsScanResult
	if err := conn.Call(ctx, proto.MethodStatsScan, proto.StatsScanParams{}, &result); err != nil || result.Validate() != nil {
		return ""
	}
	return result.ScannedAt
}

func statsSummaryReadError(err error) error {
	if errors.Is(err, errStatsReadLimit) {
		return proto.Errorf(proto.CodeTooLarge, "stats ledger exceeds read limit")
	}
	return proto.Errorf(proto.CodeInternalError, "could not read stats ledger")
}

func groupStatsSummary(ctx context.Context, merged []statsMergedRequest, p proto.StatsSummaryParams, prices proto.StatsPrices) ([]proto.StatsSummaryRow, int64, error) {
	type groupKey [proto.MaxStatsSummaryGroups]string
	groups := make(map[groupKey]*proto.StatsTotals)
	if len(p.By) == 0 {
		groups[groupKey{}] = new(proto.StatsTotals)
	}
	zone := time.FixedZone("", p.UTCOffset*60)
	var mismatched int64
	for _, row := range merged {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		var key groupKey
		for i, group := range p.By {
			key[i] = statsGroupValue(row, group, zone)
		}
		totals := groups[key]
		if totals == nil {
			if len(groups) == proto.MaxStatsSummaryRows {
				return nil, 0, proto.Errorf(proto.CodeTooLarge, "too many stats summary rows")
			}
			totals = new(proto.StatsTotals)
			groups[key] = totals
		}
		if _, err := addStatsTotal(totals, row, prices); err != nil {
			return nil, 0, err
		}
		if row.Mismatched {
			mismatched++
		}
	}
	keys := make([]groupKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b groupKey) int {
		return slices.CompareFunc(a[:], b[:], cmp.Compare[string])
	})
	rows := make([]proto.StatsSummaryRow, 0, len(keys))
	for _, key := range keys {
		values := make(map[string]string, len(p.By))
		for i, group := range p.By {
			values[group] = key[i]
		}
		rows = append(rows, proto.StatsSummaryRow{Key: values, StatsTotals: *groups[key]})
	}
	return rows, mismatched, nil
}

func statsGroupValue(row statsMergedRequest, group string, zone *time.Location) string {
	switch group {
	case proto.StatsByDay:
		return sessionTime(row.End).In(zone).Format(time.DateOnly)
	case proto.StatsByMonth:
		return sessionTime(row.End).In(zone).Format(statsMonthLayout)
	case proto.StatsByAgent:
		return row.Agent
	case proto.StatsByModel:
		return row.Model
	case proto.StatsByCWD:
		return row.CWD
	case proto.StatsByAccount:
		return row.Account
	case proto.StatsBySource:
		return row.Source
	}
	return ""
}
