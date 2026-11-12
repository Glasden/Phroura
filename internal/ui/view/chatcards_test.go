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

// TestChatChangesCard: a turn that ended with files changed ends in their card
// (ADR-0039): each file once, in the order it first changed, its lines added up; a
// failed call, a script and a command are not in it. The card goes into the reply
// that ends the turn, or on a row of its own where none does, and only while the
// setting is on and the turn has ended.
func TestChatChangesCard(t *testing.T) {
	rows := chatCardsRows("en", time.Now())
	// A second edit of the first file, and one that failed.
	rows = slices.Insert(rows, 20,
		proto.ChatRow{Offset: 1120, Kind: proto.ChatKindToolUse, ToolID: "t20", Tool: "Edit", Summary: "src/search/EmptyState.tsx", Text: "x"},
		proto.ChatRow{Offset: 1130, Kind: proto.ChatKindToolResult, ToolID: "t20", Added: chatInt(2), Removed: chatInt(3)},
		proto.ChatRow{Offset: 1140, Kind: proto.ChatKindToolUse, ToolID: "t21", Tool: "Edit", Summary: "src/failed.ts", Text: "x"},
		proto.ChatRow{Offset: 1150, Kind: proto.ChatKindToolResult, ToolID: "t21", Error: true, Text: "String not found"})
	p := &ChatPane{}
	p.Reset(rows)
	p.SetCards(true)
	p.laidOut()
	if len(p.turns) != 1 {
		t.Fatalf("%d turns", len(p.turns))
	}
	var got []string
	for _, f := range p.turns[0].changes {
		got = append(got, f.path+" "+offsetText(f.added)+" "+offsetText(f.removed))
	}
	want := []string{"src/search/EmptyState.tsx 40 15", "src/search/EmptyState.css 56 0", "src/search/SearchPage.tsx 3 1",
		"src/locales/zh-Hans.json 4 0", "src/search/EmptyState.test.tsx 18 0"}
	if !slices.Equal(got, want) {
		t.Fatalf("changes %q, want %q", got, want)
	}
	last := p.entries[len(p.entries)-1]
	if !last.card || last.kind == chatEntryChanges {
		t.Fatalf("the card isn't in the reply: %+v", last)
	}

	p.SetCards(false)
	p.laidOut()
	if len(p.turns[0].changes) != 0 || p.entries[len(p.entries)-1].card {
		t.Fatal("a card with the setting off")
	}

	// Ending with no reply: the card stands on its own row.
	p = &ChatPane{}
	p.Reset(append(slices.Clone(rows[:20]), proto.ChatRow{Offset: 1300, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted}))
	p.SetCards(true)
	p.laidOut()
	if last := p.entries[len(p.entries)-1]; last.kind != chatEntryChanges {
		t.Fatalf("the card of a turn with no reply: %+v", last)
	}

	// A turn that runs has none yet.
	p = &ChatPane{}
	p.Reset(rows[:18])
	p.SetCards(true)
	p.laidOut()
	if len(p.turns[0].changes) != 0 || slices.ContainsFunc(p.entries, func(e chatEntry) bool { return e.card || e.kind == chatEntryChanges }) {
		t.Fatal("a card for a turn that runs")
	}
}

