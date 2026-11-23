package chanb

import (
	"context"
	"encoding/json"

	"phroura/internal/proto"
)

// StatsSubscribe starts the snapshots of a conversation's statistics (§6.36).
func (s *ChatCalls) StatsSubscribe(ctx context.Context, p proto.StatsSubscribeParams) error {
	return call(ctx, s.conn, proto.MethodStatsSubscribe, p, nil)
}

// StatsUnsubscribe ends a conversation's statistics subscription.
func (s *ChatCalls) StatsUnsubscribe(ctx context.Context, id string) error {
	return call(ctx, s.conn, proto.MethodStatsUnsubscribe, proto.StatsUnsubscribeParams{SubscriptionID: id}, nil)
}

// StatsSummary reads the ledger totals for a time range (§6.37).
func (s *ChatCalls) StatsSummary(ctx context.Context, p proto.StatsSummaryParams) (proto.StatsSummaryResult, error) {
	var result proto.StatsSummaryResult
	if err := call(ctx, s.conn, proto.MethodStatsSummary, p, &result); err != nil {
		return proto.StatsSummaryResult{}, err
	}
	if err := result.Validate(); err != nil {
		return proto.StatsSummaryResult{}, err
	}
	return result, nil
}

func (c *Client) statsChanged(raw json.RawMessage) {
	var p proto.StatsChangedParams
	if err := json.Unmarshal(raw, &p); err != nil || p.Validate() != nil {
		if c.opts.Logf != nil {
			c.opts.Logf("channel B: invalid stats.changed params")
		}
		return
	}
	if c.opts.OnStats != nil {
		c.opts.OnStats(p)
	}
}
