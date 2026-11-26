// Package delegation implements outcome-centred delegation without knowing any harness.
package delegation

import (
	"fmt"
	"path"
	"regexp"
	"strings"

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

var headerLine = regexp.MustCompile(`^([a-z][a-z0-9_-]*):[ ]*(.*)$`)

// ParseBrief parses the optional simple header, preserving the body verbatim.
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
	for i, l := range lines[:sep] {
		s := lineText(l)
		if strings.TrimSpace(s) == "" {
			continue
		}
		m := headerLine.FindStringSubmatch(s)
		key, val := m[1], strings.TrimSpace(m[2])
		fail := func(msg string) (Brief, error) { return Brief{}, &BriefError{Line: i + 1, Msg: msg} }
		switch key {
		case "preset", "name", "writes", "check", "cwd", "worktree":
		default:
			return fail(fmt.Sprintf("unknown key %q", key))
		}
		if val == "" {
			return fail(fmt.Sprintf("empty value for %q", key))
		}
		if key != "check" && seen[key] {
			return fail(fmt.Sprintf("duplicate key %q", key))
		}
		seen[key] = true
		switch key {
		case "preset":
			parts := strings.Split(val, "/")
			if len(parts) > 2 {
				return fail("invalid preset")
			}
			for _, p := range parts {
				if !proto.ValidSpawnName(p) {
					return fail("invalid preset")
				}
			}
			b.Preset = val
		case "name":
			if !proto.ValidDelegationName(val) {
				return fail("invalid name")
			}
			b.Name = val
		case "writes":
			w, err := ParseWrites(val)
			if err != nil {
				return fail(err.(*BriefError).Msg)
			}
			b.Writes = w
			b.WritesSet = true
		case "check":
			if !proto.ValidCheckCommand(val) {
				return fail("invalid check command")
			}
			if len(b.Checks) >= proto.MaxDelegationChecks {
				return fail("too many check commands")
			}
			b.Checks = append(b.Checks, val)
		case "cwd":
			if seen["worktree"] {
				return fail("cannot set both cwd and worktree")
			}
			b.CWD = val
		case "worktree":
			if seen["cwd"] {
				return fail("cannot set both cwd and worktree")
			}
			if val != "auto" && !proto.ValidWorktreeName(val) {
				return fail("invalid worktree name")
			}
			b.Worktree = val
		}
	}
	return b, nil
}

// ParseWrites validates a comma-separated list of relative glob patterns.
func ParseWrites(value string) ([]string, error) {
	parts := strings.Split(value, ",")
	if len(parts) > proto.MaxDelegationWrites {
		return nil, &BriefError{Msg: "too many writes patterns"}
	}
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
		if !proto.ValidWritesPattern(parts[i]) {
			return nil, &BriefError{Msg: fmt.Sprintf("invalid writes pattern %q", parts[i])}
		}
	}
	return parts, nil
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
