package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"phroura/internal/fsx"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

type chatAttachFixture struct {
	*pasteFixture
	cs *chatState
}

func newChatAttachFixture(t *testing.T) *chatAttachFixture {
	t.Helper()
	f := newPasteFixture(t)
	cs := f.a.newChat("one", proto.AgentClaude, chatRecord)
	cs.pane.On, cs.pane.Available = true, true
	return &chatAttachFixture{f, cs}
}

func (f *chatAttachFixture) settled(t *testing.T) {
	t.Helper()
	until(t, f.p.drain, func() bool {
		return !f.cs.attach.preparing && len(f.cs.attach.pending) == 0 && f.cs.attach.running == nil && !f.cs.attach.cleaning && len(f.cs.attach.deleting) == 0
	})
}

func chatDropFiles(a *App, paths ...string) {
	a.do(view.Action{Kind: view.DoChatAttachFiles, Session: "one", Files: &paths})
}

func TestChatAttachSources(t *testing.T) {
	for _, source := range []string{"dialog", "drop", "clipboard files", "clipboard image", "empty clipboard"} {
		t.Run(source, func(t *testing.T) {
			f := newChatAttachFixture(t)
			files := []LocalFile{localFile("one.txt", "hello")}
			f.p.chooseFiles = func(multiple bool, accept []string) ([]LocalFile, error) {
				if !multiple || len(accept) != 0 {
					t.Errorf("dialog options %v %v", multiple, accept)
				}
				return files, nil
			}
			f.p.localFiles = func(paths []string) ([]LocalFile, error) {
				if !slices.Equal(paths, []string{"/local/one.txt"}) {
					t.Errorf("paths %v", paths)
				}
				return files, nil
			}
			imageCalls := 0
			f.p.clipboardImage = func() ([]byte, error) { imageCalls++; return []byte("invalid png still uploads"), nil }
			wantName := "one.txt"
			switch source {
			case "dialog":
				f.a.do(view.Action{Kind: view.DoChatAttach, Session: "one"})
			case "drop":
				chatDropFiles(f.a, "/local/one.txt")
			case "clipboard files":
				f.p.clipboardFiles = func() ([]string, error) { return []string{"/local/one.txt"}, nil }
				f.a.do(view.Action{Kind: view.DoChatAttachPaste, Session: "one"})
			case "clipboard image":
				wantName = "paste-123456.png"
				f.a.do(view.Action{Kind: view.DoChatAttachPaste, Session: "one"})
			case "empty clipboard":
				wantName = ""
				f.p.clipboardImage = func() ([]byte, error) { return nil, nil }
				f.a.do(view.Action{Kind: view.DoChatAttachPaste, Session: "one"})
			}
			f.settled(t)
			cards := f.cs.pane.Attachments
			if wantName == "" {
				if len(cards) != 0 || len(f.a.m.Notices) != 0 {
					t.Fatalf("empty paste: %+v %+v", cards, f.a.m.Notices)
				}
				return
			}
			if len(cards) != 1 || cards[0].State != view.ChatAttachReady || cards[0].Name != wantName || cards[0].Done != cards[0].Size {
				t.Fatalf("cards %+v", cards)
			}
			if source == "clipboard files" && imageCalls != 0 {
				t.Fatal("clipboard image read before files")
			}
			data, err := os.ReadFile(f.uploadPath(wantName))
			if err != nil || len(data) == 0 {
				t.Fatalf("upload: %q %v", data, err)
			}
			if source == "clipboard image" && (!cards[0].Image || cards[0].Thumb != nil) {
				t.Fatalf("image card %+v", cards[0])
			}
		})
	}
}

