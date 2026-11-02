package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"phroura/internal/fsx"
	"phroura/internal/ui/view"
)

func savedNames(p *fakePlatform) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.saveNames...)
}
func revealedFiles(p *fakePlatform) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.revealed...)
}

func TestDownloadCancelAndValidation(t *testing.T) {
	a, p, _ := fileApp(t, &fileServer{})
	for _, path := range []string{"", "relative", "/nul\x00"} {
		a.downloadFile(path)
	}
	if len(savedNames(p)) != 0 || len(a.m.Notices) != 0 {
		t.Fatal("invalid path reached dialog")
	}
	a.downloadFile("/CON.txt")
	until(t, p.drain, func() bool { return len(savedNames(p)) == 1 })
	a.workers.Wait()
	p.drain()
	if len(a.m.Notices) != 0 || savedNames(p)[0] != "_CON.txt" {
		t.Fatalf("canceled download: notices=%+v, names=%v", a.m.Notices, savedNames(p))
	}
}

func TestDownloadSuccessNoticesAndReveal(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/a": []byte("saved content")}, gate: gate, entered: make(chan struct{}, 1)})
	destination := filepath.Join(t.TempDir(), "copy")
	p.savePath = destination
	// Image tabs keep their server path in fileTab.file too.
	tab := &fileTab{rightTabState: rightTabState{id: "image", owner: "one"}, file: &view.File{Path: "/a"}, image: &view.Image{Path: "/a"}}
	_ = a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabImage, Image: tab.image})
	a.do(view.Action{Kind: view.DoFileDownload, Tab: tab.id})
	until(t, p.drain, func() bool { return len(a.m.Notices) == 1 })
	first := a.m.Notices[0]
	if first.Text != view.NoticeDownloading || first.Level != view.NoticeInfo || first.Arg != "a" || first.Key == "" {
		t.Fatalf("first notice %+v", first)
	}
	a.do(view.Action{Kind: view.DoRevealDownload, Path: destination})
	release()
	until(t, p.drain, func() bool { return len(a.m.Notices) == 2 })
	last := a.m.Notices[1]
	if last.Text != view.NoticeDownloaded || last.Key != first.Key || last.Arg != destination || last.Level != view.NoticeInfo {
		t.Fatalf("success notice %+v", last)
	}
	if len(revealedFiles(p)) != 0 {
		t.Fatal("revealed an uncompleted save")
	}
	if b, err := os.ReadFile(destination); err != nil || string(b) != "saved content" {
		t.Fatalf("saved %q, %v", b, err)
	}
	a.do(view.Action{Kind: view.DoRevealDownload, Path: destination + "x"})
	a.do(view.Action{Kind: view.DoRevealDownload, Path: destination})
	until(t, p.drain, func() bool { return len(revealedFiles(p)) == 1 })
	if revealedFiles(p)[0] != destination {
		t.Fatal("wrong reveal")
	}
	a.Shutdown()
	a.do(view.Action{Kind: view.DoRevealDownload, Path: destination})
}

func TestDownloadFailuresAndKeys(t *testing.T) {
	for _, failure := range []string{"missing", "dialog", "disconnected", "no-sftp", "unsupported-sftp", "rename"} {
		t.Run(failure, func(t *testing.T) {
			a, p, c := fileApp(t, &fileServer{})
			dir := t.TempDir()
			p.savePath = filepath.Join(dir, "copy")
			serverPath := "/missing"
			switch failure {
			case "dialog":
				p.saveErr = errors.New("PRIVATE DIALOG ERROR")
			case "disconnected":
				a.current = nil
			case "no-sftp":
				c.files = nil
			case "unsupported-sftp":
				c.files = fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) { return nil, nil, fsx.ErrNoSFTP }})
			case "rename":
				serverPath = "/a"
				if err := os.Mkdir(p.savePath, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			var logs strings.Builder
			var mu sync.Mutex
			a.o.Logf = func(format string, args ...any) { mu.Lock(); defer mu.Unlock(); fmt.Fprintf(&logs, format, args...) }
			browse := &browseTab{rightTabState: rightTabState{id: "b", owner: "one"}, browse: &view.Browse{Dir: "/"}}
			_ = a.registerRightTab(browse, view.RightTab{ID: "b", Kind: view.TabBrowse, Browse: browse.browse})
			a.do(view.Action{Kind: view.DoDownload, Tab: "b", Path: serverPath})
			until(t, p.drain, func() bool {
				return len(a.m.Notices) > 0 && a.m.Notices[len(a.m.Notices)-1].Text == view.NoticeDownloadFailed
			})
			n := a.m.Notices[len(a.m.Notices)-1]
			if n.Level != view.NoticeError || n.Key == "" {
				t.Fatalf("failure %+v", n)
			}
			if len(a.m.Notices) == 2 && a.m.Notices[0].Key != n.Key {
				t.Fatal("failure key changed")
			}
			entries, err := os.ReadDir(dir)
			want := 0
			if failure == "rename" {
				want = 1
			}
			if err != nil || len(entries) != want {
				t.Fatalf("temporary file survived: %v, %v", entries, err)
			}
			if len(a.downloads) != 0 {
				t.Fatal("failed path became revealable")
			}
			mu.Lock()
			private := strings.Contains(logs.String(), "PRIVATE")
			mu.Unlock()
			if private {
				t.Fatal("logged private error content")
			}
			previousCount := len(a.m.Notices)
			a.downloadFile("/missing")
			until(t, p.drain, func() bool { return len(a.m.Notices) > previousCount })
			if a.m.Notices[len(a.m.Notices)-1].Key == n.Key {
				t.Fatal("downloads share keys")
			}
		})
	}
}

func TestDownloadDisconnectDuringTransfer(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	reached := make(chan struct{}, 1)
	a, p, c := fileApp(t, &fileServer{gate: gate, entered: reached})
	dir := t.TempDir()
	p.savePath = filepath.Join(dir, "copy")
	a.downloadFile("/a")
	until(t, p.drain, func() bool {
		select {
		case <-reached:
			return true
		default:
			return false
		}
	})
	a.retire(c)
	until(t, p.drain, func() bool { return len(a.m.Notices) == 2 })
	if a.m.Notices[0].Text != view.NoticeDownloading || a.m.Notices[1].Text != view.NoticeDownloadFailed || a.m.Notices[0].Key != a.m.Notices[1].Key {
		t.Fatalf("disconnect notices: %+v", a.m.Notices)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("interrupted download left temporary file: %v, %v", entries, err)
	}
}

// A download that stops moving, as an open that blocks on a FIFO swapped
// in after the check, is given up rather than held forever.
func TestDownloadStall(t *testing.T) {
	stall := downloadStall
	downloadStall = 100 * time.Millisecond
	t.Cleanup(func() { downloadStall = stall })
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/fifo": []byte("never")}, gate: gate, entered: make(chan struct{}, 1)})
	dir := t.TempDir()
	p.savePath = filepath.Join(dir, "copy")
	a.downloadFile("/fifo")
	until(t, p.drain, func() bool { return len(a.m.Notices) == 2 })
	if n := a.m.Notices[1]; n.Text != view.NoticeDownloadFailed || n.Level != view.NoticeError {
		t.Fatalf("notice %+v", n)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}
