package e2e

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"phroura/internal/drive"
	"phroura/internal/proto"
)

// delegationResult is what a delegation's child "replies": Claude's result
// envelope, so that the helper reads a session ID to continue it with, and a
// reply that begins with the STATUS line the brief asks for (ADR-0027).
func delegationResult(session, reply string) string {
	envelope, err := json.Marshal(map[string]string{"type": "result", "result": reply, "session_id": session})
	if err != nil {
		panic(err)
	}
	return `printf '%s' ` + shellQuote(string(envelope)) + ` > "$PHROURA_RESULT_FILE"`
}

// delegationPresets writes a Claude preset in exec mode that answers at once,
// and continues ({id}) with another answer; children open in tabs beside their
// parent (ADR-0017), so that a round's tab and the overview's cards show.
func (r *rig) delegationPresets() {
	r.t.Helper()
	r.writeSettings(map[string]any{
		"version": 1,
		"general": map[string]any{"autoSplit": "tabs"},
		"preview": map[string]bool{"autoBrowse": false, "autoChanges": false},
		"presets": []map[string]string{{
			"name": "dele", "kind": "claude", "mode": "exec", "description": "a stand-in for a delegate",
			"command": delegationResult("e2e-dele-1", "STATUS: done\nFirst round done.\n\nThe report."),
			"resume":  delegationResult("{id}", "STATUS: done\nSecond round done.\n\nThe report."),
		}},
	})
}

// delegationOut reads what await and send print with --json.
func delegationOut(t *testing.T, out string) proto.DelegationResults {
	t.Helper()
	var r proto.DelegationResults
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("not the results: %v: %q", err, out)
	}
	return r
}

// described reports whether a session's row has a tooltip, which is what the
// element tree has for its description, that holds text.
func described(tree *drive.Tree, name, text string) bool {
	for _, n := range tree.Find(sessionRow(name)) {
		if strings.Contains(n.Description, text) {
			return true
		}
	}
	return false
}

// rowSays waits for a session's row to have text in its tooltip.
func (w *terminal) rowSays(what, name, text string) {
	w.T.Helper()
	w.WaitFor(what, func(tree *drive.Tree) bool { return described(tree, name, text) })
}

var startedIn = regexp.MustCompile(`auth started in (\S+);`)