func TestChatAttachThumbnail(t *testing.T) {
	f := newChatAttachFixture(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{imageFile("test.PNG", data.Bytes())}, nil }
	chatDropFiles(f.a, "image")
	f.settled(t)
	until(t, f.p.drain, func() bool { return f.cs.pane.Attachments[0].Thumb != nil })
	card := f.cs.pane.Attachments[0]
	if card.State != view.ChatAttachReady || !card.Image || card.Thumb == nil || card.Format != "png" {
		t.Fatalf("card %+v", card)
	}
	// Decoded whole, for the full-window view (ADR-0041), whose copy reads the
	// local file again.
	if w, h := card.Thumb.Size(); w != 16 || h != 16 {
		t.Fatalf("thumb %d×%d", w, h)
	}
	f.a.do(view.Action{Kind: view.DoChatAttachCopy, Session: "one", Item: card.ID})
	until(t, f.p.drain, func() bool {
		f.p.mu.Lock()
		defer f.p.mu.Unlock()
		return len(f.p.clipboardImages) == 1 && !f.a.copyingImage
	})
	f.p.mu.Lock()
	copied := f.p.clipboardImages[0]
	f.p.mu.Unlock()
	if !bytes.Equal(copied, data.Bytes()) {
		t.Fatal("copied something other than the attached file")
	}
	f.a.do(view.Action{Kind: view.DoChatAttachCopy, Session: "one", Item: card.ID + 1})
	f.p.drain()
	if f.a.copyingImage {
		t.Fatal("an unknown attachment started a copy")
	}
}

