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

func (c *cli) writeClaudeUsage(ctx context.Context, record usageRecord) {
	cache, err := c.openReportCache("usage")
	if err != nil {
		return
	}
	defer cache.Close()
	name := usageFilename(record.Home)
	if old, ok := cache.readUsage(name); ok && old.Home == record.Home {
		record.Limits = mergeClaudeLimits(old.Limits, record.Limits)
		at, _ := time.Parse(time.RFC3339, old.At)
		now, _ := time.Parse(time.RFC3339, record.At)
		if age := now.Sub(at); slices.Equal(old.Limits, record.Limits) && age >= 0 && age < time.Minute {
			return
		}
	}
	if ctx.Err() == nil {
		cache.write(name, record)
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
