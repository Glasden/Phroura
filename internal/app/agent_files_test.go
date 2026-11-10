package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func awaitAgentFile(t *testing.T, p *fakePlatform, run func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run() }()
	var err error
	until(t, p.drain, func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAgentFilesDoNotTakeOver(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		for _, owner := range []string{"ph-app-1", "background", unownedOwner} {
			t.Run(map[bool]string{false: "visible", true: "hidden"}[hidden]+"/"+strings.ReplaceAll(owner, "\x00", ""), func(t *testing.T) {
				h := newHarness(t)
				c := permissionConnection(t, h)
				c.files = fileClient(t, &fileServer{data: map[string][]byte{"/a.txt": []byte("one\ntwo\n")}, modes: map[string]fs.FileMode{"/dir": fs.ModeDir}})
				h.a.connections = []*connection{c}
				f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a.txt", false, 1)}}}
				h.a.o.ServeDial = f.dial
				h.a.startServe(c, "/helper")
				readyFileServe(t, h.p, c)
				h.a.m.Shown = "ph-app-1"
				h.a.m.Mounted = []string{"ph-app-1"}
				h.a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "ph-app-1", Icon: icons.SquareTerminal}, {Name: "background", Icon: icons.SquareTerminal}}}}
				h.a.sessionDirs = map[string]string{"ph-app-1": "/project", "background": "/project"}
				h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
					var terminal ui.Element
					slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("files terminal").Focusable() })
					return terminal
				}
				h.a.AfterFrame()
				h.a.m.Right = view.RightPane{Tabs: []view.RightTab{{ID: "chosen", Kind: view.TabFile, Title: "User content"}}, Chosen: 0}
				h.a.m.Panes.RightHidden = hidden
				// Enlarging images is for what the user opens, not an agent.
				h.a.m.Settings.AutoZoomImage = true
				h.frame()
				h.frame()
				if !h.tt.Focused("files terminal") {
					t.Fatal("terminal did not start focused")
				}
				panes, drawer := h.a.m.Panes, h.a.m.Drawer
				var session *proto.SessionInfo
				if owner != unownedOwner {
					session = &proto.SessionInfo{Name: owner}
				}
				origin := proto.Origin{CWD: "/project", Agent: &proto.AgentOrigin{Kind: proto.AgentCodex}}
				adapter := h.a.channelOptions(c)
				for _, p := range []string{"/a.txt", "/a.png", "/dir"} {
					done := make(chan error, 1)
					go func() {
						line, col := 2, 3
						done <- adapter.FileOpener.ShowFile(t.Context(), proto.FileOpenParams{Path: p, Line: &line, Column: &col}, origin, session)
					}()
					var err error
					until(t, h.frame, func() bool {
						select {
						case err = <-done:
							return true
						default:
							return false
						}
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				done := make(chan error, 1)
				go func() {
					_, err := adapter.DiffOpener.ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project", Base: "HEAD~1"}, origin, session)
					done <- err
				}()
				var err error
				until(t, h.frame, func() bool {
					select {
					case err = <-done:
						return true
					default:
						return false
					}
				})
				if err != nil {
					t.Fatal(err)
				}
				h.frame()
				if h.a.m.Shown != "ph-app-1" || h.a.m.Right.Chosen != 0 || h.a.m.Right.Tabs[0].ID != "chosen" || !reflect.DeepEqual(h.a.m.Panes, panes) || !reflect.DeepEqual(h.a.m.Drawer, drawer) || !h.tt.Focused("files terminal") {
					t.Fatal("agent content changed selection, layout or focus")
				}
				if h.a.m.ZoomedImage() != "" {
					t.Fatal("an agent's image enlarged")
				}
				pane := h.a.rightPane(owner)
				kinds := map[view.TabKind]bool{}
				for _, tab := range pane.Tabs {
					if tab.ID == "chosen" {
						continue
					}
					if !tab.Agent {
						t.Fatalf("missing agent mark: %+v", tab)
					}
					kinds[tab.Kind] = true
					if tab.File != nil && (tab.File.Line != 2 || tab.File.Column != 3) {
						t.Fatal("lost location")
					}
				}
				if len(kinds) != 4 {
					t.Fatalf("missing file/image/browse/diff: %v", kinds)
				}
				if owner == unownedOwner && len(h.a.m.Unowned) != 4 {
					t.Fatal("unknown origin did not enter Unassigned")
				}
			})
		}
	}
}

