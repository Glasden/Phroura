package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/pkg/sftp"

	"phroura/internal/chana"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// pickServer is an SFTP server on a temporary directory, the server's home.
func pickServer(t *testing.T) (*fsx.Client, string) {
	t.Helper()
	home := t.TempDir()
	c := fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
		cc, peer := net.Pipe()
		srv, err := sftp.NewServer(peer, sftp.WithServerWorkingDirectory(home))
		if err != nil {
			return nil, nil, err
		}
		go func() { defer peer.Close(); _ = srv.Serve() }()
		sc, err := fsx.NewClientPipe(cc, cc)
		return sc, func() { cc.Close(); sc.Close() }, err
	}})
	t.Cleanup(func() { _ = c.Close() })
	return c, home
}

func localFile(name, data string) LocalFile {
	return LocalFile{Name: name, Size: int64(len(data)), Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(data)), nil }}
}

// pickRequest presents a file request whose Submit records what the app
// submits and closes the card, as the channel does.
type pickRequest struct {
	chana.PendingRequest
	mu        sync.Mutex
	submitted []any
	finish    func(chana.Resolution)
}

func (r *pickRequest) inputs() []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]any(nil), r.submitted...)
}

func presentPick(t *testing.T, h *harness, c *connection, id string, params proto.FilePickParams) *pickRequest {
	t.Helper()
	base, finish := testPermission(t, h, id, "ph-app-1")
	pr := &pickRequest{finish: finish}
	base.Kind, base.Method, base.Target, base.GrantKey = proto.RequestInput, proto.MethodFilePick, params.Why, ""
	base.Params, _ = json.Marshal(params)
	base.Submit = func(input any) bool {
		select {
		case <-base.Closed:
			return false
		default:
		}
		pr.mu.Lock()
		pr.submitted = append(pr.submitted, input)
		pr.mu.Unlock()
		finish(chana.Resolution{Decision: chana.Allow})
		return true
	}
	pr.PendingRequest = base
	h.a.presentRequest(c, base)
	until(t, h.p.drain, func() bool { return h.a.pendingPick(id) != nil })
	return pr
}

func lastActivity(a *App) view.Activity { return a.m.Activity[len(a.m.Activity)-1] }

func TestPickUploadsWhatTheUserChose(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	files, home := pickServer(t)
	c.files = files
	dest := path.Join(home, "assets")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(dest, "design.png"), []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.chooseFiles = func(multiple bool, accept []string) ([]LocalFile, error) {
		if !multiple || len(accept) != 1 || accept[0] != ".png" {
			t.Errorf("dialog asked for %v %v", multiple, accept)
		}
		return []LocalFile{localFile("design.png", "mine"), localFile("notes.txt", "hello")}, nil
	}
	r := presentPick(t, h, c, "rq_pick", proto.FilePickParams{Why: "the mockup", Multiple: true, Accept: []string{".png"}, Dest: dest})
	if pick := a.pendingPick(r.ID); pick.Why != "the mockup" || !pick.Multiple {
		t.Fatalf("card %+v", pick)
	}
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID}) // one dialog at a time
	until(t, p.drain, func() bool { return len(r.inputs()) > 0 })
	res, ok := r.inputs()[0].(proto.FilePickResult)
	if !ok || res.RequestID != r.ID || len(res.Files) != 2 {
		t.Fatalf("submitted %#v", r.inputs()[0])
	}
	if f := res.Files[0]; f.Name != "design-1.png" || f.Path != path.Join(dest, "design-1.png") || f.Size != 4 {
		t.Fatalf("first file %+v", f)
	}
	if got, _ := os.ReadFile(path.Join(dest, "design.png")); string(got) != "theirs" {
		t.Fatal("overwrote the server's file")
	}
	if got, _ := os.ReadFile(path.Join(dest, "notes.txt")); string(got) != "hello" {
		t.Fatalf("notes %q", got)
	}
	if len(p.chooseAsked) != 1 || len(p.confirmAsked) != 0 {
		t.Fatalf("dialogs %v, confirmations %v", p.chooseAsked, p.confirmAsked)
	}
	until(t, p.drain, func() bool { return a.pendingPick(r.ID) == nil })
	if act := lastActivity(a); act.Kind != view.ActPick || act.Count != 2 || act.Detail != "design-1.png, notes.txt" {
		t.Fatalf("activity %+v", act)
	}
}

func TestPickDefaultDestinationAndLargeUploads(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	files, home := pickServer(t)
	c.files = files
	big := LocalFile{Name: "video.mp4", Size: proto.PickConfirmBytes + 1, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("small in truth")), nil
	}}
	p.chooseFiles = func(bool, []string) ([]LocalFile, error) { return []LocalFile{big, localFile("extra.txt", "x")}, nil }
	r := presentPick(t, h, c, "rq_big", proto.FilePickParams{Why: "a recording"})

	// Declined: nothing uploads, the card stays.
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	until(t, p.drain, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.confirmAsked) == 1 })
	until(t, p.drain, func() bool { return !a.permissionCards[r.ID].picking })
	if len(r.inputs()) != 0 || a.pendingPick(r.ID).Files != nil {
		t.Fatal("uploaded what the user declined")
	}
	// Accepted: one file only, as the request is not multiple, into
	// today's uploads directory, which is created.
	p.confirmUpload = true
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	until(t, p.drain, func() bool { return len(r.inputs()) > 0 })
	res := r.inputs()[0].(proto.FilePickResult)
	want := path.Join(home, proto.UploadsDir, a.now().Format("20060102"), "video.mp4")
	if len(res.Files) != 1 || res.Files[0].Path != want {
		t.Fatalf("result %+v; want %s", res, want)
	}
	if fi, err := os.Stat(path.Dir(want)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("uploads directory %v %v", fi, err)
	}
}

