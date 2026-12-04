package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
)

// Post never executes inline: model writes are observed only when the test
// drains the queue, between real headless UI frames, as Window.Update does.
type fakePlatform struct {
	mu              sync.Mutex
	queue           []func()
	pages           []*fakePage
	external, title string
	pageErr         error
	externalCalls   int
	savePath        string
	downloadsDir    string
	openedLocal     []string
	openLocalErr    error
	saveErr         error
	saveNames       []string
	revealed        []string
	saveGate        <-chan struct{}
	colorModes      []int
	locales         []string
	clipboard       []string
	clipboardHTML   []struct{ HTML, Text string }
	clipboardErr    error
	clipboardImages [][]byte
	// chooseFiles answers ChooseFiles, which records what it was asked;
	// confirmUpload answers ConfirmUpload, which records the totals.
	chooseFiles    func(multiple bool, accept []string) ([]LocalFile, error)
	chooseAsked    [][]string
	localFiles     func([]string) ([]LocalFile, error)
	clipboardFiles func() ([]string, error)
	clipboardImage func() ([]byte, error)
	confirmUpload  bool
	confirmAsked   []int64

	icons               []IconState
	notifications       []Notification
	focused             bool
	activations, closes int
	hides               int
}

func (p *fakePlatform) Notify(n Notification) { p.notifications = append(p.notifications, n) }
func (p *fakePlatform) Focused() bool         { return p.focused }
func (p *fakePlatform) Activate()             { p.activations++; p.focused = true }
func (p *fakePlatform) Close()                { p.closes++ }
func (p *fakePlatform) HideToTray()           { p.hides++; p.focused = false }

func (p *fakePlatform) Post(fn func())          { p.mu.Lock(); p.queue = append(p.queue, fn); p.mu.Unlock() }
func (p *fakePlatform) SetColorMode(mode int)   { p.colorModes = append(p.colorModes, mode) }
func (p *fakePlatform) SetLocale(locale string) { p.locales = append(p.locales, locale) }
func (p *fakePlatform) drain() {
	p.mu.Lock()
	queue := p.queue
	p.queue = nil
	p.mu.Unlock()
	for _, fn := range queue {
		fn()
	}
}
func (p *fakePlatform) NewPage() (Page, error) {
	if p.pageErr != nil {
		return nil, p.pageErr
	}
	page := &fakePage{}
	p.pages = append(p.pages, page)
	return page, nil
}
func (p *fakePlatform) SetTitle(s string)     { p.title = s }
func (p *fakePlatform) SetIcon(s IconState)   { p.icons = append(p.icons, s) }
func (p *fakePlatform) OpenExternal(s string) { p.external = s; p.externalCalls++ }

type fakePage struct {
	url                                 string
	urls                                []string
	load                                func(string, error)
	title                               func(string)
	navigate                            func(string) bool
	loadErr                             error
	destroyed, reloads, backs, forwards int
	canBack, canForward                 bool
	capture                             func() ([]byte, float64, error) // off the UI thread
}

func (p *fakePage) LoadURL(s string) error              { p.url = s; p.urls = append(p.urls, s); return p.loadErr }
func (p *fakePage) Reload()                             { p.reloads++ }
func (p *fakePage) GoBack()                             { p.backs++ }
func (p *fakePage) GoForward()                          { p.forwards++ }
func (p *fakePage) CanGoBack() bool                     { return p.canBack }
func (p *fakePage) CanGoForward() bool                  { return p.canForward }
func (p *fakePage) URL() string                         { return p.url }
func (p *fakePage) OnLoad(fn func(string, error))       { p.load = fn }
func (p *fakePage) OnTitle(fn func(string))             { p.title = fn }
func (p *fakePage) OnNavigate(fn func(string) bool)     { p.navigate = fn }
func (p *fakePage) View(c *ui.Context, slot ui.Element) { slot.Children(func() { ui.Text(c, "page") }) }
func (p *fakePage) Destroy()                            { p.destroyed++ }
func (p *fakePage) Capture() ([]byte, float64, error)   { return p.capture() }

type fakeTimer struct {
	d       time.Duration
	fn      func()
	stopped bool
}
type harness struct {
	a      *App
	p      *fakePlatform
	tt     *ui.Tester
	timers []*fakeTimer
	probes atomic.Int32 // load failures the app probed the server for
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{p: &fakePlatform{}}
	h.a = New(Options{Host: "it", Session: "ph-app-1", Platform: h.p})
	quietRight(h.a)
	// The harness drives a window past its first connection: the tab bar
	// and the terminal, not the start page.
	h.a.m.Start = false
	h.a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		h.timers = append(h.timers, timer)
		return func() { timer.stopped = true }
	}
	probe := h.a.probe
	h.a.probe = func(ctx context.Context, raw string) (int, bool) { h.probes.Add(1); return probe(ctx, raw) }
	h.tt = uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 880, func(c *ui.Context, _ *theme.Tokens) {
		view.Window(c, h.a.Model())
		h.a.AfterFrame()
	})
	t.Cleanup(func() { h.a.Shutdown(); h.a.Teardown(time.Second); h.p.drain() })
	return h
}
func (h *harness) frame() { h.p.drain(); h.tt.Frame() }

