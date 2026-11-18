package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// TestAgentsBoardItems: the tab's rows in their two groups, the latest first in
// each: a subagent another started lies under it and counts for nothing, a
// delegation counts once as its latest round, and the chip's marks are one of each
// kind there is.
func TestAgentsBoardItems(t *testing.T) {
	now := time.Now()
	d := chatDelegationsRunning("en", now)
	// A second round of search-tags, which stands for it.
	again := d.Rounds[0]
	again.Round, again.Verdict, again.SettledAt = 2, proto.VerdictDone, now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	d.Rounds = append(d.Rounds, again)
	p := &ChatPane{}
	p.SetBoard(boardAgents("en", now), d)
	items := p.board.items()
	key := func(its []boardItem) []string {
		var out []string
		for _, it := range its {
			switch it.kind {
			case boardSub:
				out = append(out, p.board.agents.subs[it.i].ID)
			case boardFlow:
				out = append(out, p.board.agents.flows[it.i].Run)
			case boardRound:
				r := p.board.dels.rounds[it.i]
				out = append(out, r.Name+"#"+string(rune('0'+r.Round)))
			}
		}
		return out
	}
	if got, want := key(items.running), []string{"wf_912a8f4d-604", "a2", "seed-tags#1"}; !slices.Equal(got, want) {
		t.Errorf("running %q, want %q", got, want)
	}
	if got, want := key(items.ended), []string{"search-tags#2", "a1", "a0"}; !slices.Equal(got, want) {
		t.Errorf("ended %q, want %q", got, want)
	}
	if items.needs != 1 {
		t.Errorf("%d wait on the user", items.needs)
	}
	if want := []icons.Name{icons.Bot, icons.Workflow, chatKindMark(proto.AgentCodex)}; !slices.Equal(items.marks, want) {
		t.Errorf("marks %v, want %v", items.marks, want)
	}
	// None: nothing to show.
	p.SetBoard(nil, nil)
	if items := p.board.items(); len(items.running)+len(items.ended) != 0 || len(items.marks) != 0 {
		t.Errorf("an empty snapshot has %+v", items)
	}
}

// agentsRun builds the window on the terminal of chatAgentsModel's session, which
// shows no Chat to say the same, its subagents tab open with board's snapshot.
func agentsRun(t *testing.T, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	actions := &[]Action{}
	tt, m, _ := chatRunWith(t, func(m *Model) {
		now := time.Now()
		m.Groups = chatDelegationGroups("en")
		p := m.Chats[m.Shown]
		p.On = false
		p.SetBoard(boardAgents("en", now), chatDelegationsRunning("en", now))
		withAgentsTab(m)
		if edit != nil {
			edit(m)
		}
		m.Do = func(a Action) { *actions = append(*actions, a) }
	})
	chatSettle(tt)
	return tt, m, actions
}

// TestAgentsTabList: the tab lists what runs and what ended, each row saying how
// it stands; a workflow unfolds while it runs and folds by the user's click; a
// subagent's row and a workflow's agent's open its record, a delegation's its
// session.
func TestAgentsTabList(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := agentsRun(t, nil)
	nested := "Find where the URL's parameters are read and written"
	for _, s := range []string{tx.TabAgents(), tx.AgentsRunning(4), tx.AgentsEnded(2), "Trace how the filters flow", nested,
		"review-changes", "verify:SearchPage.tsx", "search-tags", "seed-tags", tx.SessionWordNeedsYou(),
		tx.AgoMinutes(2), tx.ChatAgentFailed(), tx.AgoHours(1)} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	// Nothing that waits on nobody is in the kiln red: only the delegation is.
	if tt.HasText(tx.AgentsChipNeeds(2)) {
		t.Fatal("two wait on the user")
	}

	flow := tx.ChatWorkflowLabel("review-changes", tx.ChatAgentRunning())
	if err := tt.Click(flow); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if tt.HasText("verify:SearchPage.tsx") {
		t.Fatal("the workflow didn't fold")
	}
	if err := tt.Click(flow); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if err := tt.Click(tx.ChatAgentLabel("review:perf", tx.ChatAgentRunning())); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(tx.ChatAgentLabel("Trace how the filters flow", tx.ChatAgentRunning())); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	got := chatActed(actions, DoChatAgentShow)
	if len(got) != 2 || got[0].ID != "b2" || got[0].Name != "wf_912a8f4d-604" || got[1].ID != "a2" || got[1].Name != "" || got[1].Session != m.Shown {
		t.Fatalf("the rows asked for %+v", got)
	}
	if err := tt.Click(tx.ChatDelegationLabel("seed-tags", 1, tx.SessionWordNeedsYou())); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoOpenSession); len(got) != 1 || got[0].Session != "ph-atlas-4" {
		t.Fatalf("the delegation's row asked for %+v", got)
	}
}

