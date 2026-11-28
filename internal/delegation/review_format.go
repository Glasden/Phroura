package delegation

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

const maxReviewChanges = 60

// ReviewFactBlock contains only measured facts and coordinator requirements.
type ReviewFactBlock struct {
	ReviewLaunchBlock
	Briefs       []ReviewRequirement
	Git          *proto.DelegationGit
	GitError     string
	Checks       []proto.CheckResult
	SinceChanges []proto.DelegationChange
	SinceMore    int // paths omitted from SinceChanges before formatting
}

type ReviewRequirement struct {
	Round int
	Body  string
}

// ReviewFacts renders the facts section of the prompt. The CLI supplies
// requirements, check output and other text with channel A tokens redacted.
func ReviewFacts(blocks []ReviewFactBlock, integration proto.ReviewIntegration) string {
	var out strings.Builder
	out.WriteString(reviewFactsHeader)
	for _, block := range blocks {
		fmt.Fprintf(&out, "\n\nBlock %q", block.Name)
		if block.Carried {
			fmt.Fprintf(&out, ": unchanged since review round %d (tree %s)", block.Since, displayPath(block.Root))
			continue
		}
		var detail strings.Builder
		fmt.Fprintf(&detail, " (round %d)\n  tree: %s\n", block.Round, displayPath(block.Root))
		start := block.Start
		if start == "" && block.Git != nil {
			start = block.Git.Head.Start
		}
		fmt.Fprintf(&detail, "  start: %s\n", textsafe.Line(start, 128))
		briefs := slices.Clone(block.Briefs)
		slices.SortStableFunc(briefs, func(a, b ReviewRequirement) int { return a.Round - b.Round })
		for _, brief := range briefs {
			if brief.Round < 1 || brief.Round > block.Round {
				continue
			}
			fmt.Fprintf(&detail, "  requirements, round %d:\n", brief.Round)
			for _, line := range strings.Split(strings.TrimSuffix(brief.Body, "\n"), "\n") {
				fmt.Fprintf(&detail, "    %s\n", line)
			}
		}
		writeReviewFactChanges(&detail, block)
		fmt.Fprintf(&detail, "  checks: %s\n", reviewChecks(block.Checks, true))
		for _, check := range block.Checks {
			if check.Exit == 0 && !check.TimedOut {
				continue
			}
			reason := fmt.Sprintf("exit %d", check.Exit)
			if check.TimedOut {
				reason = "timed out"
			}
			fmt.Fprintf(&detail, "    FAIL %s (%s)\n", textsafe.Line(check.Cmd, proto.MaxDelegationCheckBytes), reason)
			lines := strings.Split(strings.TrimRight(check.Tail, "\r\n"), "\n")
			for _, line := range lines[max(0, len(lines)-5):] {
				if line != "" {
					fmt.Fprintf(&detail, "      %s\n", sanitizeOutputLine(line, 400))
				}
			}
		}
		if block.Since > 0 {
			fmt.Fprintf(&detail, "  since review round %d:\n", block.Since)
			if len(block.SinceChanges) == 0 && block.SinceMore == 0 {
				detail.WriteString("    none\n")
			}
			writeReviewChangeList(&detail, block.SinceChanges, false, block.SinceMore)
		}
		out.WriteString(strings.TrimSuffix(detail.String(), "\n"))
	}
	if integration.Error != "" {
		fmt.Fprintf(&out, "\n\nIntegration tree: failed (%s); review the block trees:", textsafe.Line(integration.Error, 600))
		for _, block := range blocks {
			fmt.Fprintf(&out, "\n  %s: %s", textsafe.Line(block.Name, 32), displayPath(block.Root))
		}
	} else {
		fmt.Fprintf(&out, "\n\nIntegration tree: %s (start %s; applied: %s)", displayPath(integration.Path),
			textsafe.Line(integration.Start, 128), textsafe.Line(strings.Join(integration.Applied, ", "), 0))
	}
	return out.String()
}

func writeReviewFactChanges(out *strings.Builder, block ReviewFactBlock) {
	if block.Git == nil {
		fmt.Fprintf(out, "  changes: unknown (%s); outside writes: unknown; in others' writes: %s\n",
			textsafe.Line(block.GitError, 600), reviewPathList(block.OthersWrites))
		return
	}
	git := block.Git
	others := block.OthersWrites
	if others == nil {
		others = git.OthersWrites
	}
	fmt.Fprintf(out, "  changes: %s; outside writes: %s; in others' writes: %s",
		reviewChangeSummary(git), reviewPathList(git.OutsideWrites), reviewPathList(others))
	if block.Shared || git.Shared {
		out.WriteString(" (shared tree)")
	}
	if git.Partial {
		out.WriteString(" (partial)")
	}
	out.WriteByte('\n')
	writeReviewChangeList(out, git.Changed, true, 0)
}

