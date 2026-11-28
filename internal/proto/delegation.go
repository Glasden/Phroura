package proto

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Delegation (ADR-0027, protocol §7.8): a parent's named, multi-round task
// built on agent.spawn and §6.12's result directories. Only the CLI reads most
// of these; serve uses Round to decide whether it takes facts, and never runs
// Checks.

// Limits of a delegation's writes and checks (§7.8).
const (
	MaxDelegationWrites           = 32
	MaxDelegationWritesBytes      = 256 // one pattern
	MaxDelegationChecks           = 16
	MaxDelegationCheckBytes       = 1 << 10
	MaxDelegationSummaryChars     = 600
	MaxDelegationInlineReplyBytes = 16 << 10
	MaxReviewBlocks               = 8
	MaxReviewFindings             = 10
	MaxReviewFindingBytes         = 300
)

// Files of a delegation's round in its result directory (§6.12).
const (
	SpawnBaseFile      = "base.json"
	SpawnEndFile       = "end.json"
	SpawnChecksFile    = "checks.json"
	SpawnAnnouncedFile = "announced"
	SpawnNeedsUserFile = "needs_user"
	SpawnQuietFile     = "quiet"
)

// Verdicts of a round (§7.8's table).
const (
	VerdictWorking     = "working"
	VerdictNeedsUser   = "needs_user"
	VerdictDone        = "done"
	VerdictClaimed     = "claimed"
	VerdictUnmet       = "unmet"
	VerdictPartial     = "partial"
	VerdictQuestion    = "question"
	VerdictFailed      = "failed"
	VerdictNoReport    = "no_report"
	VerdictNoReply     = "no_reply"
	VerdictInterrupted = "interrupted"
	VerdictCrashed     = "crashed"
	VerdictClosed      = "closed"
)

// Statuses a child may claim on its STATUS line (§7.8).
const (
	ClaimDone     = "done"
	ClaimPartial  = "partial"
	ClaimQuestion = "question"
	ClaimFailed   = "failed"
)

// VerdictSettled reports whether a round with this verdict has ended: only
// working and needs_user have not.
func VerdictSettled(v string) bool { return v != VerdictWorking && v != VerdictNeedsUser && v != "" }

// Ways a coordinator waits for a result (§5.5's wait, ADR-0027's capability).
// Poll is the fallback for every kind that declares none.
const (
	WaitBackground = "background"
	WaitPoll       = "poll"
)

// Deliveries of a round (§7.8's envelope).
const (
	DeliveryLaunched = "launched"
	DeliveryResumed  = "resumed"
)

var (
	delegationMsgKey = regexp.MustCompile(`^[0-9a-f]{32}$`)
	presetFp         = regexp.MustCompile(`^[0-9a-f]{16}$`)
	presetModel      = regexp.MustCompile(`^[A-Za-z0-9._:/@\[\]-]{1,128}$`)
	presetEffort     = regexp.MustCompile(`^[a-z]{1,16}$`)
)

// ValidPresetModel and ValidPresetEffort are the rules of a structured preset's
// model and effort (ADR-0018), which meta.json repeats.
func ValidPresetModel(s string) bool  { return presetModel.MatchString(s) }
func ValidPresetEffort(s string) bool { return presetEffort.MatchString(s) }

// ValidPresetFp reports whether s is §5.5's presetFp: 16 lowercase hex digits.
func ValidPresetFp(s string) bool { return presetFp.MatchString(s) }

// ValidDelegationMsgKey reports whether s is send's idempotency key (§7.8).
func ValidDelegationMsgKey(s string) bool { return delegationMsgKey.MatchString(s) }

// ValidDelegationName reports whether name may name a delegation: a child's
// name that cannot be mistaken for a child's ID.
func ValidDelegationName(name string) bool {
	return ValidSpawnName(name) && !strings.HasPrefix(name, "sp_")
}

// ValidWritesPattern reports whether p is one glob of writes (§7.8): relative,
// slash-separated, each segment a path.Match pattern or **, no . or ..
// segments, a trailing slash for a whole directory.
func ValidWritesPattern(p string) bool { return WritesPatternProblem(p) == "" }

// WritesPatternProblem says which rule of ValidWritesPattern p breaks, with
// the limit when it is one, or "" when p is valid. The CLI prints it.
func WritesPatternProblem(p string) string {
	switch {
	case p == "":
		return "empty pattern"
	case len(p) > MaxDelegationWritesBytes:
		return fmt.Sprintf("%d bytes, at most %d", len(p), MaxDelegationWritesBytes)
	case hasControl(p):
		return "has a control character"
	case strings.HasPrefix(p, "/"):
		return "absolute; make it relative to cwd"
	}
	for _, s := range strings.Split(strings.TrimSuffix(p, "/"), "/") {
		switch {
		case s == "":
			return "has an empty segment"
		case s == "." || s == "..":
			return "has a . or .. segment"
		case s == "**":
			continue
		}
		if _, err := path.Match(s, ""); err != nil {
			return "malformed glob"
		}
	}
	return ""
}