func until(t *testing.T, step func(), ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for app")
		}
		step()
		time.Sleep(time.Millisecond)
	}
}

// request sends p, for the shown session unless p says otherwise. The
// test's goroutine is the UI thread: it drains what the app posts.
func request(h *harness, ctx context.Context, p chana.Preview) <-chan previewResult {
	if p.Session == nil {
		p.Session = &proto.SessionInfo{Name: h.a.m.Shown}
	}
	return unownedPreview(h, ctx, p)
}

// unownedPreview sends p as it is: without a session, for none.
func unownedPreview(h *harness, ctx context.Context, p chana.Preview) <-chan previewResult {
	done := make(chan previewResult, 1)
	go func() { w, err := h.a.ShowPreview(ctx, p); done <- previewResult{w, err} }()
	return done
}
func result(t *testing.T, h *harness, done <-chan previewResult) previewResult {
	t.Helper()
	var r previewResult
	until(t, h.frame, func() bool {
		select {
		case r = <-done:
			return true
		default:
			return false
		}
	})
	return r
}
func openPreview(t *testing.T, h *harness, id, raw string) string {
	t.Helper()
	done := request(h, context.Background(), chana.Preview{ID: id, URL: raw, AgentURL: raw, Reload: true})
	until(t, h.frame, func() bool { return h.a.previewIDs[id] != "" })
	tabID := h.a.previewIDs[id]
	h.a.previewTab(tabID).page.(*fakePage).load("", nil)
	if r := result(t, h, done); r.err != nil {
		t.Fatal(r.err)
	}
	return tabID
}

func TestPreviewReuseSupersedeAndSlow(t *testing.T) {
	h := newHarness(t)
	raw := "http://localhost:39101/"
	first := request(h, context.Background(), chana.Preview{ID: "pv_1", URL: raw, Reload: true})
	until(t, h.frame, func() bool { return len(h.p.pages) == 1 })
	if h.a.m.Right.Chosen != -1 || h.a.m.Right.Tabs[0].ID != "p_1" {
		t.Fatalf("right pane %+v", h.a.m.Right)
	}
	second := request(h, context.Background(), chana.Preview{ID: "pv_2", URL: raw, Reload: true})
	until(t, h.frame, func() bool { return len(h.p.pages[0].urls) == 2 })
	if r := result(t, h, first); r.err != nil || fmt.Sprint(r.warnings) != "[superseded by a newer preview]" {
		t.Fatalf("old waiter %+v", r)
	}
	page := h.p.pages[0]
	page.load("http://localhost:39101/older", errors.New("stale failure"))
	h.frame()
	if h.a.m.Right.Tabs[0].Preview.State != view.PreviewLoading || h.probes.Load() != 0 {
		t.Fatal("stale failure was taken for the load's")
	}
	timer := h.timers[len(h.timers)-1]
	if timer.d != 15*time.Second {
		t.Fatalf("slow timer %v", timer.d)
	}
	timer.fn()
	if h.a.m.Right.Tabs[0].Preview.State != view.PreviewSlow {
		t.Fatal("preview did not become slow")
	}
	// Load events come on the UI thread and are handled at once.
	page.load("", nil)
	if h.a.m.Right.Tabs[0].Preview.State != view.PreviewLoaded {
		t.Fatal("load event was not handled at once")
	}
	if r := result(t, h, second); r.err != nil {
		t.Fatal(r.err)
	}
	if h.a.m.Right.Tabs[0].Preview.State != view.PreviewLoaded {
		t.Fatal("load did not finish")
	}
	third := request(h, context.Background(), chana.Preview{ID: "pv_3", URL: raw})
	if r := result(t, h, third); r.err != nil {
		t.Fatal(r.err)
	}
	if len(page.urls) != 2 || len(h.p.pages) != 1 {
		t.Fatal("no-reload navigated or made a page")
	}
	if h.a.previewIDs["pv_3"] != "p_1" {
		t.Fatal("reused ID mapping missing")
	}
}

