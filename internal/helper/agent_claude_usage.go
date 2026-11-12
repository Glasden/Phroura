package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"phroura/internal/proto"
)

const maxClaudeUsageFiles = 64

// ReadUsage reads what phroura statusline kept of each configuration
// directory's limits under run/usage (§6.19, §7.5): Claude Code tells them
// only to its status line. records are another agent's.
func (claudeAgent) ReadUsage(ctx context.Context, c *cli, _ []string) []proto.AgentUsage {
	return c.readClaudeUsage(ctx)
}

func usageFilename(home string) string {
	sum := sha256.Sum256([]byte(home))
	return "claude-" + hex.EncodeToString(sum[:8])
}

func (c *cli) reportUsage(ctx context.Context, input []byte) {
	if ctx.Err() != nil {
		return
	}
	fields := usageObject(input)
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	home := spec.TranscriptRoot(claudeModelText(fields["transcript_path"]))
	if !proto.ValidUsagePath(home) {
		return
	}
	limits := usageObject(fields["rate_limits"])
	record := usageRecord{Home: home, At: proto.UsageTime(c.env.now())}
	for _, w := range []struct {
		key     string
		minutes int
	}{{"five_hour", proto.UsageFiveHours}, {"seven_day", proto.UsageSevenDays}} {
		if l, ok := usageWindow(limits[w.key], w.minutes, "used_percentage"); ok {
			record.Limits = append(record.Limits, l)
		}
	}
	if len(record.Limits) > 0 {
		c.writeClaudeUsage(ctx, record)
	}
}

// mergeClaudeLimits keeps each window's newest of what the file kept and what
// a status line told. Every Claude Code process of a configuration directory
// tells its own last response's limits, an idle one's hours old, and writes
// after the fresh ones (ADR-0043). Within a window the use only grows, and a
// later reset is a later window: neither an older window nor less use of the
// same one replaces what is kept, and a window not told keeps its value.
func mergeClaudeLimits(kept, told []proto.UsageLimit) []proto.UsageLimit {
	merged := slices.Clone(kept)
	for _, l := range told {
		i := slices.IndexFunc(merged, func(k proto.UsageLimit) bool { return k.Window == l.Window })
		switch {
		case i < 0:
			merged = append(merged, l)
		case claudeLimitNewer(l, merged[i]):
			merged[i] = l
		}
	}
	slices.SortFunc(merged, func(a, b proto.UsageLimit) int { return a.Window - b.Window })
	return merged
}

// claudeLimitNewer reports l of a later window than k, or of the same one
// with more used. The next window starts at a use after the last reset, so
// its reset is at least a window's length later: resets within half of one
// are the same window's.
func claudeLimitNewer(l, k proto.UsageLimit) bool {
	lr, _ := time.Parse(time.RFC3339, l.ResetsAt)
	kr, _ := time.Parse(time.RFC3339, k.ResetsAt)
	half := time.Duration(l.Window) * time.Minute / 2
	switch d := lr.Sub(kr); {
	case d > half:
		return true
	case d < -half:
		return false
	}
	return l.Used > k.Used || l.Used == k.Used && lr.After(kr)
}
