package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

type fileTestInfo struct {
	name  string
	size  int64
	mode  fs.FileMode
	mtime time.Time
}

func (f fileTestInfo) Name() string       { return f.name }
func (f fileTestInfo) Size() int64        { return f.size }
func (f fileTestInfo) Mode() fs.FileMode  { return f.mode }
func (f fileTestInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fileTestInfo) ModTime() time.Time { return f.mtime }
func (f fileTestInfo) Sys() any           { return nil }

type fileTestList []fs.FileInfo

func (f fileTestList) ListAt(dst []fs.FileInfo, off int64) (int, error) {
	if off >= int64(len(f)) {
		return 0, io.EOF
	}
	return copy(dst, f[off:]), io.EOF
}

type fileServer struct {
	// mu guards data and gate, which a test may change while the server runs,
	// by setFile and setGate. The rest stays as the fixture wrote it.
	mu         sync.RWMutex
	data       map[string][]byte
	modes      map[string]fs.FileMode
	sizes      map[string]int64
	gate       <-chan struct{}
	entered    chan struct{}
	opens      atomic.Int32
	missing    atomic.Bool
	mtimeDelta atomic.Int64
	sizeDelta  atomic.Int64
	target     atomic.Pointer[string]
	directory  atomic.Bool
}

func (f *fileServer) file(name string) []byte {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.data[name]
}

// setFile changes a file on the server while it runs.
func (f *fileServer) setFile(name string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[name] = data
}

// setGate holds the reads that start from now on until gate closes.
func (f *fileServer) setGate(gate <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gate = gate
}

func (f *fileServer) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if f.missing.Load() || r.Filepath == "/missing" {
		return nil, sftp.ErrSSHFxNoSuchFile
	}
	if r.Filepath == "/denied" {
		return nil, sftp.ErrSSHFxPermissionDenied
	}
	if r.Filepath == "/unsafe" {
		return nil, errors.New("UNTRUSTED REMOTE TEXT")
	}
	mode := f.modes[r.Filepath]
	if r.Filepath == "/a" && f.directory.Load() {
		mode = fs.ModeDir
	}
	if r.Filepath == "/link" && r.Method == "Stat" {
		mode = 0
	}
	size := int64(len(f.file(r.Filepath)))
	if n, ok := f.sizes[r.Filepath]; ok {
		size = n
	}
	return fileTestList{fileTestInfo{path.Base(r.Filepath), size + f.sizeDelta.Load(), mode, time.Unix(1+f.mtimeDelta.Load(), 0)}}, nil
}
func (f *fileServer) Lstat(r *sftp.Request) (sftp.ListerAt, error) { return f.Filelist(r) }
func (f *fileServer) Readlink(string) (string, error) {
	if target := f.target.Load(); target != nil {
		return *target, nil
	}
	return "../target\u202e", nil
}
func (f *fileServer) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	f.opens.Add(1)
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	f.mu.RLock()
	gate := f.gate
	f.mu.RUnlock()
	if gate != nil {
		<-gate
	}
	return bytes.NewReader(f.file(r.Filepath)), nil
}
func fileClient(t *testing.T, f *fileServer) *fsx.Client {
	t.Helper()
	c := fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
		cc, peer := net.Pipe()
		srv := sftp.NewRequestServer(peer, sftp.Handlers{FileGet: f, FileList: f})
		go func() { defer peer.Close(); _ = srv.Serve() }()
		sc, err := sftp.NewClientPipe(cc, cc)
		return sc, func() { cc.Close(); sc.Close() }, err
	}})
	t.Cleanup(func() { _ = c.Close() })
	return c
}
func fileApp(t *testing.T, f *fileServer) (*App, *fakePlatform, *connection) {
	t.Helper()
	p := &fakePlatform{}
	a := New(Options{Platform: p})
	quietRight(a)
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{ctx: ctx, cancel: cancel, files: fileClient(t, f)}
	a.current, a.connections = c, []*connection{c}
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	return a, p, c
}

