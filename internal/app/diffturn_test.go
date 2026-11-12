package app

import (
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

const turnRecord = "/home/u/.claude/projects/-project/r.jsonl"

// turnRows are two turns of a Claude record that changed files: the first
// other.go, the second b.go twice, a.go, and a file outside the repository.
func turnRows() []proto.ChatRow {
	n := func(v int) *int { return &v }
	return []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: "one"},
		{Offset: 110, Kind: proto.ChatKindToolUse, ToolID: "t1", Tool: "Edit", Summary: "other.go", Text: "other.go"},
		{Offset: 120, Kind: proto.ChatKindToolResult, ToolID: "t1", Added: n(5), Removed: n(0)},
		{Offset: 130, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
		{Offset: 200, Kind: proto.ChatKindUser, Text: "two"},
		{Offset: 210, Kind: proto.ChatKindToolUse, ToolID: "t2", Tool: "Edit", Summary: "b.go", Text: "b.go"},
		{Offset: 220, Kind: proto.ChatKindToolResult, ToolID: "t2", Added: n(1), Removed: n(1)},
		{Offset: 230, Kind: proto.ChatKindToolUse, ToolID: "t3", Tool: "Write", Summary: "a.go", Text: "a.go"},
		{Offset: 240, Kind: proto.ChatKindToolResult, ToolID: "t3", Added: n(3), Removed: n(0)},
		{Offset: 250, Kind: proto.ChatKindToolUse, ToolID: "t4", Tool: "Edit", Summary: "b.go", Text: "b.go"},
		{Offset: 260, Kind: proto.ChatKindToolResult, ToolID: "t4", Added: n(1), Removed: n(0)},
		{Offset: 270, Kind: proto.ChatKindToolUse, ToolID: "t5", Tool: "Write", Summary: "/elsewhere/x.go", Text: "/elsewhere/x.go"},
		{Offset: 280, Kind: proto.ChatKindToolResult, ToolID: "t5", Added: n(1), Removed: n(0)},
		{Offset: 290, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
	}
}

// turnServe is a repository whose working tree changed a.go and other.go, and
// whose last turn changed b.go, which serve can compare, and a.go, which it
// can't.
func turnServe() *diffServe {
	text := textPointer
	n := func(v int) *int { return &v }
	f := &diffServe{
		result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a.go", false, 3), change("other.go", false, 5)}},
		versions: map[string]proto.GitFileVersionsResult{
			"a.go": {Old: text("a\n"), New: text("a\nb\n")}, "other.go": {Old: text("o\n"), New: text("o\np\n")},
		},
	}
	f.turnChanges = func(p proto.ChatTurnChangesParams) (proto.ChatTurnChangesResult, error) {
		var r proto.ChatTurnChangesResult
		for _, file := range p.Files {
			switch file.Path {
			case "/project/b.go":
				r.Files = append(r.Files, proto.ChatTurnFileChange{Path: file.Path, Status: proto.ChatTurnModified, Additions: n(2), Deletions: n(1)})
			case "/project/c.go":
				r.Files = append(r.Files, proto.ChatTurnFileChange{Path: file.Path, Status: proto.ChatTurnAdded, Additions: n(4), Deletions: n(0)})
			case "/project/same.go":
				r.Files = append(r.Files, proto.ChatTurnFileChange{Path: file.Path, Status: proto.ChatTurnUnchanged, Additions: n(0), Deletions: n(0)})
			default:
				r.Files = append(r.Files, proto.ChatTurnFileChange{Path: file.Path, Status: proto.ChatTurnUnknown})
			}
		}
		return r, nil
	}
	f.turnFile = func(p proto.ChatTurnFileParams) (proto.ChatTurnFileResult, error) {
		if p.Path == "/project/b.go" {
			return proto.ChatTurnFileResult{Old: text("b\n"), New: text("b\nc\n")}, nil
		}
		return proto.ChatTurnFileResult{New: text("now\n"), Unknown: true}, nil
	}
	return f
}

// turnFixture is the session "one" on /project, its Chat on turnRows with the
// cards on.
func turnFixture(t *testing.T, f *diffServe) (*App, *fakePlatform, *connection, *chatState) {
	t.Helper()
	a, p, c := diffFixture(t, f)
	browseTimers(a)
	cs := a.newChat("one", proto.AgentClaude, turnRecord)
	cs.file = "64769:1234"
	cs.pane.Dir = "/project"
	cs.pane.Reset(turnRows())
	cs.pane.SetCards(true)
	a.AfterFrame()
	return a, p, c, cs
}

// awaitTurn waits for the tab to show its last turn, listed and read.
func awaitTurn(t *testing.T, a *App, p *fakePlatform, on bool) *diffTab {
	t.Helper()
	var tab *diffTab
	until(t, p.drain, func() bool {
		tab = diffFor(a, "one")
		return tab != nil && tab.diff.State == view.DiffReady && tab.diff.Turn == on && !tab.busy && !tab.pending && !tab.reading &&
			(tab.diff.Chosen < 0 || tab.diff.Body.State != view.FileLoading)
	})
	return tab
}

func turnPaths(d *view.Diff) []string {
	var out []string
	for _, f := range d.Files {
		out = append(out, string(f.Status)+" "+f.Path)
	}
	return out
}

// TestDiffTurnFromLatestCard: the latest card opens the right pane on its turn
// (ADR-0040): the turn's files in the repository, read only, each against before
// the turn as serve worked it out from the record, given every change of each in
// the record's order. The base waits behind, still listed. A file serve couldn't
// work out says so without asking again.
func TestDiffTurnFromLatestCard(t *testing.T) {
	f := turnServe()
	a, p, _, _ := turnFixture(t, f)
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project", On: true})
	tab := awaitTurn(t, a, p, true)
	d := tab.diff
	if got := turnPaths(d); !slices.Equal(got, []string{"M b.go", "! a.go"}) || d.Split || d.Files[0].Added != 2 || d.Files[0].Removed != 1 {
		t.Fatalf("files %q split %v %+v", got, d.Split, d.Files)
	}
	if d.Chosen != 0 || d.Body.State != view.FileLoaded || d.Body.Code == nil || d.Body.Code.Old.String() != "b\n" || d.Body.Code.New.String() != "b\nc\n" {
		t.Fatalf("body %+v", d.Body)
	}
	lists, reads := f.turnCalls()
	want := proto.ChatTurnChangesParams{Agent: proto.AgentClaude, Record: turnRecord, File: "64769:1234", Files: []proto.ChatTurnFileSpec{
		{Path: "/project/b.go", Changes: []proto.ChatTurnChange{{Offset: 220, ToolID: "t2"}, {Offset: 260, ToolID: "t4"}}},
		{Path: "/project/a.go", Changes: []proto.ChatTurnChange{{Offset: 240, ToolID: "t3"}}},
	}}
	if len(lists) == 0 || !sameTurnParams(lists[len(lists)-1], want) {
		t.Fatalf("listing asked %+v", lists)
	}
	if len(reads) != 1 || reads[0].Path != "/project/b.go" || !slices.Equal(reads[0].Changes, want.Files[0].Changes) {
		t.Fatalf("reads %+v", reads)
	}
	changes, _, _ := f.calls()
	if len(changes) == 0 || changes[len(changes)-1].Base != "HEAD" || !changes[len(changes)-1].Split {
		t.Fatalf("the base behind isn't listed: %+v", changes)
	}
	a.AfterFrame()
	if !d.TurnOffered {
		t.Fatal("the popover doesn't offer the turn")
	}

	d.Chosen = 1
	a.do(view.Action{Kind: view.DoDiffChoose, Tab: tab.id})
	if !d.Body.Unknown || d.Body.State != view.FileLoaded || d.Body.Code != nil {
		t.Fatalf("an unknown file: %+v", d.Body)
	}
	if _, reads := f.turnCalls(); len(reads) != 1 {
		t.Fatalf("asked again of a file serve couldn't work out: %+v", reads)
	}
}

func sameTurnParams(x, y proto.ChatTurnChangesParams) bool {
	return x.Agent == y.Agent && x.Record == y.Record && x.File == y.File && slices.EqualFunc(x.Files, y.Files, func(a, b proto.ChatTurnFileSpec) bool {
		return a.Path == b.Path && slices.Equal(a.Changes, b.Changes)
	})
}

// TestDiffTurnLeaves: the user's other choices leave the last turn for the
// working tree's changes (ADR-0040): the base it had from the popover, at once
// from the listing it has; an earlier card; another base, which it then is.
func TestDiffTurnLeaves(t *testing.T) {
	f := turnServe()
	a, p, _, _ := turnFixture(t, f)
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project", On: true})
	tab := awaitTurn(t, a, p, true)

	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "HEAD"})
	if tab.turn != nil || tab.diff.Turn || !slices.Equal(turnPaths(tab.diff), []string{"M a.go", "M other.go"}) || !tab.diff.Split || tab.diff.Body.Unknown {
		t.Fatalf("back to HEAD: %q split %v", turnPaths(tab.diff), tab.diff.Split)
	}
	awaitTurn(t, a, p, false)

	a.do(view.Action{Kind: view.DoDiffTurn, Tab: tab.id})
	awaitTurn(t, a, p, true)
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project"})
	if tab.turn != nil || tab.diff.Turn {
		t.Fatal("an earlier card left the tab on the turn")
	}
	awaitTurn(t, a, p, false)

	a.do(view.Action{Kind: view.DoDiffTurn, Tab: tab.id})
	awaitTurn(t, a, p, true)
	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "main"})
	if tab.turn != nil || tab.diff.Turn || tab.diff.Base != "main" {
		t.Fatalf("another base: turn %v base %q", tab.diff.Turn, tab.diff.Base)
	}
	awaitTurn(t, a, p, false)
	if changes, _, _ := f.calls(); changes[len(changes)-1].Base != "main" {
		t.Fatalf("listed against %+v", changes[len(changes)-1])
	}

	// A file row of the latest card chooses its file on the turn.
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project", Path: "/project/a.go", On: true})
	tab = awaitTurn(t, a, p, true)
	if f, ok := selectedDiff(tab.diff); !ok || f.Path != "a.go" || !tab.diff.Body.Unknown {
		t.Fatalf("the row's file: %+v %+v", f, tab.diff.Body)
	}
}

