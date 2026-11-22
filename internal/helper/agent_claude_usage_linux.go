package helper

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

func (cache *statuslineCache) readUsage(name string) (usageRecord, bool) {
	var record usageRecord
	f, err := cache.open(name)
	if err != nil {
		return record, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxUsageFile+1))
	if err != nil || len(b) > maxUsageFile || json.Unmarshal(b, &record) != nil {
		return record, false
	}
	// A missing/null percentage must not decode to the valid value zero.
	var limits []json.RawMessage
	if json.Unmarshal(usageObject(b)["limits"], &limits) != nil {
		return record, false
	}
	for i, raw := range limits {
		used, ok := usagePercentage(usageObject(raw)["used"])
		if !ok {
			return record, false
		}
		record.Limits[i].Used = used
	}
	u := proto.AgentUsage{Agent: proto.AgentClaude, Home: record.Home, At: record.At, Limits: record.Limits}
	return record, u.Valid() && usageFilename(record.Home) == name
}

// readUsageSession reads what a session told last (ADR-0095); not seen when
// there is none fit to read.
func (cache *statuslineCache) readUsageSession(session string) ([]proto.UsageLimit, bool) {
	f, err := cache.open(usageSessionFilename(session))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var s usageSession
	b, err := io.ReadAll(io.LimitReader(f, maxUsageFile+1))
	if err != nil || len(b) > maxUsageFile || json.Unmarshal(b, &s) != nil || len(s.Limits) == 0 || len(s.Limits) > proto.MaxUsageLimits {
		return nil, false
	}
	for i, l := range s.Limits {
		if !l.Valid() || i > 0 && l.Window <= s.Limits[i-1].Window {
			return nil, false
		}
	}
	return s.Limits, true
}

// writeClaudeUsage merges what a session's status line told into its
// configuration directory's file (§7.5); session is "" when the input names
// none, every telling then a first one.
func (c *cli) writeClaudeUsage(ctx context.Context, record usageRecord, session string) {
	cache, err := c.openReportCache("usage")
	if err != nil {
		return
	}
	defer cache.Close()
	told := record.Limits
	var before []proto.UsageLimit
	seen := false
	if session != "" {
		before, seen = cache.readUsageSession(session)
	}
	name := usageFilename(record.Home)
	write := true
	if old, ok := cache.readUsage(name); ok && old.Home == record.Home {
		record.Limits = mergeClaudeLimits(old.Limits, told, before, seen)
		at, _ := time.Parse(time.RFC3339, old.At)
		now, _ := time.Parse(time.RFC3339, record.At)
		// Telling what is kept confirms it, once a minute; other numbers,
		// left out, confirm nothing.
		confirms := !slices.ContainsFunc(told, func(l proto.UsageLimit) bool {
			k, ok := usageLimitOf(record.Limits, l.Window)
			return !ok || k != l
		})
		age := now.Sub(at)
		write = !slices.Equal(old.Limits, record.Limits) || confirms && (age < 0 || age >= time.Minute)
	}
	if write && ctx.Err() == nil {
		cache.write(name, record)
	}
	if next := withUsageLimits(before, told); session != "" && (!seen || !slices.Equal(next, before)) && ctx.Err() == nil {
		cache.write(usageSessionFilename(session), usageSession{Limits: next})
	}
}

func (c *cli) readClaudeUsage(ctx context.Context) []proto.AgentUsage {
	cache, err := c.readUsageCache()
	if err != nil {
		return nil
	}
	defer cache.Close()
	var result []proto.AgentUsage
	count := 0
	for count < maxClaudeUsageFiles && ctx.Err() == nil {
		entries, err := cache.ReadDir(64)
		for _, entry := range entries {
			name := entry.Name()
			if len(name) != len("claude-")+16 || !strings.HasPrefix(name, "claude-") || strings.ContainsFunc(name[7:], func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') }) {
				continue
			}
			count++
			if r, ok := cache.readUsage(name); ok {
				result = append(result, proto.AgentUsage{Agent: proto.AgentClaude, Home: r.Home, At: r.At, Limits: r.Limits})
			}
			if count == maxClaudeUsageFiles || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	return result
}