func TestPreviewEvictionKeepsSelectedTab(t *testing.T) {
	h := newHarness(t)
	for i := range 5 {
		openPreview(t, h, fmt.Sprintf("pv_%d", i), fmt.Sprintf("http://localhost:39101/%d", i))
	}
	h.a.m.Right.Chosen = 2
	selected := h.a.m.Right.Tabs[2].ID
	openPreview(t, h, "pv_5", "http://localhost:39101/5")
	if len(h.a.m.Right.Tabs) != 5 || h.p.pages[0].destroyed != 1 {
		t.Fatal("oldest tab was not replaced")
	}
	if h.a.m.Right.Chosen != 1 || h.a.m.Right.Tabs[1].ID != selected {
		t.Fatal("selected tab changed on eviction")
	}
	h.a.m.Right.Tabs[0].Pinned = true
	h.a.m.Right.Chosen = 0
	openPreview(t, h, "pv_6", "http://localhost:39101/6")
	if h.p.pages[1].destroyed != 0 || h.p.pages[2].destroyed != 1 {
		t.Fatal("pinned or selected tab replaced")
	}
	for i := range h.a.m.Right.Tabs {
		h.a.m.Right.Tabs[i].Pinned = true
	}
	done := request(h, context.Background(), chana.Preview{ID: "full", URL: "http://localhost:39101/full"})
	if r := result(t, h, done); errorReason(r.err) != "not_ready" {
		t.Fatalf("full pane: %+v", r)
	}
	if len(h.a.m.Right.Tabs) != 5 || h.p.pages[len(h.p.pages)-1].destroyed != 1 {
		t.Fatal("pinned limit leaked page")
	}
}

// WebView2 fails the navigation to a page the server answers with an HTTP
// error, and shows the page: that counts as shown, with a warning. Any
// other failed navigation is a failure, the server's answer notwithstanding.
func TestPreviewHTTPAndFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	mux.HandleFunc("/broken", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	mux.HandleFunc("/hop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/missing", http.StatusFound) })
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/never-follow", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, tc := range []struct {
		path    string
		warning string // "" for load_failed
	}{
		{"/missing", "[the server answered HTTP 404]"},
		{"/broken", "[the server answered HTTP 500]"},
		{"/hop", "[the server answered HTTP 404]"},
		{"/ok", ""},
		{"/away", ""},
		{"/loop", ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			h := newHarness(t)
			raw := srv.URL + tc.path
			done := request(h, context.Background(), chana.Preview{ID: "http", URL: raw, Reload: true})
			until(t, h.frame, func() bool { return len(h.p.pages) == 1 })
			h.p.pages[0].load(raw, errors.New("WebView2 navigation failure"))
			r := result(t, h, done)
			state := h.a.m.Right.Tabs[0].Preview.State
			if tc.warning == "" {
				if errorReason(r.err) != "load_failed" || state != view.PreviewFailed {
					t.Fatalf("HTTP probe %+v, state %d", r, state)
				}
				return
			}
			if r.err != nil || fmt.Sprint(r.warnings) != tc.warning || state != view.PreviewLoaded {
				t.Fatalf("HTTP probe %+v, state %d", r, state)
			}
		})
	}
	t.Run("failure", func(t *testing.T) {
		h := newHarness(t)
		done := request(h, context.Background(), chana.Preview{ID: "bad", URL: "http://127.0.0.1:0/", Reload: true})
		until(t, h.frame, func() bool { return len(h.p.pages) == 1 })
		h.p.pages[0].load(h.p.pages[0].url, errors.New("platform description"))
		if r := result(t, h, done); errorReason(r.err) != "load_failed" {
			t.Fatalf("failure %+v", r)
		}
		p := h.a.m.Right.Tabs[0].Preview
		if p.State != view.PreviewFailed || p.Failure != "platform description" {
			t.Fatalf("preview %+v", p)
		}
	})
}

func TestPreviewCanceledAndShutdown(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := request(h, ctx, chana.Preview{ID: "canceled", URL: "http://localhost:39101/"})
	if r := result(t, h, done); !errors.Is(r.err, context.Canceled) {
		t.Fatal(r.err)
	}
	h.frame()
	if len(h.p.pages) != 0 {
		t.Fatal("canceled request created a page")
	}
	done = request(h, context.Background(), chana.Preview{ID: "waiting", URL: "http://localhost:39101/"})
	until(t, h.frame, func() bool { return len(h.p.pages) == 1 })
	h.a.Shutdown()
	if r := result(t, h, done); !errors.Is(r.err, context.Canceled) {
		t.Fatal(r.err)
	}
	if h.p.pages[0].destroyed != 1 {
		t.Fatal("shutdown did not destroy page")
	}
}

