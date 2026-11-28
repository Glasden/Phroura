package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// TestChatReviewState: a block held for review says its stage, awaiting the review,
// in it, then its verdict in it; a block the review left out, and one that ended
// otherwise than done, says its own verdict; a review that reported says the
// synthesized one; a review whose verdict lists no such block says it has none.
func TestChatReviewState(t *testing.T) {
	tx := locales.In("en")
	tk := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	now := time.Now()
	state := func(d *proto.ChatDelegations, name string) (chatRoundState, bool) {
		g := chatDelsOf(d)
		for i := range g.rounds {
			if g.rounds[i].Name == name {
				return chatReviewState(tk, tx, &g, &g.rounds[i])
			}
		}
		t.Fatalf("no round %s", name)
		return chatRoundState{}, false
	}
	blocks := chatReviewBlocks("en", now)
	if s, ok := state(blocks, "search-tags"); !ok || s.review != chatReviewAwaiting || s.word != tx.ChatReviewAwaiting() {
		t.Fatalf("held, no review yet: %+v %v", s, ok)
	}
	running := chatReviewInReview("en", now)
	if s, ok := state(running, "seed-tags"); !ok || s.review != chatReviewRunning || !s.spin {
		t.Fatalf("in review: %+v %v", s, ok)
	}
	if _, ok := state(running, "tags-review"); ok {
		t.Fatal("a review at work took its own state over")
	}
	done := chatReviewDels("en", now)
	if s, ok := state(done, "search-tags"); !ok || s.review != proto.ReviewFix || s.tip != tx.ChatReviewFindingsIn(2, "tags-review") {
		t.Fatalf("fix: %+v %v", s, ok)
	}
	if s, ok := state(done, "seed-tags"); !ok || s.review != proto.ReviewPass || s.tip != "" {
		t.Fatalf("pass: %+v %v", s, ok)
	}
	if s, ok := state(done, "tags-review"); !ok || s.review != proto.ReviewFix {
		t.Fatalf("the review's own: %+v %v", s, ok)
	}

	// Left out: its own verdict.
	done.Rounds[2].Review.Blocks[1].Verdict = proto.ReviewExcluded
	if _, ok := state(done, "seed-tags"); ok {
		t.Fatal("a block left out says the review's word")
	}
	// Not in the verdict at all: none.
	done.Rounds[2].Review.Blocks = done.Rounds[2].Review.Blocks[:1]
	if s, ok := state(done, "seed-tags"); !ok || s.review != chatReviewNone {
		t.Fatalf("not in the verdict: %+v %v", s, ok)
	}
	// A block that failed isn't held, whatever names it.
	failed := chatReviewBlocks("en", now)
	failed.Rounds[0].Verdict = proto.VerdictFailed
	if _, ok := state(failed, "search-tags"); ok {
		t.Fatal("a failed block is held")
	}
	// A block delegated again after the review took it isn't the one it reviewed.
	again := chatReviewDels("en", now)
	again.Rounds = append(again.Rounds, again.Rounds[0])
	r := &again.Rounds[len(again.Rounds)-1]
	r.ID, r.Round, r.StartedAt, r.SettledAt = "sp_5d1e0a7c3b9f2469", 2, now.UTC().Format(time.RFC3339Nano), now.Add(time.Second).UTC().Format(time.RFC3339Nano)
	g := chatDelsOf(again)
	if s, ok := chatReviewState(tk, tx, &g, &g.rounds[len(g.rounds)-1]); !ok || s.review != chatReviewAwaiting {
		t.Fatalf("the next round of a reviewed block: %+v %v", s, ok)
	}
}

