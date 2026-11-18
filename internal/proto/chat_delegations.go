package proto

import (
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// What a conversation's delegations look like (§6.13 `delegations`,
// ADR-0045): the rounds it started or picked up, read from their round
// directories (§6.12). The verdict is §7.8's; the claim stays the child's.
const (
	MaxChatDelegations          = 20
	MaxChatDelegationText       = 128
	MaxChatDelegationBrief      = 4 << 10
	MaxChatDelegationTail       = 2 << 10
	MaxChatDelegationFiles      = 50
	MaxChatDelegationOutside    = MaxChatDelegationFiles
	MaxChatDelegationSharedWith = 20
	MaxChatDelegationPathSize   = 4096
	// MaxChatDelegationPathBytes is what the rounds' file lists take together,
	// encoded, the round created last first: one past it keeps its counts only.
	MaxChatDelegationPathBytes = 96 << 10
	// MaxChatTaskResult bounds what a task notice says its task reported.
	MaxChatTaskResult = 4 << 10
	// MaxChatTaskStatus bounds a task notice's status word.
	MaxChatTaskStatus = 32
)

// ChatTask is what a background task's notice tells of how the task ended
// (§6.13 notice `task`). Result is what the task reported of itself, a
// native subagent's last reply: untrusted, as all of the record is.
type ChatTask struct {
	Status          string `json:"status,omitempty"`
	Result          string `json:"result,omitempty"`
	ResultTruncated bool   `json:"resultTruncated,omitempty"`
	Tokens          int    `json:"tokens,omitempty"`
	ToolUses        int    `json:"toolUses,omitempty"`
	DurationMs      int64  `json:"durationMs,omitempty"`
}

// Valid is what a receiver holds a notice's task to.
func (t ChatTask) Valid() bool {
	return validChatTaskStatus(t.Status) && len(t.Result) <= MaxChatTaskResult && validChatBlock(t.Result) &&
		(!t.ResultTruncated || t.Result != "") && t.Tokens >= 0 && t.ToolUses >= 0 && t.DurationMs >= 0
}

func validChatTaskStatus(s string) bool {
	if len(s) > MaxChatTaskStatus {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c != '_' && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// validChatBlock reports whether s is text a block may show: valid UTF-8
// whose only control characters are newlines and tabs.
func validChatBlock(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}

// ChatDelegations is the whole of it at once: an event that carries one
// replaces what the terminal had.
type ChatDelegations struct {
	Rounds []ChatDelegation `json:"rounds"`
}

// ChatDelegation is one round of a delegation. Task is the background task
// of the command that started it, Reported that of the command that first
// reported it, each only when that command ran in this conversation: they
// find the rows the round's cards go with.
type ChatDelegation struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Round    int    `json:"round"`
	Task     string `json:"task,omitempty"`
	Reported string `json:"reported,omitempty"`
	// CalledAt is when the command that started the round did, for a Chat to
	// place it by when no row names Task (ADR-0052).
	CalledAt string `json:"calledAt,omitempty"`

	Kind    string   `json:"kind,omitempty"`
	Preset  string   `json:"preset,omitempty"`
	Model   string   `json:"model,omitempty"`
	Effort  string   `json:"effort,omitempty"`
	Mode    string   `json:"mode,omitempty"`
	Session string   `json:"session,omitempty"`
	CWD     string   `json:"cwd,omitempty"`
	Writes  []string `json:"writes,omitempty"`
	Checks  []string `json:"checks,omitempty"`

	// Brief is the start of what the parent agent wrote, BriefBytes all of
	// it, at BriefPath when that is more.
	Brief      string `json:"brief,omitempty"`
	BriefBytes int    `json:"briefBytes,omitempty"`
	BriefPath  string `json:"briefPath,omitempty"`

	Verdict   string `json:"verdict"`
	Checking  bool   `json:"checking,omitempty"`
	Unread    bool   `json:"unread,omitempty"`
	StartedAt string `json:"startedAt,omitempty"`
	SettledAt string `json:"settledAt,omitempty"`
	Seconds   int    `json:"seconds,omitempty"`

	Claim         *ChatDelegationClaim   `json:"claim,omitempty"`
	CheckResults  []CheckResult          `json:"checkResults,omitempty"`
	Changes       *ChatDelegationChanges `json:"changes,omitempty"`
	GitError      string                 `json:"gitError,omitempty"`
	PresetChanged []PresetChange         `json:"presetChanged,omitempty"`
	UserTurns     int                    `json:"userTurns,omitempty"`
	ReplyPath     string                 `json:"replyPath,omitempty"`
}

// ChatDelegationClaim is the child's STATUS and summary: untrusted.
type ChatDelegationClaim struct {
	Status  string `json:"status,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// ChatDelegationChanges is what the reporting command measured of the
// round's files (result.json and base.json), cut down for the Chat.
type ChatDelegationChanges struct {
	Root         string             `json:"root,omitempty"`
	Files        []DelegationChange `json:"files"`
	More         int                `json:"more,omitempty"`
	Added        *int               `json:"added,omitempty"`
	Deleted      *int               `json:"deleted,omitempty"`
	Outside      []string           `json:"outside,omitempty"`
	OutsideMore  int                `json:"outsideMore,omitempty"`
	OthersWrites []string           `json:"othersWrites,omitempty"`
	OthersMore   int                `json:"othersMore,omitempty"`
	SharedWith   []string           `json:"sharedWith,omitempty"`
	Commits      int                `json:"commits,omitempty"`
	Rewritten    bool               `json:"rewritten,omitempty"`
	Shared       bool               `json:"shared,omitempty"`
	Partial      bool               `json:"partial,omitempty"`
	DirtyAtStart int                `json:"dirtyAtStart,omitempty"`
}

// ValidVerdict reports whether s is one of §7.8's verdicts.
func ValidVerdict(s string) bool {
	switch s {
	case VerdictWorking, VerdictNeedsUser, VerdictDone, VerdictClaimed, VerdictUnmet, VerdictPartial,
		VerdictQuestion, VerdictFailed, VerdictNoReport, VerdictNoReply, VerdictInterrupted, VerdictCrashed, VerdictClosed:
		return true
	}
	return false
}

// Empty reports that there is nothing to tell: such a value is left out of a
// reset.
func (d ChatDelegations) Empty() bool { return len(d.Rounds) == 0 }

// Valid is what a receiver holds an event to. A sender gets there with
// Normalized.
func (d ChatDelegations) Valid() bool {
	if d.Rounds == nil || len(d.Rounds) > MaxChatDelegations {
		return false
	}
	lists := 0
	for i := range d.Rounds {
		if !d.Rounds[i].valid() {
			return false
		}
		lists += chatDelegationListBytes(d.Rounds[i].Changes)
	}
	return lists <= MaxChatDelegationPathBytes
}

func (r *ChatDelegation) valid() bool {
	if !ValidSpawnID(r.ID) || !ValidDelegationName(r.Name) || r.Round < 1 || !ValidVerdict(r.Verdict) ||
		r.Task != "" && !ValidChatAgentID(r.Task) || r.Reported != "" && !ValidChatAgentID(r.Reported) {
		return false
	}
	for _, s := range []string{r.Kind, r.Preset, r.Model, r.Effort, r.Mode, r.Session} {
		if !validChatText(s, MaxChatDelegationText) {
			return false
		}
	}
	for _, p := range []string{r.CWD, r.BriefPath, r.ReplyPath} {
		if p != "" && !validChatDelegationPath(p) {
			return false
		}
	}
	if len(r.Writes) > MaxDelegationWrites || len(r.Checks) > MaxDelegationChecks || len(r.CheckResults) > MaxDelegationChecks {
		return false
	}
	for _, w := range r.Writes {
		if !ValidWritesPattern(w) {
			return false
		}
	}
	for _, c := range r.Checks {
		if !ValidCheckCommand(c) {
			return false
		}
	}
	if len(r.Brief) > MaxChatDelegationBrief || !validChatBlock(r.Brief) || r.BriefBytes < len(r.Brief) ||
		r.BriefPath != "" && r.BriefBytes <= len(r.Brief) {
		return false
	}
	if r.Seconds < 0 || r.UserTurns < 0 || !validChatText(r.StartedAt, MaxChatDelegationText) || !validChatText(r.SettledAt, MaxChatDelegationText) || !validChatText(r.CalledAt, MaxChatDelegationText) ||
		!validChatText(r.GitError, MaxChatAgentNoteBytes) {
		return false
	}
	if c := r.Claim; c != nil && (!validChatText(c.Status, MaxChatDelegationText) || utf8.RuneCountInString(c.Summary) > MaxDelegationSummaryChars || !validChatText(c.Summary, len(c.Summary))) {
		return false
	}
	for _, c := range r.CheckResults {
		if !ValidCheckCommand(c.Cmd) || c.Seconds < 0 || len(c.Tail) > MaxChatDelegationTail || !validChatBlock(c.Tail) {
			return false
		}
	}
	if ch := r.Changes; ch != nil {
		if ch.Root != "" && !validChatDelegationPath(ch.Root) || ch.Files == nil || len(ch.Files) > MaxChatDelegationFiles || ch.More < 0 ||
			ch.Added != nil && *ch.Added < 0 || ch.Deleted != nil && *ch.Deleted < 0 ||
			len(ch.Outside) > MaxChatDelegationOutside || ch.OutsideMore < 0 ||
			len(ch.OthersWrites) > MaxChatDelegationOutside || ch.OthersMore < 0 ||
			len(ch.SharedWith) > MaxChatDelegationSharedWith || ch.Commits < 0 || ch.DirtyAtStart < 0 {
			return false
		}
		for _, f := range ch.Files {
			if !validChatDelegationRel(f.Path) || !validChatText(f.Status, 8) || f.Added != nil && *f.Added < 0 || f.Deleted != nil && *f.Deleted < 0 {
				return false
			}
		}
		for _, paths := range [][]string{ch.Outside, ch.OthersWrites} {
			for _, p := range paths {
				if !validChatDelegationRel(p) {
					return false
				}
			}
		}
		for _, name := range ch.SharedWith {
			if !ValidDelegationName(name) {
				return false
			}
		}
	}
	for _, c := range r.PresetChanged {
		if !validChatText(c.Field, MaxChatDelegationText) || !validChatText(c.From, MaxChatDelegationText) || !validChatText(c.To, MaxChatDelegationText) {
			return false
		}
	}
	return true
}

func validChatDelegationPath(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && validChatText(p, MaxChatDelegationPathSize)
}

// validChatDelegationRel: a changed path is relative to the repository.
// validChatDelegationRel is a path from the root of the round's working tree,
// inside it: no ".." step, as a git path never has.
func validChatDelegationRel(p string) bool {
	return p != "" && !strings.HasPrefix(p, "/") && !slices.Contains(strings.Split(p, "/"), "..") && validChatText(p, MaxChatDelegationPathSize)
}

// Normalized makes what was read of the round directories fit §6.13: a round
// without a usable ID, name, round or verdict goes, another field that does
// not fit is left out, a text too long is cut, and of too many rounds the
// ones created first go. The rounds are taken to be in the order they were
// created.
func (d ChatDelegations) Normalized() ChatDelegations {
	out := ChatDelegations{Rounds: []ChatDelegation{}}
	for _, r := range d.Rounds {
		if !ValidSpawnID(r.ID) || !ValidDelegationName(r.Name) || r.Round < 1 || !ValidVerdict(r.Verdict) {
			continue
		}
		if !ValidChatAgentID(r.Task) {
			r.Task = ""
		}
		if !ValidChatAgentID(r.Reported) {
			r.Reported = ""
		}
		r.Kind, r.Preset, r.Model = chatAgentText(r.Kind, MaxChatDelegationText), chatAgentText(r.Preset, MaxChatDelegationText), chatAgentText(r.Model, MaxChatDelegationText)
		r.Effort, r.Mode, r.Session = chatAgentText(r.Effort, MaxChatDelegationText), chatAgentText(r.Mode, MaxChatDelegationText), chatAgentText(r.Session, MaxChatDelegationText)
		r.StartedAt, r.SettledAt, r.CalledAt = chatAgentText(r.StartedAt, MaxChatDelegationText), chatAgentText(r.SettledAt, MaxChatDelegationText), chatAgentText(r.CalledAt, MaxChatDelegationText)
		r.GitError = chatAgentText(r.GitError, MaxChatAgentNoteBytes)
		for _, p := range []*string{&r.CWD, &r.BriefPath, &r.ReplyPath} {
			if !validChatDelegationPath(*p) {
				*p = ""
			}
		}
		r.Writes = chatKeep(r.Writes, ValidWritesPattern, MaxDelegationWrites)
		r.Checks = chatKeep(r.Checks, ValidCheckCommand, MaxDelegationChecks)
		if !validChatBlock(r.Brief) {
			r.Brief, r.BriefBytes, r.BriefPath = "", 0, ""
		}
		r.BriefBytes = max(r.BriefBytes, len(r.Brief))
		r.Brief = ChatBlockHead(r.Brief, MaxChatDelegationBrief)
		if r.BriefBytes <= len(r.Brief) {
			r.BriefPath = ""
		}
		r.Seconds, r.UserTurns = max(r.Seconds, 0), max(r.UserTurns, 0)
		if c := r.Claim; c != nil {
			claim := ChatDelegationClaim{Status: chatAgentText(c.Status, MaxChatDelegationText), Summary: chatAgentText(c.Summary, len(c.Summary))}
			if utf8.RuneCountInString(claim.Summary) > MaxDelegationSummaryChars {
				claim.Summary = string([]rune(claim.Summary)[:MaxDelegationSummaryChars])
			}
			r.Claim = &claim
			if claim == (ChatDelegationClaim{}) {
				r.Claim = nil
			}
		}
		var checks []CheckResult
		for _, c := range r.CheckResults {
			if !ValidCheckCommand(c.Cmd) {
				continue
			}
			c.Seconds = max(c.Seconds, 0)
			if !validChatBlock(c.Tail) {
				c.Tail = ""
			}
			c.Tail = ChatBlockTail(c.Tail, MaxChatDelegationTail)
			checks = append(checks, c)
		}
		r.CheckResults = checks[:min(len(checks), MaxDelegationChecks)]
		if len(r.CheckResults) == 0 {
			r.CheckResults = nil
		}
		if ch := r.Changes; ch != nil {
			c := *ch
			if !validChatDelegationPath(c.Root) {
				c.Root = ""
			}
			var files []DelegationChange
			for _, f := range c.Files {
				if !validChatDelegationRel(f.Path) {
					c.More++
					continue
				}
				if !validChatText(f.Status, 8) {
					f.Status = ""
				}
				if f.Added != nil && *f.Added < 0 {
					f.Added = nil
				}
				if f.Deleted != nil && *f.Deleted < 0 {
					f.Deleted = nil
				}
				files = append(files, f)
			}
			if len(files) > MaxChatDelegationFiles {
				c.More += len(files) - MaxChatDelegationFiles
				files = files[:MaxChatDelegationFiles]
			}
			c.Files = files
			if c.Files == nil {
				c.Files = []DelegationChange{}
			}
			if c.Added != nil && *c.Added < 0 {
				c.Added = nil
			}
			if c.Deleted != nil && *c.Deleted < 0 {
				c.Deleted = nil
			}
			// A path left out still counts, as one of the files does.
			c.OutsideMore, c.OthersMore = max(c.OutsideMore, 0), max(c.OthersMore, 0)
			outside, others := c.Outside, c.OthersWrites
			c.Outside = chatKeep(outside, validChatDelegationRel, MaxChatDelegationOutside)
			c.OthersWrites = chatKeep(others, validChatDelegationRel, MaxChatDelegationOutside)
			c.OutsideMore += len(outside) - len(c.Outside)
			c.OthersMore += len(others) - len(c.OthersWrites)
			c.SharedWith = chatKeep(c.SharedWith, ValidDelegationName, MaxChatDelegationSharedWith)
			c.More, c.Commits, c.DirtyAtStart = max(c.More, 0), max(c.Commits, 0), max(c.DirtyAtStart, 0)
			r.Changes = &c
		}
		var changed []PresetChange
		for _, c := range r.PresetChanged {
			if validChatText(c.Field, MaxChatDelegationText) && validChatText(c.From, MaxChatDelegationText) && validChatText(c.To, MaxChatDelegationText) {
				changed = append(changed, c)
			}
		}
		r.PresetChanged = changed
		out.Rounds = append(out.Rounds, r)
	}
	out.Rounds = chatAgentsLast(out.Rounds, MaxChatDelegations)
	chatDelegationPathBudget(out.Rounds)
	return out
}

// chatDelegationPathBudget keeps the rounds' file lists within
// MaxChatDelegationPathBytes, from the round created last: the lists of a round
// past it, and of every round before that, go, their counts staying. It bounds
// only the lists: the rest of the rounds has no bound together (PROGRESS).
func chatDelegationPathBudget(rounds []ChatDelegation) {
	budget := MaxChatDelegationPathBytes
	for i := len(rounds) - 1; i >= 0; i-- {
		c := rounds[i].Changes
		if c == nil {
			continue
		}
		if n := chatDelegationListBytes(c); n <= budget {
			budget -= n
			continue
		}
		budget = 0
		cc := *c
		cc.More += len(cc.Files)
		cc.OutsideMore += len(cc.Outside)
		cc.OthersMore += len(cc.OthersWrites)
		cc.Files, cc.Outside, cc.OthersWrites = []DelegationChange{}, nil, nil
		rounds[i].Changes = &cc
	}
}

// chatDelegationListBytes is about what a round's file lists take encoded, as a
// message's params are, escaping "<", ">" and "&" too; a file entry's fields
// other than its path count as 64 bytes.
func chatDelegationListBytes(c *ChatDelegationChanges) int {
	if c == nil {
		return 0
	}
	n := 0
	for _, f := range c.Files {
		n += chatJSONBytes(f.Path) + 64
	}
	for _, p := range slices.Concat(c.Outside, c.OthersWrites) {
		n += chatJSONBytes(p) + 1
	}
	return n
}

// chatJSONBytes is the length of s as a JSON string. The paths hold no control
// characters.
func chatJSONBytes(s string) int {
	n := len(s) + 2
	for _, r := range s {
		switch r {
		case '"', '\\':
			n++
		case '<', '>', '&':
			n += 5
		case '\u2028', '\u2029':
			n += 3
		}
	}
	return n
}

// chatKeep keeps the items that pass, at most limit of them.
func chatKeep(items []string, ok func(string) bool, limit int) []string {
	var out []string
	for _, s := range items {
		if ok(s) && len(out) < limit {
			out = append(out, s)
		}
	}
	return out
}

// ChatBlockHead is the start of s in at most limit bytes, ending at a line's
// end when one fits, else at a rune's edge.
func ChatBlockHead(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	if i := strings.LastIndexByte(s[:limit], '\n'); i > 0 {
		return s[:i+1]
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// ChatBlockTail is the end of s in at most limit bytes, starting at a line's
// start when one fits, else at a rune's edge.
func ChatBlockTail(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := len(s) - limit
	if i := strings.IndexByte(s[cut:], '\n'); i >= 0 && cut+i+1 < len(s) {
		return s[cut+i+1:]
	}
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}