func TestActivityMappingAndLimit(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "fallback"
	id := openPreview(t, h, "pv_ok", "http://localhost:39101/path?q=kept")
	for _, e := range []chana.Event{
		{Method: proto.MethodPing},
		{Method: proto.MethodHello},
		{Method: proto.MethodPreviewOpen, Session: &proto.SessionInfo{Name: "ph-other-2"}, Preview: &chana.PreviewEvent{ID: "pv_ok", URL: "http://user:pw@localhost:39101/path?token=secret#secret"}},
		{Method: proto.MethodPreviewOpen, Preview: &chana.PreviewEvent{Title: "given", URL: "http://localhost:39101/"}, Err: fmt.Errorf("wrapped: %w", proto.Errorf(proto.CodePortNotListening, "private message"))},
		{Method: proto.MethodPreviewOpen, Err: errors.New("private message")},
	} {
		h.a.onEvent(e)
	}
	h.frame()
	acts := h.a.m.Activity
	if len(acts) != 3 {
		t.Fatalf("activities %+v", acts)
	}
	if acts[0].TabID != id || acts[0].Title != "localhost:39101" || acts[0].Detail != "http://localhost:39101/path" || acts[0].Session != "ph-other-2" {
		t.Fatalf("success %+v", acts[0])
	}
	// For no session: it shows under all sessions only.
	if acts[1].Error != "port_not_listening" || acts[1].TabID != "" || acts[1].Title != "given" || acts[1].Session != "" {
		t.Fatalf("failure %+v", acts[1])
	}
	if acts[2].Error != "error" || acts[2].Detail != "" {
		t.Fatalf("malformed %+v", acts[2])
	}
	for i := range 201 {
		h.a.onEvent(chana.Event{Method: proto.MethodPreviewOpen, Preview: &chana.PreviewEvent{Title: fmt.Sprint(i)}})
	}
	h.frame()
	if len(h.a.m.Activity) != 200 || h.a.m.Activity[0].Title != "1" {
		t.Fatal("activity limit")
	}
}

func TestPageActionsAndSafeExternalURL(t *testing.T) {
	h := newHarness(t)
	id := openPreview(t, h, "pv", "http://localhost:39101/")
	page := h.p.pages[0]
	// The page navigates on its own; the address bar follows it as it
	// loads, and the browser opens what the address bar shows.
	for _, tc := range []struct{ current, want string }{
		{"file:///etc/passwd", "http://localhost:39101/"},
		{"javascript:alert(1)", "http://localhost:39101/"},
		{"ws://localhost:39101/", "http://localhost:39101/"},
		{"not a url", "http://localhost:39101/"},
		{"https://user:password@EXAMPLE.com/next?q=1", "https://example.com/next?q=1"},
	} {
		page.url = tc.current
		page.load("", nil)
		h.a.m.Do(view.Action{Kind: view.DoPreviewOpenBrowser, Tab: id})
		if h.p.external != tc.want || h.a.previewTab(id).model.Current != tc.want {
			t.Fatalf("external %q, address bar %q, want %q", h.p.external, h.a.previewTab(id).model.Current, tc.want)
		}
	}
	page.canBack, page.canForward = true, true
	for _, kind := range []view.ActionKind{view.DoPreviewReload, view.DoPreviewBack, view.DoPreviewForward} {
		h.a.m.Do(view.Action{Kind: kind, Tab: id})
	}
	if page.reloads != 1 || page.backs != 1 || page.forwards != 1 {
		t.Fatal("page actions")
	}
	if !h.a.previewTab(id).model.CanBack || !h.a.previewTab(id).model.CanForward {
		t.Fatal("history availability")
	}
	// The view removes the model entry before emitting DoCloseTab.
	h.a.m.Right.Tabs = nil
	h.a.m.Right.Chosen = -1
	h.a.m.Do(view.Action{Kind: view.DoCloseTab, Tab: id})
	h.a.m.Do(view.Action{Kind: view.DoCloseTab, Tab: id})
	if page.destroyed != 1 {
		t.Fatal("close did not destroy once")
	}
}