// TestChatReviewCards: where the notice is, the review's card says the verdict on
// each block, what Phroura measured of each, and how they applied together; a block's
// card, its verdict in the review. Folded, the review's says how many blocks came out
// each way.
func TestChatReviewCards(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, _, did := chatDelegationsRun(t, append(chatReviewRows("en", now), chatReviewReported("en", now)...), chatReviewDels("en", now), nil)
	for _, s := range []string{tx.ChatReviewTitle(), tx.ChatReviewFindings(2), tx.ChatReviewApplied(2), tx.ChatReviewChecks(2, 2), tx.ChatReviewChecks(1, 1)} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	for _, l := range []string{tx.ChatDelegationResultLabel("tags-review", 1, tx.ChatReviewFix()),
		tx.ChatDelegationResultLabel("search-tags", 1, tx.ChatReviewFix()), tx.ChatDelegationResultLabel("seed-tags", 1, tx.ChatReviewPassed())} {
		if _, ok := tt.Find(l); !ok {
			t.Fatalf("no card labelled %q", l)
		}
	}
	if len(*did) != 0 {
		t.Fatalf("the cards did something by themselves: %+v", *did)
	}
}

// TestChatReviewFailures: a review whose blocks don't apply together says why, and
// the gates that failed by what they check.
func TestChatReviewFailures(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	d := chatReviewDels("en", now)
	rv := d.Rounds[2].Review
	rv.Verdict, rv.Cross = proto.ReviewEscalate, 1
	rv.Integration = &proto.ChatDelegationReviewIntegration{Applied: []string{"search-tags"}, Error: "conflict in db/seed/items.json"}
	rv.Gates[1].OK, rv.Gates[2].OK = false, false
	tt, _, _ := chatDelegationsRun(t, append(chatReviewRows("en", now), chatReviewReported("en", now)...), d, nil)
	for _, s := range []string{tx.ChatReviewIntegrationFailed("conflict in db/seed/items.json"), tx.ChatReviewCross(1),
		tx.ChatReviewGates(tx.ChatReviewGateTrees() + tx.ListSeparator() + tx.ChatReviewGateIntegration())} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if _, ok := tt.Find(tx.ChatDelegationResultLabel("tags-review", 1, tx.ChatReviewEscalate())); !ok {
		t.Fatal("the review's card doesn't say a decision is needed")
	}
}

// TestAgentsTabReview: a review's row holds its blocks' under it, unfolded while any
// of them runs; a click on it folds and unfolds them rather than open its session; a
// block's row opens its own. Blocks held for a review that hasn't reported are among
// what runs.
func TestAgentsTabReview(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, _, actions := agentsRun(t, func(m *Model) {
		m.Groups = chatReviewGroups("en")
		d := chatReviewInReview("en", now)
		// Waiting on the user, so that its label says it in a word that doesn't
		// change with the time.
		d.Rounds[2].Verdict = proto.VerdictNeedsUser
		m.Chats[m.Shown].SetBoard(&proto.ChatAgents{}, d)
	})
	for _, s := range []string{tx.AgentsRunning(1), tx.AgentsEnded(0), tx.ChatReviewRunning()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	for _, name := range []string{"search-tags", "seed-tags"} {
		if _, ok := tt.Find(tx.ChatDelegationLabel(name, 1, tx.ChatReviewRunning())); !ok {
			t.Fatalf("no row of %s in review", name)
		}
	}
	if err := tt.Click(tx.ChatDelegationLabel("tags-review", 1, tx.SessionWordNeedsYou())); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if _, ok := tt.Find(tx.ChatDelegationLabel("seed-tags", 1, tx.ChatReviewRunning())); ok {
		t.Fatal("the review didn't fold its blocks")
	}
	if len(chatActed(actions, DoOpenSession)) != 0 {
		t.Fatal("folding the review opened its session")
	}

	// Before the review starts: the blocks are their own rows, awaiting it, among
	// what runs.
	tt2, _, actions2 := agentsRun(t, func(m *Model) {
		m.Groups = chatReviewGroups("en")
		m.Chats[m.Shown].SetBoard(&proto.ChatAgents{}, chatReviewBlocks("en", now))
	})
	if !tt2.HasText(tx.AgentsRunning(2)) || !tt2.HasText(tx.ChatReviewAwaiting()) {
		t.Fatalf("blocks awaiting review: %q", tt2.Texts())
	}
	if err := tt2.Click(tx.ChatDelegationLabel("seed-tags", 1, tx.ChatReviewAwaiting())); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt2)
	if got := chatActed(actions2, DoOpenSession); len(got) != 1 || got[0].Session != "ph-atlas-4" {
		t.Fatalf("the block's row asked for %+v", got)
	}
}