func TestFileTypesAndStates(t *testing.T) {
	f := &fileServer{data: map[string][]byte{
		"/main.go": []byte("package main\r\n//\u202etest\r\n"),
		"/blob":    {0, 1, 2}, "/encoded": {0xff, 0xfe, 0x61}, "/link": []byte("linked"),
		"/icon.svg": []byte("<svg/>")},
		modes: map[string]fs.FileMode{"/fifo": fs.ModeNamedPipe, "/socket": fs.ModeSocket, "/device": fs.ModeDevice, "/dir": fs.ModeDir, "/link": fs.ModeSymlink}}
	c := fileClient(t, f)
	for _, tc := range []struct {
		p     string
		state view.FileState
		kind  string
	}{
		{"/main.go", view.FileLoaded, ""}, {"/blob", view.FileBinary, ""}, {"/encoded", view.FileUnknownEncoding, ""},
		{"/missing", view.FileNotFound, ""}, {"/denied", view.FileNoPermission, ""}, {"/unsafe", view.FileFailed, ""},
		{"/fifo", view.FileNotRegular, "FIFO"}, {"/socket", view.FileNotRegular, "socket"}, {"/device", view.FileNotRegular, "device"},
		{"/link", view.FileLoaded, ""}, {"/icon.svg", view.FileLoaded, ""},
	} {
		t.Run(tc.p, func(t *testing.T) {
			r := loadFile(context.Background(), c, tc.p, false, false)
			if r.file.State != tc.state || r.file.Kind != tc.kind || r.file.Failure != "" {
				t.Fatalf("state=%d kind=%q failure=%q", r.file.State, r.file.Kind, r.file.Failure)
			}
			if tc.p == "/main.go" && (!r.file.CRLF || r.file.Lang != "Go" || len(r.file.Hidden) != 1 || !r.file.Code.ReadOnly || strings.Contains(r.file.Code.Buffer.String(), "\r")) {
				t.Fatalf("text metadata: %+v", r.file)
			}
			if tc.p == "/link" && r.file.Symlink != "../target\u202e" {
				t.Fatal("lost link target")
			}
			if tc.state == view.FileFailed && r.stamp != nil {
				t.Fatal("failed read retained a stamp")
			}
		})
	}
	if r := loadFile(context.Background(), c, "/dir", false, false); !r.directory {
		t.Fatal("directory not handed off")
	}
	noSFTP := fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) { return nil, nil, fsx.ErrNoSFTP }})
	defer noSFTP.Close()
	if r := loadFile(context.Background(), noSFTP, "/a", false, false); r.file.State != view.FileNoSFTP {
		t.Fatal(r.file.State)
	}
	if state, _ := fileError(&fsx.NotRegularError{Kind: fsx.Other}); state != view.FileNotRegular || fileKind(fsx.Other) != "other" {
		t.Fatal("other type mapping")
	}
}

