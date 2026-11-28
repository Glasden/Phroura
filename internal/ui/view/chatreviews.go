package view

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// A review (ADR-0129) is a delegation whose rounds name the blocks they review; a
// block is a delegation a review holds. Phroura synthesizes the review's verdict
// block by block, and the Chat and the subagents tab say it in three words: passed,
// fixes asked, a decision needed. None is in the kiln red: the coordinator acts on
// them first (ADR-0129 §10), and a session that waits on the user says so itself.

// Stages of a held block, and the verdicts, as chatRoundState.review has them: what
// a line of rounds groups them by (ADR-0060).
const (
	chatReviewAwaiting = "awaiting"
	chatReviewRunning  = "running"
	chatReviewNone     = "none"
)

// chatReviewVerdict is a synthesized verdict as a state; false for one this build
// doesn't know.
func chatReviewVerdict(t *theme.Tokens, tx locales.Messages, v string) (chatRoundState, bool) {
	switch v {
	case proto.ReviewPass:
		return chatRoundState{word: tx.ChatReviewPassed(), col: t.Color.Success, mark: icons.CircleCheck, review: v}, true
	case proto.ReviewFix:
		return chatRoundState{word: tx.ChatReviewFix(), col: t.Color.Warning, mark: icons.Wrench, review: v}, true
	case proto.ReviewEscalate:
		return chatRoundState{word: tx.ChatReviewEscalate(), col: t.Color.Warning, mark: icons.TriangleAlert, review: v}, true
	}
	return chatRoundState{}, false
}

// chatReviewState is the state review takes over of round r, if it does: a review
// that reported says its synthesized verdict; a block held for review, its stage,
// then its verdict in that review. A block the review left out, and one that ended
// otherwise than done or claimed, says its own (ADR-0129 §3).
func chatReviewState(t *theme.Tokens, tx locales.Messages, g *chatDels, r *proto.ChatDelegation) (chatRoundState, bool) {
	if len(r.Reviews) > 0 {
		if r.Review != nil {
			return chatReviewVerdict(t, tx, r.Review.Verdict)
		}
		return chatRoundState{}, false
	}
	if !chatHeld(r) {
		return chatRoundState{}, false
	}
	rv := g.reviewOf(r)
	switch {
	case rv == nil:
		return chatRoundState{word: tx.ChatReviewAwaiting(), col: t.Color.TextMuted, review: chatReviewAwaiting}, true
	case !proto.VerdictSettled(rv.Verdict) || chatAwaitingChecks(rv):
		return chatRoundState{word: tx.ChatReviewRunning(), col: t.Color.TextMuted, spin: true, review: chatReviewRunning}, true
	case rv.Review == nil:
		return chatRoundState{word: tx.ChatReviewNone(), col: t.Color.Warning, review: chatReviewNone}, true
	}
	i := slices.IndexFunc(rv.Review.Blocks, func(b proto.ChatDelegationReviewBlock) bool { return b.Name == r.Name })
	if i < 0 {
		return chatRoundState{word: tx.ChatReviewNone(), col: t.Color.Warning, review: chatReviewNone}, true
	}
	b := rv.Review.Blocks[i]
	s, ok := chatReviewVerdict(t, tx, b.Verdict)
	if ok && b.Findings > 0 {
		s.tip = tx.ChatReviewFindingsIn(b.Findings, rv.Name)
	}
	return s, ok
}

// chatHeld says that round r went into review: it ended done or claimed, its checks
// done, and a review names it (protocol §6.13's reviewedBy).
func chatHeld(r *proto.ChatDelegation) bool {
	return r.ReviewedBy != "" && (r.Verdict == proto.VerdictDone || r.Verdict == proto.VerdictClaimed) && !chatAwaitingChecks(r)
}

// reviewOf is the round of the review that took block round r: of those of its
// reviewer's name that list it, the first to start once r had ended. nil while
// none has.
func (g *chatDels) reviewOf(r *proto.ChatDelegation) *proto.ChatDelegation {
	ended := boardTime(r.SettledAt)
	var best *proto.ChatDelegation
	var bestAt time.Time
	for i := range g.rounds {
		rv := &g.rounds[i]
		if rv.Name != r.ReviewedBy || !slices.Contains(rv.Reviews, r.Name) {
			continue
		}
		at := boardTime(rv.StartedAt)
		if !ended.IsZero() && !at.IsZero() && at.Before(ended) {
			continue
		}
		if best == nil || at.Before(bestAt) {
			best, bestAt = rv, at
		}
	}
	return best
}

// blockOf is the round of block name review round rv took: the last of that name it
// held to end by the time rv started. nil when the snapshot has none.
func (g *chatDels) blockOf(rv *proto.ChatDelegation, name string) *proto.ChatDelegation {
	started := boardTime(rv.StartedAt)
	var best *proto.ChatDelegation
	var bestAt time.Time
	for i := range g.rounds {
		r := &g.rounds[i]
		if r.Name != name || r.ReviewedBy != rv.Name {
			continue
		}
		at := boardTime(r.SettledAt)
		if !started.IsZero() && !at.IsZero() && at.After(started) {
			continue
		}
		if best == nil || at.After(bestAt) {
			best, bestAt = r, at
		}
	}
	return best
}

// chatReviewWord is what a review's cards and row say first of what it is; none for
// a round that isn't one.
func chatReviewWord(tx locales.Messages, r *proto.ChatDelegation) string {
	if len(r.Reviews) == 0 {
		return ""
	}
	return tx.ChatReviewTag()
}