func TestChatAttachServer(t *testing.T) {
	f := newChatAttachFixture(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	const filename = "existing image.PNG"
	remote := path.Join(f.home, filename)
	if err := os.WriteFile(remote, data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	attach := func() view.ChatAttachment {
		t.Helper()
		f.a.do(view.Action{Kind: view.DoChatAttachServer, Session: "one", Path: remote})
		cards := f.cs.pane.Attachments
		if len(cards) != 1 || cards[0].State != view.ChatAttachUploading || !cards[0].Image || cards[0].Name != filename {
			t.Fatalf("initial cards %+v", cards)
		}
		// The ordinary transfer queue can run while the server read is in progress.
		f.a.chatAttachStart(f.cs)
		if f.cs.attach.running != nil {
			t.Fatal("started uploading the server file")
		}
		until(t, f.p.drain, func() bool { return f.cs.pane.Attachments[0].State != view.ChatAttachUploading })
		card := f.cs.pane.Attachments[0]
		if card.State != view.ChatAttachReady || card.Thumb == nil || card.Format != "png" || card.Size != int64(data.Len()) || card.Done != card.Size {
			t.Fatalf("finished card %+v", card)
		}
		if paths, ok := f.a.chatAttachPaths(f.cs); !ok || !slices.Equal(paths, []string{remote}) {
			t.Fatalf("send paths %v, ready %v", paths, ok)
		}
		return card
	}
	card := attach()
	f.a.do(view.Action{Kind: view.DoChatAttachCopy, Session: "one", Item: card.ID})
	until(t, f.p.drain, func() bool {
		f.p.mu.Lock()
		defer f.p.mu.Unlock()
		return len(f.p.clipboardImages) == 1 && !f.a.copyingImage
	})
	f.p.mu.Lock()
	copied := f.p.clipboardImages[0]
	f.p.mu.Unlock()
	if !bytes.Equal(copied, data.Bytes()) {
		t.Fatal("clipboard differs from server image")
	}
	wantKept := func() {
		t.Helper()
		if len(f.cs.pane.Attachments) != 0 || f.cs.attach.cleaning || len(f.cs.attach.deleting) > 0 {
			t.Fatal("removing card did not leave the server file out of upload cleanup")
		}
		if got, err := os.ReadFile(remote); err != nil || !bytes.Equal(got, data.Bytes()) {
			t.Fatalf("server image changed or disappeared: %v", err)
		}
	}
	f.a.do(view.Action{Kind: view.DoChatAttachRemove, Session: "one", Item: card.ID})
	wantKept()
	attach()
	f.a.chatDrop("one")
	wantKept()
}

func TestChatAttachServerRejectsInvalidPaths(t *testing.T) {
	f := newChatAttachFixture(t)
	server := &fileServer{}
	f.c.files = fileClient(t, server)
	for _, p := range []string{"relative.png", "/project/../image.png", "/project//image.png", "/image.png/", "/line\nbreak.png", "/bad\x00.png", "/bad\xff.png", "/doc.txt"} {
		f.a.do(view.Action{Kind: view.DoChatAttachServer, Session: "one", Path: p})
	}
	if len(f.cs.pane.Attachments) != 0 || server.opens.Load() != 0 {
		t.Fatalf("invalid paths were attached: %+v", f.cs.pane.Attachments)
	}
	f.cs.pane.Attachments = make([]view.ChatAttachment, view.ChatAttachMost)
	f.a.do(view.Action{Kind: view.DoChatAttachServer, Session: "one", Path: "/image.png"})
	if len(f.cs.pane.Attachments) != view.ChatAttachMost || server.opens.Load() != 0 {
		t.Fatalf("attachment limit exceeded: %+v", f.cs.pane.Attachments)
	}
}

func TestChatAttachServerSharesLimitWithLocalFiles(t *testing.T) {
	f := newChatAttachFixture(t)
	f.cs.pane.Attachments = make([]view.ChatAttachment, view.ChatAttachMost-1)
	started, finish := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(finish) })
	defer release()
	f.p.chooseFiles = func(bool, []string) ([]LocalFile, error) {
		close(started)
		<-finish
		return []LocalFile{localFile("pending.txt", "data")}, nil
	}
	f.a.do(view.Action{Kind: view.DoChatAttach, Session: "one"})
	until(t, f.p.drain, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	f.a.do(view.Action{Kind: view.DoChatAttachServer, Session: "one", Path: "/missing.png"})
	release()
	f.settled(t)
	if len(f.cs.pane.Attachments) != view.ChatAttachMost || !hasUploadNotice(f.a, view.NoticeChatAttachMost) {
		t.Fatalf("attachment limit was not enforced when the chooser returned: %d cards", len(f.cs.pane.Attachments))
	}
}

func TestChatAttachServerReadFailures(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/missing.png", "/invalid.png", "/large.png"} {
		t.Run(p, func(t *testing.T) {
			f := newChatAttachFixture(t)
			server := &fileServer{data: map[string][]byte{
				"/invalid.png": []byte("not an image"), "/large.png": data.Bytes(),
			}, sizes: map[string]int64{"/large.png": imageLimit + 1}}
			server.missing.Store(p == "/missing.png")
			f.c.files = fileClient(t, server)
			f.a.do(view.Action{Kind: view.DoChatAttachServer, Session: "one", Path: p})
			if len(f.cs.pane.Attachments) != 1 {
				t.Fatal("attachment card was not created")
			}
			until(t, f.p.drain, func() bool { return f.cs.pane.Attachments[0].State != view.ChatAttachUploading })
			if card := f.cs.pane.Attachments[0]; card.State != view.ChatAttachFailed || card.Thumb != nil {
				t.Fatalf("card %+v", card)
			}
			if paths, ok := f.a.chatAttachPaths(f.cs); ok || paths != nil {
				t.Fatalf("failed file became sendable: %v, %v", paths, ok)
			}
		})
	}
}

