// Package delegation implements outcome-centred delegation without knowing any harness.
package delegation

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

// Brief is a parsed brief file. Set fields say which header keys appeared.
type Brief struct {
	Preset    string
	Name      string
	Writes    []string
	WritesSet bool
	Checks    []string
	CWD       string
	Worktree  string
	Reviews   []string
	Body      string
	HasHeader bool
}

// BriefError is a usage error in a brief; Line is 1-based, or zero.
type BriefError struct {
	Line int
	Msg  string
}

func (e *BriefError) Error() string {
	if e.Line == 0 {
		return "brief: " + e.Msg
	}
	return fmt.Sprintf("brief line %d: %s", e.Line, e.Msg)
}

// BriefErrors are all the usage errors of one brief or writes value, in line
// order, so that one run reports everything to fix.
type BriefErrors []*BriefError

func (e BriefErrors) Error() string {
	lines := make([]string, len(e))
	for i, be := range e {
		lines[i] = be.Error()
	}
	return strings.Join(lines, "\n")
}

func (e BriefErrors) Unwrap() []error {
	errs := make([]error, len(e))
	for i, be := range e {
		errs[i] = be
	}
	return errs
}

var headerLine = regexp.MustCompile(`^([a-z][a-z0-9_-]*):[ ]*(.*)$`)

// ParseBrief parses the optional simple header, preserving the body verbatim.
// A header with errors returns BriefErrors listing every one of them.
func ParseBrief(data []byte) (Brief, error) {
	raw := string(data)
	b := Brief{Body: raw}
	lines := strings.SplitAfter(raw, "\n")
	lineText := func(s string) string { return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r") }
	if !headerLine.MatchString(lineText(lines[0])) {
		return b, nil
	}
	sep := -1
	for i, l := range lines {
		s := lineText(l)
		if s == "---" {
			sep = i
			break
		}
		if strings.TrimSpace(s) != "" && !headerLine.MatchString(s) {
			return b, nil
		}
	}
	if sep < 0 {
		return b, nil
	}
	b.HasHeader = true
	start := sep + 1
	if start < len(lines) && strings.TrimSpace(lineText(lines[start])) == "" {
		start++
	}
	b.Body = strings.Join(lines[start:], "")
	seen := map[string]bool{}
	reviewKeys := map[string]int{}
	var errs BriefErrors
	tooManyChecks := false
	for i, l := range lines[:sep] {
		s := lineText(l)
		if strings.TrimSpace(s) == "" {
			continue
		}
		m := headerLine.FindStringSubmatch(s)
		key, val := m[1], strings.TrimSpace(m[2])
		fail := func(msg string) { errs = append(errs, &BriefError{Line: i + 1, Msg: msg}) }
		switch key {
		case "preset", "name", "writes", "check", "cwd", "worktree", "reviews":
		default:
			fail(fmt.Sprintf("unknown key %q", key))
			continue
		}
		if key == "reviews" || key == "writes" || key == "cwd" || key == "worktree" {
			if reviewKeys[key] == 0 {
				reviewKeys[key] = i + 1
			}
		}
		if val == "" && key != "reviews" {
			fail(fmt.Sprintf("empty value for %q", key))
			continue
		}
		if key != "check" && seen[key] {
			fail(fmt.Sprintf("duplicate key %q", key))
			continue
		}
		seen[key] = true
		switch key {
		case "preset":
			parts := strings.Split(val, "/")
			valid := len(parts) <= 2
			for _, p := range parts {
				valid = valid && proto.ValidSpawnName(p)
			}
			if !valid {
				fail("invalid preset")
				continue
			}
			b.Preset = val
		case "name":
			if !proto.ValidDelegationName(val) {
				fail("invalid name")
				continue
			}
			b.Name = val
		case "writes":
			w, err := ParseWrites(val)
			if err != nil {
				for _, we := range err.(BriefErrors) {
					fail(we.Msg)
				}
				continue
			}
			b.Writes = w
			b.WritesSet = true
		case "reviews":
			var err error
			b.Reviews, err = ParseReviews(val)
			if err != nil {
				for _, re := range err.(BriefErrors) {
					fail(re.Msg)
				}
			}
		case "check":
			if problem := proto.CheckCommandProblem(val); problem != "" {
				fail("invalid check: " + problem)
				continue
			}
			if len(b.Checks) >= proto.MaxDelegationChecks {
				if !tooManyChecks {
					fail(fmt.Sprintf("more than %d checks", proto.MaxDelegationChecks))
					tooManyChecks = true
				}
				continue
			}
			b.Checks = append(b.Checks, val)
		case "cwd":
			if seen["worktree"] {
				fail("cannot set both cwd and worktree")
				continue
			}
			b.CWD = val
		case "worktree":
			if seen["cwd"] {
				fail("cannot set both cwd and worktree")
				continue
			}
			if val != "auto" && !proto.ValidWorktreeName(val) {
				fail("invalid worktree name")
				continue
			}
			b.Worktree = val
		}
	}
	if line := reviewKeys["reviews"]; line != 0 {
		for _, key := range []string{"writes", "cwd", "worktree"} {
			if other := reviewKeys[key]; other != 0 {
				errs = append(errs, &BriefError{Line: max(line, other), Msg: "cannot set both reviews and " + key})
			}
		}
	}
	if len(errs) > 0 {
		slices.SortStableFunc(errs, func(a, b *BriefError) int { return a.Line - b.Line })
		return Brief{}, errs
	}
	return b, nil
}

// ParseReviews validates a brief's or --reviews flag's comma-separated names.
func ParseReviews(value string) ([]string, error) {
	var names []string
	if strings.TrimSpace(value) != "" {
		names = strings.Split(value, ",")
	}
	var errs BriefErrors
	if len(names) == 0 || len(names) > proto.MaxReviewBlocks {
		errs = append(errs, &BriefError{Msg: fmt.Sprintf("reviews has %d names, want 1 to %d", len(names), proto.MaxReviewBlocks)})
	}
	seen := make(map[string]bool)
	for i, name := range names {
		name = strings.TrimSpace(name)
		names[i] = name
		if !proto.ValidDelegationName(name) {
			errs = append(errs, &BriefError{Msg: fmt.Sprintf("invalid review block name %s", quotedPattern(name))})
		} else if seen[name] {
			errs = append(errs, &BriefError{Msg: fmt.Sprintf("duplicate review block name %q", name)})
		}
		seen[name] = true
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return names, nil
}

// ParseWrites validates a comma-separated list of relative glob patterns. Its
// error is BriefErrors with no lines: one for the count, one per bad pattern.
func ParseWrites(value string) ([]string, error) {
	parts := strings.Split(value, ",")
	var errs BriefErrors
	if len(parts) > proto.MaxDelegationWrites {
		errs = append(errs, &BriefError{Msg: fmt.Sprintf("writes has %d patterns, at most %d; cover a directory with dir/**", len(parts), proto.MaxDelegationWrites)})
	}
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
		if problem := proto.WritesPatternProblem(parts[i]); problem != "" {
			errs = append(errs, &BriefError{Msg: fmt.Sprintf("invalid writes pattern %s: %s", quotedPattern(parts[i]), problem)})
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return parts, nil
}

// quotedPattern quotes a pattern for an error, cut to its first 64 bytes.
func quotedPattern(p string) string {
	if len(p) <= 64 {
		return strconv.Quote(p)
	}
	cut := 64
	for cut > 0 && !utf8.RuneStart(p[cut]) {
		cut--
	}
	return strconv.Quote(p[:cut]) + "..."
}

// Slug turns a title into at most 32 ASCII bytes.
func Slug(s string) string {
	var out strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			out.WriteRune(r)
			dash = false
		} else if !dash {
			out.WriteByte('-')
			dash = true
		}
	}
	s = strings.Trim(out.String(), "-")
	if len(s) > 32 {
		s = s[:32]
	}
	return strings.TrimRight(s, "-")
}

// DefaultName uses the first level-one heading, or the filename stem.
func DefaultName(body, filename string) string {
	candidate := ""
	found := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			candidate = Slug(strings.TrimSuffix(line[2:], "\r"))
			found = true
			break
		}
	}
	if !found && filename != "" && filename != "-" {
		base := path.Base(filename)
		candidate = Slug(strings.TrimSuffix(base, path.Ext(base)))
	}
	if !proto.ValidDelegationName(candidate) {
		return ""
	}
	return candidate
}