func TestAgentFileReuseAndPinnedBrowse(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{modes: map[string]fs.FileMode{"/dir": fs.ModeDir, "/other": fs.ModeDir}})
	adapter := connectionFiles{a, c}
	owner := &proto.SessionInfo{Name: "one"}
	a.openFile("one", "/a", 0, true)
	before := len(a.rightPane("one").Tabs)
	line := 42
	awaitAgentFile(t, p, func() error {
		return adapter.ShowFile(t.Context(), proto.FileOpenParams{Path: "/a", Line: &line}, proto.Origin{}, owner)
	})
	if len(a.rightPane("one").Tabs) != before || a.rightPane("one").Tabs[0].File.Line != 42 || a.rightPane("one").Tabs[0].Agent {
		t.Fatal("file not reused or user's tab became evictable")
	}
	awaitAgentFile(t, p, func() error {
		return adapter.ShowFile(t.Context(), proto.FileOpenParams{Path: "/dir"}, proto.Origin{}, owner)
	})
	tab := a.browseFor("one")
	pane := a.rightPane("one")
	for i := range pane.Tabs {
		if pane.Tabs[i].ID == tab.id {
			pane.Tabs[i].Pinned = true
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- adapter.ShowFile(t.Context(), proto.FileOpenParams{Path: "/other"}, proto.Origin{}, owner)
	}()
	var err error
	until(t, p.drain, func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err == nil || tab.browse.Dir != "/dir" {
		t.Fatal("agent replaced a pinned browser")
	}
}

func TestAgentDiffBaseStagedAndFilter(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("src/a", false, 1), change("src/a", true, 1), change("src/b", true, 1), change("else", true, 1)}}}
	a, p, c := diffFixture(t, f)
	adapter := connectionFiles{a, c}
	owner := &proto.SessionInfo{Name: "one"}
	for _, tc := range []struct {
		base, filter string
		staged       bool
		count        int
	}{
		{"HEAD~1", "src", true, 2}, {"@{u}", "src/a", false, 1}, {"HEAD", "", false, 3},
	} {
		var result proto.DiffOpenResult
		awaitAgentFile(t, p, func() error {
			var err error
			result, err = adapter.ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project", Base: tc.base, Path: tc.filter, Staged: tc.staged}, proto.Origin{}, owner)
			return err
		})
		tab := diffFor(a, "one")
		if result.Files != tc.count || tab.diff.Base != tc.base || len(a.rightPane("one").Tabs) != 1 || a.rightPane("one").Chosen != -1 {
			t.Fatalf("diff %s: %+v %+v", tc.base, result, tab.diff)
		}
		until(t, p.drain, func() bool { return !tab.reading })
		_, reads, _ := f.calls()
		if len(reads) == 0 || reads[len(reads)-1].Base != tc.base {
			t.Fatalf("base not sent to versions: %+v", reads)
		}
	}
	changes, _, _ := f.calls()
	if len(changes) < 3 || changes[0].Base != "HEAD~1" || changes[len(changes)-1].Base != "HEAD" {
		t.Fatalf("base not sent to changes: %+v", changes)
	}
	// Failed capability calls return the stable channel B errors without creating tabs.
	f.mu.Lock()
	f.changesErr = proto.Errorf(proto.CodeUnsupported, "git missing")
	f.mu.Unlock()
	_, err := adapter.ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project"}, proto.Origin{}, owner)
	pe, ok := proto.AsError(err)
	if !ok || pe.Code != proto.CodeUnsupported {
		t.Fatal(err)
	}
}

