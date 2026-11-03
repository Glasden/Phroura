package chana

import (
	"context"
	"slices"
	"strings"
	"sync"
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
// session, and the URL each page is at when captured.
type fakeShots struct {
	mu      sync.Mutex
	targets map[string]ShotTarget
	latest  map[string]string // session → preview ID
	moved   map[string]string // preview ID → URL when captured
	calls   []shotCall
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

func (f *fakeShots) Screenshot(_ context.Context, target ShotTarget, delay time.Duration, out string, check func(string) error) (proto.PreviewScreenshotResult, error) {
	f.mu.Lock()
	now := target.URL
	if u, ok := f.moved[target.PreviewID]; ok {
		now = u
	}
	f.mu.Unlock()
	if err := check(now); err != nil {
		return proto.PreviewScreenshotResult{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, shotCall{target, delay, out})
	return proto.PreviewScreenshotResult{Path: "/home/u/.phroura/shots/x-" + target.PreviewID + ".png", Width: 984, Height: 1040, Scale: 2, URL: now}, nil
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
	shots.add(ShotTarget{Tab: "p_2", PreviewID: "pv_2", URL: "http://localhost:5173/"})
	shots.add(ShotTarget{Tab: "p_3", PreviewID: "pv_3", URL: "https://user:pw@Mail.Example.com./inbox?id=7", Session: "ph-other"})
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
	// A loopback page no session opened: no card either; delay defaults.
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
	// The grant covers the host for this session.
	if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_3"}, &shot); err != nil {
		t.Fatal(err)
	}
	noCard(t, cards)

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

func TestScreenshotPageThatMovedHost(t *testing.T) {
	shots := &fakeShots{moved: map[string]string{
		"pv_1": "https://mail.example.com/",   // a loopback page that redirected away
		"pv_2": "http://localhost:5173/other", // stayed on its host
		"pv_3": "https://elsewhere.example/",  // the session's own tab
	}}
	shots.add(ShotTarget{Tab: "p_1", PreviewID: "pv_1", URL: "http://localhost:5173/"})
	shots.add(ShotTarget{Tab: "p_2", PreviewID: "pv_2", URL: "http://localhost:5173/"})
	shots.add(ShotTarget{Tab: "p_3", PreviewID: "pv_3", URL: "http://localhost:5173/", Session: "ph-test-1"})
	h, cards, _ := permissionHarness(t, func(a *Channel) { a.opts.Shots = shots })
	c := h.helloed(t)
	err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: "pv_1"}, nil)
	wantCode(t, err, proto.CodePolicyDenied)
	if len(shots.captured()) != 0 {
		t.Fatal("captured a page that left loopback")
	}
	var shot proto.PreviewScreenshotResult
	for _, id := range []string{"pv_2", "pv_3"} {
		if err := call(t, c, proto.MethodPreviewScreenshot, proto.PreviewScreenshotParams{PreviewID: id}, &shot); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if shot.URL != "https://elsewhere.example/" || len(shots.captured()) != 2 {
		t.Fatalf("result %+v captures %+v", shot, shots.captured())
	}
	noCard(t, cards)
}

func TestScreenshotURLOpensFirst(t *testing.T) {
	shots := &fakeShots{}
	h, cards, host := permissionHarness(t, func(a *Channel) { a.opts.Shots = shots })
	// The page opens as the host's preview of its ID, the session's.
	host.setShow(func(context.Context, string, string) ([]string, error) { return nil, nil })
	h.a.opts.Previewer = previewerFunc(func(ctx context.Context, p Preview) ([]string, error) {
		session := ""
		if p.Session != nil {
			session = p.Session.Name
		}
		shots.add(ShotTarget{Tab: "p_" + p.ID, PreviewID: p.ID, URL: p.AgentURL, Session: session})
		if !p.Reload {
			t.Error("url opens with reload")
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
	r.Decide(Allow)
	var shot proto.PreviewScreenshotResult
	if err := call(t, c, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, &shot); err != nil {
		t.Fatal(err)
	}
	if got := shots.captured(); len(got) != 1 || shot.URL != "https://staging.example.com/x" || got[0].target.Session != "ph-test-1" {
		t.Fatalf("result %+v captures %+v", shot, got)
	}
	noCard(t, cards)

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
	err := call(t, c2, proto.MethodRequestWait, proto.RequestWaitParams{RequestID: pending.RequestID}, nil)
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