func TestHelloSnapshotAndPerSessionPanes(t *testing.T) {
	h := newHarness(t)
	origin := proto.Origin{Tmux: &proto.TmuxOrigin{Pane: "%1"}}
	h.a.terminals["one"] = &terminalTab{id: "t_1"}
	h.a.terminals["two"] = &terminalTab{id: "t_2"}
	h.a.m.Mounted, h.a.m.Shown = []string{"one", "two"}, "one"
	h.frame()
	s := h.a.session(origin)
	if s == nil || s.Name != "one" || *s.Tab != "t_1" || !s.Visible {
		t.Fatalf("session %+v", s)
	}
	*s.Tab = "mutated"
	if *h.a.session(origin).Tab != "t_1" {
		t.Fatal("snapshot exposed pointer")
	}
	if h.a.session(proto.Origin{}) != nil {
		t.Fatal("non-tmux origin resolved")
	}
	first := openPreview(t, h, "one-preview", "http://localhost:39101/one")
	h.a.m.Right.Chosen = 0
	// The real tab bar changes Shown without Do, even when Ended means
	// the terminal builder is skipped. Check immediately after its frame.
	h.a.m.Ended["two"] = true
	if err := h.tt.Click("two"); err != nil {
		t.Fatal(err)
	}
	if h.a.session(origin).Name != "two" || len(h.a.m.Right.Tabs) != 0 || h.a.m.Right.Chosen != -1 {
		t.Fatal("frame did not publish shown session")
	}
	openPreview(t, h, "two-preview", "http://localhost:39101/two")
	// A background session's preview must not change the visible pane.
	done := request(h, context.Background(), chana.Preview{ID: "background", URL: "http://localhost:39101/background", Session: &proto.SessionInfo{Name: "one"}})
	until(t, h.frame, func() bool { return len(h.p.pages) == 3 })
	h.p.pages[2].load("", nil)
	if r := result(t, h, done); r.err != nil {
		t.Fatal(r.err)
	}
	if len(h.a.m.Right.Tabs) != 1 {
		t.Fatal("background preview changed pane")
	}
	h.a.m.Shown = "one"
	h.frame()
	if len(h.a.m.Right.Tabs) != 2 || h.a.m.Right.Tabs[0].ID != first || h.a.m.Right.Chosen != 0 {
		t.Fatal("per-session pane lost selection")
	}
	h.a.m.Mounted, h.a.m.Shown = []string{"one"}, "one"
	h.frame()
	r, ok := h.tt.Find("one")
	if !ok {
		t.Fatal("terminal tab missing")
	}
	h.tt.ClickAt(r.X+r.W+theme.Space(1.5)+9, r.Y+r.H/2)
	if len(h.a.m.Mounted) != 0 {
		t.Fatal("the view did not close the last terminal tab")
	}
	if h.a.session(origin) != nil {
		t.Fatal("closed last tab kept hello session")
	}
}

func TestConnectionProblems(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want view.ConnProblem
	}{
		{&sshx.UnknownHostError{}, view.ProblemHostKey}, {&sshx.HostKeyMismatchError{}, view.ProblemHostKeyChanged},
		{&sshx.PassphraseError{Canceled: true}, view.ProblemPassphrase}, {&sshx.PassphraseError{}, view.ProblemPassphraseWrong},
		{&sshx.AuthenticationError{}, view.ProblemAuth}, {&sshx.NoIdentityError{}, view.ProblemNoIdentity},
		{&sshx.ConnectError{}, view.ProblemUnreachable}, {&sshx.HandshakeError{}, view.ProblemUnreachable},
		{context.DeadlineExceeded, view.ProblemUnreachable}, {errors.New("ProxyCommand"), view.ProblemFailed},
	} {
		wrapped := fmt.Errorf("wrapped: %w", tc.err)
		if got := connProblem(wrapped, false); got != tc.want {
			t.Errorf("%T: %v, want %v", tc.err, got, tc.want)
		}
		if got := connProblem(wrapped, true); got != view.ProblemNone {
			t.Errorf("connected %T: %v", tc.err, got)
		}
	}
	h := newHarness(t)
	h.a.onState(conn.State{Kind: conn.Connected})
	if h.a.m.Groups[0].Sessions[0].Offline {
		t.Fatal("connected session stayed offline")
	}
	h.a.onState(conn.State{Kind: conn.Disconnected, Err: errors.New("connection lost")})
	if h.a.m.Host.State != view.ConnDisconnected || h.a.m.Host.Problem != view.ProblemNone || h.a.m.ChannelA != view.ChanAPending || !h.a.m.Groups[0].Sessions[0].Offline {
		t.Fatal("disconnect model")
	}
}