// ValidCheckCommand reports whether c is one check (§7.8): one line of at most
// 1 KiB without control characters.
func ValidCheckCommand(c string) bool { return CheckCommandProblem(c) == "" }

// CheckCommandProblem says which rule of ValidCheckCommand c breaks, with the
// limit when it is one, or "" when c is valid. The CLI prints it.
func CheckCommandProblem(c string) string {
	switch {
	case strings.TrimSpace(c) == "":
		return "empty command"
	case len(c) > MaxDelegationCheckBytes:
		return fmt.Sprintf("%d bytes, at most %d; split it into several checks", len(c), MaxDelegationCheckBytes)
	case hasControl(c):
		return "has a tab, line break or other control character"
	}
	return ""
}

// validDelegation checks the delegation fields agent.spawn's child and
// agent.launch share. Writes and checks need a round; a later round needs prev.
func validDelegation(round int, prev, msgKey string, writes, checks []string) *Error {
	if round == 0 {
		if prev != "" || msgKey != "" || writes != nil || checks != nil {
			return Errorf(CodeInvalidParams, "delegation fields need round")
		}
		return nil
	}
	switch {
	case round < 0:
		return Errorf(CodeInvalidParams, "round must be positive")
	case round > 1 && prev == "", round == 1 && prev != "":
		return Errorf(CodeInvalidParams, "prev is required after round 1, and only then")
	case prev != "" && !ValidSpawnID(prev):
		return Errorf(CodeInvalidParams, "prev is not a child's ID")
	case msgKey != "" && !ValidDelegationMsgKey(msgKey):
		return Errorf(CodeInvalidParams, "msgKey must be 32 hex digits")
	case len(writes) > MaxDelegationWrites:
		return Errorf(CodeInvalidParams, "writes must be at most %d patterns", MaxDelegationWrites)
	case len(checks) > MaxDelegationChecks:
		return Errorf(CodeInvalidParams, "checks must be at most %d commands", MaxDelegationChecks)
	}
	for _, w := range writes {
		if !ValidWritesPattern(w) {
			return Errorf(CodeInvalidParams, "writes holds an invalid pattern")
		}
	}
	for _, c := range checks {
		if !ValidCheckCommand(c) {
			return Errorf(CodeInvalidParams, "checks holds an invalid command")
		}
	}
	return nil
}

// SpawnReplace is agent.launch's replace (§6.12): the previous round's session,
// which serve closes before it launches.
type SpawnReplace struct {
	TmuxID  string `json:"tmuxId"`
	Created string `json:"created"`
}

// FactsSnapshot is base.json and end.json (§6.12's facts). Error set means git
// facts are unavailable. Reply and Settlement are only written to TUI ends.
type FactsSnapshot struct {
	At         string                `json:"at"`
	Root       string                `json:"root,omitempty"`
	Format     string                `json:"format,omitempty"`
	Head       string                `json:"head,omitempty"`
	Branch     string                `json:"branch,omitempty"`
	Dirty      map[string]string     `json:"dirty,omitempty"`
	Partial    bool                  `json:"partial,omitempty"`
	Late       bool                  `json:"late,omitempty"`
	Error      string                `json:"error,omitempty"`
	Reply      string                `json:"reply,omitempty"`
	Settlement *DelegationSettlement `json:"settlement,omitempty"`
}

// DelegationSettlement preserves the runtime conclusion and facts that can
// change after the reply event, including for a turn without a hook reply.
type DelegationSettlement struct {
	Exit            int    `json:"exit"`
	Reason          string `json:"reason,omitempty"`
	Background      bool   `json:"background,omitempty"`
	Subagents       bool   `json:"subagents,omitempty"`
	ReplyTruncated  bool   `json:"replyTruncated,omitempty"`
	TranscriptReply string `json:"transcriptReply,omitempty"`
}

// Values of FactsSnapshot.Dirty besides a hash: no file, and unknown.
const (
	FactsAbsent  = "-"
	FactsUnknown = "?"
)

// CheckResult is one check's outcome (§7.8), in checks.json and the envelope.
type CheckResult struct {
	Cmd      string  `json:"cmd"`
	Exit     int     `json:"exit"`
	Seconds  float64 `json:"seconds"`
	TimedOut bool    `json:"timedOut"`
	Tail     string  `json:"tail"`
}

// ChecksFile is checks.json (§6.12).
type ChecksFile struct {
	At      string        `json:"at"`
	Results []CheckResult `json:"results"`
}