// Prompt renders the delegation line, body, optional changes and convention.
func Prompt(name string, round int, body, changes string, writes []string) string {
	s := fmt.Sprintf("[phroura] Delegation %q, round %d. The sender sees only your final message.\n\n", name, round) + strings.TrimRight(body, "\r\n")
	if changes != "" {
		s += "\n\n" + strings.TrimRight(changes, "\r\n")
	}
	return s + "\n\n" + Tail(writes)
}

// Tail is the fixed final-message and scope convention.
func Tail(writes []string) string {
	scope := "Scope: read-only; do not change any file. Changes are reported to the sender."
	if len(writes) > 0 {
		scope = "Scope: change only " + strings.Join(writes, ", ") + ". Changes elsewhere are reported to the sender."
	}
	return "[phroura] When you stop, begin your final message with exactly one line:\n" +
		"  STATUS: done | STATUS: partial | STATUS: question | STATUS: failed\n" +
		"then a summary of at most three sentences, a blank line, and your full report.\n" +
		"If you start sub-agents, background tasks or other agents, write the STATUS line only after you have their results; messages before that must not start with STATUS.\n" +
		"If they do not resume you when they finish, wait for them in this turn.\n" +
		"If you need an answer or a file outside your scope, end your turn with STATUS: question.\n" +
		"Do not open a question dialog: nobody who can answer it is watching.\n" + scope
}

// Changes lists at most 60 paths changed since the previous round.
func Changes(prevRound int, changes []proto.DelegationChange) string {
	if len(changes) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[phroura] Computed by Phroura, not written by the sender: since round %d these paths changed:", prevRound)
	for _, c := range changes[:min(60, len(changes))] {
		fmt.Fprintf(&b, "\n%s %s", textsafe.Line(c.Status, 32), displayPath(c.Path))
	}
	if len(changes) > 60 {
		fmt.Fprintf(&b, "\n... and %d more", len(changes)-60)
	}
	return b.String()
}
