package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// TestChatDelegationsMatchTheRecord: a round is found by the background task of the
// command that started it, its result by the task whose notice brought it back; a
// round no loaded call started doesn't show, its text is cleaned, and a snapshot
// replaces the one before it whole (ADR-0045).
func TestChatDelegationsMatchTheRecord(t *testing.T) {
	now := time.Now()
	p := chatPaneOf(chatDelegationRows("en", now)...)
	d := chatDelegationsRunning("en", now)
	d.Rounds = append(d.Rounds, proto.ChatDelegation{ID: "sp_0000000000000001", Name: "elsewhere", Round: 2, Task: "bgone", Verdict: proto.VerdictWorking})
	p.SetDelegations(d)
	tr := &p.turns[0]
	if got := p.delegationsIn(tr.from, tr.tail); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("rounds of the turn %v", got)
	}
	if p.reportedHere(0) {
		t.Fatal("reported before any notice came")
	}
	p.Append(chatDelegationReported("en", now))
	settled := chatDelegationsSettled("en", now)
	p.SetDelegations(settled)
	if !p.reportedHere(0) || !p.reportedHere(1) {
		t.Fatal("the notice that brought them back is in the list")
	}
	notice := p.items[len(p.items)-3]
	if notice.Notice != proto.ChatNoticeTask || !slices.Equal(p.dels.byReport[notice.Ref], []int{0, 1}) {
		t.Fatalf("the notice %+v doesn't find its rounds", notice.ChatRow)
	}

	// All of it is untrusted text, cleaned as the rows' is.
	r := settled.Rounds[0]
	r.Brief, r.Claim.Summary = "# search-tags\n\nsafe‮txt.exe\n", "done‮"
	r.CheckResults[1].Tail = "line‮\n\tmore"
	r.Writes = []string{"internal/‮**"}
	p.SetDelegations(&proto.ChatDelegations{Rounds: []proto.ChatDelegation{r}})
	got := p.Delegations()[0]
	if strings.ContainsRune(got.Brief+got.Claim.Summary+got.CheckResults[1].Tail+got.Writes[0], '‮') {
		t.Fatalf("a round's text not cleaned: %+v", got)
	}
	if !strings.Contains(got.CheckResults[1].Tail, "\n\tmore") || !strings.Contains(got.Brief, "\n\nsafe") {
		t.Fatal("the blocks lost their lines")
	}
	if settled.Rounds[0].Claim.Summary == got.Claim.Summary {
		t.Fatal("cleaning changed the snapshot it was given")
	}

	p.PauseAgents()
	if p.dels.live {
		t.Fatal("a paused subscription still counts the rounds' time")
	}
	p.SetDelegations(nil)
	if len(p.Delegations()) != 0 || len(p.delegationsIn(tr.from, tr.tail)) != 0 {
		t.Fatal("a snapshot outlived the one that replaced it")
	}
	p.SetDelegations(settled)
	p.Clear()
	if len(p.Delegations()) != 0 || len(p.taskNotices) != 0 {
		t.Fatal("another record shows this one's rounds")
	}
}

// TestChatBriefHead: a card starts a brief past the heading that only names the
// round again.
func TestChatBriefHead(t *testing.T) {
	for _, c := range []struct{ brief, name, want string }{
		{"# search-tags\n\nAdd it.\n", "search-tags", "Add it."},
		{"\n# Search tags\nAdd it.", "search-tags", "Add it."},
		{"# Something else\n\nAdd it.", "search-tags", "# Something else\n\nAdd it."},
		{"Add it.\n# search-tags", "search-tags", "Add it.\n# search-tags"},
		{"", "x", ""},
	} {
		if got := chatBriefHead(c.brief, c.name); got != c.want {
			t.Errorf("%q: %q, want %q", c.brief, got, c.want)
		}
	}
}

// chatDelegationsRun builds the window on the Chat of chatDelegationRows with d,
// and the actions it sends.
func chatDelegationsRun(t *testing.T, rows []proto.ChatRow, d *proto.ChatDelegations, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	var did []Action
	tt, m, _ := chatRunWith(t, func(m *Model) {
		m.Groups = chatDelegationGroups("en")
		p := m.Chats[m.Shown]
		p.Send, p.Images = ChatSendReady, nil
		p.Reset(rows)
		p.SetDelegations(d)
		m.Do = func(a Action) { did = append(did, a) }
		if edit != nil {
			edit(m)
		}
	})
	chatSettle(tt)
	return tt, m, &did
}

