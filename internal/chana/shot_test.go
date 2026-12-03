package chana

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

type shotCall struct {
	target ShotTarget
	delay  time.Duration
	out    string
}

// fakeShots stands for the app's previews: targets by ID, the latest per
// session, and the page each one is, as the app tells it, right before
// and right after its capture.
type fakeShots struct {
	mu          sync.Mutex
	targets     map[string]ShotTarget
	latest      map[string]string     // session → preview ID
	moved       map[string]ShotTarget // preview ID → the page before the capture
	after       map[string]ShotTarget // preview ID → the page after it
	calls       []shotCall
	beforeCheck func(after bool)
}

func (f *fakeShots) FindPreview(previewID, session string) (ShotTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if previewID == "" {
		previewID = f.latest[session]
	}
	t, ok := f.targets[previewID]
	if !ok {
		return ShotTarget{}, proto.Errorf(proto.CodeNotFound, "no such preview")
	}
	return t, nil
}

func (f *fakeShots) Screenshot(_ context.Context, target ShotTarget, delay time.Duration, out string, check func(ShotTarget) error) (proto.PreviewScreenshotResult, error) {
	f.mu.Lock()
	before, ok := f.moved[target.PreviewID]
	if !ok {
		before = target
	}
	after, ok := f.after[target.PreviewID]
	if !ok {
		after = before
	}
	f.mu.Unlock()
	if f.beforeCheck != nil {
		f.beforeCheck(false)
	}
	if err := check(before); err != nil {
		return proto.PreviewScreenshotResult{}, err
	}
	if f.beforeCheck != nil {
		f.beforeCheck(true)
	}
	if err := check(after); err != nil {
		return proto.PreviewScreenshotResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, shotCall{target, delay, out})
	return proto.PreviewScreenshotResult{Path: "/home/u/.phroura/shots/x-" + target.PreviewID + ".png", Width: 984, Height: 1040, Scale: 2, URL: after.URL}, nil
}

func (f *fakeShots) add(t ShotTarget) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.targets == nil {
		f.targets = map[string]ShotTarget{}
	}
	f.targets[t.PreviewID] = t
}

func (f *fakeShots) captured() []shotCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func noCard(t *testing.T, cards <-chan PendingRequest) {
	t.Helper()
	select {
	case r := <-cards:
		t.Fatalf("unexpected card %+v", r)
	default:
	}
}

func TestScreenshotLevels(t *testing.T) {
	shots := &fakeShots{latest: map[string]string{"ph-test-1": "pv_1"}}
	shots.add(ShotTarget{Tab: "p_1", PreviewID: "pv_1", URL: "https://app.example.com/admin", Session: "ph-test-1"})
	shots.add(ShotTarget{Tab: "p_2", PreviewID: "pv_2", URL: "http://localhost:5173/", Tunneled: true})
	shots.add(ShotTarget{Tab: "p_3", PreviewID: "pv_3", URL: "https://user:pw@Mail.Example.com./inbox?id=7", Session: "ph-other"})
	// Loopback but on no tunnel: a service of the user's own computer.
	shots.add(ShotTarget{Tab: "p_4", PreviewID: "pv_4", URL: "http://127.0.0.1:8888/tree"})
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Shots = shots })
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Methods, proto.MethodPreviewScreenshot) {
		t.Fatalf("hello lacks preview.screenshot: %v", res.Methods)
	}

	// The session's own tab, on any host, and neither ID nor URL: its
	// latest. No card.
	var shot proto.PreviewScreenshotResult
	delay := 0
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{DelayMs: &delay, Out: "/tmp/a.png"}, &shot); err != nil {
		t.Fatal(err)
	}
	got := shots.captured()
	if len(got) != 1 || got[0].target.Tab != "p_1" || got[0].delay != 0 || got[0].out != "/tmp/a.png" || shot.Width != 984 {
		t.Fatalf("captures %+v result %+v", got, shot)
	}
	// A tunneled page no session opened: no card either; delay defaults.
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_2"}, &shot); err != nil {
		t.Fatal(err)
	}
	if got := shots.captured(); len(got) != 2 || got[1].delay != proto.DefaultScreenshotDelayMs*time.Millisecond {
		t.Fatalf("captures %+v", got)
	}
	noCard(t, cards)

	// Another session's page on another host: a card, its URL without
	// the user info, the host as the grant.
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_3"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("pv_3: %+v %v", pending, err)
	}
	r := receiveCard(t, cards)
	if r.Method != proto.MethodPreviewScreenshot || r.Target != "https://Mail.Example.com./inbox?id=7" || r.GrantKey != "mail.example.com" {
		t.Fatalf("card %+v", r)
	}
	if len(shots.captured()) != 2 {
		t.Fatal("captured before confirmation")
	}
	if !r.Decide(AllowAlways) {
		t.Fatal("decide")
	}
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &shot); err != nil {
		t.Fatal(err)
	}
	if got := shots.captured(); len(got) != 3 || got[2].target.Tab != "p_3" {
		t.Fatalf("captures %+v", got)
	}
	// The result has no user info either.
	if shot.URL != "https://Mail.Example.com./inbox?id=7" {
		t.Fatalf("result URL %q", shot.URL)
	}
	// The grant covers the host for this session.
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_3"}, &shot); err != nil {
		t.Fatal(err)
	}
	noCard(t, cards)

	// A loopback page on no tunnel asks; its grant is the host and port.
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_4"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("pv_4: %+v %v", pending, err)
	}
	if r := receiveCard(t, cards); r.GrantKey != "127.0.0.1:8888" {
		t.Fatalf("card %+v", r)
	} else {
		r.Decide(Deny)
	}

	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_9"}, nil); err == nil {
		t.Fatal("unknown preview")
	} else {
		wantCode(t, err, proto.CodeNotFound)
	}
	events, _ := h.rec.snapshot()
	var logged int
	for _, e := range events {
		if e.Method == proto.MethodPreviewScreenshot && e.Err == nil && e.Preview != nil && e.Preview.ID != "" {
			logged++
		}
	}
	if logged != 4 {
		t.Fatalf("%d screenshot events, want 4: %+v", logged, events)
	}
}

