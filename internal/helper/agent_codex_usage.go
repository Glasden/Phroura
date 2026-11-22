package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"time"

	"phroura/internal/proto"
)

// ReadUsage reads the rate limits of the last token_count in each record
// that is Codex's, merging each configuration directory's by window (§6.19,
// ADR-0043, ADR-0095): sessions in parallel each write their own last
// response's, the newest line not always the most used.
func (codexAgent) ReadUsage(ctx context.Context, c *cli, records []string) []proto.AgentUsage {
	byHome := map[string]proto.AgentUsage{}
	for _, record := range records {
		if ctx.Err() != nil {
			break
		}
		u, ok := c.readCodexUsage(ctx, record)
		if !ok {
			continue
		}
		if old, seen := byHome[u.Home]; seen {
			u = proto.MergeRecordUsage(old, u)
		}
		byHome[u.Home] = u
	}
	return slices.Collect(maps.Values(byHome))
}

func (c *cli) readCodexUsage(ctx context.Context, name string) (proto.AgentUsage, bool) {
	spec, _ := proto.LookupAgent(proto.AgentCodex)
	home := spec.TranscriptRoot(name)
	if !proto.ValidUsagePath(home) {
		return proto.AgentUsage{}, false
	}
	return c.readUsageTail(ctx, name, func(line []byte, mtime time.Time) (proto.AgentUsage, bool) {
		return codexUsageLine(line, home, mtime)
	})
}

func codexUsageLine(line []byte, home string, mtime time.Time) (proto.AgentUsage, bool) {
	// Most lines are the conversation, some of them large: decode only those
	// that can be one.
	if !bytes.Contains(line, []byte(`"rate_limits"`)) {
		return proto.AgentUsage{}, false
	}
	fields := usageObject(line)
	if claudeModelText(fields["type"]) != "event_msg" {
		return proto.AgentUsage{}, false
	}
	payload := usageObject(fields["payload"])
	if claudeModelText(payload["type"]) != "token_count" {
		return proto.AgentUsage{}, false
	}
	limits := usageObject(payload["rate_limits"])
	if id := limits["limit_id"]; len(id) > 0 && !bytes.Equal(id, []byte("null")) {
		if claudeModelText(id) != "codex" {
			return proto.AgentUsage{}, false
		}
	}
	u := proto.AgentUsage{Agent: proto.AgentCodex, Home: home, At: proto.UsageTime(mtime)}
	if at, err := time.Parse(time.RFC3339, claudeModelText(fields["timestamp"])); err == nil {
		u.At = proto.UsageTime(at)
	}
	for _, key := range []string{"primary", "secondary"} {
		var window int
		_ = json.Unmarshal(usageObject(limits[key])["window_minutes"], &window)
		l, ok := usageWindow(limits[key], window, "used_percent")
		if ok && !slices.ContainsFunc(u.Limits, func(old proto.UsageLimit) bool { return old.Window == l.Window }) {
			u.Limits = append(u.Limits, l)
		}
	}
	slices.SortFunc(u.Limits, func(a, b proto.UsageLimit) int { return a.Window - b.Window })
	u.Credits = codexUsageCredits(limits["credits"])
	return u, u.Valid()
}

var codexCreditDecimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func codexUsageCredits(raw json.RawMessage) *proto.UsageCredits {
	fields := usageObject(raw)
	var unlimited bool
	if flag := fields["unlimited"]; len(flag) > 0 && json.Unmarshal(flag, &unlimited) != nil {
		return nil
	}
	if unlimited {
		return &proto.UsageCredits{Unlimited: true}
	}
	if !bytes.Equal(fields["has_credits"], []byte("true")) {
		return nil
	}
	var balance *float64
	rawBalance := fields["balance"]
	if len(rawBalance) > 0 && rawBalance[0] == '"' {
		decimal := claudeModelText(rawBalance)
		if !codexCreditDecimal.MatchString(decimal) {
			return nil
		}
		v, err := strconv.ParseFloat(decimal, 64)
		if err != nil {
			return nil
		}
		balance = &v
	} else if json.Unmarshal(rawBalance, &balance) != nil {
		return nil
	}
	credits := &proto.UsageCredits{Balance: balance}
	if !credits.Valid() {
		return nil
	}
	return credits
}