// TestChatDelegationCardsShow: under the folded turn that delegated, a card of what
// each round was asked; once one ended, a card of what came back, under it while
// no notice says it was taken back, and where the notice is once one does, never
// both. Without a snapshot, the notice is the line it always was.
func TestChatDelegationCardsShow(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, m, did := chatDelegationsRun(t, chatDelegationRows("en", now), chatDelegationsRunning("en", now), nil)
	for _, s := range []string{"search-tags", "seed-tags", tx.DelegationRound(1), "codex/impl · gpt-6.1-sol high · ph-atlas-3",
		tx.SessionWordNeedsYou(), "internal/search/**", "go vet ./internal/...", "make seed-check", tx.ChatDelegationBriefMore()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if !strings.HasPrefix(tx.ChatTurnWorkingFor(chatSpan(tx, 13*time.Minute+12*time.Second)), "Working") || !slices.ContainsFunc(tt.Texts(), func(s string) bool {
		return strings.HasPrefix(s, strings.SplitN(tx.ChatTurnWorkingFor(""), " ", 2)[0])
	}) {
		t.Fatalf("the round at work doesn't say so: %q", tt.Texts())
	}
	if _, ok := tt.Find(tx.ChatDelegationLabel("seed-tags", 1, tx.SessionWordNeedsYou())); !ok {
		t.Fatal("the card waiting on the user isn't labelled so")
	}
	if tt.HasText(tx.ChatDelegationClaimTitle()) || tt.HasText("# search-tags") {
		t.Fatalf("a result, or the brief's heading, before anything came back: %q", tt.Texts())
	}
	if len(*did) != 0 {
		t.Fatalf("the cards did something by themselves: %+v", *did)
	}

	// Ended, not yet taken back: the result under the card of what was asked.
	p := m.Chats[m.Shown]
	settled := chatDelegationsSettled("en", now)
	p.SetDelegations(settled)
	chatSettle(tt)
	result := tx.ChatDelegationResultLabel("search-tags", 1, tx.SessionVerdictUnmet())
	if _, ok := tt.Find(result); !ok {
		t.Fatalf("no result's card under the round's: %q", tt.Texts())
	}

	// Taken back: where the notice is, and only there.
	p.Append(chatDelegationReported("en", now))
	chatSettle(tt)
	if n := chatCount(tt, tx.ChatDelegationClaimTitle()); n != 2 {
		t.Fatalf("%d results' cards, want one for each round", n)
	}
	if tt.HasText(`Background command "Delegate the tag filter and the seed data to Codex" completed (exit code 0)`) {
		t.Fatal("the notice's line shows beside the cards")
	}
	for _, s := range []string{"STATUS: done", tx.ChatDelegationFactsTitle(), tx.ChatDelegationOutside(1), tx.ChatDelegationChanged(4), "docs/", tx.ChatDelegationReport()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	// What it changed outside its scope isn't folded away.
	if n := chatCount(tt, "api.md"); n != 1 {
		t.Fatalf("the file outside its scope shows %d times", n)
	}

	// None the server knows: the notice's line.
	p.SetDelegations(nil)
	chatSettle(tt)
	if !tt.HasText(`Background command "Delegate the tag filter and the seed data to Codex" completed (exit code 0)`) || tt.HasText(tx.ChatDelegationClaimTitle()) {
		t.Fatalf("without a snapshot: %q", tt.Texts())
	}
}

// TestChatDelegationActions: only the user's clicks act, each as it says: a round's
// session, its whole report in that session's Chat or as the saved reply once the
// session is gone, its changes, and a failed check's output.
func TestChatDelegationActions(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	rows := append(chatDelegationRows("en", now), chatDelegationReported("en", now)...)
	tt, m, did := chatDelegationsRun(t, rows, chatDelegationsSettled("en", now), nil)
	if len(*did) != 0 {
		t.Fatalf("the cards did something by themselves: %+v", *did)
	}
	click := func(s string) {
		t.Helper()
		*did = nil
		chatScrollTo(t, tt, s)
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		chatSettle(tt)
	}

	// The search-tags round's session is there without a Chat (an exec child): its
	// report is the reply it saved.
	reply := "/home/u/.phroura/spawn/sp_3f9a1c0d2b4e6f70/replies/1.md"
	click(tx.ChatDelegationReport())
	if len(*did) != 1 || (*did)[0].Kind != DoOpenPath || (*did)[0].Path != reply {
		t.Fatalf("the report of a session without a Chat did %+v", *did)
	}

	// Its agent told its record: the report is its Chat.
	m.Chats["ph-atlas-3"] = &ChatPane{Available: true, Agent: proto.AgentCodex}
	chatSettle(tt)
	click(tx.ChatDelegationReport())
	want := []Action{{Kind: DoOpenSession, Session: "ph-atlas-3"}, {Kind: DoChatShow, Session: "ph-atlas-3", On: true}}
	if len(*did) != 2 || (*did)[0].Kind != want[0].Kind || (*did)[0].Session != want[0].Session || (*did)[1].Kind != want[1].Kind || !(*did)[1].On {
		t.Fatalf("the report did %+v", *did)
	}
	delete(m.Chats, "ph-atlas-3")

	// A failed check opens on the end of its output, and closes again.
	tail := "internal/search/query.go:48:2: fmt.Sprintf format %d has arg tag of wrong type string"
	if tt.HasText("# atlas/internal/search\n" + tail) {
		t.Fatal("a check's output open to begin with")
	}
	failed := tx.ChatDelegationCheckFailed("go vet ./internal/...")
	click(failed)
	if !tt.HasText("# atlas/internal/search\n"+tail) || len(*did) != 0 {
		t.Fatalf("the failed check didn't open: %q %+v", tt.Texts(), *did)
	}
	click(failed)
	if tt.HasText("# atlas/internal/search\n" + tail) {
		t.Fatal("the failed check didn't close")
	}

	// A file opens its changes, from the round's directory.
	click(tx.ChatChangesFile("internal/search/query.go"))
	if len(*did) != 1 || (*did)[0].Kind != DoOpenChanges || (*did)[0].Dir != "/home/u/atlas/api" || (*did)[0].Path != "/home/u/atlas/api/internal/search/query.go" {
		t.Fatalf("the file did %+v", *did)
	}

	// Its session gone, the report is the reply it saved.
	m.Groups = chatDelegationGroups("en")[1:]
	chatSettle(tt)
	if tt.HasText(tx.ChatDelegationOpenSession()) {
		t.Fatal("a button to a session that is gone")
	}
	click(tx.ChatDelegationReport())
	if len(*did) != 1 || (*did)[0].Kind != DoOpenPath || (*did)[0].Path != reply {
		t.Fatalf("the report did %+v", *did)
	}
}

// TestChatDelegationFilesFromTheRoot: a round that worked in a subdirectory reports
// its files from the root of its working tree, and a file opens there by the path as
// reported, not as cleaned to show (ADR-0077). A file in another delegation's scope
// says so, and the counts are the whole round's, not the listed files'.
func TestChatDelegationFilesFromTheRoot(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	n := func(i int) *int { return &i }
	d := chatDelegationsSettled("en", now)
	d.Rounds[0].Changes = &proto.ChatDelegationChanges{Root: "/home/u/atlas", Files: []proto.DelegationChange{
		{Path: "docs/api.md", Status: "M", Added: n(6), Deleted: n(0)},
		{Path: "web/src/tag  filter.ts", Status: "M", Added: n(20), Deleted: n(2)},
		{Path: "api/internal/search/query.go", Status: "M", Added: n(64), Deleted: n(8)},
	}, More: 3, Outside: []string{"docs/api.md"}, OutsideMore: 2, OthersWrites: []string{"web/src/tag  filter.ts"}, SharedWith: []string{"web-tags"},
		Shared: true, Added: n(400), Deleted: n(30)}
	rows := append(chatDelegationRows("en", now), chatDelegationReported("en", now)...)
	tt, _, did := chatDelegationsRun(t, rows, d, nil)
	for _, s := range []string{tx.ChatDelegationChanged(6), tx.ChatDelegationOutside(3), tx.ChatDelegationOthers(1, "web-tags"), "+400", "−30"} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	click := func(s string) {
		t.Helper()
		*did = nil
		chatScrollTo(t, tt, s)
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		chatSettle(tt)
	}
	click(tx.ChatChangesFile("api/internal/search/query.go"))
	if len(*did) != 1 || (*did)[0].Kind != DoOpenChanges || (*did)[0].Dir != "/home/u/atlas" || (*did)[0].Path != "/home/u/atlas/api/internal/search/query.go" {
		t.Fatalf("the file in its directory did %+v", *did)
	}
	click(tx.ChatChangesFile("web/src/tag filter.ts"))
	if len(*did) != 1 || (*did)[0].Path != "/home/u/atlas/web/src/tag  filter.ts" {
		t.Fatalf("the file outside its directory did %+v", *did)
	}
}

// TestChatDelegationSessionBySpawn: a round's session is the one that runs its spawn,
// by the name it goes by now; a session given the round's name after its own closed
// is not it (ADR-0077).
func TestChatDelegationSessionBySpawn(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	rows := append(chatDelegationRows("en", now), chatDelegationReported("en", now)...)
	tt, _, _ := chatDelegationsRun(t, rows, chatDelegationsSettled("en", now), nil)
	both := chatCount(tt, tx.ChatDelegationOpenSession())
	tt, _, did := chatDelegationsRun(t, rows, chatDelegationsSettled("en", now), func(m *Model) {
		for i := range m.Groups[0].Sessions {
			s := &m.Groups[0].Sessions[i]
			switch s.Name {
			case "ph-atlas-3":
				s.Spawn, s.Round = "", 0 // a new shell with the closed child's name
			case "ph-atlas-4":
				s.Name = "seed-work" // the child, renamed
			}
		}
	})
	if n := chatCount(tt, tx.ChatDelegationOpenSession()); both < 2 || n != both/2 {
		t.Fatalf("%d buttons to a session, %d with both there", n, both)
	}
	chatScrollTo(t, tt, tx.ChatDelegationOpenSession())
	if err := tt.Click(tx.ChatDelegationOpenSession()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if len(*did) != 1 || (*did)[0].Kind != DoOpenSession || (*did)[0].Session != "seed-work" {
		t.Fatalf("the button did %+v", *did)
	}
}

// TestChatResultCard: a subagent's notice that says what it reported is a card of it
// where the notice is (ADR-0046), its head opening the subagent's record as clicked
// and what it reported folded; a workflow's is a card of its phases and of what its
// script returned as an outline, with its summary file to open; a failed one says
// why; a notice that says nothing more is still a line.
func TestChatResultCard(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	var did []Action
	tt, m, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send, p.Images = ChatSendReady, nil
		p.Reset(chatAgentResultRows("en", now))
		over := chatAgentsOver("en")
		over.Workflows[0].File = chatAgentResultFile
		p.SetAgents(over)
		m.Do = func(a Action) { did = append(did, a) }
	})
	chatSettle(tt)
	sub := tx.ChatResultLabel("Find the callers of the search page", tx.ChatAgentDone())
	if _, ok := tt.Find(sub); !ok {
		t.Fatalf("no subagent's card in %q", tt.Texts())
	}
	if _, ok := tt.Find(tx.ChatResultLabel("review-changes", tx.ChatAgentDone())); !ok {
		t.Fatalf("no workflow's card in %q", tt.Texts())
	}
	for _, s := range []string{
		chatJoin("Explore", "haiku", tx.ChatWorkflowTokens("18.4K"), tx.ChatWorkflowCalls(12), chatSpan(tx, 41*time.Second)),
		"Review 2", "Verify 6", tx.ChatResultFailedAgents(1), "confirmed:", " src/header/QuickSearch.tsx", tx.ChatResultFull(),
	} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(`Agent "Find the callers of the search page" completed`) || tt.HasText(`Dynamic workflow "review-changes" completed`) || tt.HasText("refuted:") {
		t.Fatalf("a notice's line, or the outline past its first rows: %q", tt.Texts())
	}
	if len(did) != 0 {
		t.Fatalf("the cards did something by themselves: %+v", did)
	}
	// The reply is built whole and clipped: its last line lies under the fold until
	// it opens, then above the row that folds it again.
	const last = "src/search/SearchPage.test.tsx mounts it too. No other callers."
	chatScrollTo(t, tt, tx.ChatResultMore())
	end, _ := tt.Find(last)
	fold, _ := tt.Find(tx.ChatResultMore())
	if end.Y < fold.Y {
		t.Fatalf("the reply's last line at %v shows above its fold at %v", end, fold)
	}
	if err := tt.Click(tx.ChatResultMore()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	end, _ = tt.Find(last)
	fold, ok := tt.Find(tx.ChatFoldLess())
	if !ok || end.Y+end.H > fold.Y {
		t.Fatalf("the reply didn't open: its last line at %v, its fold at %v (%v)", end, fold, ok)
	}
	chatScrollTo(t, tt, tx.ChatResultMore())
	if err := tt.Click(tx.ChatResultMore()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText("refuted:") || !tt.HasText(" 2 findings hold, 1 was refuted; the check of useFilters.ts failed with no verdict.") {
		t.Fatalf("the outline didn't open: %q", tt.Texts())
	}
	if err := tt.Click(tx.ChatResultFull()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if len(did) != 1 || did[0].Kind != DoOpenPath || did[0].Path != chatAgentResultFile {
		t.Fatalf("the full result did %+v", did)
	}
	did = nil
	// The card's head, not the subagent's row under the turn that started it.
	chatScrollTo(t, tt, "Find the callers of the search page")
	list, _ := tt.Find(tx.ChatList())
	head, _ := tt.Find(sub)
	for i := 0; i < 20 && (head.Y+16 > list.Y+list.H || !chatClear(tt, ui.Rect{X: head.X, Y: head.Y, W: head.W, H: 16})); i++ {
		tt.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, 50)
		chatSettle(tt)
		head, _ = tt.Find(sub)
	}
	tt.ClickAt(head.X+head.W/2, head.Y+8)
	chatSettle(tt)
	if len(did) != 1 || did[0].Kind != DoChatAgentShow || did[0].ID != "a1" {
		t.Fatalf("the head did %+v", did)
	}

	// The workflow failed: the card says why, and has no result to open.
	p := m.Chats[m.Shown]
	rows := chatAgentResultRows("en", now)
	for i := range rows {
		if rows[i].Ref == "wf_912a8f4d-604" && rows[i].Notice == proto.ChatNoticeTask {
			rows[i].Task = &proto.ChatTask{Status: "failed"}
		}
	}
	p.Reset(rows)
	over := chatAgentsOver("en")
	over.Workflows[0].State, over.Workflows[0].Error = proto.ChatAgentFailed, "TypeError: no findings"
	p.SetAgents(over)
	chatSettle(tt)
	if _, ok := tt.Find(tx.ChatResultLabel("review-changes", tx.ChatWorkflowFailed())); !ok {
		t.Fatalf("no failed workflow's card in %q", tt.Texts())
	}
	if n := strings.Count(strings.Join(tt.Texts(), "\n"), "TypeError: no findings"); n < 2 {
		t.Fatalf("the error shows %d times, not on the card as well as under the call: %q", n, tt.Texts())
	}

	// The snapshot doesn't know them, and the notices say nothing more: lines.
	rows = chatAgentResultRows("en", now)
	for i := range rows {
		if rows[i].Notice == proto.ChatNoticeTask {
			rows[i].Task.Result = ""
		}
	}
	p.Reset(rows)
	p.SetAgents(nil)
	chatSettle(tt)
	if !tt.HasText(`Agent "Find the callers of the search page" completed`) || !tt.HasText(`Dynamic workflow "review-changes" completed`) {
		t.Fatalf("no notices' lines in %q", tt.Texts())
	}
}

// TestChatResultNotJSON: what a workflow returned that is no JSON object or array
// shows as its text, folded as a reply's.
func TestChatResultNotJSON(t *testing.T) {
	now := time.Now()
	tt, _, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send, p.Images = ChatSendReady, nil
		rows := chatAgentResultRows("en", now)
		for i := range rows {
			if rows[i].Ref == "wf_912a8f4d-604" && rows[i].Task != nil {
				rows[i].Task.Result = "All three directories check out."
			}
		}
		p.Reset(rows)
		p.SetAgents(chatAgentsOver("en"))
	})
	chatSettle(tt)
	if !tt.HasText("All three directories check out.") {
		t.Fatalf("no result's text in %q", tt.Texts())
	}
	if tt.HasText(locales.In("en").ChatResultFull()) {
		t.Fatal("a full result to open with no summary file")
	}
}

// TestChatResultOutlineCases: a few rows with a long value still open, to all of it;
// a workflow's JSON is an outline though the snapshot lost its run; and text that
// starts as JSON and breaks off into words is text.
func TestChatResultOutlineCases(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	run := func(t *testing.T, result string, agents *proto.ChatAgents) *ui.Tester {
		tt, _, _ := chatRunWith(t, func(m *Model) {
			p := m.Chats[m.Shown]
			p.Send, p.Images = ChatSendReady, nil
			rows := chatAgentResultRows("en", now)
			for i := range rows {
				if rows[i].Task == nil {
					continue
				}
				// The subagent's card says how it ended alone: the one fold is the
				// workflow's.
				switch rows[i].Ref {
				case "wf_912a8f4d-604":
					rows[i].Task.Result = result
				case "a1":
					rows[i].Task.Result = ""
				}
			}
			p.Reset(rows)
			p.SetAgents(agents)
		})
		chatSettle(tt)
		return tt
	}
	t.Run("few rows, a long value", func(t *testing.T) {
		tt := run(t, `{"summary":"first line\nsecond line","ok":true}`, chatAgentsOver("en"))
		if !tt.HasText(" first line") || tt.HasText("second line") {
			t.Fatalf("not folded to its first line: %q", tt.Texts())
		}
		chatScrollTo(t, tt, tx.ChatResultMore())
		if err := tt.Click(tx.ChatResultMore()); err != nil {
			t.Fatal(err)
		}
		chatSettle(tt)
		if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "second line") }) {
			t.Fatalf("didn't open: %q", tt.Texts())
		}
	})
	t.Run("run unknown", func(t *testing.T) {
		rows := chatAgentResultRows("en", now)
		tt := run(t, rows[len(rows)-3].Task.Result, nil)
		if !tt.HasText("confirmed:") || tt.HasText(`{"confirmed"`) || tt.HasText(tx.ChatResultFull()) {
			t.Fatalf("not an outline, or a file to open: %q", tt.Texts())
		}
	})
	t.Run("text in brackets", func(t *testing.T) {
		tt := run(t, "[done] 3 agents ran", chatAgentsOver("en"))
		if !tt.HasText("[done] 3 agents ran") {
			t.Fatalf("no text in %q", tt.Texts())
		}
	})
}