func writeReviewChangeList(out *strings.Builder, changes []proto.DelegationChange, counts bool, omitted int) {
	shown := min(maxReviewChanges, len(changes))
	for _, change := range changes[:shown] {
		fmt.Fprintf(out, "    %s %s", textsafe.Line(change.Status, 32), displayPath(change.Path))
		if counts {
			fmt.Fprintf(out, " +%s -%s", reviewCount(change.Added), reviewCount(change.Deleted))
		}
		out.WriteByte('\n')
	}
	if more := omitted + len(changes) - shown; more > 0 {
		fmt.Fprintf(out, "    ... and %d more\n", more)
	}
}

func reviewPathList(paths []string) string {
	if len(paths) == 0 {
		return "none"
	}
	shown := make([]string, min(maxReviewChanges, len(paths)))
	for i := range shown {
		shown[i] = displayPath(paths[i])
	}
	if len(paths) > len(shown) {
		shown = append(shown, fmt.Sprintf("... and %d more", len(paths)-len(shown)))
	}
	return strings.Join(shown, ", ")
}

func reviewChangeSummary(git *proto.DelegationGit) string {
	if git == nil {
		return "changes unknown"
	}
	added, deleted := 0, 0
	knownAdded, knownDeleted := true, true
	for _, change := range git.Changed {
		if change.Added == nil {
			knownAdded = false
		} else {
			added += *change.Added
		}
		if change.Deleted == nil {
			knownDeleted = false
		} else {
			deleted += *change.Deleted
		}
	}
	a, d := "?", "?"
	if knownAdded {
		a = strconv.Itoa(added)
	}
	if knownDeleted {
		d = strconv.Itoa(deleted)
	}
	return fmt.Sprintf("%d files +%s -%s", len(git.Changed), a, d)
}

func reviewChecks(checks []proto.CheckResult, withPass bool) string {
	switch {
	case checks == nil:
		return "not run"
	case len(checks) == 0:
		return "none"
	}
	pass := 0
	for _, check := range checks {
		if check.Exit == 0 && !check.TimedOut {
			pass++
		}
	}
	summary := fmt.Sprintf("%d/%d", pass, len(checks))
	if withPass {
		summary += " pass"
	}
	return summary
}

// ReviewBlockSummary summarizes a block's measured outcome for FormatReview.
func ReviewBlockSummary(env proto.DelegationEnvelope) string {
	return fmt.Sprintf("%s, %s, checks %s", env.Verdict, reviewChangeSummary(env.Facts.Git), reviewChecks(env.Facts.Checks, false))
}

// FormatReview renders one result block. summaries is keyed by block name and
// mainRoot is the main worktree for displaying the integration path.
func FormatReview(env proto.DelegationEnvelope, summaries map[string]string, mainRoot string) string {
	if env.Review == nil || !proto.VerdictSettled(env.Verdict) {
		return FormatResult(env)
	}
	review := env.Review
	header := proto.DelegationEnvelope{
		Name: env.Name, Round: env.Round, Verdict: "review " + review.Verdict,
		Delegate: env.Delegate, Facts: proto.DelegationFacts{Seconds: env.Facts.Seconds},
	}
	firstLine, _, _ := strings.Cut(FormatResult(header), "\n")
	var out strings.Builder
	out.WriteString(firstLine + "\n  blocks:\n")
	nameWidth, verdictWidth := 0, 0
	for _, block := range review.Blocks {
		nameWidth = max(nameWidth, len(textsafe.Line(block.Name, 32)))
		verdictWidth = max(verdictWidth, len(textsafe.Line(block.Verdict, 16)))
	}
	for _, block := range review.Blocks {
		summary := reviewBlockText(block, summaries[block.Name])
		fmt.Fprintf(&out, "    %-*s  %-*s  %s\n", nameWidth, textsafe.Line(block.Name, 32),
			verdictWidth, textsafe.Line(block.Verdict, 16), summary)
		if block.Verdict == proto.ReviewPass {
			continue
		}
		for _, reason := range block.Reasons {
			if strings.HasPrefix(reason, "reviewer: ") || (block.Verdict == proto.ReviewExcluded && reason == block.Delegation) {
				continue
			}
			fmt.Fprintf(&out, "      %s\n", textsafe.Line(reason, 600))
		}
		writeReviewFindings(&out, "      ", block.Findings, block.FindingsMore)
	}
	if len(review.Cross) == 0 && review.CrossMore == 0 {
		out.WriteString("  cross: none\n")
	} else {
		out.WriteString("  cross:\n")
		writeReviewFindings(&out, "    ", review.Cross, review.CrossMore)
	}
	integrationError := review.Integration.Error
	if integrationError == "" {
		if gate, ok := reviewGate(review, proto.ReviewGateIntegration); ok && !gate.OK {
			integrationError = gate.Detail
			if integrationError == "" {
				integrationError = "not all blocks applied"
			}
		}
	}
	if integrationError != "" {
		fmt.Fprintf(&out, "  integration: failed (%s)\n", textsafe.Line(integrationError, 600))
	} else {
		p := review.Integration.Path
		if pathWithin := reviewRelativePath(p, mainRoot); pathWithin != "" {
			p = pathWithin
		}
		fmt.Fprintf(&out, "  integration: %s, %d blocks applied, checks %s\n",
			displayPath(p), len(review.Integration.Applied), reviewChecks(env.Facts.Checks, true))
	}
	fmt.Fprintf(&out, "  gates: %s\n  report: phroura show %s\n", reviewGatesText(review), textsafe.Line(env.Name, 32))
	return out.String()
}