func TestFilePartAndLogTail(t *testing.T) {
	data := []byte("HEAD\n" + strings.Repeat("x\n", textLimit) + "TAIL\n")
	a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/large.txt": data, "/server.log": data}})
	for _, name := range []string{"/large.txt", "/server.log"} {
		a.openFile("one", name, 0, true)
		model := a.rightPane("one").Tabs[len(a.rightPane("one").Tabs)-1]
		until(t, p.drain, func() bool { return model.File.State != view.FileLoading })
		want := view.PartHead
		if name == "/server.log" {
			want = view.PartTail
		}
		if model.File.Part != want || model.File.Size != int64(len(data)) {
			t.Fatalf("part=%v size=%d", model.File.Part, model.File.Size)
		}
		text := model.File.Code.Buffer.String()
		if want == view.PartHead && !strings.HasPrefix(text, "HEAD") || want == view.PartTail && !strings.HasSuffix(text, "TAIL\n") {
			t.Fatal("wrong end read")
		}
		a.do(view.Action{Kind: view.DoFilePart, Tab: model.ID})
		until(t, p.drain, func() bool { return model.File.State != view.FileLoading })
		if model.File.Part == want {
			t.Fatal("did not switch part")
		}
	}
	// A log opened at a line reads its head: a tail's line numbers are
	// not the file's.
	a.openFile("two", "/server.log", 3, true)
	model := a.rightPane("two").Tabs[len(a.rightPane("two").Tabs)-1]
	until(t, p.drain, func() bool { return model.File.State != view.FileLoading })
	if model.File.Part != view.PartHead {
		t.Fatalf("log at a line: part=%v", model.File.Part)
	}
	// To the tail and back: the head goes to the line again, the tail
	// does not (view.File.Line).
	model.File.Target = false
	for _, want := range []view.FilePart{view.PartTail, view.PartHead} {
		a.do(view.Action{Kind: view.DoFilePart, Tab: model.ID})
		until(t, p.drain, func() bool { return model.File.State != view.FileLoading })
		if model.File.Part != want || model.File.Line != 3 || model.File.Target != (want == view.PartHead) {
			t.Fatalf("switched to %v: part=%v line=%d target=%v", want, model.File.Part, model.File.Line, model.File.Target)
		}
	}
	// A log open on its tail, opened again at a line, reads its head.
	a.openFile("three", "/server.log", 0, true)
	model = a.rightPane("three").Tabs[len(a.rightPane("three").Tabs)-1]
	until(t, p.drain, func() bool { return model.File.State != view.FileLoading })
	a.openFile("three", "/server.log", 5, false)
	until(t, p.drain, func() bool { return model.File.State != view.FileLoading })
	if model.File.Part != view.PartHead || model.File.Line != 5 || !model.File.Target {
		t.Fatalf("tail opened at a line: part=%v line=%d target=%v", model.File.Part, model.File.Line, model.File.Target)
	}
}

func TestFileReuseAndCloseDuringRead(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &fileServer{data: map[string][]byte{"/a": []byte("ok")}, gate: gate, entered: make(chan struct{}, 1)}
	a, p, c := fileApp(t, f)
	a.m.Shown = "one"
	a.AfterFrame()
	a.m.Panes.RightHidden = true
	a.openFile("one", "/a", 2, false)
	model := a.m.Right.Tabs[0]
	if a.m.Right.Chosen != -1 || !a.m.Panes.RightHidden || !model.Agent {
		t.Fatal("agent took over")
	}
	until(t, func() {}, func() bool { return f.opens.Load() > 0 })
	a.openFile("one", "/./a", 8, true)
	if len(a.m.Right.Tabs) != 1 || a.m.Right.Chosen != 0 || a.m.Panes.RightHidden || model.File.Line != 8 || !model.File.Target {
		t.Fatal("reuse did not target/select")
	}
	a.m.Panes.RightHidden = true
	a.m.Right.Chosen = -1
	a.openFile("one", "/a", 9, false)
	if a.m.Right.Chosen != -1 || !a.m.Panes.RightHidden {
		t.Fatal("agent reuse took over")
	}
	a.destroyRightTab(model.ID)
	release()
	a.workers.Wait()
	p.drain()
	if model.File.State != view.FileLoading || len(a.m.Right.Tabs) != 0 {
		t.Fatal("closed model was written")
	}
	// Closing a tab must leave the same SFTP client usable.
	if _, err := c.files.Stat(context.Background(), "/a"); err != nil {
		t.Fatal(err)
	}
}