// Hold only SFTP: the local preview must arrive while its upload is waiting,
// and an upload failure must preserve that same preview.
func TestChatAttachThumbnailWhileUploadingAndAfterFailure(t *testing.T) {
	f := newChatAttachFixture(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	files := fsx.New(nil, fsx.Options{Dial: func(ctx context.Context) (*sftp.Client, func(), error) {
		select {
		case <-gate:
			return nil, nil, errors.New("upload failed")
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}})
	t.Cleanup(func() { _ = files.Close() })
	f.c.files = files
	f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{imageFile("test.png", data.Bytes())}, nil }
	chatDropFiles(f.a, "image")
	until(t, f.p.drain, func() bool { return len(f.cs.pane.Attachments) == 1 && f.cs.pane.Attachments[0].Thumb != nil })
	card := f.cs.pane.Attachments[0]
	if card.State != view.ChatAttachUploading || f.cs.attach.running == nil {
		t.Fatalf("preview waited for upload: %+v", card)
	}
	release()
	f.settled(t)
	cardAfter := f.cs.pane.Attachments[0]
	if cardAfter.State != view.ChatAttachFailed || cardAfter.Thumb != card.Thumb {
		t.Fatalf("failed upload lost preview: %+v", cardAfter)
	}
}

// Hold only local decoding: the transfer can fail and release its slot first.
// Results published after removing a card or dropping its Chat are discarded.
func TestChatAttachLateThumbnail(t *testing.T) {
	for _, outcome := range []string{"failed", "removed", "dropped"} {
		t.Run(outcome, func(t *testing.T) {
			f := newChatAttachFixture(t)
			var data bytes.Buffer
			if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
				t.Fatal(err)
			}
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			files := fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) { return nil, nil, errors.New("upload failed") }})
			t.Cleanup(func() { _ = files.Close() })
			f.c.files = files
			f.p.localFiles = func([]string) ([]LocalFile, error) {
				return []LocalFile{{Name: "late.png", Size: int64(data.Len()), Open: func() (io.ReadCloser, error) {
					<-gate
					return io.NopCloser(bytes.NewReader(data.Bytes())), nil
				}}}, nil
			}
			chatDropFiles(f.a, "image")
			f.settled(t)
			card := &f.cs.pane.Attachments[0]
			if card.State != view.ChatAttachFailed || card.Thumb != nil {
				t.Fatalf("upload waited for decoding: %+v", card)
			}
			switch outcome {
			case "removed":
				f.a.chatAttachRemove("one", card.ID)
			case "dropped":
				f.a.chatDrop("one")
			}
			release()
			f.a.workers.Wait()
			f.p.drain()
			if outcome == "failed" {
				if card.Thumb == nil {
					t.Fatal("failed card rejected a late thumbnail")
				}
			} else if len(f.cs.pane.Attachments) != 0 || card.Thumb != nil {
				t.Fatal("removed card accepted a late thumbnail")
			}
		})
	}
}

func TestChatAttachLimitsAndConfirmation(t *testing.T) {
	t.Run("limit", func(t *testing.T) {
		f := newChatAttachFixture(t)
		f.p.localFiles = func([]string) ([]LocalFile, error) {
			var out []LocalFile
			for i := 0; i < view.ChatAttachMost+2; i++ {
				out = append(out, localFile(fmt.Sprintf("file-%d.txt", i), "x"))
			}
			return out, nil
		}
		chatDropFiles(f.a, "batch")
		f.settled(t)
		if len(f.cs.pane.Attachments) != view.ChatAttachMost {
			t.Fatalf("cards %d", len(f.cs.pane.Attachments))
		}
		notices := f.a.m.Notices
		if len(notices) != 1 || notices[0].Text != view.NoticeChatAttachMost || notices[0].Count != view.ChatAttachMost {
			t.Fatalf("notices %+v", notices)
		}
		chatDropFiles(f.a, "more")
		f.settled(t)
		if len(f.cs.pane.Attachments) != view.ChatAttachMost {
			t.Fatal("limit exceeded")
		}
	})
	for _, confirm := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirm-%v", confirm), func(t *testing.T) {
			f := newChatAttachFixture(t)
			file := localFile("large.txt", "x")
			file.Size = proto.PickConfirmBytes + 1
			f.p.confirmUpload = confirm
			f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{file}, nil }
			chatDropFiles(f.a, "large")
			f.settled(t)
			f.p.mu.Lock()
			asked := slices.Clone(f.p.confirmAsked)
			f.p.mu.Unlock()
			if !slices.Equal(asked, []int64{file.Size}) {
				t.Fatalf("confirmation %v", asked)
			}
			want := 0
			if confirm {
				want = 1
			}
			if len(f.cs.pane.Attachments) != want {
				t.Fatalf("cards %+v", f.cs.pane.Attachments)
			}
		})
	}
}

func TestChatAttachPreparationAndUploadFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		notice view.NoticeText
	}{
		{"folder", ErrLocalDirectory, view.NoticeUploadFolder},
		{"read", errors.New("private local path"), view.NoticeUploadRead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newChatAttachFixture(t)
			var logs strings.Builder
			f.a.o.Logf = func(format string, args ...any) { fmt.Fprintf(&logs, format, args...) }
			f.p.localFiles = func([]string) ([]LocalFile, error) { return nil, tc.err }
			chatDropFiles(f.a, "x")
			f.settled(t)
			if len(f.cs.pane.Attachments) != 0 || !hasUploadNotice(f.a, tc.notice) {
				t.Fatalf("cards %+v notices %+v", f.cs.pane.Attachments, f.a.m.Notices)
			}
			if strings.Contains(logs.String(), "private local path") {
				t.Fatal("local error leaked")
			}
		})
	}
	t.Run("upload", func(t *testing.T) {
		f := newChatAttachFixture(t)
		f.p.localFiles = func([]string) ([]LocalFile, error) {
			return []LocalFile{{Name: "broken.txt", Size: 10, Open: func() (io.ReadCloser, error) { return nil, errors.New("private") }}}, nil
		}
		chatDropFiles(f.a, "broken")
		f.settled(t)
		if len(f.cs.pane.Attachments) != 1 || f.cs.pane.Attachments[0].State != view.ChatAttachFailed {
			t.Fatal(f.cs.pane.Attachments)
		}
		if _, err := os.Stat(f.uploadPath("broken.txt")); !os.IsNotExist(err) {
			t.Fatalf("partial upload retained: %v", err)
		}
	})
}

func TestChatAttachOffline(t *testing.T) {
	for _, change := range []string{"no chat", "not shown", "no connection", "no files", "disconnected"} {
		t.Run(change, func(t *testing.T) {
			f := newChatAttachFixture(t)
			switch change {
			case "no chat":
				f.a.chatDrop("one")
			case "not shown":
				f.cs.pane.On = false
			case "no connection":
				f.a.current = nil
			case "no files":
				f.c.files = nil
			case "disconnected":
				f.c.cancel()
			}
			chatDropFiles(f.a, "x")
			if len(f.cs.pane.Attachments) != 0 || !hasUploadNotice(f.a, view.NoticeUploadOffline) {
				t.Fatal(f.a.m.Notices)
			}
		})
	}
}

func TestChatAttachRemoveAndDrop(t *testing.T) {
	for _, drop := range []bool{false, true} {
		t.Run(fmt.Sprintf("drop-%v", drop), func(t *testing.T) {
			f := newChatAttachFixture(t)
			f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{localFile("ready.txt", "ready")}, nil }
			chatDropFiles(f.a, "ready")
			f.settled(t)
			readyID := f.cs.pane.Attachments[0].ID
			slow, b := blockedPasteFile()
			defer close(b.release)
			f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{slow, localFile("queued.txt", "queued")}, nil }
			chatDropFiles(f.a, "slow")
			waitPasteOpened(t, f.pasteFixture, b)
			slowID := f.cs.pane.Attachments[1].ID
			if drop {
				f.a.chatDrop("one")
			} else {
				f.a.do(view.Action{Kind: view.DoChatAttachRemove, Session: "one", Item: readyID})
				f.a.do(view.Action{Kind: view.DoChatAttachRemove, Session: "one", Item: slowID})
				if len(f.cs.pane.Attachments) != 1 || f.cs.pane.Attachments[0].Name != "queued.txt" {
					t.Fatal(f.cs.pane.Attachments)
				}
			}
			until(t, f.p.drain, func() bool {
				select {
				case <-b.closed:
				default:
					return false
				}
				_, err := os.Stat(f.uploadPath("ready.txt"))
				return os.IsNotExist(err) && f.cs.attach.running == nil && !f.cs.attach.cleaning && len(f.cs.attach.deleting) == 0
			})
			if _, err := os.Stat(f.uploadPath("slow.bin")); !os.IsNotExist(err) {
				t.Fatalf("partial retained %v", err)
			}
			if drop {
				if f.a.chats["one"] != nil || len(f.cs.pane.Attachments) != 0 {
					t.Fatal("chat retained")
				}
				if _, err := os.Stat(f.uploadPath("queued.txt")); !os.IsNotExist(err) {
					t.Fatal("queued upload started after drop")
				}
			} else if f.cs.pane.Attachments[0].State != view.ChatAttachReady {
				t.Fatal(f.cs.pane.Attachments)
			}
		})
	}
}

