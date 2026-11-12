package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// lastTurnRows are two turns that changed files: the first a.go, the second
// b.go twice, a file outside where the agent works, and a.go, with an edit that
// failed between.
func lastTurnRows() []proto.ChatRow {
	return []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: "one"},
		{Offset: 110, Kind: proto.ChatKindToolUse, ToolID: "t1", Tool: "Edit", Summary: "a.go", Text: "a.go"},
		{Offset: 120, Kind: proto.ChatKindToolResult, ToolID: "t1", Added: chatInt(1), Removed: chatInt(1)},
		{Offset: 130, Kind: proto.ChatKindText, Text: "done"},
		{Offset: 140, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
		{Offset: 200, Kind: proto.ChatKindUser, Text: "two"},
		{Offset: 210, Kind: proto.ChatKindToolUse, ToolID: "t2", Tool: "Edit", Summary: "b.go", Text: "b.go"},
		{Offset: 220, Kind: proto.ChatKindToolResult, ToolID: "t2", Added: chatInt(2), Removed: chatInt(0)},
		{Offset: 230, Kind: proto.ChatKindToolUse, ToolID: "t3", Tool: "Write", Summary: "/etc/app.conf", Text: "/etc/app.conf"},
		{Offset: 240, Kind: proto.ChatKindToolResult, ToolID: "t3", Added: chatInt(3), Removed: chatInt(0)},
		{Offset: 250, Kind: proto.ChatKindToolUse, ToolID: "t4", Tool: "Edit", Summary: "c.go", Text: "c.go"},
		{Offset: 260, Kind: proto.ChatKindToolResult, ToolID: "t4", Error: true, Text: "String not found"},
		{Offset: 270, Kind: proto.ChatKindToolUse, ToolID: "t5", Tool: "Edit", Summary: "./b.go", Text: "./b.go"},
		{Offset: 280, Kind: proto.ChatKindToolResult, ToolID: "t5", Added: chatInt(1), Removed: chatInt(1)},
		{Offset: 290, Kind: proto.ChatKindToolUse, ToolID: "t6", Tool: "Edit", Summary: "a.go", Text: "a.go"},
		{Offset: 300, Kind: proto.ChatKindToolResult, ToolID: "t6", Added: chatInt(4), Removed: chatInt(2)},
		{Offset: 310, Kind: proto.ChatKindText, Text: "done again"},
		{Offset: 320, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
	}
}

// TestChatLastTurn: the latest card's turn, as the right pane's last turn asks
// about it (ADR-0040): its files from where the agent works made absolute, each
// once with the results of the calls that changed it in the record's order; a
// failed call is not among them. Without a card there is none, and a running
// turn has none yet.
func TestChatLastTurn(t *testing.T) {
	p := &ChatPane{Dir: "/repo"}
	p.Reset(lastTurnRows())
	p.SetCards(true)
	key, ok := p.LastTurnKey()
	if !ok || key != (ChatKey{Offset: 210}) {
		t.Fatalf("key %+v %v", key, ok)
	}
	turn, ok := p.LastTurn()
	if !ok || turn.Key != key {
		t.Fatalf("turn %+v %v", turn, ok)
	}
	want := []proto.ChatTurnFileSpec{
		{Path: "/repo/b.go", Changes: []proto.ChatTurnChange{{Offset: 220, ToolID: "t2"}, {Offset: 280, ToolID: "t5"}}},
		{Path: "/etc/app.conf", Changes: []proto.ChatTurnChange{{Offset: 240, ToolID: "t3"}}},
		{Path: "/repo/a.go", Changes: []proto.ChatTurnChange{{Offset: 300, ToolID: "t6"}}},
	}
	if !slices.EqualFunc(turn.Files, want, func(x, y proto.ChatTurnFileSpec) bool {
		return x.Path == y.Path && slices.Equal(x.Changes, y.Changes)
	}) {
		t.Fatalf("files %+v, want %+v", turn.Files, want)
	}

	// Not knowing where the agent works, only the absolute path is sure.
	p.Dir = ""
	if turn, ok := p.LastTurn(); !ok || len(turn.Files) != 1 || turn.Files[0].Path != "/etc/app.conf" {
		t.Fatalf("without a directory: %+v %v", turn, ok)
	}

	p.SetCards(false)
	if _, ok := p.LastTurnKey(); ok {
		t.Fatal("a last turn with the cards off")
	}
	if _, ok := p.LastTurn(); ok {
		t.Fatal("a last turn with the cards off")
	}

	// The second turn running: the first's card is the latest.
	p = &ChatPane{Dir: "/repo"}
	p.Reset(lastTurnRows()[:12])
	p.SetCards(true)
	if key, ok := p.LastTurnKey(); !ok || key != (ChatKey{Offset: 110}) {
		t.Fatalf("while the next runs: %+v %v", key, ok)
	}
}