func TestImageLimitsAndDecode(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	large := make([]byte, 54)
	copy(large, "BM")
	binary.LittleEndian.PutUint32(large[14:], 40)
	binary.LittleEndian.PutUint32(large[18:], 8001)
	binary.LittleEndian.PutUint32(large[22:], 1)
	binary.LittleEndian.PutUint16(large[26:], 1)
	broken := append([]byte(nil), large...)
	binary.LittleEndian.PutUint32(broken[18:], 2)
	f := &fileServer{data: map[string][]byte{"/ok.png": pngData.Bytes(), "/bad.jpg": []byte("bad"), "/broken.bmp": broken, "/wide.bmp": large}, sizes: map[string]int64{"/huge.png": imageLimit + 1}}
	c := fileClient(t, f)
	for _, tc := range []struct {
		p     string
		state view.FileState
	}{{"/ok.png", view.FileLoaded}, {"/bad.jpg", view.FileFailed}, {"/broken.bmp", view.FileFailed}, {"/wide.bmp", view.FileTooLarge}, {"/huge.png", view.FileTooLarge}} {
		before := f.opens.Load()
		r := loadFile(context.Background(), c, tc.p, false, true)
		if r.image.State != tc.state {
			t.Fatalf("%s: %v", tc.p, r.image.State)
		}
		if r.image.Failure != "" {
			t.Fatalf("%s: untranslated failure: %q", tc.p, r.image.Failure)
		}
		if tc.state == view.FileFailed && r.stamp != nil {
			t.Fatal("failed image retained a stamp")
		}
		if tc.p == "/huge.png" && before != f.opens.Load() {
			t.Fatal("read huge image")
		}
		if tc.p == "/ok.png" && (r.image.Width != 2 || r.image.Height != 3 || r.image.Bitmap == nil) {
			t.Fatal("missing bitmap")
		}
	}
	if imagePath("icon.svg") || !imagePath("PHOTO.JPEG") {
		t.Fatal("image classification")
	}
	a, p, _ := fileApp(t, f)
	a.openFile("one", "/ok.png", 0, true)
	m := a.rightPane("one").Tabs[0]
	until(t, p.drain, func() bool { return m.Image.State != view.FileLoading })
	a.openFile("one", "/ok.png", 0, true)
	if len(a.rightPane("one").Tabs) != 1 || m.Kind != view.TabImage || m.Image.Bitmap == nil {
		t.Fatal("image tab not reused")
	}
}