// TestAgentsTabLatestRound: a delegation's row is the round of its name that started
// last, though an earlier one went further (ADR-0077); with its session gone the row
// opens the reply it saved, and with neither it does nothing.
func TestAgentsTabLatestRound(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, m, actions := agentsRun(t, func(m *Model) {
		d := chatDelegationsRunning("en", now)
		old := d.Rounds[1]
		old.ID, old.Round, old.Verdict, old.Session = "sp_0a1b2c3d4e5f6071", 3, proto.VerdictDone, "ph-atlas-2"
		old.SettledAt = now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
		d.Rounds = append([]proto.ChatDelegation{old}, d.Rounds...)
		m.Chats[m.Shown].SetBoard(boardAgents("en", now), d)
	})
	if !tt.HasText(tx.ChatDelegationLabel("seed-tags", 1, tx.SessionWordNeedsYou())) || tt.HasText(tx.ChatDelegationLabel("seed-tags", 3, tx.SessionVerdictDone())) {
		t.Fatalf("the row is not the latest round: %q", tt.Texts())
	}
	// The session gone, the reply it saved.
	reply := "/home/u/.phroura/spawn/sp_8c21e7b04d9f3a65/replies/1.md"
	d := chatDelegationsSettled("en", now)
	d.Rounds[1].ReplyPath = reply
	m.Chats[m.Shown].SetBoard(boardAgents("en", now), d)
	m.Groups = groups("en", widget.SessionIdle)
	chatSettle(tt)
	label := tx.ChatDelegationLabel("seed-tags", 1, tx.SessionVerdictDone())
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoOpenPath); len(got) != 1 || got[0].Path != reply || len(chatActed(actions, DoOpenSession)) != 0 {
		t.Fatalf("the row of a closed round asked for %+v", *actions)
	}
	*actions = nil
	d.Rounds[1].ReplyPath = ""
	m.Chats[m.Shown].SetBoard(boardAgents("en", now), d)
	chatSettle(tt)
	_ = tt.Click(label)
	chatSettle(tt)
	if len(*actions) != 0 {
		t.Fatalf("a row with nothing to show asked for %+v", *actions)
	}
}

// TestAgentsTabStates: before a snapshot came the tab says that it reads, with none
// that there is none, and for a session whose record nobody told that there is no
// conversation to read.
func TestAgentsTabStates(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := agentsRun(t, nil)
	p := m.Chats[m.Shown]
	p.ForgetBoard()
	chatSettle(tt)
	if !tt.HasText(tx.AgentsLoading()) {
		t.Fatalf("no word of reading: %q", tt.Texts())
	}
	p.SetBoard(nil, nil)
	chatSettle(tt)
	if !tt.HasText(tx.AgentsEmptyTitle()) || !tt.HasText(tx.AgentsEmptyDesc()) {
		t.Fatalf("no word of none: %q", tt.Texts())
	}
	m.Right.Tabs[m.Right.Chosen].Agents.Session = "nobody"
	chatSettle(tt)
	if !tt.HasText(tx.AgentsNoChatTitle()) {
		t.Fatalf("no word of no conversation: %q", tt.Texts())
	}
}

// TestAgentsChip: the chip on the stack's bar says what waits on the user, else what
// runs, else what ended, for the terminal as for the Chat; it is not there without
// subagents, and a click opens the tab, by the user alone.
func TestAgentsChip(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := agentsRun(t, func(m *Model) {
		m.Right.Tabs, m.Right.Chosen = m.Right.Tabs[:len(m.Right.Tabs)-1], -1
	})
	p := m.Chats[m.Shown]
	chip := tx.AgentsChipLabel(tx.AgentsChipNeeds(1))
	if !tt.HasText(tx.AgentsChipNeeds(1)) {
		t.Fatalf("no chip on the terminal's bar: %q", tt.Texts())
	}
	if len(chatActed(actions, DoAgentsShow)) != 0 || slices.ContainsFunc(m.Right.Tabs, func(tb RightTab) bool { return tb.Kind == TabAgents }) {
		t.Fatal("the tab opened by itself")
	}
	if err := tt.Click(chip); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoAgentsShow); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("the chip asked for %+v", got)
	}

	now := time.Now()
	p.SetBoard(boardAgents("en", now), nil)
	p.On = true
	chatSettle(tt)
	if !tt.HasText(tx.AgentsChipRunning(2)) {
		t.Fatalf("the Chat's bar: %q", tt.Texts())
	}
	p.SetBoard(boardAgentsOver("en", now), nil)
	chatSettle(tt)
	if !tt.HasText(tx.AgentsChipEnded(3)) {
		t.Fatalf("all of it ended: %q", tt.Texts())
	}
	p.SetBoard(nil, nil)
	chatSettle(tt)
	if _, ok := tt.Find(tx.AgentsChipTip()); ok || tt.HasText(tx.AgentsChipEnded(3)) {
		t.Fatal("a chip with nothing to say")
	}
}

// TestAgentsTabLatestRoundSameSecond: rounds created in the same second come in no
// order of theirs; the row is the round that started last.
func TestAgentsTabLatestRoundSameSecond(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, _, _ := agentsRun(t, func(m *Model) {
		d := chatDelegationsRunning("en", now)
		d.Rounds[1].StartedAt = now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
		old := d.Rounds[1]
		old.ID, old.Round, old.Verdict, old.Session = "sp_0a1b2c3d4e5f6071", 3, proto.VerdictDone, "ph-atlas-2"
		old.StartedAt = now.Add(-time.Minute - 500*time.Millisecond).UTC().Format(time.RFC3339Nano)
		d.Rounds = append(d.Rounds, old)
		m.Chats[m.Shown].SetBoard(boardAgents("en", now), d)
	})
	if !tt.HasText(tx.ChatDelegationLabel("seed-tags", 1, tx.SessionWordNeedsYou())) || tt.HasText(tx.ChatDelegationLabel("seed-tags", 3, tx.SessionVerdictDone())) {
		t.Fatalf("the row is not the round that started last: %q", tt.Texts())
	}
}
