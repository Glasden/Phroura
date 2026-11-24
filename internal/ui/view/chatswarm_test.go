package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// swarmRun builds the window on swarmChatModel, in English, with edit's changes.
func swarmRun(t *testing.T, model func(testing.TB, lang, time.Time) *Model, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	actions := &[]Action{}
	var m *Model
	tt := uitest.New(t, en, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
		if m == nil {
			m = labelTerminal(model(t, "en", c.Now()))
			if edit != nil {
				edit(m)
			}
			m.Do = func(a Action) { *actions = append(*actions, a) }
		}
		Window(c, m)
	})
	tt.Frame()
	chatSettle(tt)
	return tt, m, actions
}

// hasTextPart says that some text the window shows holds s.
func hasTextPart(tt *ui.Tester, s string) bool {
	return slices.ContainsFunc(tt.Texts(), func(x string) bool { return strings.Contains(x, s) })
}

// TestSwarmCard: the swarm's card stands under the call that added its first member,
// its members each a row that opens their record, the one standing by in words with
// no spinner; its button opens the board, the user's click (ADR-0110 §5, §6).
func TestSwarmCard(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := swarmRun(t, swarmChatModel, nil)
	for _, s := range []string{"Document add.py and mul.py", "adddoc", "muldoc", "monitor", tx.ChatAgentIdle(), tx.ChatSwarmPosts(5)} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if err := tt.Click(tx.ChatAgentLabel("muldoc", tx.ChatAgentRunning())); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoChatAgentShow); len(got) != 1 || got[0].ID != swarmFixtureMul || got[0].Session != m.Shown {
		t.Fatalf("the member's row asked for %+v", got)
	}
	if err := tt.Click(tx.ChatSwarmBoardOpen()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoSwarmBoardShow); len(got) != 1 || !got[0].On || got[0].Session != m.Shown {
		t.Fatalf("the board's button asked for %+v", got)
	}
	// The record of a member says whose it is.
	p := m.Chats[m.Shown]
	p.Sub = &ChatSub{ID: swarmFixtureAdd}
	if name, about, state, _ := p.subShown(tx); name != "adddoc" || state != proto.ChatAgentIdle || about != "Document add.py and mul.py · worker · gemini-4-carbon-medium" {
		t.Fatalf("the member's record is %q %q %q", name, about, state)
	}
}

// TestSwarmCardLine: at the line level the swarm is one of the line's names, its mark
// among the marks (ADR-0060).
func TestSwarmCardLine(t *testing.T) {
	p := &ChatPane{}
	p.Reset(swarmRows("en", time.Now()))
	p.SetAgents(swarmAgents("en", time.Now()))
	at := p.agentsIn(0, len(p.items))
	if len(at.swarms) != 1 || len(at.subs) != 1 {
		t.Fatalf("the turn started %+v", at)
	}
	tx := locales.In("en")
	l := chatAgentsLine(&theme.Tokens{}, tx, p, "k", at)
	if len(l.marks) != 2 {
		t.Fatalf("marks %v", l.marks)
	}
}

// TestBlockedAt: what waits for approval matches the one row that runs with its type
// and role: a subagent by its type and role, a swarm member by its role and name; one
// that matches none or several, or only what ended, is the session's.
func TestBlockedAt(t *testing.T) {
	p := &ChatPane{}
	a := swarmAgents("en", time.Now())
	a.Subagents = append(a.Subagents,
		proto.ChatSubagent{ID: "s-twin-1", Type: "self", Label: "twin", State: proto.ChatAgentRunning},
		proto.ChatSubagent{ID: "s-twin-2", Type: "self", Label: "twin", State: proto.ChatAgentRunning},
		proto.ChatSubagent{ID: "s-over", Type: "self", Label: "over", State: proto.ChatAgentDone})
	p.SetBoard(a, nil)
	p.SetBlocked([]proto.PaneBlocked{
		{Type: "self", Role: "reviewer", Tool: "Bash"},
		{Type: "worker", Role: "muldoc", Tool: "Edit"},
		{Type: "self", Role: "twin", Tool: "Bash"},
		{Type: "self", Role: "over", Tool: "Bash"},
		{Type: "worker", Role: "adddoc", Tool: "Bash"}, // standing by: not at work
	})
	bl := p.blockedAt()
	if b, ok := bl.byID[swarmFixtureSub]; !ok || b.Tool != "Bash" {
		t.Errorf("the reviewer: %+v", bl.byID)
	}
	if b, ok := bl.byID[swarmFixtureMul]; !ok || b.Tool != "Edit" {
		t.Errorf("muldoc: %+v", bl.byID)
	}
	if len(bl.byID) != 2 || len(bl.unmatched) != 3 {
		t.Errorf("matched %d, unmatched %+v", len(bl.byID), bl.unmatched)
	}
	// What the screen shows is the agents' text: what isn't fit to show goes, as does
	// an item without a tool.
	p.SetBlocked([]proto.PaneBlocked{{Type: "self\u202e", Tool: "Bash\x1b[31m"}, {Type: "self"}, {Type: "worker", Tool: "Edit"}})
	if got := p.Blocked(); len(got) != 1 || got[0].Type != "worker" {
		t.Errorf("blocked %+v", got)
	}
}

