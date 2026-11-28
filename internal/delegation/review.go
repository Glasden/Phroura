package delegation

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"phroura/internal/proto"
)

const (
	ReviewPromptLine = "[phroura] Review %q, round %d. The sender sees only your final message."
	ReviewTail       = "[phroura] Review each block on its own, then how the blocks fit together. You see the sender's requirements and Phroura's measurements, not the workers' accounts of their work.\n" + reviewTailBody
	ReviewSingleTail = "[phroura] Review the block.\n" + reviewTailBody
	reviewTailBody   = `When you stop, begin your final message with exactly one line:
  STATUS: done | STATUS: partial | STATUS: question | STATUS: failed
then exactly one line per block:
  REVIEW <block>: pass | fix | escalate
then your findings, one per line, at most 10 per block and 10 across blocks:
  FINDING <block>-<n> <path>:<line> <one sentence>
  FINDING cross-<n> <path>:<line> <one sentence>
then a blank line and your full report.
fix: the worker can correct it within its requirements. escalate: it needs the sender's decision (a requirement is unclear or wrong, blocks conflict, the scope must change).
Scope: read-only; do not change any file, and do not run formatters or generators that write. Changes are reported to the sender.`

	// ReviewFactsInlineBytes is the largest facts section kept in a prompt.
	ReviewFactsInlineBytes = 48 << 10
	reviewFactsHeader      = "[phroura] Computed by Phroura, not written by the sender or the workers:"
)

// ReviewPrompt combines the coordinator's brief, measured facts and reply convention.
// blocks counts the blocks the reviewer must give a new opinion about.
func ReviewPrompt(name string, round int, body, facts string, blocks int) string {
	tail := ReviewTail
	if blocks == 1 {
		tail = ReviewSingleTail
	}
	return fmt.Sprintf(ReviewPromptLine, name, round) + "\n\n" + body + "\n\n" + facts + "\n\n" + tail
}

// ReviewFactsReference replaces the facts section when it exceeds the inline limit.
func ReviewFactsReference(filename string, size int) string {
	return fmt.Sprintf("%s see %s (%d bytes).", reviewFactsHeader, displayPath(filename), size)
}

// ParsedReview contains only opinions and findings from the reply's header.
// Missing and conflicting opinions both lack a Verdicts entry.
type ParsedReview struct {
	Verdicts map[string]string
	Findings map[string][]proto.ReviewFinding
	Cross    []proto.ReviewFinding
}

// ParseReview reads the header immediately following a valid first STATUS line.
func ParseReview(reply string, blocks []string) ParsedReview {
	parsed := ParsedReview{
		Verdicts: make(map[string]string),
		Findings: make(map[string][]proto.ReviewFinding),
	}
	lines := strings.Split(reply, "\n")
	first := slices.IndexFunc(lines, func(line string) bool { return strings.TrimSpace(line) != "" })
	if first < 0 || !claimLine.MatchString(trimReviewLineStart(lines[first], "#>*_`")) {
		return parsed
	}
	allowed := make(map[string]bool, len(blocks))
	for _, block := range blocks {
		allowed[block] = true
	}
	conflict := make(map[string]bool)
	for _, raw := range lines[first+1:] {
		if strings.TrimSpace(raw) == "" {
			break
		}
		line := strings.TrimRightFunc(trimReviewLineStart(raw, "#>*_-`"), func(r rune) bool {
			return r == '`' || unicode.IsSpace(r)
		})
		keyword, rest := cutReviewWord(line)
		switch strings.ToLower(keyword) {
		case "review":
			name, value, ok := strings.Cut(rest, ":")
			value = strings.ToLower(strings.TrimSpace(value))
			if !ok || !allowed[name] || !validReviewOpinion(value) || conflict[name] {
				continue
			}
			if previous := parsed.Verdicts[name]; previous != "" && previous != value {
				delete(parsed.Verdicts, name)
				conflict[name] = true
			} else {
				parsed.Verdicts[name] = value
			}
		case "finding":
			id, text := cutReviewWord(rest)
			name, valid := reviewFindingBlock(id)
			if !valid || (name != "cross" && !allowed[name]) {
				continue
			}
			text = cleanReviewFinding(text)
			if text == "" {
				continue
			}
			finding := proto.ReviewFinding{ID: id, Text: text}
			if name == "cross" {
				parsed.Cross = append(parsed.Cross, finding)
			} else {
				parsed.Findings[name] = append(parsed.Findings[name], finding)
			}
		}
	}
	return parsed
}

func cutReviewWord(line string) (word, rest string) {
	if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
		return line[:i], strings.TrimSpace(line[i:])
	}
	return line, ""
}

func trimReviewLineStart(line, markers string) string {
	return strings.TrimLeftFunc(line, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(markers, r) })
}