func reviewBlockText(block proto.ReviewBlock, summary string) string {
	if block.Carried {
		return fmt.Sprintf("unchanged since review round %d", block.Since)
	}
	if block.Verdict == proto.ReviewExcluded {
		if block.Delegation != "" {
			return textsafe.Line(block.Delegation, 32) + ", reported separately"
		}
		return "reported separately"
	}
	if summary != "" {
		return textsafe.Line(summary, 600)
	}
	return textsafe.Line(block.Delegation, 32)
}

func reviewRelativePath(filename, mainRoot string) string {
	if mainRoot == "" {
		return ""
	}
	if filename == mainRoot {
		return "."
	}
	root := strings.TrimRight(mainRoot, "/") + "/"
	name, ok := strings.CutPrefix(filename, root)
	if !ok {
		return ""
	}
	return name
}

func reviewGate(review *proto.DelegationReview, name string) (proto.ReviewGate, bool) {
	for _, gate := range review.Gates {
		if gate.Name == name {
			return gate, true
		}
	}
	return proto.ReviewGate{}, false
}

func reviewGatesText(review *proto.DelegationReview) string {
	var failed []string
	if gate, ok := reviewGate(review, proto.ReviewGateTrees); ok && !gate.OK {
		failed = append(failed, "trees changed ("+textsafe.Line(gate.Detail, 600)+")")
	}
	if gate, ok := reviewGate(review, proto.ReviewGateVerdict); ok && !gate.OK {
		failed = append(failed, "verdict "+textsafe.Line(gate.Detail, 32))
	}
	if gate, ok := reviewGate(review, proto.ReviewGateIntegration); ok && !gate.OK {
		failed = append(failed, "integration failed")
	}
	if len(failed) == 0 {
		return "ok"
	}
	return strings.Join(failed, ", ")
}

func writeReviewFindings(out *strings.Builder, indent string, findings []proto.ReviewFinding, more int) {
	n := min(proto.MaxReviewFindings, len(findings))
	for _, finding := range findings[:n] {
		if _, valid := reviewFindingBlock(finding.ID); !valid {
			continue
		}
		if line := cleanReviewFinding(finding.Text); line != "" {
			fmt.Fprintf(out, "%s%s %s (untrusted)\n", indent, finding.ID, line)
		}
	}
	if more += len(findings) - n; more > 0 {
		fmt.Fprintf(out, "%sand %d more\n", indent, more)
	}
}

// ReviewNext returns commands for addressing and re-reviewing non-pass blocks,
// then closing the reviewer. FormatTail can render the returned commands.
func ReviewNext(name string, review proto.DelegationReview) []string {
	if !proto.ValidDelegationName(name) {
		return nil
	}
	var next, retry []string
	for _, block := range review.Blocks {
		if !proto.ValidDelegationName(block.Name) {
			continue
		}
		switch block.Verdict {
		case proto.ReviewFix, proto.ReviewEscalate:
			next = append(next, "phroura send "+block.Name+" <brief>")
			retry = append(retry, block.Name)
		case proto.ReviewExcluded:
			retry = append(retry, block.Name)
		}
	}
	if len(retry) > 0 {
		next = append(next, "phroura send "+name+" <brief> --reviews "+strings.Join(retry, ","))
	}
	return append(next, "phroura close "+name)
}