func TestChatAttachDisconnectFailsActiveAndQueued(t *testing.T) {
	f := newChatAttachFixture(t)
	slow, b := blockedPasteFile()
	defer close(b.release)
	f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{slow, localFile("queued.txt", "x")}, nil }
	chatDropFiles(f.a, "slow")
	waitPasteOpened(t, f.pasteFixture, b)
	f.c.cancel()
	f.settled(t)
	if len(f.cs.pane.Attachments) != 2 {
		t.Fatal(f.cs.pane.Attachments)
	}
	for _, card := range f.cs.pane.Attachments {
		if card.State != view.ChatAttachFailed {
			t.Fatal(f.cs.pane.Attachments)
		}
	}
}

func TestChatAttachPreparationFollowsRenameAndRejectsLostChat(t *testing.T) {
	for _, change := range []string{"rename", "drop", "disconnect", "hide"} {
		t.Run(change, func(t *testing.T) {
			f := newChatAttachFixture(t)
			gate := make(chan struct{})
			started := make(chan struct{})
			f.p.localFiles = func([]string) ([]LocalFile, error) {
				close(started)
				<-gate
				return []LocalFile{localFile("late.txt", "x")}, nil
			}
			chatDropFiles(f.a, "late")
			<-started
			switch change {
			case "rename":
				f.a.chatRename("one", "renamed")
			case "drop":
				f.a.chatDrop("one")
			case "disconnect":
				f.c.cancel()
			case "hide":
				f.cs.pane.On = false
			}
			close(gate)
			f.settled(t)
			if change == "rename" || change == "hide" {
				if hasUploadNotice(f.a, view.NoticeUploadOffline) {
					t.Fatal("switching Chat to terminal rejected pending files")
				}
				if len(f.cs.pane.Attachments) != 1 || f.cs.pane.Attachments[0].State != view.ChatAttachReady {
					t.Fatal(f.cs.pane.Attachments)
				}
				f.a.chatForget(f.cs)
				if len(f.cs.pane.Attachments) != 1 {
					t.Fatal("record change lost attachments")
				}
			} else if len(f.cs.pane.Attachments) != 0 {
				t.Fatal("late files added to vanished chat")
			}
		})
	}
}

func TestChatAttachPreparationOrder(t *testing.T) {
	f := newChatAttachFixture(t)
	gate := make(chan struct{})
	f.p.localFiles = func(paths []string) ([]LocalFile, error) {
		if paths[0] == "one" {
			<-gate
		}
		return []LocalFile{localFile(paths[0]+".txt", paths[0])}, nil
	}
	chatDropFiles(f.a, "one")
	chatDropFiles(f.a, "two")
	close(gate)
	f.settled(t)
	if len(f.cs.pane.Attachments) != 2 || f.cs.pane.Attachments[0].Name != "one.txt" || f.cs.pane.Attachments[1].Name != "two.txt" {
		t.Fatal(f.cs.pane.Attachments)
	}
}

