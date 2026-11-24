package proto

import (
	"cmp"
	"math"
	"path"
	"slices"
	"time"
)

// MethodUsageRead reads the usage of the agents' accounts on the server, for
// the status bar (§6.19, ADR-0043).
const MethodUsageRead = "usage.read"

// MethodUsageProbe runs an agent's own command for its account's usage, for
// the usage page (§6.33, ADR-0096).
const MethodUsageProbe = "usage.probe"

// Limits of usage.read (§6.19).
const (
	MaxUsageRecords   = 16
	MaxUsageEntries   = 32
	MaxUsageLimits    = 4
	MaxUsageWindow    = 525600 // minutes: a year
	MaxUsagePathBytes = 4096
	MaxUsageGroups    = 4
	MaxUsageGroupName = 64 // bytes
	MaxUsageCredits   = 1e12
	UsageAccountLen   = 16 // lowercase hexadecimal digits
)

// The reasons usage.probe gives where it has no usage (§6.33).
const (
	UsageProbeMissing     = "missing"     // no executable
	UsageProbeAPIKey      = "apikey"      // an API key: no account limits
	UsageProbeUnsupported = "unsupported" // too old, or its version unread
	UsageProbeFailed      = "failed"
)

// The windows Claude and agy statusline inputs tell (§7.5), in minutes.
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

