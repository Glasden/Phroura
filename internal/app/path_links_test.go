package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func TestPathLinkOutcomesAndTimers(t *testing.T) {
	for _, kind := range []string{"file", "dir", "missing", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			a, p, c := fileApp(t, &fileServer{data: map[string][]byte{"/project/a.go": []byte("package main")}})
			gate := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(gate) }) }
			defer release()
			filePath := "/project/a.go"
			f := &fileServe{pathGate: gate, pathStarted: make(chan struct{}, 1), pathParams: make(chan proto.PathResolveParams, 1), result: proto.PathResolveResult{Path: &filePath, Kind: kind, Line: 12}}
			if kind == "missing" {
				f.result.Path = nil
			}
			startFileServe(a, c, f)
			readyFileServe(t, p, c)
			a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/project", 0, window(true, pane("%4", "zsh", "", true)))}}
			a.tmux.Sessions[0].Windows[0].Panes[0].CWD = "/actual"
			a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "one"}}}}
			a.sessionDirs = map[string]string{"one": "/project"}
			tab := &terminalTab{connection: c}
			a.terminals["one"] = tab
			var timers []*fakeTimer
			a.after = func(d time.Duration, fn func()) func() {
				timer := &fakeTimer{d: d, fn: fn}
				timers = append(timers, timer)
				return func() { timer.stopped = true }
			}
			a.openPathLink(tab, "src/a.go:12")
			until(t, p.drain, func() bool { return len(f.pathParams) > 0 })
			params := <-f.pathParams
			if params.Pane == nil || *params.Pane != "%4" || params.CWD != nil {
				t.Fatalf("params=%+v", params)
			}
			if len(timers) != 2 || timers[0].d != 300*time.Millisecond || timers[1].d != 3*time.Second {
				t.Fatal("UI deadlines changed")
			}
			timers[0].fn()
			if len(a.linkToasts) != 1 || !a.linkToasts[0].resolving {
				t.Fatal("no 300ms resolving toast")
			}
			a.linkToasts = nil
			if kind == "timeout" {
				timers[1].fn()
				if len(a.linkToasts) != 1 || a.linkToasts[0].dir != "/actual" {
					t.Fatal("no timeout directory")
				}
				if _, ready := c.serveClient().Hello(); !ready {
					t.Fatal("UI timeout canceled serve")
				}
			}
			release()
			a.workers.Wait()
			p.drain()
			if kind == "file" {
				models := a.rightPane("one").Tabs
				if len(models) != 1 || models[0].File.Path != filePath || models[0].File.Line != 12 || models[0].Agent {
					t.Fatal("file result did not open in clicked session")
				}
				if !timers[0].stopped || !timers[1].stopped {
					t.Fatal("timers left running")
				}
			} else if kind == "dir" {
				models := a.rightPane("one").Tabs
				if len(models) != 1 || models[0].Kind != view.TabBrowse || models[0].Browse.Dir != filePath {
					t.Fatalf("directory result did not open the file browser: %+v", models)
				}
			} else if len(a.rightTabs) != 0 {
				t.Fatal("missing or late result opened a tab")
			}
			if (kind == "file" || kind == "dir") && (len(a.linkToasts) != 1 || !a.linkToasts[0].close) {
				t.Fatal("successful resolution did not close the resolving toast")
			}
			if kind == "missing" && (len(a.linkToasts) != 1 || a.linkToasts[0].dir != "/actual") {
				t.Fatal("missing result did not show directory")
			}
			if kind == "timeout" && (len(a.linkToasts) != 1 || f.dials.Load() != 1) {
				t.Fatal("late result changed UI or restarted serve")
			}
		})
	}
}

// TestChatFileURLOpensTheServerFile: a reply's file: URL, as Antigravity writes them,
// is looked up as the path it names, lines and all, and opens in the session's right
// island at its first line (ADR-0090 §6).
func TestChatFileURLOpensTheServerFile(t *testing.T) {
	target := "/project/a b.go"
	a, p, c := fileApp(t, &fileServer{data: map[string][]byte{target: []byte("package main")}})
	f := &fileServe{pathParams: make(chan proto.PathResolveParams, 1), result: proto.PathResolveResult{Path: &target, Kind: "file", Line: 19}}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/project", 0, window(true, pane("%4", "agy", "", true)))}}
	a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "one"}}}}
	a.sessionDirs = map[string]string{"one": "/project"}
	a.terminals["one"] = &terminalTab{connection: c}
	a.after = func(time.Duration, func()) func() { return func() {} }
	a.do(view.Action{Kind: view.DoChatLink, Session: "one", Path: "file:///project/a%20b.go#L19-L20"})
	until(t, p.drain, func() bool { return len(f.pathParams) > 0 })
	if params := <-f.pathParams; params.Text != "/project/a b.go#L19-L20" {
		t.Fatalf("resolved %q", params.Text)
	}
	a.workers.Wait()
	p.drain()
	models := a.rightPane("one").Tabs
	if len(models) != 1 || models[0].File.Path != target || models[0].File.Line != 19 {
		t.Fatalf("opened %+v", models)
	}
	if len(a.linkToasts) != 0 {
		t.Fatalf("toasts %+v", a.linkToasts)
	}
}

