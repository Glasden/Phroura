package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestUploadInput(t *testing.T) {
	for _, tc := range []struct {
		paths []string
		want  []string
		ok    bool
	}{
		{[]string{"/home/u/a.png"}, []string{"/home/u/a.png "}, true},
		{[]string{"/中文/截图.png"}, []string{"/中文/截图.png "}, true},
		{[]string{"/a b"}, []string{"'/a b' "}, true},
		{[]string{"/a'b"}, []string{"'/a'\\''b' "}, true},
		{[]string{"/a\nb"}, nil, false},
		{[]string{"/a\x1bb"}, nil, false},
		{[]string{"/a\x00b"}, nil, false},
		{[]string{"relative"}, nil, false},
		// A paste each: Codex attaches an image only from a paste of its own.
		{[]string{"/a", "/b c"}, []string{"/a ", "'/b c' "}, true},
		// One bad path and none is written.
		{[]string{"/a", "relative"}, nil, false},
		{[]string{"/a;$()"}, []string{"'/a;$()' "}, true},
		{nil, nil, false},
	} {
		t.Run(fmt.Sprint(tc.paths), func(t *testing.T) {
			got, ok := uploadInput(tc.paths)
			if !slices.Equal(got, tc.want) || ok != tc.ok {
				t.Fatalf("%q %v", got, ok)
			}
		})
	}
}

type pasteFixture struct {
	*harness
	c       *connection
	tab     *terminalTab
	home    string
	pasted  []string
	targets []*terminal.Terminal
}

func newPasteFixture(t *testing.T) *pasteFixture {
	t.Helper()
	h := newHarness(t)
	c := permissionConnection(t, h)
	files, home := pickServer(t)
	c.files = files
	tab := &terminalTab{connection: c, term: &terminal.Terminal{}, id: "t_paste"}
	h.a.terminals["one"] = tab
	h.a.m.Mounted, h.a.m.Shown = []string{"one"}, "one"
	h.a.setTerminalFont = func(*terminal.Terminal, terminal.Font) {}
	f := &pasteFixture{harness: h, c: c, tab: tab, home: home}
	h.a.pasteText = func(term *terminal.Terminal, text string) {
		f.pasted = append(f.pasted, text)
		f.targets = append(f.targets, term)
	}
	h.a.now = func() time.Time { return time.Date(2026, 11, 4, 12, 34, 56, 0, time.UTC) }
	return f
}
func (f *pasteFixture) done(t *testing.T) {
	t.Helper()
	until(t, f.p.drain, func() bool { return len(f.a.pastes) == 0 && f.a.pasteRunning == nil })
}
func (f *pasteFixture) uploadPath(name string) string {
	return path.Join(f.home, proto.UploadsDir, "20261104", name)
}
func hasUploadNotice(a *App, text view.NoticeText) bool {
	for _, n := range a.m.Notices {
		if n.Text == text {
			return true
		}
	}
	return false
}
func pasteData(text string, png bool, files bool) transfer.Data {
	reps := []transfer.Representation{transfer.Bytes(transfer.Text, []byte(text))}
	if png {
		reps = append(reps, transfer.Bytes(transfer.PNG, []byte("png")))
	}
	if files {
		reps = append(reps, transfer.Bytes(transfer.FileList, []byte("file:///local/sentinel.txt")))
	}
	return transfer.New(transfer.NewItem(reps...))
}

func TestPasteContentPriority(t *testing.T) {
	for _, tc := range []struct {
		name, text        string
		png, files, taken bool
		uploaded          string
	}{
		{"files first", "text", true, true, true, "sentinel.txt"},
		{"text before image", "text", true, false, false, ""},
		{"image", "", true, false, true, "paste-123456.png"},
		{"whitespace", " \t\n", true, false, true, "paste-123456.png"},
		{"empty", "", false, false, false, ""},
		{"only whitespace", " \t", false, false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPasteFixture(t)
			f.p.localFiles = func(paths []string) ([]LocalFile, error) {
				if !reflect.DeepEqual(paths, []string{"/local/sentinel.txt"}) {
					t.Errorf("paths %v", paths)
				}
				return []LocalFile{localFile("sentinel.txt", "content")}, nil
			}
			if got := f.a.terminalPaste(f.tab, pasteData(tc.text, tc.png, tc.files)); got != tc.taken {
				t.Fatalf("taken %v", got)
			}
			f.done(t)
			if tc.uploaded != "" {
				if len(f.pasted) != 1 || !strings.Contains(f.pasted[0], tc.uploaded) {
					t.Fatalf("pasted %v", f.pasted)
				}
			} else if len(f.pasted) != 0 {
				t.Fatal(f.pasted)
			}
			// Typing once something went in: the text the terminal pastes, or
			// the uploaded paths (§6.31).
			noted := !(connectionSpawner{f.a, f.c}).LastInput("one").IsZero()
			if want := tc.uploaded != "" || !tc.taken && tc.text != ""; noted != want {
				t.Fatalf("input noted %v, want %v", noted, want)
			}
		})
	}
}