// DelegationEnvelope is one result of §7.8: the child's claim and Phroura's
// facts never share a field.
type DelegationEnvelope struct {
	Name     string             `json:"name"`
	Round    int                `json:"round"`
	ID       string             `json:"id"`
	Verdict  string             `json:"verdict"`
	Delegate DelegationDelegate `json:"delegate"`
	Claim    DelegationClaim    `json:"claim"`
	Facts    DelegationFacts    `json:"facts"`
	Review   *DelegationReview  `json:"review,omitempty"`
	Next     []string           `json:"next"`
	Quiet    bool               `json:"-"` // text-only notice for this wait
}

// Review verdicts and gate names (§7.8, ADR-0129).
const (
	ReviewPass     = "pass"
	ReviewFix      = "fix"
	ReviewEscalate = "escalate"
	ReviewExcluded = "excluded"

	ReviewGateVerdict     = "verdict"
	ReviewGateTrees       = "trees"
	ReviewGateIntegration = "integration"
)

// DelegationReview is Phroura's synthesis of one settled review round.
type DelegationReview struct {
	Verdict     string            `json:"verdict"`
	Blocks      []ReviewBlock     `json:"blocks"`
	Cross       []ReviewFinding   `json:"cross"`
	CrossMore   int               `json:"crossMore"`
	Integration ReviewIntegration `json:"integration"`
	Gates       []ReviewGate      `json:"gates"`
}

type ReviewBlock struct {
	Name         string          `json:"name"`
	ID           string          `json:"id"`
	Round        int             `json:"round"`
	Verdict      string          `json:"verdict"`
	Delegation   string          `json:"delegation"`
	Reasons      []string        `json:"reasons"`
	Findings     []ReviewFinding `json:"findings"`
	FindingsMore int             `json:"findingsMore,omitempty"`
	Carried      bool            `json:"carried,omitempty"`
	Since        int             `json:"since,omitempty"`
}

type ReviewFinding struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type ReviewIntegration struct {
	Path    string   `json:"path"`
	Start   string   `json:"start"`
	Applied []string `json:"applied"`
	Error   string   `json:"error"`
}

type ReviewGate struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// DelegationDelegate says who did the round and how it was delivered.
type DelegationDelegate struct {
	Preset        string         `json:"preset"`
	Kind          string         `json:"kind"`
	Mode          string         `json:"mode"`
	Model         string         `json:"model,omitempty"`
	Effort        string         `json:"effort,omitempty"`
	CWD           string         `json:"cwd"`
	Session       string         `json:"session"`
	Delivery      string         `json:"delivery"`
	PresetChanged []PresetChange `json:"presetChanged"`
}

// PresetChange is one field of a preset that changed between rounds. Field
// "other" means only the fingerprint did.
type PresetChange struct {
	Field string `json:"field"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// DelegationClaim is what the child wrote: untrusted data.
type DelegationClaim struct {
	Status         string `json:"status"`
	Summary        string `json:"summary"`
	Reply          string `json:"reply"`
	ReplyBytes     int    `json:"replyBytes"`
	ReplyTruncated bool   `json:"replyTruncated"`
}

// DelegationFacts is what Phroura measured, never taken from the child.
type DelegationFacts struct {
	StartedAt string         `json:"startedAt"`
	SettledAt string         `json:"settledAt"`
	Seconds   int            `json:"seconds"`
	Interim   bool           `json:"interim"`
	Subagents bool           `json:"subagents,omitempty"`
	UserTurns int            `json:"userTurns"`
	Checks    []CheckResult  `json:"checks"`
	Git       *DelegationGit `json:"git"`
	GitError  string         `json:"gitError"`
}

// DelegationGit is the facts §6.12 derives from base.json and end.json.
type DelegationGit struct {
	Head          DelegationHead     `json:"head"`
	Changed       []DelegationChange `json:"changed"`
	OutsideWrites []string           `json:"outsideWrites"`
	SharedWith    []string           `json:"sharedWith"`
	OthersWrites  []string           `json:"othersWrites"`
	DirtyAtStart  []string           `json:"dirtyAtStart"`
	Shared        bool               `json:"shared"`
	Partial       bool               `json:"partial"`
	Late          bool               `json:"late"`
}

// DelegationHead is HEAD at the start and end of a round.
type DelegationHead struct {
	Start     string `json:"start"`
	End       string `json:"end"`
	Commits   int    `json:"commits"`
	Rewritten bool   `json:"rewritten"`
}

// DelegationChange is one changed path. Added and Deleted are nil when unknown:
// binary, or already dirty at the start.
type DelegationChange struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   *int   `json:"added"`
	Deleted *int   `json:"deleted"`
}

// DelegationResults is what delegate, send and await print with --json.
type DelegationResults struct {
	Results      []DelegationEnvelope `json:"results"`
	StillWorking []string             `json:"stillWorking"`
	Next         []string             `json:"next"`
}

// DelegationRoster is what show prints with --json and no name.
type DelegationRoster struct {
	Delegations []DelegationEnvelope `json:"delegations"`
}