func TestStartValidationAndTeardownBeforeStart(t *testing.T) {
	for _, name := range []string{"", "bad.name", "bad:name", "bad\x00name"} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			p := &fakePlatform{}
			a := New(Options{Host: "it", Session: name, Platform: p})
			a.Start()
			if a.m.Host.Problem != view.ProblemFailed || a.m.Host.State != view.ConnDisconnected {
				t.Fatal("invalid session accepted")
			}
			a.Teardown(time.Second)
		})
	}
	p := &fakePlatform{}
	a := New(Options{Host: "it", Session: "it's fine", Platform: p, TmuxSocket: "/tmp/it's mine"})
	if cmd := a.attachCommand("it's fine"); cmd != "tmux -u -S '/tmp/it'\\''s mine' new-session -A -s 'it'\\''s fine' \\; set-option status off" {
		t.Fatal(cmd)
	}
	if cmd := a.attachCommand("a#[x"); !strings.Contains(cmd, "new-session -A -s 'a#[x' ") {
		t.Errorf("attach of a name with a style in it: %q", cmd)
	}
	if cmd := a.attachCommand("a#(id)"); !strings.Contains(cmd, "new-session -A -s 'a##(id)' ") {
		t.Fatal(cmd)
	}
	a.Teardown(time.Second)
	a.Teardown(time.Second)
	a.Start()
	if a.started {
		t.Fatal("Start after teardown")
	}
}

func TestLogsDoNotFormatSensitiveErrors(t *testing.T) {
	p := &fakePlatform{}
	var logs strings.Builder
	a := New(Options{Host: "it", Session: "ph-it-1", Platform: p, Logf: func(f string, args ...any) { fmt.Fprintf(&logs, f, args...) }})
	defer a.Teardown(time.Second)
	a.onState(conn.State{Kind: conn.Disconnected, Err: errors.New("private-key-password-token-sentinel")})
	a.onEvent(chana.Event{Method: proto.MethodPreviewOpen, Summary: "preview failed", Err: errors.New("private-key-password-token-sentinel")})
	p.drain()
	if strings.Contains(logs.String(), "sentinel") {
		t.Fatal("sensitive error in logs")
	}
}

func TestFailedDialAndBoundedTeardown(t *testing.T) {
	h := newHarness(t)
	h.a.o.Dial = func(context.Context) (*ssh.Client, error) { return nil, &sshx.AuthenticationError{} }
	h.a.Start()
	until(t, h.frame, func() bool { return h.a.m.Host.State == view.ConnDisconnected })
	if h.a.m.Host.Problem != view.ProblemAuth {
		t.Fatal("manager callback did not classify failure")
	}
	h.a.Teardown(time.Second)
	select {
	case <-h.a.manager.Done():
	default:
		t.Fatal("manager did not stop after failed dial")
	}

	a := New(Options{Platform: &fakePlatform{}})
	release := make(chan struct{})
	a.worker(func() { <-release })
	start := time.Now()
	a.Teardown(10 * time.Millisecond)
	if time.Since(start) > 250*time.Millisecond {
		t.Fatal("teardown exceeded timeout")
	}
	close(release)
	a.Teardown(time.Second)
	select {
	case <-a.teardownDone:
	default:
		t.Fatal("cleanup did not finish after stalled worker returned")
	}
}

func TestCanceledDialAndDetach(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	canceled := make(chan struct{})
	h.a.o.Dial = func(ctx context.Context) (*ssh.Client, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}
	h.a.Start()
	<-started
	h.a.Shutdown()
	h.a.Teardown(time.Second)
	select {
	case <-canceled:
	default:
		t.Fatal("teardown did not cancel in-flight dial")
	}

	a := New(Options{Platform: &fakePlatform{}})
	closed := make(chan struct{})
	a.terminals["one"] = &terminalTab{id: "t_1", close: func() { close(closed) }}
	a.m.Mounted, a.m.Shown = []string{"one"}, "one"
	a.AfterFrame()
	a.m.Do(view.Action{Kind: view.DoDetach, Session: "one"})
	if a.terminals["one"] != nil || a.session(proto.Origin{Tmux: &proto.TmuxOrigin{}}) != nil {
		t.Fatal("detached terminal still present")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("detach did not close terminal asynchronously")
	}
	a.Shutdown()
	a.Teardown(time.Second)
}