func TestShotSituation(t *testing.T) {
	owner := &proto.SessionInfo{Name: "ph-test-1"}
	for _, tc := range []struct {
		target    ShotTarget
		host, key string
		owned     bool
	}{
		{ShotTarget{URL: "http://localhost:51234/", Tunneled: true}, "localhost", "localhost:51234", false},
		{ShotTarget{URL: "http://[::1]:51234/", Tunneled: true}, "localhost", "[::1]:51234", false},
		{ShotTarget{URL: "http://localhost/"}, "", "localhost:80", false},
		{ShotTarget{URL: "https://LOCALHOST./"}, "", "localhost:443", false},
		// A trailing dot makes an IP no loopback (§5.5), tunneled or not.
		{ShotTarget{URL: "http://127.0.0.1.:51234/", Tunneled: true}, "", "127.0.0.1", false},
		{ShotTarget{URL: "https://Docs.Example.com:8443/a", Session: "ph-test-1"}, "", "docs.example.com", true},
		{ShotTarget{URL: "https://docs.example.com/", Session: "ph-other"}, "", "docs.example.com", false},
		{ShotTarget{URL: "://bad", Session: "ph-test-1"}, "", "", true},
	} {
		situation, key := shotSituation(tc.target, owner)
		if situation.Host != tc.host || key != tc.key || situation.Owned != tc.owned {
			t.Errorf("%+v: host %q key %q owned %v", tc.target, situation.Host, key, situation.Owned)
		}
		if EffectiveLevel(proto.MethodPreviewScreenshot, situation, "") == Auto != (tc.host == "localhost" || tc.owned) {
			t.Errorf("%+v: level %s", tc.target, EffectiveLevel(proto.MethodPreviewScreenshot, situation, ""))
		}
	}
	if s, _ := shotSituation(ShotTarget{URL: "https://docs.example.com/", Session: "ph-test-1"}, nil); s.Owned {
		t.Error("owned with no verified session")
	}
}

func TestScreenshotPageThatMovedHost(t *testing.T) {
	tunneled := ShotTarget{URL: "http://localhost:5173/", Tunneled: true}
	at := func(id string, t ShotTarget) ShotTarget { t.Tab, t.PreviewID = "p_"+id[3:], id; return t }
	shots := &fakeShots{
		moved: map[string]ShotTarget{
			"pv_1": at("pv_1", ShotTarget{URL: "https://mail.example.com/"}),                               // a tunneled page that redirected away
			"pv_2": at("pv_2", ShotTarget{URL: "http://localhost:5173/other", Tunneled: true}),             // stayed where it was
			"pv_3": at("pv_3", ShotTarget{URL: "https://elsewhere.example/"}),                              // the session's own tab, gone to another origin
			"pv_4": at("pv_4", ShotTarget{URL: "http://localhost:8888/"}),                                  // to a service of the user's computer
			"pv_6": at("pv_6", ShotTarget{URL: "https://staging.example.com:8443/", Session: "ph-test-1"}), // its own origin still
		},
		after: map[string]ShotTarget{
			// Allowed right before the capture, gone while it ran.
			"pv_5": at("pv_5", ShotTarget{URL: "https://mail.example.com/"}),
			// The page's URL then holds the channel's token.
			"pv_7": at("pv_7", ShotTarget{URL: "http://u:p@localhost:5173/cb?t=" + testToken + "#x", Tunneled: true}),
		},
	}
	for _, id := range []string{"pv_1", "pv_2", "pv_4", "pv_5", "pv_7"} {
		shots.add(at(id, tunneled))
	}
	shots.add(at("pv_3", ShotTarget{URL: "http://localhost:5173/", Tunneled: true, Session: "ph-test-1"}))
	shots.add(at("pv_6", ShotTarget{URL: "https://staging.example.com:8443/login", Session: "ph-test-1"}))
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Shots = shots })
	c := h.helloed(t)
	for _, id := range []string{"pv_1", "pv_3", "pv_4", "pv_5"} {
		err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: id}, nil)
		wantCode(t, err, proto.CodePolicyDenied)
	}
	if len(shots.captured()) != 0 {
		t.Fatalf("captured pages that went elsewhere: %+v", shots.captured())
	}
	var shot proto.PreviewScreenshotResult
	for _, id := range []string{"pv_2", "pv_6"} {
		if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: id}, &shot); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if shot.URL != "https://staging.example.com:8443/" || len(shots.captured()) != 2 {
		t.Fatalf("result %+v captures %+v", shot, shots.captured())
	}
	// The result's URL is the page's after the capture, without user info
	// and, as it holds the token, without its query and fragment.
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_7"}, &shot); err != nil {
		t.Fatal(err)
	}
	if shot.URL != "http://localhost:5173/cb" {
		t.Fatalf("result URL %q", shot.URL)
	}
	noCard(t, cards)
}