// TestChatSegmentImages: the images of a segment's results, named by the calls that
// read them; Codex's come back on the script and take the paths it looked at, where
// there are as many as there are images, and no names otherwise.
func TestChatSegmentImages(t *testing.T) {
	p := chatPaneOf(chatCardsRows("en", time.Now())...)
	refs := p.segmentImages(p.turns[0].from, p.turns[0].tail)
	if len(refs) != 2 || refs[0].key != (ChatImageKey{Offset: 310, ToolID: "t11"}) || refs[0].label != "docs/design/empty-state.png" ||
		refs[1].key != (ChatImageKey{Offset: 410, ToolID: "t12"}) || refs[1].label != "docs/design/empty-state-dark.png" {
		t.Fatalf("refs %+v", refs)
	}

	codex := func(looked ...string) []chatImageRef {
		rows := []proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "look"}}
		for i, l := range looked {
			id := "exec-0000000" + offsetText(i)
			rows = append(rows, proto.ChatRow{Offset: int64(10 + i*2), Kind: proto.ChatKindToolUse, ToolID: id, Tool: "view_image", Summary: l, Text: l, Nested: true},
				proto.ChatRow{Offset: int64(11 + i*2), Kind: proto.ChatKindToolResult, ToolID: id})
		}
		rows = append(rows,
			proto.ChatRow{Offset: 100, Kind: proto.ChatKindToolUse, ToolID: "call_1", Tool: "exec", Script: true, Text: "tools.view_image()"},
			proto.ChatRow{Offset: 110, Kind: proto.ChatKindToolResult, ToolID: "call_1", Images: 2})
		p := chatPaneOf(rows...)
		return p.segmentImages(0, len(p.items))
	}
	refs = codex("/tmp/a.png", "/tmp/b.png")
	if len(refs) != 2 || refs[0].label != "/tmp/a.png" || refs[1].label != "/tmp/b.png" || refs[1].key != (ChatImageKey{Offset: 110, ToolID: "call_1", N: 1}) {
		t.Fatalf("codex refs %+v", refs)
	}
	refs = codex("/tmp/a.png")
	if len(refs) != 2 || refs[0].label != "" || refs[1].label != "" {
		t.Fatalf("codex refs with a path short %+v", refs)
	}
}

// chatCardsRun is the Chat of chatCardsModel's rows, its images not taken yet, the
// actions it sends in *got.
func chatCardsRun(t *testing.T, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	var got []Action
	tt, m, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send = ChatSendReady
		p.Reset(chatCardsRows("en", time.Now()))
		m.Do = func(a Action) { got = append(got, a) }
		if edit != nil {
			edit(m)
		}
	})
	chatSettle(tt)
	return tt, m, &got
}

// imagesAsked are the images actions asked for, of kind.
func imagesAsked(got []Action, kind ActionKind) []ChatImageKey {
	var out []ChatImageKey
	for _, a := range got {
		if a.Kind == kind && a.Image != nil {
			out = append(out, *a.Image)
		}
	}
	return out
}

// TestChatShotsAskForTheirImages: the folded turn's tiles ask the app for their
// images as they are built, once each; with the setting off there are none, and
// nothing is asked for.
func TestChatShotsAskForTheirImages(t *testing.T) {
	tt, m, got := chatCardsRun(t, nil)
	asked := imagesAsked(*got, DoChatImage)
	want := []ChatImageKey{{Offset: 310, ToolID: "t11"}, {Offset: 410, ToolID: "t12"}}
	for _, k := range want {
		if !slices.Contains(asked, k) {
			t.Fatalf("asked for %+v, not %+v", asked, k)
		}
	}
	// The app's answer: on their way.
	p := m.Chats[m.Shown]
	p.Images = map[ChatImageKey]*ChatImage{want[0]: {State: ChatImageLoading}, want[1]: {State: ChatImageFailed}}
	*got = nil
	chatSettle(tt)
	if len(imagesAsked(*got, DoChatImage)) != 0 {
		t.Fatal("asked again for images on their way")
	}
	if _, ok := tt.Find(locales.In("en").ChatShotFailed()); !ok {
		t.Fatal("no word for an image that can't show")
	}

	_, _, got = chatCardsRun(t, func(m *Model) { m.Settings.ChatImages = false })
	if len(imagesAsked(*got, DoChatImage)) != 0 {
		t.Fatal("images asked for with the setting off")
	}
}

