package view

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// TestChatShotsFit: a line holds all the tiles that fit; else as many as fit beside
// the last tile, which says how many more there are, and one at least. With no room
// measured yet, as many as a segment shows.
func TestChatShotsFit(t *testing.T) {
	w := []float32{100, 100, 100, 100}
	for _, tc := range []struct {
		name   string
		widths []float32
		room   float32
		want   int
	}{
		{"all fit", w, 500, 4},
		{"just all", w, 430, 4},
		{"the more tile takes one's place", w, 429, 3},
		{"just three and more", w, 50 + 3*110, 3},
		{"two and more", w, 50 + 3*110 - 1, 2},
		{"one at least", w, 10, 1},
		{"one alone, too wide", []float32{900}, 100, 1},
		{"none", nil, 300, 0},
		{"unmeasured, fewer than most", w, 0, 4},
		{"unmeasured, more than most", []float32{1, 1, 1, 1, 1, 1, 1, 1}, 0, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := chatShotsFit(tc.widths, 50, 10, tc.room, 6); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// chatUserImagesOffset is the user's message with chatUserImagesN images in
// chatUserImagesRows.
const (
	chatUserImagesOffset = 500
	chatUserImagesN      = 12
)

// chatUserImagesRows are a turn whose message of the user's carries
// chatUserImagesN images, more than a line holds.
func chatUserImagesRows(now time.Time) []proto.ChatRow {
	return []proto.ChatRow{
		{Offset: chatUserImagesOffset, At: now.Add(-time.Minute).Format(time.RFC3339Nano), Kind: proto.ChatKindUser, Text: "These are the screens.", Images: chatUserImagesN},
		{Offset: 600, Kind: proto.ChatKindText, Text: "Looking at them now."},
	}
}

// userShown is how many of the message's tiles show, as its last tile says.
func userShown(tt *ui.Tester) int {
	tx := locales.In("en")
	for n := 1; n < chatUserImagesN; n++ {
		if labeled(tt, tx.ChatShotMore(n)) > 0 {
			return chatUserImagesN - n
		}
	}
	return 0
}

// TestChatUserImages: a message of the user's shows its images as tiles in one line
// under its text, as many as the widest its bubble can be holds, the last tile saying
// how many more there are; the line fits again as the window narrows. Each tile asks
// for its image by the message's row and no toolId (ADR-0041), and opens the
// full-window view on it, "+N" on the first not shown, named as the user's.
func TestChatUserImages(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Chats[m.Shown].Reset(chatUserImagesRows(time.Now()))
	})
	chatSettle(tt)
	shown := userShown(tt)
	if shown < 2 {
		t.Fatalf("%d tiles of %d shown in %q", shown, chatUserImagesN, tt.Texts())
	}
	for _, k := range imagesAsked(*actions, DoChatImage) {
		if k.Offset != chatUserImagesOffset || k.ToolID != "" || k.N >= chatUserImagesN {
			t.Fatalf("asked for %+v", k)
		}
	}
	more := tx.ChatShotMore(chatUserImagesN - shown)
	last, ok := tt.Find(more)
	if !ok {
		t.Fatalf("no %q in %q", more, tt.Texts())
	}
	first, _ := tt.Find(tx.ChatUserImage())
	text, _ := tt.Find("These are the screens.")
	if first.Y != last.Y || first.Y < text.Y+text.H {
		t.Fatalf("not one line under the text: first %+v, last %+v, text %+v", first, last, text)
	}
	if tt.HasText(tx.ChatShotLabel()) {
		t.Fatal("the user's images named as the agent's")
	}

	if err := tt.Click(more); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if s, k, ok := m.ChatZoomed(); !ok || s != m.Shown || k != (ChatImageKey{Offset: chatUserImagesOffset, N: shown}) {
		t.Fatalf("the view shows %q %+v %v", s, k, ok)
	}
	if !tt.HasText(tx.ChatZoomCount(strconv.Itoa(shown+1), strconv.Itoa(chatUserImagesN))) {
		t.Fatalf("no count in %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	chatSettle(tt)

	tt.SetSize(1000, 900)
	chatSettle(tt)
	chatSettle(tt)
	narrow := userShown(tt)
	if narrow == 0 || narrow >= shown {
		t.Fatalf("narrower, %d tiles show, wider %d", narrow, shown)
	}
	l, _ := tt.Find(tx.ChatShotMore(chatUserImagesN - narrow))
	list, _ := tt.Find(tx.ChatList())
	if l.X+l.W > list.X+list.W {
		t.Fatalf("the line overflows: %+v in %+v", l, list)
	}
}

// chatAttachedImages are an image, a file and another image in the box.
func chatAttachedImages(t *testing.T) func(m *Model) {
	return chatAttached(
		ChatAttachment{ID: 1, Name: "one.png", Size: 2048, Done: 2048, State: ChatAttachReady, Image: true, Thumb: chatFixtureShot(t, 0), Format: "png"},
		ChatAttachment{ID: 2, Name: "notes.txt", Size: 10, Done: 10, State: ChatAttachReady},
		ChatAttachment{ID: 3, Name: "two.png", Size: 4096, State: ChatAttachUploading, Image: true, Thumb: chatFixtureShot(t, 1), Format: "png"},
	)
}

// TestChatAttachZoom: an image's card in the box opens the full-window view on it,
// its other images attached a key away, files passed over, one still uploading too;
// it copies through the app, and closes once what it shows leaves the box (ADR-0041).
func TestChatAttachZoom(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatAttachedImages(t))
	if err := tt.Click("one.png"); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if s, id, ok := m.AttachZoomed(); !ok || s != m.Shown || id != 1 {
		t.Fatalf("the view shows %q %d %v", s, id, ok)
	}
	if !tt.Focused(tx.ImageZoomClose()) || !tt.HasText(tx.ChatZoomCount("1", "2")) {
		t.Fatalf("focus or count: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	chatSettle(tt)
	if _, id, _ := m.AttachZoomed(); id != 3 {
		t.Fatalf("→ shows %d", id)
	}
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Frame()
	if got := chatActed(actions, DoChatAttachCopy); len(got) != 1 || got[0].Item != 3 || got[0].Session != m.Shown {
		t.Fatalf("copy: %+v", got)
	}
	if len(chatActed(actions, DoChatImageCopy)) != 0 {
		t.Fatal("copied as a record's image")
	}
	p := m.Chats[m.Shown]
	p.Attachments = slices.DeleteFunc(p.Attachments, func(a ChatAttachment) bool { return a.ID == 3 })
	chatSettle(tt)
	if _, _, ok := m.AttachZoomed(); ok {
		t.Fatal("the view outlived its attachment")
	}
}

// TestChatAttachRemoveNotZoom: the button over an image's card takes it out, and
// opens nothing: it is a button of its own beside the picture's.
func TestChatAttachRemoveNotZoom(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatAttachedImages(t))
	r, ok := tt.Find("one.png")
	if !ok {
		t.Fatal("no card")
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if err := tt.Click(tx.ChatAttachRemove()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got := chatActed(actions, DoChatAttachRemove); len(got) != 1 || got[0].Item != 1 {
		t.Fatalf("remove: %+v", got)
	}
	if _, _, ok := m.AttachZoomed(); ok {
		t.Fatal("removing opened the view")
	}
}