// UsageProbeAgents are the agents usage.probe asks, in Agents' order.
var UsageProbeAgents = func() []string {
	var kinds []string
	for _, spec := range Agents {
		if spec.UsageProbe {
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
	// Groups are the groups of models with limits of their own, where the
	// account's limits fall in such (agy); Limits are then the first's.
	Groups []UsageGroup `json:"groups,omitempty"`
	// Credits are what the account has to spend beyond its limits (Codex,
	// agy, ADR-0096); nil where it has none or tells none.
	Credits *UsageCredits `json:"credits,omitempty"`
	// Account is the digest of the account these numbers describe, read from
	// Codex's records or Claude's configuration (ADR-0099, ADR-0111). For one
	// agent, directories with matching digests use the same account.
	Account string `json:"account,omitempty"`
	// creditsAt is when Credits were read, where a merge took them from an
	// older reading than At (MergeRecordUsage); "" is At. Not sent: a
	// serve's merged entry reads as of its At.
	creditsAt string
}

// UsageGroup is a group of models sharing limits: its name, the agent's
// untrusted text, and its windows.
type UsageGroup struct {
	Name   string       `json:"name"`
	Limits []UsageLimit `json:"limits"`
}

// UsageCredits is a balance of credits, or none needed.
type UsageCredits struct {
	Balance   *float64 `json:"balance,omitempty"`
	Unlimited bool     `json:"unlimited,omitempty"`
}

// Valid reports a balance of 0–MaxUsageCredits, or unlimited: one of them.
func (c UsageCredits) Valid() bool {
	if c.Unlimited {
		return c.Balance == nil
	}
	return c.Balance != nil && !math.IsNaN(*c.Balance) && *c.Balance >= 0 && *c.Balance <= MaxUsageCredits
}

// ValidUsageGroupName reports a group's name usage.read may give: 1–64
// bytes of UTF-8 without control or format characters.
func ValidUsageGroupName(s string) bool {
	return s != "" && len(s) <= MaxUsageGroupName && !hasControl(s)
}

// UsageProbeParams name the agent whose command to run (§6.33).
type UsageProbeParams struct {
	Agent string `json:"agent"`
}

// Validate rejects a kind that is not registered; a registered kind without
// UsageProbe is the handler's unsupported.
func (p *UsageProbeParams) Validate() *Error {
	if _, ok := LookupAgent(p.Agent); !ok {
		return Errorf(CodeInvalidParams, "agent is not a registered kind")
	}
	return nil
}

// UsageProbeResult holds the account's usage the agent told, or the reason
// it told none: one of the two.
type UsageProbeResult struct {
	Usage  *AgentUsage `json:"usage,omitempty"`
	Reason string      `json:"reason,omitempty"`
}

// Valid reports a result of agent: its valid usage, or a known reason.
func (r UsageProbeResult) Valid(agent string) bool {
	if r.Usage != nil {
		// The agent's groups come along even where there is one (§6.33).
		return r.Reason == "" && r.Usage.Agent == agent && len(r.Usage.Groups) > 0 && r.Usage.Valid()
	}
	return slices.Contains([]string{UsageProbeMissing, UsageProbeAPIKey, UsageProbeUnsupported, UsageProbeFailed}, r.Reason)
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

// ValidUsageAccount reports an account's digest usage.read may give:
// UsageAccountLen lowercase hexadecimal digits.
func ValidUsageAccount(s string) bool {
	if len(s) != UsageAccountLen {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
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

// usageSameCredits is how close two readings of a balance must be to be
// taken for responses in parallel (ADR-0096).
const usageSameCredits = time.Minute

// MergeRecordUsage merges two readings of one account taken from its
// conversation records (ADR-0095). Each is a session's last response's,
// and they come in no order: a response that began earlier, with less used,
// may end and be written after a later one, and a session left idle keeps
// its numbers. The windows are those of the reading with the later At; each
// takes the later window of the two, and within one window the larger use.
// A reset Codex was asked for starts a later window, so it shows. The
// account is the later reading's, or the other's where it tells none.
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
	merged.Credits, merged.creditsAt = recordCredits(newer, older)
	merged.Account = cmp.Or(newer.Account, older.Account)
	return merged
}

// recordCredits is the newer reading's credits, or the older's smaller
// balance where it was read within a minute of them (ADR-0096): a balance
// falls but as credits are bought, and a response that began earlier, with
// more left, may be written after a later one. Each balance goes by when it
// was read, not by the At of the entry it was merged into, or an old one
// would stay on as long as readings come within a minute of each other.
// It returns them and when they were read, "" for newer's At.
func recordCredits(newer, older AgentUsage) (*UsageCredits, string) {
	c, at := newer.Credits, newer.creditsAt
	if c != nil && c.Balance != nil && older.Credits != nil && older.Credits.Balance != nil && *older.Credits.Balance < *c.Balance {
		n, _ := time.Parse(time.RFC3339, cmp.Or(newer.creditsAt, newer.At))
		o, _ := time.Parse(time.RFC3339, cmp.Or(older.creditsAt, older.At))
		if n.Sub(o) < usageSameCredits {
			c, at = older.Credits, cmp.Or(older.creditsAt, older.At)
		}
	}
	if c == nil {
		return nil, ""
	}
	copied := *c
	if c.Balance != nil {
		balance := *c.Balance
		copied.Balance = &balance
	}
	return &copied, at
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

// Valid reports whether u is an entry usage.read or usage.probe may give: a
// known agent, a clean home, 1–4 valid windows from the shortest, none
// twice; valid credits if any, and 1–4 named groups if any, the first's
// windows its own.
func (u AgentUsage) Valid() bool {
	if !slices.Contains(UsageAgents, u.Agent) && !slices.Contains(UsageProbeAgents, u.Agent) || !ValidUsagePath(u.Home) || !ValidUsageTime(u.At) ||
		!validUsageLimits(u.Limits) || u.Credits != nil && !u.Credits.Valid() || u.Account != "" && !ValidUsageAccount(u.Account) {
		return false
	}
	if u.Groups == nil {
		return true
	}
	if len(u.Groups) == 0 || len(u.Groups) > MaxUsageGroups || !slices.Equal(u.Groups[0].Limits, u.Limits) {
		return false
	}
	for _, g := range u.Groups {
		if !ValidUsageGroupName(g.Name) || !validUsageLimits(g.Limits) {
			return false
		}
	}
	return true
}

func validUsageLimits(limits []UsageLimit) bool {
	if len(limits) == 0 || len(limits) > MaxUsageLimits {
		return false
	}
	for i, l := range limits {
		if !l.Valid() || i > 0 && l.Window <= limits[i-1].Window {
			return false
		}
	}
	return true
}
