package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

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