// A batch's paths come only once all are up, in its order, a paste each: Codex
// attaches an image only from a paste holding its path alone.
func TestPasteOfSeveralFiles(t *testing.T) {
	f := newPasteFixture(t)
	f.p.localFiles = func([]string) ([]LocalFile, error) {
		return []LocalFile{localFile("one.png", "1"), localFile("two words.png", "2")}, nil
	}
	f.a.pasteFiles(f.tab, []string{"/local/one.png", "/local/two words.png"})
	f.done(t)
	want := []string{f.uploadPath("one.png") + " ", shellQuote(f.uploadPath("two words.png")) + " "}
	if !slices.Equal(f.pasted, want) {
		t.Fatalf("pasted %q, want %q", f.pasted, want)
	}
}

// The session ends under the upload, its tab staying: the paste would go
// nowhere, so nothing stays on the server.
func TestPasteToAnEndedSession(t *testing.T) {
	f := newPasteFixture(t)
	f.p.localFiles = func([]string) ([]LocalFile, error) {
		f.a.m.Ended = map[string]bool{"one": true}
		return []LocalFile{localFile("one.png", "1")}, nil
	}
	f.a.pasteFiles(f.tab, []string{"/local/one.png"})
	f.done(t)
	if len(f.pasted) != 0 {
		t.Fatalf("pasted %q", f.pasted)
	}
	until(t, f.p.drain, func() bool {
		_, err := os.Stat(f.uploadPath("one.png"))
		return os.IsNotExist(err)
	})
}

func TestPasteOfflineConsumesFilesAndImages(t *testing.T) {
	f := newPasteFixture(t)
	f.c.cancel()
	if !f.a.terminalPaste(f.tab, pasteData("", true, false)) || !f.a.terminalPaste(f.tab, pasteData("text", false, true)) {
		t.Fatal("paste escaped to plugin")
	}
	if len(f.a.pastes) != 0 || !hasUploadNotice(f.a, view.NoticeUploadOffline) {
		t.Fatal("offline upload not rejected")
	}
}

func TestPasteQueuePreparationOrderAndTarget(t *testing.T) {
	f := newPasteFixture(t)
	gate := make(chan struct{})
	defer close(gate)
	f.p.localFiles = func(paths []string) ([]LocalFile, error) {
		if paths[0] == "first" {
			<-gate
		}
		return []LocalFile{localFile(paths[0]+".txt", paths[0])}, nil
	}
	f.a.pasteFiles(f.tab, []string{"first"})
	f.a.pasteFiles(f.tab, []string{"second"})
	until(t, f.p.drain, func() bool { return f.a.pastes[1].ready })
	if f.a.pasteRunning != nil {
		t.Fatal("second overtook preparation")
	}
	f.a.terminals["two"] = &terminalTab{connection: f.c, term: &terminal.Terminal{}}
	f.a.m.Shown = "two"
	// Release without closing twice at test cleanup.
	gate <- struct{}{}
	f.done(t)
	if len(f.pasted) != 2 || !strings.Contains(f.pasted[0], "first.txt") || !strings.Contains(f.pasted[1], "second.txt") || f.targets[0] != f.tab.term || f.targets[1] != f.tab.term {
		t.Fatal(f.pasted)
	}
}

func blockedPasteFile() (LocalFile, *blockingFile) {
	b := &blockingFile{release: make(chan struct{}), opened: make(chan struct{}), closed: make(chan struct{})}
	return LocalFile{Name: "slow.bin", Size: 10, Open: func() (io.ReadCloser, error) { close(b.opened); return b, nil }}, b
}
func waitPasteOpened(t *testing.T, f *pasteFixture, b *blockingFile) {
	t.Helper()
	until(t, f.p.drain, func() bool {
		select {
		case <-b.opened:
			return true
		default:
			return false
		}
	})
}