func TestTerminalExitGracePeriod(t *testing.T) {
	for _, reason := range []string{"session ended", "connection lost", "tab replaced"} {
		t.Run(reason, func(t *testing.T) {
			h := newHarness(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &connection{ctx: ctx, cancel: cancel}
			tab := &terminalTab{id: "t_1"}
			h.a.current, h.a.terminals["one"] = c, tab
			h.a.terminalExited(c, tab)
			h.frame()
			if h.a.m.Ended["one"] {
				t.Fatal("session ended before grace period")
			}
			timer := h.timers[len(h.timers)-1]
			if timer.d != 2*time.Second {
				t.Fatalf("grace period %v", timer.d)
			}
			switch reason {
			case "connection lost":
				cancel()
			case "tab replaced":
				h.a.terminals["one"] = &terminalTab{id: "t_2"}
			}
			timer.fn()
			if got, want := h.a.m.Ended["one"], reason == "session ended"; got != want {
				t.Fatalf("Ended = %v, want %v", got, want)
			}
		})
	}
}

func TestRedirectAndHistoryAfterLoad(t *testing.T) {
	h := newHarness(t)
	done := request(h, context.Background(), chana.Preview{ID: "redirect", URL: "http://localhost:39101/", Reload: true})
	until(t, h.frame, func() bool { return len(h.p.pages) == 1 })
	page := h.p.pages[0]
	page.url = "http://localhost:39101/redirected"
	page.load("", nil)
	if r := result(t, h, done); r.err != nil {
		t.Fatal(r.err)
	}
	page.canBack, page.canForward = true, true
	page.load("", nil)
	h.frame()
	if !h.a.m.Right.Tabs[0].Preview.CanBack || !h.a.m.Right.Tabs[0].Preview.CanForward {
		t.Fatal("history not updated after a later navigation")
	}
}

// An older navigation's load event cannot finish a load begun after it:
// load events come on the UI thread, in order with posted work.
func TestOlderLoadEventKeepsNewerLoad(t *testing.T) {
	h := newHarness(t)
	raw := "http://localhost:39101/"
	first := request(h, context.Background(), chana.Preview{ID: "pv_1", URL: raw, Reload: true})
	until(t, h.frame, func() bool { return len(h.p.pages) == 1 })
	second := request(h, context.Background(), chana.Preview{ID: "pv_2", URL: raw, Reload: true})
	until(t, func() { time.Sleep(time.Millisecond) }, func() bool {
		h.p.mu.Lock()
		defer h.p.mu.Unlock()
		return len(h.p.queue) > 0
	})
	page := h.p.pages[0]
	page.load("", nil) // the first navigation finishes before the second request runs
	if r := result(t, h, first); r.err != nil || len(r.warnings) != 0 {
		t.Fatalf("first %+v", r)
	}
	until(t, h.frame, func() bool { return len(page.urls) == 2 })
	select {
	case r := <-second:
		t.Fatalf("second finished by the first's event: %+v", r)
	default:
	}
	if h.a.m.Right.Tabs[0].Preview.State != view.PreviewLoading {
		t.Fatal("second load is not loading")
	}
	page.load("", nil)
	if r := result(t, h, second); r.err != nil {
		t.Fatal(r.err)
	}
}

// Reusing an agent's tab for the same URL neither selects it nor changes
// the session shown (AGENTS.md invariant 4); a tab the user pinned, or
// opened, is not reused at all (protocol §5.6 rule 3).
func TestPreviewReuseKeepsUserTabs(t *testing.T) {
	h := newHarness(t)
	raw := "http://localhost:39101/"
	id := openPreview(t, h, "pv_1", raw)
	shown := h.a.m.Shown
	for _, reload := range []bool{true, false} {
		done := request(h, context.Background(), chana.Preview{ID: fmt.Sprint("reuse-", reload), URL: raw, Reload: reload})
		if reload {
			until(t, h.frame, func() bool { return len(h.p.pages[0].urls) == 2 })
			h.p.pages[0].load("", nil)
		}
		if r := result(t, h, done); r.err != nil {
			t.Fatal(r.err)
		}
		if len(h.p.pages) != 1 || h.a.m.Right.Chosen != -1 || h.a.m.Shown != shown {
			t.Fatalf("reuse (reload %v): %d pages, chosen %d, shown %q", reload, len(h.p.pages), h.a.m.Right.Chosen, h.a.m.Shown)
		}
	}
	h.a.m.Right.Tabs[0].Pinned = true
	pinned := openPreview(t, h, "pv_pinned", raw)
	h.a.m.Right.Tabs[1].Agent = false
	user := openPreview(t, h, "pv_user", raw)
	if pinned == id || user == id || user == pinned || len(h.p.pages) != 3 || len(h.p.pages[0].urls) != 2 || len(h.p.pages[1].urls) != 1 {
		t.Fatalf("a pinned or user tab was reused: %s %s %s", id, pinned, user)
	}
	if h.a.m.Right.Chosen != -1 || h.a.m.Shown != shown {
		t.Fatal("new tab selected or session switched")
	}
}

// The window's title is the shown terminal's, or the host's when it has
// none, and follows the session shown.
func TestWindowTitleFollowsShownSession(t *testing.T) {
	h := newHarness(t)
	h.a.terminals["one"] = &terminalTab{id: "t_1", title: "vim one"}
	h.a.terminals["two"] = &terminalTab{id: "t_2"}
	h.a.m.Mounted, h.a.m.Shown = []string{"one", "two"}, "one"
	h.frame()
	if h.p.title != "vim one" {
		t.Fatalf("title %q", h.p.title)
	}
	h.a.m.Shown = "two"
	h.frame()
	if h.p.title != "it" {
		t.Fatalf("title %q, want the host's", h.p.title)
	}
}

func TestPreviewReleaseClearsPendingIDs(t *testing.T) {
	for _, action := range []string{"close", "evict", "session", "unowned", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			a := newRightTabsApp(t)
			owner := a.m.Shown
			if action == "unowned" {
				owner = unownedOwner
			}
			tab, err := a.newPreview(owner, previewForPort(30312), true)
			if err != nil {
				t.Fatal(err)
			}
			other, err := a.newPreview("other", previewForPort(30313), true)
			if err != nil {
				t.Fatal(err)
			}
			a.previewIDs["pending-one"], a.previewIDs["pending-two"] = tab.id, tab.id
			a.previewIDs["unrelated"] = other.id
			// The old connection's completion never reaches previewIDs cleanup.
			ctx, cancel := context.WithCancel(a.ctx)
			cancel()
			stale := &connection{ctx: ctx}
			a.connectionEvent(stale, chana.Event{Method: proto.MethodPreviewOpen, Preview: &chana.PreviewEvent{ID: "pending-one"}})
			a.o.Platform.(*fakePlatform).drain()
			if a.previewIDs["pending-one"] != tab.id {
				t.Fatal("fixture did not retain the stale connection's mapping")
			}
			switch action {
			case "close":
				a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
			case "evict":
				for i := range 5 {
					addFileTab(t, a, owner, fmt.Sprintf("file-%d", i), true)
				}
			case "session":
				a.dropSession(owner)
			case "unowned":
				a.clearUnowned(tab.id)
			case "shutdown":
				a.Shutdown()
			}
			if _, found := a.previewIDs["pending-one"]; found {
				t.Error("released preview retained its first pending mapping")
			}
			if _, found := a.previewIDs["pending-two"]; found {
				t.Error("released preview retained another pending mapping")
			}
			if action != "shutdown" && a.previewIDs["unrelated"] != other.id {
				t.Error("preview release cleared an unrelated mapping")
			}
			if tab.page.(*fakePage).destroyed != 1 {
				t.Fatal("preview was not released exactly once")
			}
		})
	}
}