func TestPickFailuresKeepTheCard(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	files, home := pickServer(t)
	c.files = files
	dest := path.Join(home, "in")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	broken := LocalFile{Name: "b.txt", Size: 3, Open: func() (io.ReadCloser, error) { return nil, errors.New(`C:\Users\me\b.txt: denied`) }}
	p.chooseFiles = func(bool, []string) ([]LocalFile, error) { return []LocalFile{localFile("a.txt", "abc"), broken}, nil }
	r := presentPick(t, h, c, "rq_fail", proto.FilePickParams{Why: "logs", Multiple: true, Dest: dest})
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	until(t, p.drain, func() bool { return a.pendingPick(r.ID).Error == view.PickRead })
	if entries, _ := os.ReadDir(dest); len(entries) != 0 || len(r.inputs()) != 0 || a.pendingPick(r.ID).Files != nil {
		t.Fatalf("after a failed upload: %d files on the server", len(entries))
	}
	// The dialog failing says so too; then a good choice goes through.
	p.chooseFiles = func(bool, []string) ([]LocalFile, error) { return nil, errors.New("dialog") }
	a.pendingPick(r.ID).Error = view.PickOK
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	until(t, p.drain, func() bool { return a.pendingPick(r.ID).Error == view.PickRead })
	p.chooseFiles = func(bool, []string) ([]LocalFile, error) { return []LocalFile{localFile("a.txt", "abc")}, nil }
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	until(t, p.drain, func() bool { return len(r.inputs()) == 1 })

	// The folder gone: the request ends with not_found, and a toast says why.
	if err := os.Remove(path.Join(dest, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	r2 := presentPick(t, h, c, "rq_gone", proto.FilePickParams{Why: "logs", Dest: dest})
	a.do(view.Action{Kind: view.DoPickFiles, Request: r2.ID})
	until(t, p.drain, func() bool { return len(r2.inputs()) == 1 })
	if pe, ok := r2.inputs()[0].(*proto.Error); !ok || pe.Code != proto.CodeNotFound {
		t.Fatalf("submitted %#v", r2.inputs()[0])
	}
	until(t, p.drain, func() bool { return a.pendingPick(r2.ID) == nil })
	if len(agentNotices(&a.m, view.NoticePickDest)) != 1 {
		t.Fatalf("notices %+v", a.m.Notices)
	}
	if act := lastActivity(a); act.Kind != view.ActPick || act.Error != "not_found" || act.Detail != "logs" {
		t.Fatalf("activity %+v", act)
	}
}

// blockingFile is a local file whose content waits for release, or for
// Close, as a read the upload abandons.
type blockingFile struct {
	release, opened chan struct{}
	closeOnce       sync.Once
	closed          chan struct{}
}

func (b *blockingFile) Read(p []byte) (int, error) {
	select {
	case <-b.release:
		return 0, io.EOF
	case <-b.closed:
		return 0, os.ErrClosed
	}
}
func (b *blockingFile) Close() error { b.closeOnce.Do(func() { close(b.closed) }); return nil }

func TestPickCancelledDuringUploadRemovesFiles(t *testing.T) {
	h := newHarness(t)
	a, p := h.a, h.p
	c := permissionConnection(t, h)
	files, home := pickServer(t)
	c.files = files
	block := &blockingFile{release: make(chan struct{}), opened: make(chan struct{}), closed: make(chan struct{})}
	defer close(block.release)
	slow := LocalFile{Name: "slow.bin", Size: 10, Open: func() (io.ReadCloser, error) { close(block.opened); return block, nil }}
	p.chooseFiles = func(bool, []string) ([]LocalFile, error) { return []LocalFile{localFile("first.txt", "1"), slow}, nil }
	r := presentPick(t, h, c, "rq_cancel", proto.FilePickParams{Why: "w", Multiple: true, Dest: home})
	a.do(view.Action{Kind: view.DoPickFiles, Request: r.ID})
	until(t, p.drain, func() bool {
		select {
		case <-block.opened:
			return true
		default:
			return false
		}
	})
	if pick := a.pendingPick(r.ID); len(pick.Files) != 2 || pick.Files[1].Name != "slow.bin" {
		t.Fatalf("progress rows %+v", pick.Files)
	}
	a.do(view.Action{Kind: view.DoCancel, Request: r.ID})
	until(t, p.drain, func() bool {
		entries, _ := os.ReadDir(home)
		return len(entries) == 0
	})
	if len(r.inputs()) != 0 {
		t.Fatal("submitted after cancelling")
	}
	if act := lastActivity(a); act.Kind != view.ActPick || act.Outcome != view.OutcomeUserCancelled || act.Count != 0 {
		t.Fatalf("activity %+v", act)
	}
}
