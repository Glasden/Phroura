package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"time"

	"phroura/internal/proto"
)

const maxClaudeUsageFiles = maxStatuslineUsageFiles

// ReadUsage reads what phroura statusline kept of each configuration
// directory's limits under run/usage (§6.19, §7.5): Claude Code tells them
// only to its status line. records are another agent's.
func (claudeAgent) ReadUsage(ctx context.Context, c *cli, _ []string) []proto.AgentUsage {
	return c.readClaudeUsage(ctx)
}

func usageFilename(home string) string {
	return statuslineUsageFilename(proto.AgentClaude, home)
}

func statuslineUsageFilename(agent, home string) string {
	sum := sha256.Sum256([]byte(home))
	return agent + "-" + hex.EncodeToString(sum[:8])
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
	session := claudeModelText(fields["session_id"])
	if !proto.ValidAgentSessionID(session) {
		session = ""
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
		c.writeClaudeUsage(ctx, record, session)
	}
}

// usageSession is what one session last told of each window (ADR-0095),
// kept under run/usage as <agent>-session-<session ID>.
type usageSession struct {
	Limits []proto.UsageLimit `json:"limits"`
}

func usageSessionFilename(agent, session string) string { return agent + "-session-" + session }

func usageLimitOf(limits []proto.UsageLimit, window int) (proto.UsageLimit, bool) {
	i := slices.IndexFunc(limits, func(l proto.UsageLimit) bool { return l.Window == window })
	if i < 0 {
		return proto.UsageLimit{}, false
	}
	return limits[i], true
}

// withUsageLimits is limits with each window of told in place of its own.
func withUsageLimits(limits, told []proto.UsageLimit) []proto.UsageLimit {
	merged := slices.Clone(limits)
	for _, l := range told {
		if i := slices.IndexFunc(merged, func(k proto.UsageLimit) bool { return k.Window == l.Window }); i >= 0 {
			merged[i] = l
		} else {
			merged = append(merged, l)
		}
	}
	slices.SortFunc(merged, func(a, b proto.UsageLimit) int { return a.Window - b.Window })
	return merged
}

// mergeStatuslineLimits keeps each window's newest of what the file kept and what
// a session's status line told; before is what the session told last, seen
// whether it told any before (ADR-0043, ADR-0095). Every Claude Code process
// of a configuration directory tells its own last response's limits at each
// redraw, an idle one's hours old. A window not told keeps its value; one a
// session tells again as it told it last is no news and changes nothing.
// Otherwise a later reset is a later window and replaces what is kept, an
// earlier one does not; within one window the use grows, and falls only as
// a session told before tells a new reading more than a point under it:
// Claude's reset credits refill a window or give back one model's share of
// the week, while responses in parallel differ by a point.
func mergeStatuslineLimits(kept, told, before []proto.UsageLimit, seen bool) []proto.UsageLimit {
	merged := slices.Clone(kept)
	for _, l := range told {
		i := slices.IndexFunc(merged, func(k proto.UsageLimit) bool { return k.Window == l.Window })
		if i < 0 {
			merged = append(merged, l)
			continue
		}
		if last, ok := usageLimitOf(before, l.Window); seen && ok && last == l {
			continue
		}
		if statuslineLimitNewer(l, merged[i]) || seen && statuslineLimitGivesBack(l, merged[i]) {
			merged[i] = l
		}
	}
	slices.SortFunc(merged, func(a, b proto.UsageLimit) int { return a.Window - b.Window })
	return merged
}

// usageEpsilon keeps a point exactly from reading as more than one: agy's
// percentages are fractions, and 1.1-1 is 0.10000000000000009.
const usageEpsilon = 1e-9

// statuslineLimitGivesBack reports l of the same window as k, with more than a
// point less used.
func statuslineLimitGivesBack(l, k proto.UsageLimit) bool {
	lr, _ := time.Parse(time.RFC3339, l.ResetsAt)
	kr, _ := time.Parse(time.RFC3339, k.ResetsAt)
	half := time.Duration(l.Window) * time.Minute / 2
	d := lr.Sub(kr)
	return d <= half && d >= -half && l.Used < k.Used-1-usageEpsilon
}

// statuslineLimitNewer reports l of a later window than k, or of the same one
// with more used. The next window starts at a use after the last reset, so
// its reset is at least a window's length later: resets within half of one
// are the same window's.
func statuslineLimitNewer(l, k proto.UsageLimit) bool {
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