func (p *fakePlatform) SaveFile(name string) (string, error) {
	p.mu.Lock()
	p.saveNames = append(p.saveNames, name)
	destination, err, gate := p.savePath, p.saveErr, p.saveGate
	p.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return destination, err
}
func (p *fakePlatform) ShowInFolder(localPath string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.revealed = append(p.revealed, localPath)
}

func (p *fakePlatform) DownloadsDirectory() (string, error) { return p.downloadsDir, nil }
func (p *fakePlatform) WriteClipboard(text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clipboardErr != nil {
		return p.clipboardErr
	}
	p.clipboard = append(p.clipboard, text)
	return nil
}
func (p *fakePlatform) WriteClipboardHTML(html, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clipboardErr != nil {
		return p.clipboardErr
	}
	p.clipboardHTML = append(p.clipboardHTML, struct{ HTML, Text string }{html, text})
	return nil
}
func (p *fakePlatform) WriteClipboardImage(png []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.clipboardErr != nil {
		return p.clipboardErr
	}
	p.clipboardImages = append(p.clipboardImages, png)
	return nil
}
func (p *fakePlatform) ChooseFiles(multiple bool, accept []string) ([]LocalFile, error) {
	p.mu.Lock()
	p.chooseAsked = append(p.chooseAsked, accept)
	choose := p.chooseFiles
	p.mu.Unlock()
	if choose == nil {
		return nil, nil
	}
	return choose(multiple, accept)
}
func (p *fakePlatform) ConfirmUpload(total int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.confirmAsked = append(p.confirmAsked, total)
	return p.confirmUpload
}
func (p *fakePlatform) OpenLocal(localPath string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.openedLocal = append(p.openedLocal, localPath)
	return p.openLocalErr
}

func (p *fakePlatform) LocalFiles(paths []string) ([]LocalFile, error) {
	p.mu.Lock()
	fn := p.localFiles
	p.mu.Unlock()
	if fn == nil {
		return nil, nil
	}
	return fn(paths)
}
func (p *fakePlatform) ClipboardImage() ([]byte, error) {
	p.mu.Lock()
	fn := p.clipboardImage
	p.mu.Unlock()
	if fn == nil {
		return nil, nil
	}
	return fn()
}

func (p *fakePlatform) ClipboardFiles() ([]string, error) {
	p.mu.Lock()
	fn := p.clipboardFiles
	p.mu.Unlock()
	if fn == nil {
		return nil, nil
	}
	return fn()
}