func reviewFindingBlock(id string) (string, bool) {
	separator := strings.LastIndexByte(id, '-')
	if separator < 1 || !proto.ValidDelegationName(id[:separator]) {
		return "", false
	}
	number := id[separator+1:]
	if number == "" || strings.TrimLeft(number, "0") == "" {
		return "", false
	}
	for _, r := range number {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return id[:separator], true
}

func cleanReviewFinding(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\n", ""), "\t", "")
	return sanitizeOutputLine(text, proto.MaxReviewFindingBytes)
}

func validReviewOpinion(v string) bool {
	return v == proto.ReviewPass || v == proto.ReviewFix || v == proto.ReviewEscalate
}

func reviewAcceptsVerdict(v string) bool {
	return v == proto.VerdictDone || v == proto.VerdictClaimed
}

// SynthesizeReview combines immutable launch and settlement facts with the
// reviewer's header. An unsettled review has no synthesized result.
func SynthesizeReview(launch ReviewLaunch, end ReviewEnd, parsed ParsedReview, verdict string) *proto.DelegationReview {
	if !proto.VerdictSettled(verdict) {
		return nil
	}
	result := &proto.DelegationReview{
		Verdict:     proto.ReviewPass,
		Integration: launch.Integration.ReviewIntegration,
	}
	result.Integration.Applied = append([]string{}, result.Integration.Applied...)
	result.Cross, result.CrossMore = limitReviewFindings(parsed.Cross)
	blocks := make(map[string]proto.ReviewBlock, len(launch.Blocks)+len(launch.Excluded))
	var order, changed []string
	for _, b := range launch.Blocks {
		treeChanged := fingerprintChanged(b.Fingerprint, end.Fingerprints[b.Root])
		if treeChanged {
			changed = append(changed, b.Name)
		}
		blocks[b.Name] = synthesizeReviewBlock(b, parsed, treeChanged)
		order = append(order, b.Name)
	}
	for _, b := range launch.Excluded {
		delegation := b.Verdict
		if delegation == "" && validSettledReviewVerdict(b.Reason) {
			delegation = b.Reason
		}
		blocks[b.Name] = proto.ReviewBlock{
			Name: b.Name, ID: b.ID, Round: b.Round, Verdict: proto.ReviewExcluded, Delegation: delegation,
			Reasons: []string{b.Reason}, Findings: []proto.ReviewFinding{},
		}
		order = append(order, b.Name)
	}
	if l := launch.Integration; l.Error == "" && l.Path != "" && fingerprintChanged(l.Fingerprint, end.Fingerprints[l.Path]) {
		changed = append(changed, "integration")
	}
	integrationOK := reviewIntegrationOK(launch)
	integrationDetail := launch.Integration.Error
	if !integrationOK && integrationDetail == "" {
		integrationDetail = "not all blocks applied"
	}
	result.Gates = []proto.ReviewGate{
		{Name: proto.ReviewGateVerdict, OK: reviewAcceptsVerdict(verdict), Detail: verdict},
		{Name: proto.ReviewGateTrees, OK: len(changed) == 0, Detail: strings.Join(changed, ", ")},
		{Name: proto.ReviewGateIntegration, OK: integrationOK, Detail: integrationDetail},
	}
	var gates []string
	for _, gate := range result.Gates {
		if !gate.OK {
			gates = append(gates, "gate: "+gate.Name)
		}
	}
	if len(gates) > 0 || len(result.Cross) > 0 {
		result.Verdict = proto.ReviewEscalate
	}
	if len(launch.Order) > 0 {
		order = launch.Order
	}
	result.Blocks = make([]proto.ReviewBlock, 0, len(order))
	for _, name := range order {
		b := blocks[name]
		if b.Verdict == proto.ReviewPass && len(gates) > 0 {
			b.Verdict = proto.ReviewEscalate
			b.Reasons = append(b.Reasons, gates...)
		}
		switch b.Verdict {
		case proto.ReviewEscalate:
			result.Verdict = proto.ReviewEscalate
		case proto.ReviewFix:
			if result.Verdict == proto.ReviewPass {
				result.Verdict = proto.ReviewFix
			}
		}
		result.Blocks = append(result.Blocks, b)
	}
	return result
}

func synthesizeReviewBlock(b ReviewLaunchBlock, parsed ParsedReview, treeChanged bool) proto.ReviewBlock {
	out := proto.ReviewBlock{
		Name: b.Name, ID: b.ID, Round: b.Round, Delegation: b.Verdict,
		Carried: b.Carried, Reasons: []string{}, Findings: []proto.ReviewFinding{},
	}
	opinion := parsed.Verdicts[b.Name]
	if b.Carried {
		opinion = b.Prior
		out.Since = b.Since
	} else {
		out.Findings, out.FindingsMore = limitReviewFindings(parsed.Findings[b.Name])
	}
	out.Verdict = opinion
	switch opinion {
	case proto.ReviewEscalate, proto.ReviewFix:
		if !b.Carried {
			out.Reasons = append(out.Reasons, "reviewer: "+opinion)
		}
	case proto.ReviewPass:
	default:
		out.Reasons = append(out.Reasons, "no REVIEW line")
		out.Verdict = proto.ReviewEscalate
	}
	if treeChanged {
		out.Reasons = append(out.Reasons, "tree changed during the review")
		out.Verdict = proto.ReviewEscalate
	}
	if b.Shared {
		out.Reasons = append(out.Reasons, "shared tree")
		out.Verdict = proto.ReviewEscalate
	}
	if len(b.OthersWrites) > 0 {
		out.Reasons = append(out.Reasons, "others' writes")
		out.Verdict = proto.ReviewEscalate
	}
	return out
}

func fingerprintChanged(before, after string) bool {
	return before == "" || after == "" || before != after
}

func reviewIntegrationOK(launch ReviewLaunch) bool {
	tree := launch.Integration
	if tree.Error != "" || tree.Path == "" || tree.Start == "" || len(launch.Blocks) == 0 || len(tree.Applied) != len(launch.Blocks) {
		return false
	}
	for _, b := range launch.Blocks {
		if !slices.Contains(tree.Applied, b.Name) {
			return false
		}
	}
	return true
}

func limitReviewFindings(in []proto.ReviewFinding) ([]proto.ReviewFinding, int) {
	n := min(len(in), proto.MaxReviewFindings)
	return append([]proto.ReviewFinding{}, in[:n]...), len(in) - n
}

// reviewCount renders an individual metric or the unknown marker.
func reviewCount(n *int) string {
	if n == nil {
		return "?"
	}
	return strconv.Itoa(*n)
}