func TestAgentDownloadStatCardsAndSave(t *testing.T) {
	server := &fileServer{data: map[string][]byte{"/a:b.pdf": []byte("report"), "/a.EXE": []byte("exe")}, modes: map[string]fs.FileMode{"/dir": fs.ModeDir, "/fifo": fs.ModeNamedPipe}}
	a, p, c := fileApp(t, server)
	p.downloadsDir = t.TempDir()
	adapter := connectionFiles{a, c}
	for _, target := range []string{"/dir", "/fifo", "/missing"} {
		_, err := adapter.StatDownload(t.Context(), target)
		pe, ok := proto.AsError(err)
		want := proto.CodeUnsupported
		if target == "/missing" {
			want = proto.CodeNotFound
		}
		if !ok || pe.Code != want {
			t.Fatalf("%s: %v", target, err)
		}
	}
	for _, tc := range []struct {
		p         proto.FileDownloadParams
		method    view.ConfirmMethod
		openCount int
	}{
		{proto.FileDownloadParams{Path: "/a:b.pdf"}, view.ConfirmDownload, 0},
		{proto.FileDownloadParams{Path: "/a:b.pdf", Open: true}, view.ConfirmDownloadOpen, 1},
		{proto.FileDownloadParams{Path: "/a.EXE", Open: true}, view.ConfirmExecutable, 1},
	} {
		expected, err := adapter.StatDownload(t.Context(), tc.p.Path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(tc.p)
		subject := permissionSubject(chana.PendingRequest{Method: proto.MethodFileDownload, Target: tc.p.Path, Size: expected.Size, Params: raw})
		if subject.Confirm.Method != tc.method || subject.Confirm.Size != expected.Size || subject.Confirm.Target != tc.p.Path {
			t.Fatalf("card %+v", subject)
		}
		result, err := adapter.DownloadFile(t.Context(), tc.p, expected)
		if err != nil {
			t.Fatal(err)
		}
		p.drain()
		b, err := os.ReadFile(result.LocalPath)
		if err != nil || int64(len(b)) != result.Size {
			t.Fatalf("download %q %v", b, err)
		}
		if len(p.saveNames) != 0 || len(p.openedLocal) != tc.openCount {
			t.Fatal("agent download used dialog or opened executable")
		}
		notice := a.m.Notices[len(a.m.Notices)-1]
		if notice.Text != view.NoticeDownloaded || notice.Arg != result.LocalPath {
			t.Fatal("missing completion toast")
		}
		a.revealDownload(result.LocalPath)
		a.workers.Wait()
	}
	if _, err := os.Stat(filepath.Join(p.downloadsDir, "ab (1).pdf")); err != nil {
		t.Fatal("missing sanitized collision suffix")
	}
	// Local-open errors are reported and preserve the successfully saved file.
	p.openLocalErr = errors.New("private error detail")
	expected, err := adapter.StatDownload(t.Context(), "/a:b.pdf")
	if err != nil {
		t.Fatal(err)
	}
	_, err = adapter.DownloadFile(t.Context(), proto.FileDownloadParams{Path: "/a:b.pdf", Open: true}, expected)
	p.drain()
	if err == nil || strings.Contains(err.Error(), "private") || a.m.Notices[len(a.m.Notices)-1].Level != view.NoticeError {
		t.Fatal("local open failure was not safely reported")
	}
}

func TestAgentFilePostsRetireWithConnection(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	adapter := connectionFiles{a, c}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := adapter.ShowFile(ctx, proto.FileOpenParams{Path: "/a"}, proto.Origin{}, nil); err == nil {
		t.Fatal("cancelled operation succeeded")
	}
	p.drain()
	if len(a.rightTabs) != 0 {
		t.Fatal("cancelled post created content")
	}
}

func TestAgentDownloadRejectsChangedConfirmation(t *testing.T) {
	for _, change := range []string{"size", "mtime"} {
		t.Run(change, func(t *testing.T) {
			server := &fileServer{data: map[string][]byte{"/a.pdf": []byte("confirmed")}}
			a, p, c := fileApp(t, server)
			p.downloadsDir = t.TempDir()
			adapter := connectionFiles{a, c}
			expected, err := adapter.StatDownload(t.Context(), "/a.pdf")
			if err != nil {
				t.Fatal(err)
			}
			if change == "size" {
				server.sizeDelta.Store(2 << 30)
			} else {
				server.mtimeDelta.Store(1)
			}
			_, err = adapter.DownloadFile(t.Context(), proto.FileDownloadParams{Path: "/a.pdf", Open: true}, expected)
			pe, ok := proto.AsError(err)
			if !ok || pe.Code != proto.CodeTransferFailed || pe.Message != "file changed since confirmation" {
				t.Fatalf("changed file error: %v", err)
			}
			entries, e := os.ReadDir(p.downloadsDir)
			if e != nil || len(entries) != 0 {
				t.Fatal("changed confirmation published a download or left a temporary file")
			}
			p.drain()
			if len(p.openedLocal) != 0 || a.m.Notices[len(a.m.Notices)-1].Text != view.NoticeDownloadFailed {
				t.Fatal("changed file opened or missing failure toast")
			}
		})
	}
}

func TestBrowseInitialFileRetainsNavigationSource(t *testing.T) {
	for _, tc := range []struct {
		name, owner string
		user        bool
		reuse       bool
	}{
		{"agent", "ph-app-1", false, false},
		{"unassigned agent", unownedOwner, false, false},
		{"user", "ph-app-1", true, false},
		{"user navigates agent browser", "ph-app-1", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			c := permissionConnection(t, h)
			server := &fileServer{data: map[string][]byte{"/a": []byte("file now")}}
			c.files = fileClient(t, server)
			h.a.connections = []*connection{c}
			h.a.m.Shown = "ph-app-1"
			h.a.m.Mounted = []string{"ph-app-1"}
			h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
				var term ui.Element
				slot.Children(func() { term = ui.Box(ctx).Fill().Label("directory swap terminal").Focusable() })
				return term
			}
			h.a.AfterFrame()
			h.a.m.Right = view.RightPane{Tabs: []view.RightTab{{ID: "chosen", Kind: view.TabFile, Title: "User content"}}, Chosen: 0}
			h.a.m.Panes.RightHidden = true
			h.frame()
			h.frame()
			if !h.tt.Focused("directory swap terminal") {
				t.Fatal("terminal did not start focused")
			}
			var done chan error
			if tc.user {
				if tc.reuse {
					tab, err := h.a.openBrowseTab(tc.owner, "/before", "", false)
					if err != nil {
						t.Fatal(err)
					}
					h.a.do(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: "/a"})
				} else if _, err := h.a.openBrowseTab(tc.owner, "/a", "", true); err != nil {
					t.Fatal(err)
				}
			} else {
				server.directory.Store(true)
				done = make(chan error, 1)
				var owner *proto.SessionInfo
				if tc.owner != unownedOwner {
					owner = &proto.SessionInfo{Name: tc.owner}
				}
				go func() {
					done <- connectionFiles{h.a, c}.ShowFile(t.Context(), proto.FileOpenParams{Path: "/a"}, proto.Origin{CWD: "/origin", Agent: &proto.AgentOrigin{Kind: proto.AgentCodex}}, owner)
				}()
				// The first stat has seen a directory; do not run the UI post until
				// it has become a regular file, so the browser's first stat sees it.
				until(t, func() {}, func() bool { h.p.mu.Lock(); defer h.p.mu.Unlock(); return len(h.p.queue) > 0 })
				server.directory.Store(false)
			}
			var file *fileTab
			until(t, h.frame, func() bool {
				if h.a.browseFor(tc.owner) != nil {
					return false
				}
				for _, model := range h.a.rightPane(tc.owner).Tabs {
					if tab, ok := h.a.rightTabs[model.ID].(*fileTab); ok && tab.file.Path == "/a" {
						file = tab
						return true
					}
				}
				return false
			})
			if done != nil {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			if tc.user {
				if h.a.m.Panes.RightHidden || h.a.m.Right.Tabs[h.a.m.Right.Chosen].ID != file.id {
					t.Fatal("user redirect lost selection or failed to expand")
				}
			} else {
				if !h.a.m.Panes.RightHidden || h.a.m.Right.Chosen != 0 || h.a.m.Right.Tabs[0].ID != "chosen" || !h.tt.Focused("directory swap terminal") {
					t.Fatal("agent directory conversion took over selection, pane or focus")
				}
				if file.dir != "/origin" || file.agent != proto.AgentCodex {
					t.Fatal("directory conversion lost the agent source")
				}
				if tc.owner == unownedOwner && (len(h.a.m.Unowned) != 1 || h.a.m.Unowned[0].Kind != view.TabFile) {
					t.Fatal("converted file lost Unassigned routing")
				}
			}
		})
	}
}

