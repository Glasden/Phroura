package helper

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"phroura/internal/proto"
)

const maxStatsSummaryPending = 16

type statsSummaryJob struct {
	params proto.StatsSummaryParams
	reply  func(any, error)
}

type statsSummaryQueue struct {
	mu      sync.Mutex
	pending []statsSummaryJob
	running bool

	ledger      *statsSummaryLedger
	ledgerTimer *time.Timer

	// Owned by the summary worker.
	titles *sessionCache
	prices *statsSummaryPrices
	cursor statsSummaryCursor
}

func (s *serveState) statsSummary(ctx context.Context, req *proto.Request, p proto.StatsSummaryParams) (any, error) {
	q := &s.statsSummaries
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) >= maxStatsSummaryPending {
		return nil, proto.Errorf(proto.CodeRateLimited, "too many stats.summary requests queued")
	}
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
	var scanned string
	if p.Scan == nil || *p.Scan {
		scanned = s.cli.requestStatsScan(ctx)
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}

	var merged []statsMergedRequest
	var priced []statsRowPrice
	var configured statsRoots
	home, homeErr := s.cli.env.homeDir()
	table := statsSummaryBuiltin
	if homeErr == nil {
		table = s.statsSummaries.loadPrices(home)
	}
	var maxAge time.Duration
	if p.Scan != nil && !*p.Scan && p.MaxAge != nil {
		maxAge = time.Duration(*p.MaxAge) * time.Millisecond
	}
	from, to := sessionTime(p.From), sessionTime(p.To)
	dir, err := s.cli.openStatsDir(false)
	switch {
	case err == nil:
		defer dir.Close()
		merged, priced, result.Gaps, err = s.statsSummaries.readLedger(ctx, dir, from, to, maxAge, table)
		if err != nil {
			return result, statsSummaryReadError(err)
		}
		configured, _ = loadStatsRoots(dir)
		if scanned == "" {
			scanned = s.statsSummaries.scannedAt(dir)
		}
	case os.IsNotExist(err), errors.Is(err, errors.ErrUnsupported):
		s.statsSummaries.clearLedger()
		result.Gaps = []proto.StatsGap{{
			From: from.UTC().Format(time.RFC3339Nano), To: to.UTC().Format(time.RFC3339Nano),
		}}
	default:
		return result, statsSummaryReadError(err)
	}
	result.ScannedAt = scanned
	result.PriceFileError = table.fileError
	result.Roots = statsSummaryRoots(s.cli.env, home, configured, p.Filter[proto.StatsByAgent])
	titleTargets, err := groupStatsSummary(ctx, merged, p, func(t *proto.StatsTotals, i int, row *statsMergedRequest) *proto.Error {
		return addPricedStatsTotal(t, row, priced[i])
	}, &result)
	if err != nil {
		return result, err
	}
	s.statsSummaries.fillTitles(ctx, result.Roots, titleTargets, result.Rows)
	return result, ctx.Err()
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