func TestPathLinkFallbackAndUnavailable(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "one"}}}}
	a.sessionDirs = map[string]string{"one": "/project"}
	tab := &terminalTab{connection: c}
	a.terminals["one"] = tab
	a.openPathLink(tab, "a.txt")
	if len(a.linkToasts) != 1 || a.linkToasts[0].dir != "/project" {
		t.Fatal("not-ready did not show missing")
	}
	a.linkToasts = nil
	f := &fileServe{pathParams: make(chan proto.PathResolveParams, 1)}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	a.openPathLink(tab, "a.txt")
	until(t, p.drain, func() bool { return len(f.pathParams) > 0 })
	params := <-f.pathParams
	if params.Pane != nil || params.CWD == nil || *params.CWD != "/project" {
		t.Fatalf("fallback params=%+v", params)
	}
	a.workers.Wait()
	p.drain()
	if len(a.linkToasts) != 1 {
		t.Fatal("missing fallback toast")
	}
	a.linkToasts = nil
	ctx, cancel := context.WithCancel(a.ctx)
	cancel()
	a.current = &connection{ctx: ctx, cancel: cancel}
	a.openPathLink(tab, "a.txt")
	if len(a.linkToasts) != 1 {
		t.Fatal("offline path did not show missing")
	}
	a.current = c
}

func TestPathLinkLateBeforeTimerPost(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	target := "/a"
	f := &fileServe{pathGate: gate, pathParams: make(chan proto.PathResolveParams, 1), result: proto.PathResolveResult{Path: &target, Kind: "file"}}
	startFileServe(a, c, f)
	readyFileServe(t, p, c)
	tab := &terminalTab{connection: c}
	a.terminals["one"] = tab
	a.m.Groups = []view.Group{{Dir: "/project", Sessions: []widget.Session{{Name: "one"}}}}
	a.sessionDirs = map[string]string{"one": "/project"}
	now := time.Now()
	a.now = func() time.Time { return now }
	a.after = func(time.Duration, func()) func() { return func() {} }
	a.openPathLink(tab, "a.txt")
	until(t, p.drain, func() bool { return len(f.pathParams) > 0 })
	now = now.Add(4 * time.Second)
	release()
	a.workers.Wait()
	p.drain()
	if len(a.rightTabs) != 0 || len(a.linkToasts) != 1 {
		t.Fatal("late response won against a delayed timer post")
	}
}

func TestPathLinkToastRendered(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "ph-app-1"
	h.a.linkToasts = []linkToast{{dir: "/project/\u202euntrusted"}}
	h.frame()
	if len(h.a.linkToasts) != 0 {
		t.Fatal("toast queue not consumed by terminal callback")
	}
	found := false
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "/project/") {
			found = true
			if strings.ContainsRune(text, '\u202e') {
				t.Fatal("raw path control reached toast")
			}
		}
	}
	if !found {
		t.Fatalf("no path toast: %v", h.tt.Texts())
	}
}

func TestPathLinkToastLocaleAndClose(t *testing.T) {
	for _, locale := range []string{"en", "zh-Hans"} {
		t.Run(locale, func(t *testing.T) {
			a := New(Options{Platform: &fakePlatform{}})
			t.Cleanup(a.cancel)
			a.linkToasts = []linkToast{{resolving: true}}
			tt := uitest.New(t, uitest.Env{Locale: locale}, 900, 600, func(c *ui.Context, _ *theme.Tokens) {
				a.showLinkToasts(c)
				ui.Text(c, "terminal")
			})
			tx := locales.In(locale)
			if !tt.HasText(tx.LinkResolving()) {
				t.Fatalf("toast ignored context locale: %v", tt.Texts())
			}
			a.linkToasts = []linkToast{{close: true}}
			tt.Frame()
			if tt.HasText(tx.LinkResolving()) {
				t.Fatal("resolving toast did not close")
			}
			dir := "/project/\u202euntrusted"
			a.linkToasts = []linkToast{{dir: dir}}
			tt.Frame()
			if !tt.HasText(tx.LinkNotFound(textsafe.MiddlePath(dir, 64))) {
				t.Fatal("directory toast ignored context locale")
			}
			a.linkToasts = []linkToast{{}}
			tt.Frame()
			if !tt.HasText(tx.LinkNotFoundNoDir()) {
				t.Fatal("no-directory toast ignored context locale")
			}
		})
	}
}