// TestChatDelegationOutsideUnfolded: the files outside the round's scope are all
// listed, not folded away with the rest; a direction of the totals that is not
// known is no total (DESIGN §9.20, ADR-0077).
func TestChatDelegationOutsideUnfolded(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	n := func(i int) *int { return &i }
	paths := []string{"a/one.go", "a/two.go", "a/three.go", "a/four.go", "b/own.go", "b/own2.go"}
	files := make([]proto.DelegationChange, len(paths))
	for i, p := range paths {
		files[i] = proto.DelegationChange{Path: p, Status: "M"}
	}
	d := chatDelegationsSettled("en", now)
	d.Rounds[0].Changes = &proto.ChatDelegationChanges{Root: "/home/u/atlas", Files: files, Outside: paths[:4], Added: n(7)}
	rows := append(chatDelegationRows("en", now), chatDelegationReported("en", now)...)
	tt, _, _ := chatDelegationsRun(t, rows, d, nil)
	for _, p := range paths[:4] {
		if !tt.HasText(tx.ChatChangesFile(p)) {
			t.Fatalf("%s outside the scope is folded away: %q", p, tt.Texts())
		}
	}
	if tt.HasText(tx.ChatChangesFile("b/own2.go")) || !tt.HasText(tx.ChatChangesMore(2)) {
		t.Fatalf("the files in the scope are not folded: %q", tt.Texts())
	}
	if tt.HasText("+7") || tt.HasText("−0") {
		t.Fatalf("a total without its other direction: %q", tt.Texts())
	}
}
