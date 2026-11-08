package view

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// chatAttached gives the Chat attachments, idle and nothing in the way.
func chatAttached(as ...ChatAttachment) func(m *Model) {
	return func(m *Model) {
		chatIdle(m)
		m.Chats[m.Shown].Attachments = as
	}
}

// TestChatAttachButton: the button at the bottom left asks for the file dialog, and
// stops asking once the box holds as many as a message takes (ADR-0025).
func TestChatAttachButton(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	if err := tt.Click(tx.ChatAttach()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatAttach); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("did %+v", *actions)
	}
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the keyboard isn't back in the box")
	}

	p := m.Chats[m.Shown]
	for i := range ChatAttachMost {
		p.Attachments = append(p.Attachments, ChatAttachment{ID: i + 1, Name: "f.txt", Size: 1, Done: 1, State: ChatAttachReady})
	}
	tt.Frame()
	_ = tt.Click(tx.ChatAttach())
	tt.Frame()
	if got := chatActed(actions, DoChatAttach); len(got) != 1 {
		t.Fatalf("a full box asked again: %+v", got)
	}
}

// TestChatAttachPaste: a paste with no text on the clipboard, as files copied in
// Explorer or a picture, goes to the app to attach; text goes into the box as text.
func TestChatAttachPaste(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the box doesn't have the keyboard")
	}
	tt.SetClipboard("see /tmp/a.png")
	tt.Command("paste")
	tt.Frame()
	if p.Draft != "see /tmp/a.png" || len(chatActed(actions, DoChatAttachPaste)) != 0 {
		t.Fatalf("text: draft %q, did %+v", p.Draft, *actions)
	}
	tt.SetClipboard("")
	tt.Command("paste")
	tt.Frame()
	if got := chatActed(actions, DoChatAttachPaste); len(got) != 1 || got[0].Session != m.Shown || p.Draft != "see /tmp/a.png" {
		t.Fatalf("no text: draft %q, did %+v", p.Draft, *actions)
	}
}

// TestChatAttachDrop: files dropped on the Chat are attached to it, and the layer that
// said where they go leaves with the drag.
func TestChatAttachDrop(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatal("no list")
	}
	if !tt.DropFiles(r.X+r.W/2, r.Y+r.H/2, `C:\a b\one.png`, `C:\two.txt`) {
		t.Fatal("nothing took the files")
	}
	tt.Frame()
	tt.Frame()
	got := chatActed(actions, DoChatAttachFiles)
	if len(got) != 1 || got[0].Session != m.Shown || got[0].Files == nil ||
		!slices.Equal(*got[0].Files, []string{`C:\a b\one.png`, `C:\two.txt`}) {
		t.Fatalf("did %+v", *actions)
	}
	if len(chatActed(actions, DoUploadFiles)) != 0 {
		t.Fatal("the terminal's upload took them too")
	}
	if tt.HasText(tx.ChatAttachDrop()) {
		t.Fatal("the layer stayed after the drop")
	}
}

// TestChatAttachSend: attachments on the server go with no text; one on its way keeps
// everything back, and one that failed says so above the box.
func TestChatAttachSend(t *testing.T) {
	tx := locales.In("en")
	ready := ChatAttachment{ID: 1, Name: "shot.png", Size: 10, Done: 10, State: ChatAttachReady, Image: true}
	tt, m, actions := chatRun(t, chatAttached(ready))
	p := m.Chats[m.Shown]
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "" {
		t.Fatalf("attachments alone: did %+v", *actions)
	}

	*actions = nil
	p.Attachments = append(p.Attachments, ChatAttachment{ID: 2, Name: "big.png", Size: 10, Done: 4, State: ChatAttachUploading, Image: true})
	tt.Frame()
	tt.Type("look")
	tt.Key(0, ui.KeyEnter)
	_ = tt.Click(tx.ChatSend())
	tt.Frame()
	// Back into the box, which the click on the button took the keyboard from.
	if err := tt.Click(tx.ChatComposer()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(chatActed(actions, DoChatSend)) != 0 || p.Draft != "look" {
		t.Fatalf("uploading: draft %q, did %+v", p.Draft, *actions)
	}
	if tt.HasText(tx.ChatAttachBlocked()) {
		t.Fatal("an upload on its way said it failed")
	}

	p.Attachments[1].State = ChatAttachFailed
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(chatActed(actions, DoChatSend)) != 0 || !tt.HasText(tx.ChatAttachBlocked()) {
		t.Fatalf("failed: did %+v, texts %q", *actions, tt.Texts())
	}

	p.Attachments = p.Attachments[:1]
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "look" || tt.HasText(tx.ChatAttachBlocked()) {
		t.Fatalf("removed: did %+v", *actions)
	}
}

// TestChatAttachRemove: each card's button takes its attachment out, by its ID, the
// picture's as much as the file's.
func TestChatAttachRemove(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatAttached(
		ChatAttachment{ID: 7, Name: "shot.png", Size: 10, Done: 10, State: ChatAttachReady, Image: true, Thumb: chatFixtureShot(t, 0)},
		ChatAttachment{ID: 9, Name: "notes.md", Size: 10, Done: 10, State: ChatAttachReady},
	))
	p := m.Chats[m.Shown]
	for range 2 {
		r, ok := tt.Find(tx.ChatAttachRemove())
		if !ok {
			t.Fatalf("no remove button with %d left", len(p.Attachments))
		}
		// The picture's shows under the pointer, as it is over the card.
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Frame()
		tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		tt.Frame()
		// The app takes it out.
		p.Attachments = p.Attachments[1:]
		tt.Frame()
	}
	var ids []int
	for _, a := range chatActed(actions, DoChatAttachRemove) {
		if a.Session != m.Shown {
			t.Fatalf("removed from %q", a.Session)
		}
		ids = append(ids, a.Item)
	}
	if !slices.Equal(ids, []int{7, 9}) {
		t.Fatalf("removed %v", ids)
	}
}