// TestSwarmTab: the swarm stands in the running group while it stands by, its rows
// unfolded; the board's row opens it; the reviewer's row says it waits for approval,
// and the chip counts it; a swarm only standing by turns no spinner on the chip.
func TestSwarmTab(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := swarmRun(t, swarmTabModel, nil)
	for _, s := range []string{tx.AgentsRunning(2), tx.AgentsBoard(), tx.AgentsApproval("Bash"), tx.AgentsChipNeeds(1)} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if err := tt.Click(tx.AgentsBoard()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoSwarmBoardShow); len(got) != 1 || !got[0].On {
		t.Fatalf("the board's row asked for %+v", got)
	}

	p := m.Chats[m.Shown]
	a := swarmAgents("en", time.Now())
	a.Subagents = nil
	a.Swarms[0].State = proto.ChatAgentIdle
	p.SetBoard(a, nil)
	p.SetBlocked(nil)
	items := p.board.items()
	if len(items.running) != 1 || len(items.ended) != 0 || items.working {
		t.Fatalf("a swarm standing by: %+v", items)
	}
	ch, ok := m.agentsChipOf(tx, m.Shown)
	if !ok || !ch.running || ch.spin {
		t.Fatalf("the chip of a swarm standing by: %+v", ch)
	}
}

// TestApprovalBar: the bar above the box says who waits for which tool, and how many
// more; its button shows the terminal, the user's click (invariant 4); the box stays
// in use, with no line that the agent waits.
func TestApprovalBar(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := swarmRun(t, swarmChatModel, func(m *Model) {
		m.Chats[m.Shown].SetBlocked(append(swarmBlocked(), proto.PaneBlocked{Type: "worker", Role: "muldoc", Tool: "Edit"}))
	})
	for _, s := range []string{tx.ChatApprovalTitle("self · reviewer", "Bash"), tx.ChatApprovalMore(1)} {
		if !hasTextPart(tt, s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(tx.ChatWaiting()) {
		t.Fatal("the line says the agent waits")
	}
	p := m.Chats[m.Shown]
	if chatWaits(m, p, m.Shown) {
		t.Fatal("the box waits for a subagent's approval")
	}
	if err := tt.Click(tx.ChatApprovalOpen()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoChatShow); len(got) != 1 || got[0].On || got[0].Session != m.Shown {
		t.Fatalf("the button asked for %+v", got)
	}
	// None waiting: no bar.
	p.SetBlocked(nil)
	chatSettle(tt)
	if tt.HasText(tx.ChatApprovalOpen()) {
		t.Fatal("the bar stayed")
	}
}

// TestSwarmBoardView: the board says it reads till its posts come, and that it can't
// be read when the server says so; older posts are the user's to ask for; the back
// button and Esc go back to the list.
func TestSwarmBoardView(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := swarmRun(t, swarmBoardModel, nil)
	p := m.Chats[m.Shown]
	for _, s := range []string{tx.SwarmCoordinator(), "muldoc", "Read src/mul.py, writing docs/mul.md now."} {
		if !hasTextPart(tt, s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	p.SwarmBoard.Reset(swarmPosts("en", time.Now())[3:], 3)
	chatSettle(tt)
	if err := tt.Click(tx.SwarmBoardOlder(3)); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoSwarmHistory); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("the older posts' button asked for %+v", got)
	}
	p.SwarmBoard.Prepend(swarmPosts("en", time.Now())[:3], 0)
	if b := p.SwarmBoard; len(b.Posts()) != 5 || b.First() != 1 || b.More != 0 {
		t.Fatalf("after prepending: %+v", b.Posts())
	}
	chatSettle(tt)
	if tt.HasText(tx.SwarmBoardOlder(3)) {
		t.Fatal("the button stayed with none older")
	}

	p.SwarmBoard = &SwarmBoard{Phase: ChatLoading}
	chatSettle(tt)
	if !tt.HasText(tx.SwarmBoardLoading()) {
		t.Fatalf("no word of reading: %q", tt.Texts())
	}
	p.SwarmBoard.Phase = ChatGone
	chatSettle(tt)
	if !tt.HasText(tx.SwarmBoardGoneTitle()) {
		t.Fatalf("no word of the board gone: %q", tt.Texts())
	}
	if err := tt.Click(tx.AgentsBack()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoSwarmBoardShow); len(got) == 0 || got[len(got)-1].On {
		t.Fatalf("back asked for %+v", got)
	}
}

// TestSwarmBoardMost: a board open a long time holds the latest posts, the oldest
// counted as older ones to ask for.
func TestSwarmBoardMost(t *testing.T) {
	b := &SwarmBoard{}
	b.Reset(nil, 0)
	var posts []proto.SwarmPost
	for i := 1; i <= swarmBoardMost+5; i++ {
		posts = append(posts, proto.SwarmPost{Seq: int64(i), Agent: "a", Text: "x"})
	}
	b.Append(posts)
	if len(b.Posts()) != swarmBoardMost || b.First() != 6 || b.More != 5 {
		t.Fatalf("held %d from %d, more %d", len(b.Posts()), b.First(), b.More)
	}
}