func TestSentinelDiffBranchRedaction(t *testing.T) {
	server, tokens, _ := sentinelSSH(t)
	h := newReconnectApp(t, server.dial)
	logs := recordAppSentinels(t, h.a, h.p)
	h.a.Start()
	h.ready(t, nil, "one")
	until(t, h.p.drain, func() bool { return h.a.m.ChannelA != view.ChanAPending })
	if h.a.m.ChannelA != view.ChanAReady {
		t.Fatal("fixture channel A was not ready")
	}
	var token string
	select {
	case token = <-tokens:
	case <-time.After(time.Second):
		t.Fatal("fixture token unavailable")
	}
	h.a.AfterFrame()
	tab := &diffTab{rightTabState: rightTabState{id: "sentinel-diff", owner: "one"}, diff: &view.Diff{Repo: "/project", Branch: "feature/" + token}}
	if err := h.a.registerRightTab(tab, view.RightTab{ID: tab.id, Kind: view.TabDiff, Agent: true, Diff: tab.diff}); err != nil {
		t.Fatal(err)
	}
	h.a.channelOptions(h.a.current).OnEvent(chana.Event{Method: proto.MethodDiffOpen, Session: &proto.SessionInfo{Name: "one"}, Files: &chana.FileEvent{Path: "/project"}})
	h.p.drain()
	checkAppSentinels(t, h.a, logs, token)
	last := h.a.m.Activity[len(h.a.m.Activity)-1]
	if last.Kind != view.ActDiff || last.Detail != "feature/[redacted]" {
		t.Fatal("diff activity did not use channel redaction")
	}
}