func chatReadyAttachments(h *chatHarness, paths ...string) {
	cs := h.a.chats["one"]
	cs.attach.files = map[int]*chatAttachFile{}
	for _, p := range paths {
		cs.attach.next++
		id := cs.attach.next
		ctx, cancel := context.WithCancel(h.c.ctx)
		cs.attach.files[id] = &chatAttachFile{id: id, c: h.c, host: h.a.o.Host, ctx: ctx, cancel: cancel, uploaded: proto.PickedFile{Path: p}}
		cs.pane.Attachments = append(cs.pane.Attachments, view.ChatAttachment{ID: id, Name: "attachment", State: view.ChatAttachReady})
	}
	cs.attach.revision++
}

func bracketed(text string) string { return "\x1b[200~" + text + "\x1b[201~" }

func TestChatAttachSendOrder(t *testing.T) {
	for _, text := range []string{"body", ""} {
		t.Run(fmt.Sprintf("body-%v", text != ""), func(t *testing.T) {
			h, pane, ct := chatSending(t)
			paths := []string{"/uploads/one.txt", "/uploads/two words.txt"}
			chatReadyAttachments(h, paths...)
			h.sendViaServe(t, pane, text, false)
			got := h.f.sendCalls()
			if len(got) != 1 || !slices.Equal(got[0].Attachments, paths) || got[0].Text != text {
				t.Fatalf("sends %+v", got)
			}
			if pane.Draft != "" || pane.Sent != 1 || len(pane.Attachments) != 0 || ct.input() != "" {
				t.Fatalf("draft %q, sent %d, attachments %+v, terminal %q", pane.Draft, pane.Sent, pane.Attachments, ct.input())
			}
		})
	}
}

// TestChatAttachNeedsText: attachments alone don't go to an agent that sends nothing
// for them (ADR-0063): nothing is checked or pasted, and the box keeps them.
func TestChatAttachNeedsText(t *testing.T) {
	h, pane, ct := chatPTYSending(t)
	chatReadyAttachments(h, "/uploads/shot.png")
	h.a.chatSend("one", " ", false)
	h.p.drain()
	h.a.AfterFrame()
	if ct.input() != "" || len(pane.Attachments) != 1 || pane.Sent != 0 || len(h.f.readyChecks()) != 0 || len(h.f.sendCalls()) != 0 {
		t.Fatal("attachments alone went to agy")
	}
}

func TestChatAttachSendRequiresReadyAndSameHost(t *testing.T) {
	for _, mode := range []string{"uploading", "failed", "other host", "invalid path"} {
		t.Run(mode, func(t *testing.T) {
			h, pane, ct := chatSending(t)
			chatReadyAttachments(h, "/uploads/one.txt")
			cs := h.a.chats["one"]
			switch mode {
			case "uploading":
				pane.Attachments[0].State = view.ChatAttachUploading
			case "failed":
				pane.Attachments[0].State = view.ChatAttachFailed
			case "other host":
				cs.attach.files[1].host = "other"
			case "invalid path":
				cs.attach.files[1].uploaded.Path = "relative"
			}
			pane.Draft = "body"
			h.a.chatSend("one", "body", false)
			h.p.drain()
			h.a.AfterFrame()
			if ct.input() != "" || pane.Draft != "body" || len(pane.Attachments) != 1 || pane.Sent != 0 || len(h.f.sendCalls()) != 0 {
				t.Fatal("blocked attachment changed send")
			}
			if mode == "other host" && pane.Attachments[0].State != view.ChatAttachFailed {
				t.Fatal("foreign host path remains ready")
			}
			if mode == "invalid path" && pane.Send != view.ChatSendFailed {
				t.Fatal("invalid path not reported")
			}
		})
	}
}