// TestDelegation runs ADR-0027's phase 1 through a real helper, sshd and tmux:
// a delegation's first round on the usual card, its verdict after the checks on
// the child's row; the next round on a card that says it continues, closes the
// last round's session first and warns of what the user typed in it; the round's
// tab; the parent's mark for a result nobody took; the overview's verdict; close.
func TestDelegation(t *testing.T) {
	r := newRig(t)
	r.delegationPresets()
	srv := r.srv
	w := r.connect(session)
	shown := w.checkedTab()
	w.FocusOn("the terminal", isTerm(session))
	// Briefs are files; the headers end at ---. The next round's check fails.
	srv.must(`mkdir -p "$HOME/e2e" && printf '%s' ` +
		shellQuote("preset: claude/dele\nname: auth\ncheck: true\n---\nFix the thing.\n") + ` > "$HOME/e2e/auth.md"`)
	srv.must(`printf '%s' ` + shellQuote("check: false\n---\nAlso the other thing.\n") + ` > "$HOME/e2e/auth-2.md"`)

	// Round 1: the card of any spawn; from a shell, the receipt says how to wait.
	started := srv.inPane(session, helper+` delegate "$HOME/e2e/auth.md"`)
	w.answerSpawn(1, tx.CardAllow())
	out := started.expect(0)
	m := startedIn.FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "next: phroura await auth") {
		t.Fatalf("delegate printed %q", out)
	}
	first := m[1]
	w.Shown("the child's row", sessionRow("auth"))
	w.undisturbed(session, shown)

	// Its result, with the check run: done, and the row says so.
	got := delegationOut(t, srv.inPane(session, helper+" await auth --json 2>/dev/null").expect(0))
	if len(got.Results) != 1 || got.Results[0].Verdict != proto.VerdictDone || got.Results[0].Round != 1 {
		t.Fatalf("await gave %+v", got.Results)
	}
	w.rowSays("the verdict on the row", "auth", tx.SessionDelegation(1, tx.SessionVerdictDone()))
	w.snap("delegation-1-done")

	// The user types in the child's tab, and goes back.
	w.Click(tabOf("auth"))
	w.FocusOn("the child's terminal", isTerm(first))
	if err := w.C.Type("x"); err != nil {
		t.Fatal(err)
	}
	w.Click(tabOf(session))
	w.FocusOn("the parent's terminal", isTerm(session))
	shown = w.checkedTab()

	// Round 2: a card that continues, closes round 1's session first, and warns of
	// the typing. A check that fails this time.
	sending := srv.inPane(session, helper+` send auth "$HOME/e2e/auth-2.md"`)
	w.Shown("the card", drive.ByLabel(tx.CardSpawnCount(1)))
	w.Shown("the card's title", drive.ByLabel(tx.ConfirmSpawnSend()))
	w.Shown("the round", drive.ByLabel(tx.DelegationRound(2)))
	w.Shown("what it closes", drive.ByLabel(tx.CardSpawnReplaces()))
	w.Shown("the session it closes", drive.ByLabel(first))
	w.Shown("the warning", drive.ByLabel(tx.CardSpawnRecentInput(first)))
	w.undisturbed(session, shown)
	w.snap("delegation-2-send-card")
	w.answerSpawn(1, tx.CardAllow())
	out = sending.expect(0)
	m = startedIn.FindStringSubmatch(out)
	if m == nil || m[1] == first {
		t.Fatalf("send printed %q", out)
	}
	second := m[1]
	srv.until("round 1's session closed", func() bool { return !srv.hasSession(first) })
	w.Shown("round 2's tab", drive.ByLabelPrefix("auth · "+tx.DelegationRound(2)).Role("tab"))
	w.undisturbed(session, shown)

	// Nobody takes round 2's result: a minute on, the parent's row says so.
	w.rowSays("the verdict on the row", "auth", tx.SessionDelegation(2, tx.SessionVerdictClaimed()))
	deadline := time.Now().Add(100 * time.Second)
	for {
		tree, err := w.C.Tree()
		if err != nil {
			t.Fatal(err)
		}
		if described(tree, session, tx.SessionUnclaimed(1)) {
			break
		}
		if time.Now().After(deadline) {
			// What the helper saw: a claim, a lease, and the rounds as show has them.
			t.Log(srv.must(`cd "$HOME/.phroura/spawn" && for d in sp_*; do echo "$d: $(ls "$d" | tr '\n' ' ')"; flock -n -s "$d/meta.json" true || echo "$d: lease held"; done; date -u`))
			t.Log(srv.inPane(session, helper+" show auth 2>&1 | head -5").expect(0))
			t.Fatal("the parent's row did not mark the result nobody took")
		}
		time.Sleep(2 * time.Second)
	}
	w.snap("delegation-3-unclaimed")

	// Taken: the check fails, the mark goes.
	got = delegationOut(t, srv.inPane(session, helper+" await auth --json 2>/dev/null").expect(0))
	if len(got.Results) != 1 || got.Results[0].Verdict != proto.VerdictUnmet || got.Results[0].Round != 2 || got.Results[0].Delegate.Session != second {
		t.Fatalf("await gave %+v", got.Results)
	}
	w.rowSays("the verdict on the row", "auth", tx.SessionDelegation(2, tx.SessionVerdictUnmet()))
	w.WaitFor("the mark gone", func(tree *drive.Tree) bool {
		return !described(tree, session, tx.SessionUnclaimed(1))
	})

	// Another delegation joins the children's stack, whose overview has each
	// verdict for its card's word.
	srv.must(`printf '%s' ` + shellQuote("preset: claude/dele\nname: docs\ncheck: true\n---\nWrite the docs.\n") + ` > "$HOME/e2e/docs.md"`)
	started = srv.inPane(session, helper+` delegate "$HOME/e2e/docs.md"`)
	w.answerSpawn(1, tx.CardAllow())
	started.expect(0)
	got = delegationOut(t, srv.inPane(session, helper+" await docs --json 2>/dev/null").expect(0))
	if len(got.Results) != 1 || got.Results[0].Verdict != proto.VerdictDone {
		t.Fatalf("await gave %+v", got.Results)
	}
	w.Click(drive.ByLabel(tx.PaneViewOverview()))
	w.Shown("auth's card", drive.ByLabel("auth · "+tx.SessionVerdictUnmet()).Role("button"))
	w.Shown("docs' card", drive.ByLabel("docs · "+tx.SessionVerdictDone()).Role("button"))
	w.snap("delegation-4-overview")
	w.Click(drive.ByLabel(tx.PaneViewTabs()))

	// Closed by their names, the sessions go. docs' tab and row with them; auth's
	// tab, which the switch above left with the keyboard, stays for the user to
	// close (ADR-0019), and its row until then.
	srv.inPane(session, helper+" close auth docs").expect(0)
	w.Gone("docs' row", sessionRow("docs"))
	srv.until("round 2's session closed", func() bool { return !srv.hasSession(second) })
	w.Shown("auth's tab ended", drive.ByLabel(tx.TerminalSessionEnded()))
	w.closeTab(drive.ByLabelPrefix("auth · " + tx.DelegationRound(2)).Role("tab"))
	w.Gone("auth's row", sessionRow("auth"))
}