// A child's name, like a session's, comes from the server and goes to the system's
// notification, where the channel's token must not.
func TestSentinelSpawnNotificationTitle(t *testing.T) {
	server, tokens, _ := sentinelSSH(t)
	h := newReconnectApp(t, server.dial)
	logs := recordAppSentinels(t, h.a, h.p)
	h.a.Start()
	h.ready(t, nil, "one")
	until(t, h.p.drain, func() bool { return h.a.m.ChannelA != view.ChanAPending })
	if h.a.m.ChannelA != view.ChanAReady {
		t.Fatal("fixture channel A was not ready")
	}
	var token string
	select {
	case token = <-tokens:
	case <-time.After(time.Second):
		t.Fatal("fixture token unavailable")
	}
	h.a.m.Settings.NotifyWaiting, h.p.focused = true, false
	for _, tc := range []struct{ session, child string }{
		{"ph-child-1", "child " + token},
		{"ph-" + token, ""},
	} {
		h.p.notifications = nil
		h.a.m.Pending = nil
		s := proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{{Name: tc.session, ID: "$7", Created: "2026-11-06T00:00:00Z"}}}
		if tc.child != "" {
			s.Sessions[0].Spawn = &proto.TmuxSpawn{ID: "sp_0123456789abcdef", Name: tc.child, State: proto.SpawnStateRunning}
		}
		h.a.tmux = &s
		h.a.notifySession(tc.session, "body")
		if len(h.p.notifications) != 1 {
			t.Fatalf("%s: %d notifications", tc.session, len(h.p.notifications))
		}
		if strings.Contains(h.p.notifications[0].Title, token) || strings.Contains(h.p.notifications[0].Body, token) {
			t.Errorf("%s: the notification carries the token", tc.session)
		}
		// With a channel to clean it, the name still shows.
		if !strings.Contains(h.p.notifications[0].Title, "[redacted]") {
			t.Errorf("%s: title %q", tc.session, h.p.notifications[0].Title)
		}
	}
	checkAppSentinels(t, h.a, logs, token)
}

// File and diff requests the settings ask to confirm show their own verb
// and the path, not a preview's; preview.open stays a preview.
func TestConfirmSubjectsOfFileMethods(t *testing.T) {
	for _, tc := range []struct {
		method string
		want   view.ConfirmMethod
	}{
		{proto.MethodFileOpen, view.ConfirmFileOpen},
		{proto.MethodDiffOpen, view.ConfirmDiffOpen},
		{proto.MethodPreviewOpen, view.ConfirmPreview},
	} {
		subject := permissionSubject(chana.PendingRequest{Method: tc.method, Target: "/srv/app/main.go"})
		if subject.Kind != view.ReqConfirm || subject.Confirm.Method != tc.want || subject.Confirm.Target != "/srv/app/main.go" {
			t.Errorf("%s: card %+v", tc.method, subject.Confirm)
		}
	}
}