func TestScreenshotURLOpensFirst(t *testing.T) {
	shots := &fakeShots{}
	var gone atomic.Bool
	h, cards, host := permissionHarness(t, func(a *Channel) {
		a.opts.Shots = shots
		a.opts.Session = func(o proto.Origin) *proto.SessionInfo {
			if o.Tmux == nil || gone.Load() {
				return nil
			}
			return &proto.SessionInfo{Name: "ph-test-1", Visible: true}
		}
	})
	// The page opens as the host's preview of its ID, the session's.
	host.setShow(func(context.Context, string, string) ([]string, error) { return nil, nil })
	var vanish atomic.Bool
	h.a.opts.Previewer = previewerFunc(func(ctx context.Context, p Preview) ([]string, error) {
		session := ""
		if p.Session != nil {
			session = p.Session.Name
		}
		shots.add(ShotTarget{Tab: "p_" + p.ID, PreviewID: p.ID, URL: p.AgentURL, Session: session})
		if !p.Reload {
			t.Error("url opens with reload")
		}
		if vanish.Load() {
			// The session goes while the page opens.
			gone.Store(true)
			h.a.opts.Policy.InvalidateRoutes()
		}
		return nil, nil
	})
	c := h.helloed(t)

	// Another host: preview.open's card first; the session's own tab then
	// captures without another.
	var pending proto.PendingResult
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{URL: "https://staging.example.com/x"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("url: %+v %v", pending, err)
	}
	r := receiveCard(t, cards)
	if r.Method != proto.MethodPreviewOpen || r.GrantKey != "staging.example.com" {
		t.Fatalf("card %+v", r)
	}
	r.Decide(AllowAlways)
	var shot proto.PreviewScreenshotResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &shot); err != nil {
		t.Fatal(err)
	}
	if got := shots.captured(); len(got) != 1 || shot.URL != "https://staging.example.com/x" || got[0].target.Session != "ph-test-1" {
		t.Fatalf("result %+v captures %+v", shot, got)
	}
	noCard(t, cards)

	// The session gone while its page opened: the capture is for no
	// session now, of a page on another host, and asks.
	vanish.Store(true)
	err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{URL: "https://staging.example.com/z"}, nil)
	wantCode(t, err, proto.CodePolicyDenied)
	if len(shots.captured()) != 1 {
		t.Fatal("captured for a session that is gone")
	}
	vanish.Store(false)
	gone.Store(false)
	h.a.opts.Policy.InvalidateRoutes()

	// No session: the page opens on confirmation, and its screenshot, of
	// a page no session opened on another host, asks for one of its own.
	c2 := h.dial(t)
	if err := call(t, c2, proto.MethodHello, proto.HelloParams{Protocol: proto.Version, Helper: "test", Token: testToken,
		Origin: proto.Origin{PID: 1, Via: proto.ViaCLI}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(t, c2, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{URL: "https://staging.example.com/y"}, &pending); err != nil || !pending.Pending {
		t.Fatalf("url: %+v %v", pending, err)
	}
	receiveCard(t, cards).Decide(Allow)
	err = call(t, c2, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil)
	e := wantCode(t, err, proto.CodePolicyDenied)
	// The CLI prints the message: the ID to ask again for is in it.
	if id, _ := e.Data["previewId"].(string); !proto.ValidPreviewID(id) || !strings.Contains(e.Message, id) {
		t.Fatalf("error %q data %+v", e.Message, e.Data)
	}
	if len(shots.captured()) != 1 {
		t.Fatal("captured without confirmation")
	}
}

type previewerFunc func(context.Context, Preview) ([]string, error)

func (f previewerFunc) ShowPreview(ctx context.Context, p Preview) ([]string, error) {
	return f(ctx, p)
}

func TestScreenshotAbsentWithoutHost(t *testing.T) {
	h := newHarness(t, hostFunc(nil), nil)
	c := h.dial(t)
	res, err := hello(t, c, testToken, proto.Version)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res.Methods, proto.MethodPreviewScreenshot) {
		t.Fatal("offered without a host")
	}
	err = call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{}, nil)
	wantCode(t, err, proto.CodeMethodNotFound)
}