func TestChatAttachCommandLeavesAttachments(t *testing.T) {
	h, pane, ct := chatSending(t)
	chatReadyAttachments(h, "/uploads/one.txt")
	pane.Attachments[0].State = view.ChatAttachFailed
	pane.Draft = "draft"
	h.command(t, "/model sonnet")
	if ct.input() != "" {
		t.Fatal("model command reached the PTY")
	}
	if len(pane.Attachments) != 1 || pane.Draft != "draft" || pane.Sent != 0 {
		t.Fatal("command changed composer")
	}
}

func TestChatAttachSendAfterReconnect(t *testing.T) {
	h, pane, ct := chatSending(t)
	chatReadyAttachments(h, "/uploads/one.txt")
	h.c.cancel()
	ctx, cancel := context.WithCancel(h.a.ctx)
	c := &connection{ctx: ctx, cancel: cancel}
	defer cancel()
	h.a.current = c
	h.a.setup.c = c
	h.a.connections = append(h.a.connections, c)
	h.a.startServe(c, "/helper")
	until(t, h.p.drain, func() bool { return c.chatQueue != nil })
	h.c = c
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "one", ID: "$1"}}})
	h.setupReport(proto.SetupOK)
	h.status(proto.StateIdle)
	cs := h.a.chats["one"]
	if block := h.a.chatSendBlock("one", cs); block != view.ChatSendReady {
		t.Fatalf("reconnected send blocked: %v, available %v, setup %v, status %+v", block, cs.pane.Available, h.a.chatSetup(cs), h.a.statuses["one"])
	}
	if paths, ok := h.a.chatAttachPaths(cs); !ok || len(paths) != 1 {
		t.Fatalf("reconnected attachments: %+v", cs.pane.Attachments)
	}
	h.sendViaServe(t, pane, "", false)
	if got := h.f.sendCalls(); len(got) != 1 || !slices.Equal(got[0].Attachments, []string{"/uploads/one.txt"}) || ct.input() != "" {
		t.Fatalf("sends %+v, terminal input %q", got, ct.input())
	}
}

func TestChatAttachSentFilesRemainOnServer(t *testing.T) {
	h, pane, _ := chatSending(t)
	files, home := pickServer(t)
	h.c.files = files
	h.a.now = func() time.Time { return time.Date(2026, 11, 4, 12, 34, 56, 0, time.UTC) }
	h.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{localFile("sent.txt", "keep")}, nil }
	chatDropFiles(h.a, "sent")
	until(t, h.p.drain, func() bool { return len(pane.Attachments) == 1 && pane.Attachments[0].State == view.ChatAttachReady })
	remote := h.a.chats["one"].attach.files[pane.Attachments[0].ID].uploaded.Path
	if !strings.HasPrefix(remote, home) {
		t.Fatal("unexpected upload destination")
	}
	h.sendViaServe(t, pane, "", false)
	h.a.chatDrop("one")
	data, err := os.ReadFile(remote)
	if err != nil || string(data) != "keep" {
		t.Fatalf("sent upload removed: %q %v", data, err)
	}
}

// TestChatSendImageOnlyUsesServe: an image alone goes to Claude by serve, which pastes it
// and waits for its placeholder (ADR-0042, protocol §6.20).
func TestChatSendImageOnlyUsesServe(t *testing.T) {
	h, pane, ct := chatSending(t)
	chatReadyAttachments(h, "/uploads/a.webp")
	h.sendViaServe(t, pane, "", false)
	got := h.f.sendCalls()
	if len(got) != 1 || got[0].Text != "" || !slices.Equal(got[0].Attachments, []string{"/uploads/a.webp"}) {
		t.Fatalf("sends %+v", got)
	}
	if pane.Sending || pane.Sent != 1 || len(pane.Attachments) != 0 || len(h.f.readyChecks()) != 0 || ct.input() != "" {
		t.Fatalf("sending %v, sent %d, attachments %+v, ready calls %v, terminal %q",
			pane.Sending, pane.Sent, pane.Attachments, h.f.readyChecks(), ct.input())
	}
}