// TestChatShotZoom: a click on a tile shows its image over the window, asking for it
// whole; the arrows go to the segment's other, and closing lets go of the whole image.
// Only the user's click opens it (AGENTS.md invariant 4).
func TestChatShotZoom(t *testing.T) {
	keys := []ChatImageKey{{Offset: 310, ToolID: "t11"}, {Offset: 410, ToolID: "t12"}}
	tt, m, got := chatCardsRun(t, func(m *Model) {
		shot := chatFixtureDesign(t, false)
		m.Chats[m.Shown].Images = map[ChatImageKey]*ChatImage{
			keys[0]: {State: ChatImageReady, Thumb: shot, Width: 960, Height: 600, Format: "png", Size: 1000},
			keys[1]: {State: ChatImageReady, Thumb: shot, Width: 960, Height: 600, Format: "png", Size: 1000},
		}
	})
	if _, _, ok := m.ChatZoomed(); ok {
		t.Fatal("open before a click")
	}
	if err := tt.Click("docs/design/empty-state.png"); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if name, k, ok := m.ChatZoomed(); !ok || name != m.Shown || k != keys[0] {
		t.Fatalf("zoomed %q %+v %v", name, k, ok)
	}
	if full := imagesAsked(*got, DoChatImageFull); !slices.Contains(full, keys[0]) {
		t.Fatalf("the whole image not asked for: %+v", full)
	}
	tt.Key(0, ui.KeyRight)
	chatSettle(tt)
	if _, k, _ := m.ChatZoomed(); k != keys[1] {
		t.Fatalf("right arrow: %+v", k)
	}
	tt.Key(0, ui.KeyRight)
	chatSettle(tt)
	if _, k, _ := m.ChatZoomed(); k != keys[1] {
		t.Fatalf("past the last: %+v", k)
	}
	tt.Key(0, ui.KeyLeft)
	chatSettle(tt)
	if _, k, _ := m.ChatZoomed(); k != keys[0] {
		t.Fatalf("left arrow: %+v", k)
	}
	*got = nil
	tt.Key(0, ui.KeyEscape)
	chatSettle(tt)
	if _, _, ok := m.ChatZoomed(); ok {
		t.Fatal("still open after Esc")
	}
	if !slices.ContainsFunc(*got, func(a Action) bool { return a.Kind == DoChatImageFull && a.Image == nil }) {
		t.Fatal("closing kept the whole image")
	}
}

// TestChatChangesCardActions: the card's button shows the agent directory's changes in
// the right pane, a file's row that file's, from where the agent works; the row under
// the first three shows the rest.
func TestChatChangesCardActions(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := chatCardsRun(t, nil)
	dir := m.Chats[m.Shown].Dir
	opened := func() []Action {
		var out []Action
		for _, a := range *got {
			if a.Kind == DoOpenChanges {
				out = append(out, a)
			}
		}
		return out
	}
	if err := tt.Click(tx.ChatChangesView()); err != nil {
		t.Fatal(err)
	}
	if o := opened(); len(o) != 1 || o[0].Dir != dir || o[0].Path != "" {
		t.Fatalf("view changes: %+v", o)
	}
	*got = nil
	if err := tt.Click(tx.ChatChangesFile("src/search/EmptyState.css")); err != nil {
		t.Fatal(err)
	}
	if o := opened(); len(o) != 1 || o[0].Dir != dir || o[0].Path != dir+"/src/search/EmptyState.css" {
		t.Fatalf("a file's changes: %+v", o)
	}
	if _, ok := tt.Find(tx.ChatChangesFile("src/search/EmptyState.test.tsx")); ok {
		t.Fatal("the fourth file shows folded")
	}
	if err := tt.Click(tx.ChatChangesMore(2)); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if _, ok := tt.Find(tx.ChatChangesFile("src/search/EmptyState.test.tsx")); !ok {
		t.Fatal("the rest don't show")
	}
	if _, ok := tt.Find(tx.ChatChangesLess()); !ok {
		t.Fatal("no way to fold them again")
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "src/failed.ts") {
		t.Fatal("a failed edit listed")
	}
}