func TestPasteCancelAdvancesAndDetachCleans(t *testing.T) {
	for _, detach := range []bool{false, true} {
		t.Run(fmt.Sprint(detach), func(t *testing.T) {
			f := newPasteFixture(t)
			slow, b := blockedPasteFile()
			defer close(b.release)
			f.p.localFiles = func(paths []string) ([]LocalFile, error) {
				if paths[0] == "slow" {
					return []LocalFile{localFile("first.txt", "1"), slow}, nil
				}
				return []LocalFile{localFile("next.txt", "2")}, nil
			}
			f.a.pasteFiles(f.tab, []string{"slow"})
			waitPasteOpened(t, f, b)
			if detach {
				f.a.pasteFiles(f.tab, []string{"slow"})
				f.a.do(view.Action{Kind: view.DoDetach, Session: "one"})
			} else {
				f.a.pasteFiles(f.tab, []string{"next"})
				f.a.do(view.Action{Kind: view.DoUploadCancel})
			}
			f.done(t)
			for _, name := range []string{"first.txt", "slow.bin"} {
				if _, err := os.Stat(f.uploadPath(name)); !os.IsNotExist(err) {
					t.Fatalf("%s retained: %v", name, err)
				}
			}
			if detach && len(f.pasted) != 0 || !detach && (len(f.pasted) != 1 || !strings.Contains(f.pasted[0], "next.txt")) {
				t.Fatal(f.pasted)
			}
			if len(f.a.m.Notices) != 0 {
				t.Fatal(f.a.m.Notices)
			}
		})
	}
}

func TestPastePreparationFailuresAndConfirm(t *testing.T) {
	for _, tc := range []struct {
		name           string
		err            error
		large, confirm bool
		notice         view.NoticeText
		uploaded       bool
	}{
		{name: "folder", err: ErrLocalDirectory, notice: view.NoticeUploadFolder},
		{name: "read", err: errors.New("/private/local/sentinel.txt"), notice: view.NoticeUploadRead},
		{name: "decline", large: true},
		{name: "accept", large: true, confirm: true, uploaded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPasteFixture(t)
			var logs strings.Builder
			var mu sync.Mutex
			f.a.o.Logf = func(format string, args ...any) { mu.Lock(); defer mu.Unlock(); fmt.Fprintf(&logs, format, args...) }
			f.p.confirmUpload = tc.confirm
			f.p.localFiles = func([]string) ([]LocalFile, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				file := localFile("sentinel.txt", "x")
				if tc.large {
					file.Size = proto.PickConfirmBytes + 1
				}
				return []LocalFile{file}, nil
			}
			f.a.pasteFiles(f.tab, []string{"/private/local/sentinel.txt"})
			f.done(t)
			if tc.err != nil && !hasUploadNotice(f.a, tc.notice) {
				t.Fatal(f.a.m.Notices)
			}
			if tc.large && !reflect.DeepEqual(f.p.confirmAsked, []int64{proto.PickConfirmBytes + 1}) {
				t.Fatal(f.p.confirmAsked)
			}
			if (len(f.pasted) > 0) != tc.uploaded {
				t.Fatal(f.pasted)
			}
			if !tc.uploaded {
				if _, err := os.Stat(f.uploadPath("sentinel.txt")); !os.IsNotExist(err) {
					t.Fatal("uploaded rejected batch")
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(logs.String(), "sentinel") || strings.Contains(logs.String(), "/private") {
				t.Fatal("local path leaked")
			}
		})
	}
}

func TestPasteLocalReadAndUnsafeRemotePath(t *testing.T) {
	for _, unsafe := range []bool{false, true} {
		t.Run(fmt.Sprint(unsafe), func(t *testing.T) {
			f := newPasteFixture(t)
			name := "bad.txt"
			if unsafe {
				name = "bad\nname.txt"
			}
			f.p.localFiles = func([]string) ([]LocalFile, error) {
				file := localFile(name, "data")
				if !unsafe {
					file.Open = func() (io.ReadCloser, error) { return nil, errors.New("private filename") }
				}
				return []LocalFile{file}, nil
			}
			f.a.pasteFiles(f.tab, []string{"local"})
			f.done(t)
			notice := view.NoticeUploadRead
			if unsafe {
				notice = view.NoticeUploadPath
			}
			if !hasUploadNotice(f.a, notice) || len(f.pasted) != 0 {
				t.Fatal(f.a.m.Notices, f.pasted)
			}
			until(t, f.p.drain, func() bool { _, err := os.Stat(f.uploadPath(name)); return os.IsNotExist(err) })
		})
	}
}

func TestPasteCardDelayVisibilityAndQueue(t *testing.T) {
	f := newPasteFixture(t)
	slow, b := blockedPasteFile()
	defer close(b.release)
	f.p.localFiles = func(paths []string) ([]LocalFile, error) {
		if paths[0] == "slow" {
			return []LocalFile{slow}, nil
		}
		return []LocalFile{localFile("next.txt", "next")}, nil
	}
	f.a.pasteFiles(f.tab, []string{"slow"})
	waitPasteOpened(t, f, b)
	f.a.pasteFiles(f.tab, []string{"next"})
	if f.a.m.Upload != nil {
		t.Fatal("card before delay")
	}
	var timer *fakeTimer
	for _, tm := range f.timers {
		if tm.d == 300*time.Millisecond {
			timer = tm
		}
	}
	if timer == nil {
		t.Fatal("no card timer")
	}
	timer.fn()
	if card := f.a.m.Upload; card == nil || card.Session != "one" || card.Queued != 1 || len(card.Files) != 1 {
		t.Fatalf("card %+v", card)
	}
	f.a.m.Shown = "other"
	f.a.AfterFrame()
	if f.a.m.Upload != nil {
		t.Fatal("card followed other session")
	}
	f.a.m.Shown = "one"
	f.a.AfterFrame()
	if f.a.m.Upload == nil {
		t.Fatal("card not restored")
	}
	f.a.do(view.Action{Kind: view.DoUploadCancel})
	f.done(t)
	if f.a.m.Upload != nil {
		t.Fatal("card retained")
	}
}

func TestPasteDisconnectDropsAllOnce(t *testing.T) {
	f := newPasteFixture(t)
	slow, b := blockedPasteFile()
	defer close(b.release)
	f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{slow}, nil }
	f.a.pasteFiles(f.tab, []string{"slow"})
	waitPasteOpened(t, f, b)
	f.a.pasteFiles(f.tab, []string{"queued"})
	f.a.disconnect()
	f.done(t)
	f.a.disconnect()
	count := 0
	for _, n := range f.a.m.Notices {
		if n.Text == view.NoticeUploadOffline {
			count++
		}
	}
	if count != 1 || f.a.m.Upload != nil || len(f.pasted) != 0 {
		t.Fatalf("offline notices %d, pasted %v", count, f.pasted)
	}
}