// TestDiffTurnFollows: a tab on the last turn follows the latest card as
// another turn ends, leaving out what the turn left as it was; an agent's
// diff.open neither takes it off the turn nor counts the turn's files as its
// own (ADR-0040).
func TestDiffTurnFollows(t *testing.T) {
	f := turnServe()
	a, p, c, cs := turnFixture(t, f)
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project", On: true})
	tab := awaitTurn(t, a, p, true)
	n := func(v int) *int { return &v }
	cs.pane.Append([]proto.ChatRow{
		{Offset: 300, Kind: proto.ChatKindUser, Text: "three"},
		{Offset: 310, Kind: proto.ChatKindToolUse, ToolID: "t6", Tool: "Write", Summary: "c.go", Text: "c.go"},
		{Offset: 320, Kind: proto.ChatKindToolResult, ToolID: "t6", Added: n(4), Removed: n(0)},
		{Offset: 330, Kind: proto.ChatKindToolUse, ToolID: "t7", Tool: "Edit", Summary: "same.go", Text: "same.go"},
		{Offset: 340, Kind: proto.ChatKindToolResult, ToolID: "t7", Added: n(1), Removed: n(1)},
		{Offset: 350, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
	})
	a.AfterFrame()
	until(t, p.drain, func() bool {
		return slices.Equal(turnPaths(tab.diff), []string{"A c.go"}) && !tab.busy && !tab.reading
	})

	var opened proto.DiffOpenResult
	awaitAgentFile(t, p, func() error {
		var err error
		opened, err = connectionFiles{a, c}.ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project", Base: "HEAD"}, proto.Origin{}, &proto.SessionInfo{Name: "one"})
		return err
	})
	if opened.Files != 2 {
		t.Fatalf("diff.open counted %d files", opened.Files)
	}
	if tab.turn == nil || !tab.diff.Turn || !slices.Equal(turnPaths(tab.diff), []string{"A c.go"}) {
		t.Fatalf("diff.open took the tab off the turn: %q", turnPaths(tab.diff))
	}
}

// TestDiffTurnListingFails: a listing that fails lists the turn's files as
// unknown, and the file is asked for on its own (ADR-0040).
func TestDiffTurnListingFails(t *testing.T) {
	f := turnServe()
	f.turnChanges = func(proto.ChatTurnChangesParams) (proto.ChatTurnChangesResult, error) {
		return proto.ChatTurnChangesResult{}, proto.Errorf(proto.CodeNotFound, "record replaced")
	}
	a, p, _, _ := turnFixture(t, f)
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project", On: true})
	tab := awaitTurn(t, a, p, true)
	if got := turnPaths(tab.diff); !slices.Equal(got, []string{"! b.go", "! a.go"}) {
		t.Fatalf("files %q", got)
	}
	if _, reads := f.turnCalls(); len(reads) != 1 || tab.diff.Body.Code == nil {
		t.Fatalf("the chosen file wasn't asked for: %+v %+v", reads, tab.diff.Body)
	}
}