// TestChatChangesCardTurn: the latest card's button and rows ask for its turn's
// changes, an earlier card's for the working tree's (ADR-0040).
func TestChatChangesCardTurn(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := chatCardsRun(t, func(m *Model) {
		p := m.Chats[m.Shown]
		rows := chatCardsRows("en", time.Now())
		end := rows[len(rows)-1].Offset
		rows = append(rows,
			proto.ChatRow{Offset: end + 100, Kind: proto.ChatKindUser, Text: "And the README."},
			proto.ChatRow{Offset: end + 110, Kind: proto.ChatKindToolUse, ToolID: "u1", Tool: "Edit", Summary: "README.md", Text: "README.md"},
			proto.ChatRow{Offset: end + 120, Kind: proto.ChatKindToolResult, ToolID: "u1", Added: chatInt(2), Removed: chatInt(0)},
			proto.ChatRow{Offset: end + 130, Kind: proto.ChatKindText, Text: "Done."},
			proto.ChatRow{Offset: end + 140, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd})
		p.Reset(rows)
	})
	dir := m.Chats[m.Shown].Dir
	opened := func() []Action {
		var out []Action
		for _, a := range *got {
			if a.Kind == DoOpenChanges {
				out = append(out, a)
			}
		}
		*got = nil
		return out
	}
	if err := tt.Click(tx.ChatChangesFile("README.md")); err != nil {
		t.Fatal(err)
	}
	if o := opened(); len(o) != 1 || !o[0].On || o[0].Path != dir+"/README.md" {
		t.Fatalf("the latest card's file: %+v", o)
	}
	// The earlier card is the first of the buttons.
	if err := tt.Click(tx.ChatChangesView()); err != nil {
		t.Fatal(err)
	}
	if o := opened(); len(o) != 1 || o[0].On || o[0].Path != "" {
		t.Fatalf("the earlier card: %+v", o)
	}
	if err := tt.Click(tx.ChatChangesFile("src/search/EmptyState.css")); err != nil {
		t.Fatal(err)
	}
	if o := opened(); len(o) != 1 || o[0].On {
		t.Fatalf("the earlier card's file: %+v", o)
	}
}

// turnFiles is the tab on the last turn (ADR-0040): the files the turn changed,
// one of which the record can't tell the content of before it.
func turnFiles(d *Diff) {
	d.Turn, d.TurnOffered, d.Base = true, true, "HEAD"
	d.Files = []DiffFile{
		{Status: 'M', Path: "src/routes/search/+page.svelte", Added: 46, Removed: 12},
		{Status: 'A', Path: "src/lib/components/TagFilter.svelte", Added: 73},
		{Status: '!', Path: "src/lib/server/search.ts"},
	}
	d.Chosen = 0
}

var turnScreens = []screen{
	// The last turn's changes: read only, the base waiting behind.
	{name: "git-turn", w: 1440, h: 900, model: diffEdit(turnFiles),
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffBaseTurn(), "+page.svelte", "search.ts"}
		}},
	// A file whose content before the turn the record can't tell.
	{name: "git-turn-unknown", w: 1440, h: 900,
		model: diffEdit(func(d *Diff) {
			turnFiles(d)
			d.Chosen, d.Body = 2, DiffBody{State: FileLoaded, Unknown: true}
		}),
		want: func(tx locales.Messages) []string { return []string{tx.DiffTurnUnknown(), tx.DiffTurnUnknownWhy()} }},
}

// TestDiffBaseTurn: the base's popover offers the last turn under HEAD while the
// session's Chat has a card (ADR-0040), and the header says it as the tab is on
// it; any revision chosen then leaves it, even the base waiting behind. With no
// card the popover has no such row.
func TestDiffBaseTurn(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		withRefs(now, m.Right.Tabs[1].Diff)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	open := func() {
		t.Helper()
		if err := tt.Click(tx.DiffBaseChoose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		got = nil
	}
	tt.Frame()
	open()
	if tt.HasText(tx.DiffBaseTurnOption()) {
		t.Fatal("the last turn offered with no card")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	d.TurnOffered = true
	tt.Frame()
	open()
	if err := tt.Click(tx.DiffBaseTurnOption()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoDiffTurn, Tab: "diff-atlas"}) {
		t.Fatalf("the last turn: %+v", got)
	}

	turnFiles(d)
	tt.Frame()
	if !tt.HasText(tx.DiffBaseTurn()) {
		t.Fatalf("the header does not say the last turn: %q", tt.Texts())
	}
	open()
	if err := tt.Click(tx.DiffBaseHead()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoDiffBase, Tab: "diff-atlas", Name: "HEAD"}) {
		t.Fatalf("back to the base waiting: %+v", got)
	}
}

// TestDiffTurnStates: on the last turn the list is read only, and stands for
// itself with no files; a file the record can't tell the earlier content of
// says so in place of its change.
func TestDiffTurnStates(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		turnFiles(m.Right.Tabs[1].Diff)
		return m
	})
	d := m.Right.Tabs[1].Diff
	d.Write = true
	tt.Frame()
	if tt.HasText(tx.GitCommitMessage()) {
		t.Fatalf("writes offered on the last turn: %q", tt.Texts())
	}
	d.Chosen, d.Body = 2, DiffBody{State: FileLoaded, Unknown: true}
	tt.Frame()
	if !tt.HasText(tx.DiffTurnUnknown()) || !tt.HasText(tx.DiffTurnUnknownWhy()) {
		t.Fatalf("an unknown file: %q", tt.Texts())
	}
	d.Files, d.Chosen, d.Body = nil, -1, DiffBody{}
	tt.Frame()
	if !tt.HasText(tx.DiffTurnClean()) || tt.HasText(tx.DiffClean()) {
		t.Fatalf("no files: %q", tt.Texts())
	}
}