func TestFileChangeReloadAndDeletion(t *testing.T) {
	f := &fileServer{data: map[string][]byte{"/a": []byte("ok")}}
	a, p, c := fileApp(t, f)
	a.openFile("one", "/a", 0, true)
	tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	w := c.watches["/"]
	w.id = "test"
	a.dispatchFS(c, chanb.FSEvent{Watch: "test", Paths: []string{"other"}})
	if tab.changeGeneration != 0 {
		t.Fatal("unrelated event triggered stat")
	}
	f.mtimeDelta.Store(1)
	a.dispatchFS(c, chanb.FSEvent{Watch: "test", Paths: []string{"a"}})
	until(t, p.drain, func() bool { return tab.file.Change == view.FileChanged })
	if tab.file.ChangedAt.IsZero() || tab.file.Code.Buffer.String() != "ok" {
		t.Fatal("change lost text/time")
	}
	a.fileAction(view.Action{Kind: view.DoFileReload, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	if tab.file.Change != view.FileUnchanged {
		t.Fatal("reload did not clear change")
	}
	f.missing.Store(true)
	a.dispatchFS(c, chanb.FSEvent{Watch: "test", Overflow: true, Ended: true})
	until(t, p.drain, func() bool { return tab.file.Change == view.FileRemoved })
	if c.watches["/"] != nil {
		t.Fatal("ended watch retained")
	}
}

// TestFileReloadKeepsTop checks that the user's reload asks the view to
// keep the line at the top, and that switching parts does not.
func TestFileReloadKeepsTop(t *testing.T) {
	text := strings.Repeat("line\n", 200)
	f := &fileServer{data: map[string][]byte{"/a": []byte(text)}}
	a, p, _ := fileApp(t, f)
	a.openFile("one", "/a", 0, true)
	tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	tab.file.Code.SetScrollY(tab.file.Code.LineTop(30))
	a.fileAction(view.Action{Kind: view.DoFileReload, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	if tab.file.KeepTop != 31 || tab.keepTop != 0 {
		t.Fatalf("keep top %d, pending %d", tab.file.KeepTop, tab.keepTop)
	}
	tab.file.KeepTop = 0
	tab.file.Code.SetScrollY(tab.file.Code.LineTop(30))
	a.fileAction(view.Action{Kind: view.DoFilePart, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	if tab.file.KeepTop != 0 {
		t.Fatalf("switching parts kept line %d", tab.file.KeepTop)
	}
}

func TestFileSupersededRead(t *testing.T) {
	f := &fileServer{data: map[string][]byte{"/a": []byte("first")}}
	a, p, _ := fileApp(t, f)
	a.openFile("one", "/a", 0, true)
	tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
	a.workers.Wait()
	// Keep the completed first read's UI post aside, then supersede it.
	p.mu.Lock()
	old := p.queue
	p.queue = nil
	p.mu.Unlock()
	f.missing.Store(true)
	a.fileAction(view.Action{Kind: view.DoFileReload, Tab: tab.id})
	for _, fn := range old {
		fn()
	}
	if tab.file.State != view.FileLoading || tab.file.Code != nil {
		t.Fatal("superseded read wrote model")
	}
	until(t, p.drain, func() bool { return tab.file.State == view.FileNotFound })
}

func TestFileOverflowStamp(t *testing.T) {
	for _, change := range []string{"unchanged", "mtime", "size", "target", "no-stamp"} {
		t.Run(change, func(t *testing.T) {
			server := &fileServer{data: map[string][]byte{"/link": []byte("ok")}, modes: map[string]fs.FileMode{"/link": fs.ModeSymlink}}
			a, p, c := fileApp(t, server)
			a.openFile("one", "/link", 0, true)
			tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
			until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
			if tab.stamp == nil {
				t.Fatal("read did not save the stat stamp")
			}
			switch change {
			case "mtime":
				server.mtimeDelta.Store(1)
			case "size":
				server.sizeDelta.Store(1)
			case "target":
				target := "../different"
				server.target.Store(&target)
			case "no-stamp":
				tab.stamp = nil
			}
			c.watches["/"].id = "test"
			a.dispatchFS(c, chanb.FSEvent{Watch: "test", Overflow: true})
			a.workers.Wait()
			p.drain()
			want := view.FileChanged
			if change == "unchanged" {
				want = view.FileUnchanged
			}
			if tab.file.Change != want {
				t.Fatalf("overflow change=%v, want %v", tab.file.Change, want)
			}
			if change == "unchanged" && !tab.file.ChangedAt.IsZero() {
				t.Fatal("unchanged file acquired a change time")
			}
		})
	}
}

func TestFileDisconnectedFailure(t *testing.T) {
	a, _, c := fileApp(t, &fileServer{})
	c.cancel()
	for _, name := range []string{"/a.txt", "/a.png"} {
		a.openFile("one", name, 0, true)
		tab := a.rightTabs[a.rightPane("one").Tabs[len(a.rightPane("one").Tabs)-1].ID].(*fileTab)
		if tab.file.State != view.FileFailed || tab.file.Failure != "" || tab.stamp != nil {
			t.Fatal("disconnected file has failure text or a stamp")
		}
		if tab.image != nil && (tab.image.State != view.FileFailed || tab.image.Failure != "") {
			t.Fatal("disconnected image has failure text")
		}
	}
}

func TestImageReconnectUnchanged(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	server := &fileServer{data: map[string][]byte{"/a.png": data.Bytes()}}
	a, p, c := fileApp(t, server)
	a.openFile("one", "/a.png", 0, true)
	tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
	until(t, p.drain, func() bool { return tab.image.State == view.FileLoaded })
	bitmap := tab.image.Bitmap
	a.retire(c)
	ctx, cancel := context.WithCancel(a.ctx)
	replacement := &connection{ctx: ctx, cancel: cancel, files: fileClient(t, server)}
	a.current = replacement
	a.connections = append(a.connections, replacement)
	a.filesReady(replacement)
	a.workers.Wait()
	p.drain()
	if tab.image.Change != view.FileUnchanged || !tab.image.ChangedAt.IsZero() || tab.image.Bitmap != bitmap {
		t.Fatal("unchanged image was marked changed or reloaded on reconnect")
	}
}

func TestFileBackgroundDirectoryDoesNotTakeOver(t *testing.T) {
	server := &fileServer{data: map[string][]byte{"/a": []byte("ok"), "/other": []byte("reading")}}
	a, p, c := fileApp(t, server)
	a.openFile("one", "/a", 0, true)
	tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	a.openFile("one", "/other", 0, true)
	a.workers.Wait()
	p.drain()
	right := a.rightPane("one")
	chosen := right.Chosen
	right.Inbox, a.m.Panes.RightHidden = true, true
	// A read interrupted by disconnection is retried by filesReady.
	a.filesDisconnected(c)
	tab.file.State = view.FileLoading
	server.directory.Store(true)
	a.filesReady(c)
	until(t, p.drain, func() bool { return tab.file.State == view.FileNotRegular })
	if a.rightTabs[tab.id] != tab || len(right.Tabs) != 2 || right.Chosen != chosen || !right.Inbox || !a.m.Panes.RightHidden {
		t.Fatal("background directory result changed tabs or layout")
	}
}

func TestFileNamedEventIgnoresSameStamp(t *testing.T) {
	for _, later := range []string{"none", "overflow", "removed"} {
		t.Run(later, func(t *testing.T) {
			server := &fileServer{data: map[string][]byte{"/a": []byte("ok")}}
			a, p, c := fileApp(t, server)
			a.openFile("one", "/a", 0, true)
			tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
			until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
			c.watches["/"].id = "test"
			if later == "removed" {
				server.missing.Store(true)
			}
			// The fixture's size, mtime and link target remain unchanged.
			a.dispatchFS(c, chanb.FSEvent{Watch: "test", Paths: []string{"a"}})
			if later == "overflow" {
				a.dispatchFS(c, chanb.FSEvent{Watch: "test", Overflow: true})
			}
			want := view.FileChanged
			if later == "removed" {
				want = view.FileRemoved
			}
			until(t, p.drain, func() bool { return tab.file.Change == want })
			if tab.file.ChangedAt.IsZero() || tab.file.Code.Buffer.String() != "ok" {
				t.Fatal("named event did not preserve text and mark change time")
			}
		})
	}
}

func TestFileWatchEndedReloadRecovery(t *testing.T) {
	server := &fileServer{data: map[string][]byte{"/a": []byte("ok")}}
	a, p, c := fileApp(t, server)
	serve := &fileServe{}
	startFileServe(a, c, serve)
	readyFileServe(t, p, c)
	a.openFile("one", "/a", 0, true)
	tab := a.rightTabs[a.rightPane("one").Tabs[0].ID].(*fileTab)
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded && c.watches["/"].id != "" })
	server.missing.Store(true)
	serve.notify(t, proto.FSChangedParams{WatchID: "w_1", Paths: []string{}, Ended: true, Overflow: true})
	until(t, p.drain, func() bool { return tab.file.Change == view.FileRemoved })
	if tab.stop != nil || tab.connection != nil || c.watches["/"] != nil {
		t.Fatal("Ended retained the file's subscription")
	}
	server.missing.Store(false)
	a.do(view.Action{Kind: view.DoFileReload, Tab: tab.id})
	until(t, p.drain, func() bool {
		return tab.file.State == view.FileLoaded && c.watches["/"] != nil && c.watches["/"].id != ""
	})
	if serve.watches.Load() != 2 {
		t.Fatal("reload did not restore file watch")
	}
	serve.notify(t, proto.FSChangedParams{WatchID: "w_2", Paths: []string{"a"}})
	until(t, p.drain, func() bool { return tab.file.Change == view.FileChanged })
}
