package proto

import (
	"path"
	"slices"
	"time"
)

// MethodUsageRead reads the usage of the agents' accounts on the server, for
// the status bar (§6.19, ADR-0043).
const MethodUsageRead = "usage.read"

// Limits of usage.read (§6.19).
const (
	MaxUsageRecords   = 16
	MaxUsageEntries   = 32
	MaxUsageLimits    = 4
	MaxUsageWindow    = 525600 // minutes: a year
	MaxUsagePathBytes = 4096
)

// The windows Claude's statusline input tells (§7.5), in minutes.
const (
	UsageFiveHours = 300
	UsageSevenDays = 10080
)

// UsageAgents are the agents usage.read reports, in the order of its result:
// Agents' order.
var UsageAgents = func() []string {
	var kinds []string
	for _, spec := range Agents {
		if spec.Usage {
			kinds = append(kinds, spec.Kind)
		}
	}
	return kinds
}()

// UsageReadParams name the records to read the usage of, of the agents with
// UsageRecords: from hooks and sessions.list, untrusted.
type UsageReadParams struct {
	Records []string `json:"records,omitempty"`
}

func (p *UsageReadParams) Validate() *Error {
	if len(p.Records) > MaxUsageRecords {
		return Errorf(CodeInvalidParams, "invalid usage parameters")
	}
	for i, r := range p.Records {
		if !ValidUsagePath(r) || slices.Contains(p.Records[:i], r) {
			return Errorf(CodeInvalidParams, "invalid usage parameters")
		}
	}
	return nil
}

// UsageReadResult holds an entry for each agent's account that has usage.
type UsageReadResult struct {
	Usage []AgentUsage `json:"usage"`
}

// AgentUsage is the usage of one account, told by its configuration
// directory Home, as it was At.
type AgentUsage struct {
	Agent  string       `json:"agent"`
	Home   string       `json:"home"`
	At     string       `json:"at"`
	Limits []UsageLimit `json:"limits"`
}

// UsageLimit is one window: Window minutes long, Used percent of it used,
// resetting at ResetsAt, which may have passed.
type UsageLimit struct {
	Window   int     `json:"window"`
	Used     float64 `json:"used"`
	ResetsAt string  `json:"resetsAt"`
}

// ValidUsagePath reports whether s is a clean absolute path usage.read
// takes or gives: a record, a configuration directory.
func ValidUsagePath(s string) bool {
	return s != "" && len(s) <= MaxUsagePathBytes && path.IsAbs(s) && path.Clean(s) == s && !hasControl(s)
}

// ValidUsageTime reports whether s is an RFC 3339 time in UTC to the second,
// as usage.read writes them.
func ValidUsageTime(s string) bool {
	t, err := time.Parse(time.RFC3339, s)
	return err == nil && t.UTC().Format(time.RFC3339) == s
}

// usageSameReset is how far apart two resets of one window may read: the
// records give a window's reset the same to the second all through it
// (ADR-0095).
const usageSameReset = time.Minute

// MergeRecordUsage merges two readings of one account taken from its
// conversation records (ADR-0095). Each is a session's last response's,
// and they come in no order: a response that began earlier, with less used,
// may end and be written after a later one, and a session left idle keeps
// its numbers. The windows are those of the reading with the later At; each
// takes the later window of the two, and within one window the larger use.
// A reset Codex was asked for starts a later window, so it shows.
func MergeRecordUsage(a, b AgentUsage) AgentUsage {
	newer, older := b, a
	if a.At > b.At {
		newer, older = a, b
	}
	merged := newer
	merged.Limits = slices.Clone(newer.Limits)
	for i, l := range merged.Limits {
		j := slices.IndexFunc(older.Limits, func(k UsageLimit) bool { return k.Window == l.Window })
		if j >= 0 && recordLimitNewer(older.Limits[j], l) {
			merged.Limits[i] = older.Limits[j]
		}
	}
	return merged
}

// recordLimitNewer reports l of a later window than k, or of the same one
// with more used.
func recordLimitNewer(l, k UsageLimit) bool {
	lr, _ := time.Parse(time.RFC3339, l.ResetsAt)
	kr, _ := time.Parse(time.RFC3339, k.ResetsAt)
	switch d := lr.Sub(kr); {
	case d >= usageSameReset:
		return true
	case d <= -usageSameReset:
		return false
	}
	return l.Used > k.Used
}

// UsageTime writes t as usage.read does.
func UsageTime(t time.Time) string { return t.UTC().Truncate(time.Second).Format(time.RFC3339) }

// Valid reports whether l is a window usage.read may give.
func (l UsageLimit) Valid() bool {
	return l.Window >= 1 && l.Window <= MaxUsageWindow && l.Used >= 0 && l.Used <= 100 && ValidUsageTime(l.ResetsAt) && l.ResetsAt > "1970-01-01T00:00:00Z"
}

// Valid reports whether u is an entry usage.read may give: a known agent, a
// clean home, and 1–4 valid windows from the shortest, none twice.
func (u AgentUsage) Valid() bool {
	if !slices.Contains(UsageAgents, u.Agent) || !ValidUsagePath(u.Home) || !ValidUsageTime(u.At) ||
		len(u.Limits) == 0 || len(u.Limits) > MaxUsageLimits {
		return false
	}
	for i, l := range u.Limits {
		if !l.Valid() || i > 0 && l.Window <= u.Limits[i-1].Window {
			return false
		}
	}
	return true
}
