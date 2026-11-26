package delegation

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

var claimLine = regexp.MustCompile(`(?i)^status:\s*(done|partial|question|failed)\b`)

// ParseClaim extracts a STATUS declaration from the first or last non-empty line.
func ParseClaim(reply string) (status, summary string) {
	lines := strings.Split(strings.ReplaceAll(reply, "\r\n", "\n"), "\n")
	first, last := -1, -1
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return "", ""
	}
	for _, i := range []int{first, last} {
		line := strings.TrimLeftFunc(lines[i], func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("#>*_`", r) })
		m := claimLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var parts []string
		for _, l := range lines[i+1:] {
			if strings.TrimSpace(l) == "" {
				break
			}
			parts = append(parts, l)
		}
		return strings.ToLower(m[1]), textsafe.Line(strings.Join(parts, " "), proto.MaxDelegationSummaryChars)
	}
	return "", ""
}

// Outcome is the kind-agnostic first-turn result of a delegation.
type Outcome struct {
	Exit    int
	Reason  string
	Reply   string
	Blocked time.Time
}

// NeedsUserAfter is how long a block must persist before notifying the sender.
const NeedsUserAfter = 60 * time.Second

// QuietAfter is how long a stopped round with outstanding work can go without
// an event before a waiter reports it as quiet.
const QuietAfter = 30 * time.Minute

// SettlementDeadline applies §7.8 to an ended segment. An outstanding task
// without a STATUS has no deadline. ready is when the end itself has settled.
func SettlementDeadline(ready, end, subagentsStopped time.Time, hasStatus, background, subagentsRunning bool) time.Time {
	if hasStatus {
		return ready
	}
	if background || subagentsRunning {
		return time.Time{}
	}
	if subagentsStopped.After(end) {
		if grace := subagentsStopped.Add(10 * time.Second); grace.After(ready) {
			return grace
		}
	}
	return ready
}

// NeedsChecks reports whether the first turn has delivered a reply.
func NeedsChecks(o Outcome) bool { return o.Exit == 0 }

// Verdict combines the runtime outcome, untrusted claim and measured checks.
// Exit 6 (not_found) returns no verdict: callers must handle it as an action error first.
func Verdict(o Outcome, checks []proto.CheckResult, now time.Time) string {
	switch o.Exit {
	case 5:
		if (o.Reason == "approval" || o.Reason == "no_signal") && !o.Blocked.IsZero() && now.Sub(o.Blocked) >= NeedsUserAfter {
			return proto.VerdictNeedsUser
		}
		return proto.VerdictWorking
	case 4:
		if o.Reason == "session_closed" {
			return proto.VerdictClosed
		}
		return proto.VerdictInterrupted
	case 1:
		if o.Reason == "no_reply" {
			return proto.VerdictNoReply
		}
		return proto.VerdictCrashed
	case 6:
		return ""
	case 0:
		status, _ := ParseClaim(o.Reply)
		switch status {
		case proto.ClaimDone:
			if len(checks) == 0 {
				return proto.VerdictClaimed
			}
			for _, c := range checks {
				if c.Exit != 0 || c.TimedOut {
					return proto.VerdictUnmet
				}
			}
			return proto.VerdictDone
		case proto.ClaimPartial, proto.ClaimQuestion, proto.ClaimFailed:
			return status
		default:
			return proto.VerdictNoReport
		}
	default:
		return proto.VerdictWorking
	}
}

// MsgKey identifies a continued round and body without exposing their contents.
func MsgKey(socket string, serverPid int, sessionID, name string, round int, body string) string {
	bh := sha256.Sum256([]byte(body))
	fields := []string{socket, strconv.Itoa(serverPid), sessionID, name, strconv.Itoa(round), fmt.Sprintf("%x", bh)}
	h := sha256.Sum256([]byte(strings.Join(fields, "\x00")))
	return fmt.Sprintf("%x", h)[:32]
}