// chatReviewSection builds a review's verdict on its result card (§9.20): a row for
// each block, with what Phroura measured of it and its verdict; then what spans the
// blocks, the integration tree and the gates that failed, where there are.
func chatReviewSection(c *ui.Context, t *theme.Tokens, tx locales.Messages, g *chatDels, rv *proto.ChatDelegation) {
	review := rv.Review
	chatSection(c, t, tx.ChatReviewTitle(), func() {
		for _, b := range review.Blocks {
			ui.Row(c.Key("block-" + b.Name)).Shrink(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
				text(c, b.Name, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(b.Name)
				if r := g.blockOf(rv, b.Name); r != nil {
					chatReviewBlockFacts(c, t, tx, r)
				}
				grow(c)
				if b.Verdict == proto.ReviewExcluded {
					text(c, tx.ChatReviewExcluded(), t.Type.Small, t.Color.TextMuted).Shrink(0)
					return
				}
				s, ok := chatReviewVerdict(t, tx, b.Verdict)
				if !ok {
					return
				}
				ui.Row(c).Shrink(0).Gap(t.Space(1.5)).AlignItems(ui.Center).Children(func() {
					icon(c, s.mark, t.Icon.Small, s.col)
					text(c, s.word, t.Type.Small, s.col)
					if b.Findings > 0 {
						text(c, tx.ChatReviewFindings(b.Findings), t.Type.Caption, t.Color.TextMuted)
					}
				})
			})
		}
		if review.Cross > 0 {
			text(c, tx.ChatReviewCross(review.Cross), t.Type.Small, t.Color.Warning)
		}
		if in := review.Integration; in != nil {
			if in.Error != "" {
				text(c, tx.ChatReviewIntegrationFailed(in.Error), t.Type.Small, t.Color.Warning).Tooltip(in.Error)
			} else {
				text(c, tx.ChatReviewApplied(len(in.Applied)), t.Type.Small, t.Color.TextSecondary).Tooltip(strings.Join(in.Applied, " "))
			}
		}
		var failed []string
		for _, gate := range review.Gates {
			if !gate.OK {
				failed = append(failed, chatReviewGateWord(tx, gate.Name))
			}
		}
		if len(failed) > 0 {
			text(c, tx.ChatReviewGates(strings.Join(failed, tx.ListSeparator())), t.Type.Small, t.Color.Warning)
		}
	})
}

// chatReviewGateWord is a gate of the synthesis (ADR-0129 §6) as a failure says it;
// one this build doesn't know goes by its name.
func chatReviewGateWord(tx locales.Messages, name string) string {
	switch name {
	case proto.ReviewGateVerdict:
		return tx.ChatReviewGateVerdict()
	case proto.ReviewGateTrees:
		return tx.ChatReviewGateTrees()
	case proto.ReviewGateIntegration:
		return tx.ChatReviewGateIntegration()
	}
	return name
}

// chatReviewBlockFacts builds what Phroura measured of a block's round, small after
// its name: its checks and what it changed.
func chatReviewBlockFacts(c *ui.Context, t *theme.Tokens, tx locales.Messages, r *proto.ChatDelegation) {
	passed := 0
	for _, res := range r.CheckResults {
		if res.Exit == 0 && !res.TimedOut {
			passed++
		}
	}
	ui.Row(c).Shrink(100).MinWidth(0).Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
		if n := len(r.CheckResults); n > 0 {
			col := t.Color.TextMuted
			if passed < n {
				col = t.Color.Warning
			}
			text(c, tx.ChatReviewChecks(passed, n), t.Type.Caption, col).Shrink(0).FontFeatures(t.Type.Tabular...)
		}
		if ch := r.Changes; ch != nil {
			if n := len(ch.Files) + ch.More; n > 0 {
				text(c, tx.ChatDelegationChanged(n), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
				if added, removed, counted := chatChangeTotals(ch); counted {
					text(c, "+"+strconv.Itoa(added)+" −"+strconv.Itoa(removed), t.Type.Caption, t.Color.TextMuted).Shrink(0).FontFeatures(t.Type.Tabular...)
				}
			}
		}
	})
}

// chatReviewFacts builds the line a review's result card keeps folded: how many
// blocks came out of it each way, and what spans them.
func chatReviewFacts(c *ui.Context, t *theme.Tokens, tx locales.Messages, review *proto.ChatDelegationReview) {
	counts := map[string]int{}
	for _, b := range review.Blocks {
		counts[b.Verdict]++
	}
	chatRule(c, t)
	ui.Row(c.Key("facts")).Shrink(0).Padding(t.Space(2), t.Space(3)).Gap(t.Space(3)).AlignItems(ui.Center).Children(func() {
		for _, v := range []string{proto.ReviewPass, proto.ReviewFix, proto.ReviewEscalate} {
			n := counts[v]
			if n == 0 {
				continue
			}
			s, _ := chatReviewVerdict(t, tx, v)
			ui.Row(c).Shrink(0).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
				icon(c, s.mark, t.Icon.Small, s.col)
				text(c, chatReviewCount(tx, v, n), t.Type.Small, t.Color.TextSecondary)
			})
		}
		if n := counts[proto.ReviewExcluded]; n > 0 {
			text(c, tx.ChatReviewCountExcluded(n), t.Type.Small, t.Color.TextMuted).Shrink(0)
		}
		if review.Cross > 0 {
			text(c, tx.ChatReviewCross(review.Cross), t.Type.Small, t.Color.Warning).Shrink(0)
		}
	})
}

// chatReviewCount says how many blocks came out of a review with verdict v.
func chatReviewCount(tx locales.Messages, v string, n int) string {
	switch v {
	case proto.ReviewPass:
		return tx.ChatReviewCountPassed(n)
	case proto.ReviewFix:
		return tx.ChatReviewCountFix(n)
	}
	return tx.ChatReviewCountEscalate(n)
}