func TestPasteClipboardImage(t *testing.T) {
	for _, have := range []bool{false, true} {
		t.Run(fmt.Sprint(have), func(t *testing.T) {
			f := newPasteFixture(t)
			f.p.clipboardImage = func() ([]byte, error) {
				if have {
					return []byte("png"), nil
				}
				return nil, errors.New("unavailable")
			}
			f.a.do(view.Action{Kind: view.DoUploadClipboardImage})
			f.done(t)
			if have {
				if len(f.pasted) != 1 || !strings.Contains(f.pasted[0], "paste-123456.png") {
					t.Fatal(f.pasted)
				}
			} else if !hasUploadNotice(f.a, view.NoticeUploadNoImage) {
				t.Fatal(f.a.m.Notices)
			}
		})
	}
}

func TestPasteDetachAfterTransferCleansLateSuccess(t *testing.T) {
	f := newPasteFixture(t)
	// Let the transfer finish without draining its UI completion. Detaching
	// now must remove its files instead of delivering a path to a closed tab.
	f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{localFile("late.txt", "late")}, nil }
	f.a.pasteFiles(f.tab, []string{"local"})
	until(t, f.p.drain, func() bool { return f.a.pasteRunning != nil })
	until(t, func() {}, func() bool {
		f.p.mu.Lock()
		defer f.p.mu.Unlock()
		// The upload posts one progress update and then its completion.
		return len(f.p.queue) >= 2
	})
	f.a.do(view.Action{Kind: view.DoDetach, Session: "one"})
	f.done(t)
	until(t, f.p.drain, func() bool { _, err := os.Stat(f.uploadPath("late.txt")); return os.IsNotExist(err) })
	if len(f.pasted) != 0 || len(f.a.m.Notices) != 0 {
		t.Fatal(f.pasted, f.a.m.Notices)
	}
}

func TestPasteGenericFailureNamesFirstFileOnlyInNotice(t *testing.T) {
	f := newPasteFixture(t)
	// A forbidden upload name fails in fsx before any local content opens.
	f.p.localFiles = func([]string) ([]LocalFile, error) { return []LocalFile{localFile("private/name.txt", "data")}, nil }
	var logs strings.Builder
	f.a.o.Logf = func(format string, args ...any) { fmt.Fprintf(&logs, format, args...) }
	f.a.pasteFiles(f.tab, []string{"/local/private/name.txt"})
	f.done(t)
	if len(f.a.m.Notices) != 1 || f.a.m.Notices[0].Text != view.NoticeUploadFailed || f.a.m.Notices[0].Arg != "private/name.txt" {
		t.Fatal(f.a.m.Notices)
	}
	if strings.Contains(logs.String(), "private") || strings.Contains(logs.String(), "/local") {
		t.Fatal("path leaked into log")
	}
}
