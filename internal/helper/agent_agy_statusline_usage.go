package helper

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"phroura/internal/proto"
)

func (agyAgent) ReadUsage(ctx context.Context, c *cli, _ []string) []proto.AgentUsage {
	return c.readStatuslineUsage(ctx, proto.AgentAgy)
}

func (c *cli) reportAgyUsage(ctx context.Context, home, sock string, fields agyStatuslineInputFields) {
	limits := parseAgyStatuslineQuota(fields.Quota)
	if len(limits) == 0 || ctx.Err() != nil {
		return
	}
	if sock != "" {
		// Usage can be written offline, but a live token cannot be part of
		// the configuration path or the per-session file name.
		if token, err := readToken(tokenPath(sock)); err == nil {
			token = strings.ToLower(token)
			if strings.Contains(strings.ToLower(home), token) || strings.Contains(fields.ID, token) {
				return
			}
		}
	}
	record := usageRecord{Home: home, At: proto.UsageTime(c.env.now()), Limits: limits}
	c.writeStatuslineUsage(ctx, proto.AgentAgy, record, fields.ID)
}

func parseAgyStatuslineQuota(raw json.RawMessage) []proto.UsageLimit {
	// Keys exactly as agy writes them: a struct would take GEMINI-5H too.
	var quota map[string]json.RawMessage
	if json.Unmarshal(raw, &quota) != nil {
		return nil
	}
	var limits []proto.UsageLimit
	if l, ok := agyStatuslineQuotaLimit(quota["gemini-5h"], proto.UsageFiveHours); ok {
		limits = append(limits, l)
	}
	if l, ok := agyStatuslineQuotaLimit(quota["gemini-weekly"], proto.UsageSevenDays); ok {
		limits = append(limits, l)
	}
	return limits
}

func agyStatuslineQuotaLimit(raw json.RawMessage, window int) (proto.UsageLimit, bool) {
	var fields map[string]json.RawMessage
	var remaining *float64
	var resetTime string
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["remaining_fraction"], &remaining) != nil || remaining == nil ||
		*remaining < 0 || *remaining > 1 || json.Unmarshal(fields["reset_time"], &resetTime) != nil {
		return proto.UsageLimit{}, false
	}
	reset, err := time.Parse(time.RFC3339, resetTime)
	if err != nil {
		return proto.UsageLimit{}, false
	}
	// Rounded: 1-0.34 is 0.65999…, which the merge would read as more than a
	// point given back from 67 (§7.5).
	used := math.Round((1-*remaining)*100*1e6) / 1e6
	l := proto.UsageLimit{Window: window, Used: used, ResetsAt: proto.UsageTime(reset)}
	return l, l.Valid()
}