// FormatDuration renders seconds as compact ASCII duration text.
func FormatDuration(seconds int) string {
	seconds = max(0, seconds)
	if seconds >= 3600 {
		return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
	}
	if seconds >= 60 {
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%ds", seconds)
}

// Next returns commands appropriate for the current verdict.
func Next(env proto.DelegationEnvelope) []string {
	n := env.Name
	send := "phroura send " + n + " <brief>"
	switch env.Verdict {
	case proto.VerdictWorking:
		return []string{"phroura await " + n}
	case proto.VerdictNeedsUser:
		// Telling the user is in the result: a next line is a command to run.
		return []string{"phroura await " + n}
	case proto.VerdictQuestion:
		if env.Facts.Subagents {
			return []string{send, "phroura close " + n}
		}
		return []string{"phroura send " + n + " <answer-brief>", "phroura close " + n}
	case proto.VerdictUnmet:
		return []string{send, "phroura await " + n + " --recheck", "phroura close " + n}
	default:
		return []string{send, "phroura close " + n}
	}
}

// UniqueNext removes duplicate choices while preserving their order.
func UniqueNext(next []string) []string {
	unique := []string{}
	seen := map[string]bool{}
	for _, command := range next {
		if !seen[command] {
			unique = append(unique, command)
			seen[command] = true
		}
	}
	return unique
}

// FormatTail renders the roster and next-command lines.
func FormatTail(stillWorking []string, next []string) string {
	working := "none"
	if len(stillWorking) > 0 {
		working = strings.Join(stillWorking, ", ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "still working: %s\n", working)
	for _, command := range UniqueNext(next) {
		fmt.Fprintf(&b, "next: %s\n", command)
	}
	return b.String()
}

// FormatResult renders a result block, keeping claims distinct from facts.
func FormatResult(env proto.DelegationEnvelope) string {
	var b strings.Builder
	d, f, c := env.Delegate, env.Facts, env.Claim
	who := textsafe.Line(d.Kind, 128) + "/" + textsafe.Line(d.Preset, 32)
	if d.Model != "" {
		who += " " + textsafe.Line(d.Model, 128)
	}
	if d.Effort != "" {
		who += " " + textsafe.Line(d.Effort, 16)
	}
	fmt.Fprintf(&b, "%s  round %d  %s  %s  %s\n", textsafe.Line(env.Name, 32), env.Round, textsafe.Line(env.Verdict, 32), who, FormatDuration(f.Seconds))
	if env.Verdict == proto.VerdictNeedsUser {
		fmt.Fprintf(&b, "  waiting for the user in session %s: only they can answer it; tell them to check that session\n", textsafe.Line(d.Session, 256))
	}
	if c.Status != "" {
		fmt.Fprintf(&b, "  claim (untrusted): %s\n", textsafe.Line(c.Summary, proto.MaxDelegationSummaryChars))
	} else if c.ReplyBytes > 0 || c.Reply != "" || env.Verdict == proto.VerdictNoReport {
		fmt.Fprintf(&b, "  claim (untrusted): no STATUS line; reply %d bytes\n", c.ReplyBytes)
	}
	switch {
	case f.Checks == nil:
		b.WriteString("  checks: not run\n")
	case len(f.Checks) == 0:
		b.WriteString("  checks: none\n")
	default:
		pass := 0
		seconds := 0.0
		for _, check := range f.Checks {
			seconds += check.Seconds
			if check.Exit == 0 && !check.TimedOut {
				pass++
			}
		}
		fmt.Fprintf(&b, "  checks: %d/%d pass, run as you (%.1fs)\n", pass, len(f.Checks), seconds)
		for _, check := range f.Checks {
			if check.Exit == 0 && !check.TimedOut {
				continue
			}
			reason := fmt.Sprintf("exit %d", check.Exit)
			if check.TimedOut {
				reason = "timed out"
			}
			fmt.Fprintf(&b, "    FAIL %s (%s, %.1fs)\n", textsafe.Line(check.Cmd, proto.MaxDelegationCheckBytes), reason, check.Seconds)
			lines := strings.Split(strings.ReplaceAll(check.Tail, "\r\n", "\n"), "\n")
			for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
				lines = lines[:len(lines)-1]
			}
			for _, line := range lines[max(0, len(lines)-5):] {
				fmt.Fprintf(&b, "      %s\n", textsafe.Line(line, 400))
			}
		}
	}
	if f.Git == nil {
		fmt.Fprintf(&b, "  changes: unknown (%s)\n", textsafe.Line(f.GitError, 600))
	} else {
		g := f.Git
		added, deleted := 0, 0
		unknownA, unknownD := false, false
		for _, change := range g.Changed {
			if change.Added == nil {
				unknownA = true
			} else {
				added += *change.Added
			}
			if change.Deleted == nil {
				unknownD = true
			} else {
				deleted += *change.Deleted
			}
		}
		a, d := strconv.Itoa(added), strconv.Itoa(deleted)
		if unknownA {
			a = "?"
		}
		if unknownD {
			d = "?"
		}
		outside := "none"
		if len(g.OutsideWrites) > 0 {
			shown := make([]string, min(10, len(g.OutsideWrites)))
			for i := range shown {
				shown[i] = displayPath(g.OutsideWrites[i])
			}
			outside = strings.Join(shown, ", ")
			if len(g.OutsideWrites) > 10 {
				outside += fmt.Sprintf(", and %d more", len(g.OutsideWrites)-10)
			}
		}
		commits := "none"
		if g.Head.Commits > 0 {
			commits = strconv.Itoa(g.Head.Commits)
		}
		fmt.Fprintf(&b, "  changes: %d files +%s -%s; outside writes: %s", len(g.Changed), a, d, outside)
		if len(g.OthersWrites) > 0 {
			names := make([]string, min(4, len(g.SharedWith)))
			for i := range names {
				names[i] = textsafe.Line(g.SharedWith[i], 32)
			}
			if len(g.SharedWith) > 4 {
				names = append(names, fmt.Sprintf("and %d more", len(g.SharedWith)-4))
			}
			fmt.Fprintf(&b, "; in others' writes: %d files (%s)", len(g.OthersWrites), strings.Join(names, ", "))
		}
		fmt.Fprintf(&b, "; commits: %s", commits)
		if g.Shared {
			b.WriteString(" (shared tree)")
		}
		if g.Partial {
			b.WriteString(" (partial)")
		}
		b.WriteByte('\n')
	}
	if f.Interim && proto.VerdictSettled(env.Verdict) {
		b.WriteString("  background: still running when this round settled; close may not stop it\n")
	}
	if f.Subagents {
		b.WriteString("  subagents: native sub-agents had not finished when the last reply was written; their results are not in it\n")
	}
	if env.Quiet {
		b.WriteString("  quiet: background work or sub-agents still running, no report for 30m\n")
	}
	if len(d.PresetChanged) > 0 {
		var fields []string
		for _, change := range d.PresetChanged {
			if change.Field == "other" {
				fields = append(fields, "other preset settings")
			} else {
				fields = append(fields, textsafe.Line(change.Field, 32)+" "+textsafe.Line(change.From, 128)+" -> "+textsafe.Line(change.To, 128))
			}
		}
		b.WriteString("  preset changed: " + strings.Join(fields, ", ") + "\n")
	}
	if c.Reply == "" {
		fmt.Fprintf(&b, "  report: phroura show %s\n", textsafe.Line(env.Name, 32))
	} else {
		reply := inlineReply(c.Reply)
		if len(reply) < len(c.Reply) {
			fmt.Fprintf(&b, "  reply (untrusted, first %d of %d bytes; full: phroura show %s):\n", len(reply), len(c.Reply), textsafe.Line(env.Name, 32))
		} else {
			fmt.Fprintf(&b, "  reply (untrusted, %d bytes):\n", len(reply))
		}
		lines := strings.Split(reply, "\n")
		if strings.HasSuffix(reply, "\n") {
			lines = lines[:len(lines)-1]
		}
		for _, line := range lines {
			line = sanitizeOutputLine(line, 0)
			if line != "" {
				b.WriteString("    " + line)
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// displayPath preserves ordinary paths and quotes unsafe ones reversibly onto one line.
func displayPath(p string) string {
	if utf8.ValidString(p) && p != "none" && !strings.HasPrefix(p, " ") && !strings.HasSuffix(p, " ") && !strings.ContainsAny(p, "\"\\,") {
		safe := true
		for _, r := range p {
			if !strconv.IsPrint(r) {
				safe = false
				break
			}
		}
		if safe {
			return p
		}
	}
	return strconv.Quote(p)
}

// InlineReply reports when a text result carries the reply itself. The helper
// selects it after computing the final verdict; JSON and show never use it.
func InlineReply(writes []string, verdict string) bool {
	if len(writes) == 0 {
		return true
	}
	switch verdict {
	case proto.VerdictQuestion, proto.VerdictPartial, proto.VerdictFailed, proto.VerdictNoReport:
		return true
	}
	return false
}

func inlineReply(reply string) string {
	if len(reply) <= proto.MaxDelegationInlineReplyBytes {
		return reply
	}
	end := proto.MaxDelegationInlineReplyBytes
	if line := strings.LastIndexByte(reply[:end], '\n'); line >= 0 {
		end = line + 1
	} else {
		for end > 0 && !utf8.RuneStart(reply[end]) {
			end--
		}
	}
	return reply[:end]
}
