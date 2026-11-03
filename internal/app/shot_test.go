package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/tunnel"
	"phroura/internal/ui/view"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// offUI runs fn as the channel does, off the UI thread, while the test's
// goroutine, the UI thread, builds frames until it returns.
func offUI[T any](t *testing.T, h *harness, fn func() (T, error)) (T, error) {
	t.Helper()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() { v, err := fn(); done <- result{v, err} }()
	var r result
	until(t, h.frame, func() bool {
		select {
		case r = <-done:
			return true
		default:
			return false
		}
	})
	return r.v, r.err
}

func allowAll(chana.ShotTarget) error { return nil }

// shotHarness is an app connected with server files, its shown session
// one whose agent opens previews.
func shotHarness(t *testing.T) (*harness, *connection, string) {
	t.Helper()
	h := newHarness(t)
	h.a.m.Shown = "ph-app-1"
	h.a.m.Mounted = []string{"ph-app-1"}
	h.frame()
	c := permissionConnection(t, h)
	files, home := pickServer(t)
	c.files = files
	return h, c, home
}

func countText(h *harness, s string) int {
	n := 0
	for _, text := range h.tt.Texts() {
		if text == s {
			n++
		}
	}
	return n
}

func TestScreenshotOfABackgroundTab(t *testing.T) {
	h, c, home := shotHarness(t)
	tabID := openPreview(t, h, "pv_100", "http://localhost:5173/")
	page := h.a.previewTab(tabID).page.(*fakePage)
	shots := connectionShots{h.a, c}

	target, err := offUI(t, h, func() (chana.ShotTarget, error) { return shots.FindPreview("", "ph-app-1") })
	if err != nil || target.Tab != tabID || target.PreviewID != "pv_100" || target.Session != "ph-app-1" || target.URL != "http://localhost:5173/" {
		t.Fatalf("latest %+v %v", target, err)
	}
	// The agent's tab opened beside, not chosen: the capture mounts it.
	if h.a.m.Right.Chosen >= 0 || countText(h, "page") != 0 {
		t.Fatalf("fixture: the tab shows (chosen %d)", h.a.m.Right.Chosen)
	}
	capturing, release := make(chan struct{}), make(chan struct{})
	data := testPNG(t, 984, 1040)
	page.capture = func() ([]byte, float64, error) {
		close(capturing)
		<-release
		return data, 492, nil
	}
	done := make(chan error, 1)
	var res proto.PreviewScreenshotResult
	go func() {
		var err error
		res, err = shots.Screenshot(context.Background(), target, 0, "", allowAll)
		done <- err
	}()
	until(t, h.frame, func() bool {
		select {
		case <-capturing:
			return true
		default:
			return false
		}
	})
	h.frame()
	if h.a.m.Capture == nil || h.a.m.Capture.Tab != tabID || countText(h, "page") != 1 {
		t.Fatalf("capture %+v, page built %d times", h.a.m.Capture, countText(h, "page"))
	}
	if h.a.m.Right.Chosen >= 0 {
		t.Fatal("the capture chose the tab")
	}
	close(release)
	var shotErr error
	until(t, h.frame, func() bool {
		select {
		case shotErr = <-done:
			return true
		default:
			return false
		}
	})
	if shotErr != nil {
		t.Fatal(shotErr)
	}
	h.frame()
	if h.a.m.Capture != nil || countText(h, "page") != 0 {
		t.Fatal("the capture stayed mounted")
	}
	dir := path.Join(home, proto.ShotsDir)
	if res.Width != 984 || res.Height != 1040 || res.Scale != 2 || res.URL != "http://localhost:5173/" ||
		path.Dir(res.Path) != dir || !strings.HasSuffix(res.Path, "-pv_100.png") {
		t.Fatalf("result %+v", res)
	}
	written, err := os.ReadFile(res.Path)
	if err != nil || !bytes.Equal(written, data) {
		t.Fatalf("written %d bytes, %v", len(written), err)
	}
	if fi, err := os.Stat(res.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode(), err)
	}

	// Shown, it captures where it is, built once.
	h.a.m.Right.Chosen = slices.IndexFunc(h.a.m.Right.Tabs, func(tb view.RightTab) bool { return tb.ID == tabID })
	h.frame()
	page.capture = func() ([]byte, float64, error) { return data, 492, nil }
	out := path.Join(home, "shot.png")
	res, err = offUI(t, h, func() (proto.PreviewScreenshotResult, error) {
		return shots.Screenshot(context.Background(), target, 0, out, allowAll)
	})
	if err != nil || res.Path != out || countText(h, "page") != 1 {
		t.Fatalf("visible %+v %v, page built %d times", res, err, countText(h, "page"))
	}
}

func TestScreenshotWaitsAndRefuses(t *testing.T) {
	h, c, home := shotHarness(t)
	shots := connectionShots{h.a, c}
	data := testPNG(t, 10, 10)

	// A page still loading is captured once it loads.
	pending := request(h, context.Background(), chana.Preview{ID: "pv_200", URL: "http://localhost:3000/", AgentURL: "http://localhost:3000/", Reload: true})
	until(t, h.frame, func() bool { return h.a.previewIDs["pv_200"] != "" })
	tab := h.a.previewTab(h.a.previewIDs["pv_200"])
	page := tab.page.(*fakePage)
	captured := make(chan struct{}, 4)
	page.capture = func() ([]byte, float64, error) { captured <- struct{}{}; return data, 10, nil }
	target := chana.ShotTarget{Tab: tab.id, PreviewID: "pv_200", URL: "http://localhost:3000/"}
	done := make(chan error, 1)
	go func() {
		_, err := shots.Screenshot(context.Background(), target, 0, path.Join(home, "a.png"), allowAll)
		done <- err
	}()
	for range 20 {
		h.frame()
	}
	if len(captured) != 0 {
		t.Fatal("captured before the page loaded")
	}
	page.load("", nil)
	if r := result(t, h, pending); r.err != nil {
		t.Fatal(r.err)
	}
	var err error
	until(t, h.frame, func() bool {
		select {
		case err = <-done:
			return true
		default:
			return false
		}
	})
	if err != nil || len(captured) != 1 {
		t.Fatalf("after load: %v, %d captures", err, len(captured))
	}

	shoot := func(target chana.ShotTarget, out string, check func(chana.ShotTarget) error) error {
		_, err := offUI(t, h, func() (proto.PreviewScreenshotResult, error) {
			return shots.Screenshot(context.Background(), target, 0, out, check)
		})
		return err
	}
	// Where the check refuses the page now, nothing mounts or captures.
	denied := proto.Errorf(proto.CodePolicyDenied, "moved")
	var checked chana.ShotTarget
	if err := shoot(target, path.Join(home, "b.png"), func(now chana.ShotTarget) error { checked = now; return denied }); !errors.Is(err, denied) {
		t.Fatalf("check: %v", err)
	}
	if checked.URL != "http://localhost:3000/" || checked.Tab != tab.id || len(captured) != 1 || h.a.m.Capture != nil {
		t.Fatalf("checked %+v, %d captures, capture %+v", checked, len(captured), h.a.m.Capture)
	}
	// A page that went elsewhere while it was captured is not written:
	// the check sees it once captured too.
	moving := make(chan struct{}, 1)
	release := make(chan struct{})
	page.capture = func() ([]byte, float64, error) { moving <- struct{}{}; <-release; return data, 10, nil }
	var checks []string
	moved := make(chan error, 1)
	go func() {
		_, err := shots.Screenshot(context.Background(), target, 0, path.Join(home, "moved.png"), func(now chana.ShotTarget) error {
			checks = append(checks, now.URL) // the UI thread
			if now.URL != "http://localhost:3000/" {
				return denied
			}
			return nil
		})
		moved <- err
	}()
	until(t, h.frame, func() bool { return len(moving) == 1 })
	page.url = "https://mail.example.com/"
	close(release)
	var movedErr error
	until(t, h.frame, func() bool {
		select {
		case movedErr = <-moved:
			return true
		default:
			return false
		}
	})
	if !errors.Is(movedErr, denied) || len(checks) != 2 || checks[1] != "https://mail.example.com/" || h.a.m.Capture != nil {
		t.Fatalf("moved while captured: %v, checks %q, capture %+v", movedErr, checks, h.a.m.Capture)
	}
	if _, err := os.Stat(path.Join(home, "moved.png")); !os.IsNotExist(err) {
		t.Fatalf("written: %v", err)
	}
	page.url = "http://localhost:3000/"
	page.capture = func() ([]byte, float64, error) { captured <- struct{}{}; return data, 10, nil }
	// out's directory must be there; out must not be a directory.
	if err := shoot(target, path.Join(home, "missing", "c.png"), allowAll); err == nil {
		t.Fatal("missing directory")
	} else if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeNotFound || strings.Contains(e.Message, home) {
		t.Fatalf("missing directory: %v", err)
	}
	if err := os.Mkdir(path.Join(home, "d.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := shoot(target, path.Join(home, "d.png"), allowAll); err == nil {
		t.Fatal("directory as out")
	} else if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeInvalidParams {
		t.Fatalf("directory as out: %v", err)
	}
	// A failed page is not captured.
	tab.model.State = view.PreviewFailed
	if err := shoot(target, path.Join(home, "e.png"), allowAll); err == nil {
		t.Fatal("failed page")
	} else if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeLoadFailed {
		t.Fatalf("failed page: %v", err)
	}
	// A closed one is not found.
	h.a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
	if err := shoot(target, path.Join(home, "f.png"), allowAll); err == nil {
		t.Fatal("closed tab")
	} else if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeNotFound {
		t.Fatalf("closed tab: %v", err)
	}
}

func TestCapturePageBound(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	page := &fakePage{capture: func() ([]byte, float64, error) { <-block; return nil, 0, nil }}
	start := time.Now()
	_, _, err := capturePage(context.Background(), page, 50*time.Millisecond)
	if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeNotReady || time.Since(start) > 2*time.Second {
		t.Fatalf("hung capture: %v after %v", err, time.Since(start))
	}
	failing := &fakePage{capture: func() ([]byte, float64, error) { return nil, 0, errors.New("E_FAIL") }}
	if _, _, err := capturePage(context.Background(), failing, time.Second); err == nil || strings.Contains(err.Error(), "E_FAIL") {
		t.Fatalf("failed capture: %v", err)
	}
}

func TestFindPreviewScopes(t *testing.T) {
	h, c, _ := shotHarness(t)
	own := openPreview(t, h, "pv_300", "http://localhost:5173/")
	unowned := unownedPreview(h, context.Background(), chana.Preview{ID: "pv_301", URL: "https://docs.example.com/", AgentURL: "https://docs.example.com/", Reload: true})
	until(t, h.frame, func() bool { return h.a.previewIDs["pv_301"] != "" })
	moved := h.a.previewIDs["pv_301"]
	h.a.previewTab(moved).page.(*fakePage).load("", nil)
	if r := result(t, h, unowned); r.err != nil {
		t.Fatal(r.err)
	}
	find := func(c *connection, id, session string) (chana.ShotTarget, error) {
		return offUI(t, h, func() (chana.ShotTarget, error) { return connectionShots{h.a, c}.FindPreview(id, session) })
	}
	// An Unassigned tab the user moved into the session is no agent's of
	// it: it captures as anyone's page, and is never the latest.
	h.a.do(view.Action{Kind: view.DoOpenUnowned, Tab: moved})
	h.frame()
	if got, err := find(c, "pv_301", ""); err != nil || got.Tab != moved || got.Session != "" {
		t.Fatalf("moved tab %+v %v", got, err)
	}
	if got, err := find(c, "", "ph-app-1"); err != nil || got.Tab != own {
		t.Fatalf("latest %+v %v", got, err)
	}
	if _, err := find(c, "", ""); err == nil {
		t.Fatal("latest of no session")
	}
	if _, err := find(c, "", "ph-app-2"); err == nil {
		t.Fatal("latest of a session without previews")
	}
	// A new connection: the IDs the old one gave name nothing; the
	// session's latest preview is still its own.
	c2 := permissionConnection(t, h)
	if _, err := find(c2, "pv_300", ""); err == nil {
		t.Fatal("an ended connection's ID")
	}
	if got, err := find(c2, "", "ph-app-1"); err != nil || got.Tab != own || got.Session != "ph-app-1" {
		t.Fatalf("latest after reconnecting %+v %v", got, err)
	}
	// Closing the tab forgets its IDs.
	h.a.do(view.Action{Kind: view.DoCloseTab, Tab: own})
	if _, ok := h.a.previewConns["pv_300"]; ok || h.a.previewIDs["pv_300"] != "" {
		t.Fatal("closed tab's ID kept")
	}
}

func TestScreenshotActivityAndCard(t *testing.T) {
	h, c, _ := shotHarness(t)
	tabID := openPreview(t, h, "pv_400", "http://localhost:5173/")
	h.a.connectionEvent(c, chana.Event{Time: time.Now(), Method: proto.MethodPreviewScreenshot, Session: &proto.SessionInfo{Name: "ph-app-1"},
		Preview: &chana.PreviewEvent{ID: "pv_400", URL: "http://localhost:5173/admin?token=abc#top"}})
	h.a.connectionEvent(c, chana.Event{Time: time.Now(), Method: proto.MethodPreviewScreenshot,
		Err: proto.Errorf(proto.CodeNotReady, "not painted")})
	h.p.drain()
	acts := h.a.m.Activity
	i := slices.IndexFunc(acts, func(a view.Activity) bool { return a.Kind == view.ActShot })
	if i < 0 || i+1 >= len(acts) {
		t.Fatalf("activity %+v", acts)
	}
	if a := acts[i]; a.Detail != "http://localhost:5173/admin" || a.TabID != tabID || a.Session != "ph-app-1" || a.Error != "" {
		t.Fatalf("screenshot entry %+v", a)
	}
	if a := acts[i+1]; a.Kind != view.ActShot || a.Error != "not_ready" || a.TabID != "" {
		t.Fatalf("failed entry %+v", a)
	}
	card := permissionSubject(chana.PendingRequest{Method: proto.MethodPreviewScreenshot, Target: "https://mail.example.com/"})
	if card.Confirm == nil || card.Confirm.Method != view.ConfirmScreenshot || card.Confirm.Target != "https://mail.example.com/" {
		t.Fatalf("card %+v", card)
	}

	// The decided card goes to the activity stream without the URL's
	// query and fragment.
	r, _ := testPermission(t, h, "rq_shot", "ph-app-1")
	r.Method, r.Target, r.GrantKey = proto.MethodPreviewScreenshot, "https://mail.example.com/inbox?token=private#secret", "mail.example.com"
	h.a.presentRequest(c, r)
	h.frame()
	h.a.do(view.Action{Kind: view.DoDeny, Request: r.ID})
	h.frame()
	if a := h.a.m.Activity[len(h.a.m.Activity)-1]; a.Kind != view.ActDecided || a.Request == nil || a.Request.Target != "https://mail.example.com/inbox" {
		t.Fatalf("archived card %+v", a)
	}
}

// A mount whose step's answer came after the request ended is taken down
// all the same: however the race goes, nothing stays mounted.
func TestScreenshotCancelledMountIsTornDown(t *testing.T) {
	h, c, home := shotHarness(t)
	tabID := openPreview(t, h, "pv_500", "http://localhost:5173/")
	page := h.a.previewTab(tabID).page.(*fakePage)
	data := testPNG(t, 10, 10)
	page.capture = func() ([]byte, float64, error) { return data, 10, nil }
	shots := connectionShots{h.a, c}
	target, err := offUI(t, h, func() (chana.ShotTarget, error) { return shots.FindPreview("pv_500", "") })
	if err != nil {
		t.Fatal(err)
	}
	out := path.Join(home, "cancelled.png")
	for range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		// Cancelled from within the mount's own step on the UI thread:
		// the step mounts, and its caller may or may not see that.
		_, err := offUI(t, h, func() (proto.PreviewScreenshotResult, error) {
			return shots.Screenshot(ctx, target, 0, out, func(chana.ShotTarget) error { cancel(); return nil })
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled: %v", err)
		}
		h.frame()
		if h.a.m.Capture != nil || countText(h, "page") != 0 {
			t.Fatalf("a cancelled capture stayed mounted: %+v", h.a.m.Capture)
		}
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("written: %v", err)
	}
}

// The page is captured once the window built it in two frames: the app's
// own updates, which run AfterFrame outside frames, do not count.
func TestScreenshotWaitsForWindowFrames(t *testing.T) {
	h, c, home := shotHarness(t)
	tabID := openPreview(t, h, "pv_600", "http://localhost:5173/")
	page := h.a.previewTab(tabID).page.(*fakePage)
	capturing := make(chan struct{}, 1)
	data := testPNG(t, 10, 10)
	page.capture = func() ([]byte, float64, error) { capturing <- struct{}{}; return data, 10, nil }
	shots := connectionShots{h.a, c}
	target, err := offUI(t, h, func() (chana.ShotTarget, error) { return shots.FindPreview("pv_600", "") })
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := shots.Screenshot(context.Background(), target, 0, path.Join(home, "frames.png"), allowAll)
		done <- err
	}()
	update := func() { h.p.drain(); h.a.AfterFrame() }
	until(t, update, func() bool { return h.a.m.Capture != nil })
	for range 20 {
		update()
	}
	if len(capturing) != 0 || h.a.m.Capture.Frames != 0 {
		t.Fatalf("captured before the window built the page (%d frames)", h.a.m.Capture.Frames)
	}
	h.frame()
	h.frame()
	until(t, h.frame, func() bool { return len(capturing) == 1 })
	var shotErr error
	until(t, h.frame, func() bool {
		select {
		case shotErr = <-done:
			return true
		default:
			return false
		}
	})
	if shotErr != nil {
		t.Fatal(shotErr)
	}
}

// A screenshot waits for another's capture a while, not for ever; the PNG
// is written within its own bound, while the next capture goes on.
func TestScreenshotBounds(t *testing.T) {
	h, c, home := shotHarness(t)
	tabID := openPreview(t, h, "pv_710", "http://localhost:5173/")
	page := h.a.previewTab(tabID).page.(*fakePage)
	data := testPNG(t, 10, 10)
	page.capture = func() ([]byte, float64, error) { return data, 10, nil }
	shots := connectionShots{h.a, c}
	target, err := offUI(t, h, func() (chana.ShotTarget, error) { return shots.FindPreview("pv_710", "") })
	if err != nil {
		t.Fatal(err)
	}
	turnWait, writeWait := shotTurnWait, shotWriteWait
	t.Cleanup(func() { shotTurnWait, shotWriteWait = turnWait, writeWait })
	shotTurnWait = 50 * time.Millisecond

	// Another capture holds the window's mount.
	h.a.shotTurn <- struct{}{}
	_, err = offUI(t, h, func() (proto.PreviewScreenshotResult, error) {
		return shots.Screenshot(context.Background(), target, 0, path.Join(home, "turn.png"), allowAll)
	})
	if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeNotReady || h.a.m.Capture != nil {
		t.Fatalf("turn held: %v, capture %+v", err, h.a.m.Capture)
	}
	<-h.a.shotTurn

	// A write past its bound fails, the mount already given back.
	shotWriteWait = time.Nanosecond
	out := path.Join(home, "slow.png")
	_, err = offUI(t, h, func() (proto.PreviewScreenshotResult, error) {
		return shots.Screenshot(context.Background(), target, 0, out, allowAll)
	})
	if e, _ := proto.AsError(err); e == nil || e.Code != proto.CodeTransferFailed || !strings.Contains(e.Message, "in time") {
		t.Fatalf("slow write: %v", err)
	}
	select {
	case h.a.shotTurn <- struct{}{}:
		<-h.a.shotTurn
	default:
		t.Fatal("the mount is still held")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("written: %v", err)
	}
}

// What a screenshot's policy sees of a page: whether it is on one of the
// connection's tunnels, and whether it is still where its session's agent
// opened it (protocol §5.5).
func TestShotTargetTunnelAndOrigin(t *testing.T) {
	h, c, _ := shotHarness(t)
	c.tunnels = tunnel.New(&portDialer{}, nil)
	t.Cleanup(func() { c.tunnels.Close() })
	info, _, err := c.tunnels.EnsureFrom(h.a.ctx, "localhost", 30401, 0, tunnel.User, "")
	if err != nil {
		t.Fatal(err)
	}
	local := "http://localhost:" + strconv.Itoa(info.LocalPort) + "/"
	tabID := openPreview(t, h, "pv_700", local)
	page := h.a.previewTab(tabID).page.(*fakePage)
	find := func() chana.ShotTarget {
		t.Helper()
		got, err := offUI(t, h, func() (chana.ShotTarget, error) { return connectionShots{h.a, c}.FindPreview("pv_700", "") })
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := find(); !got.Tunneled || got.Session != "ph-app-1" {
		t.Fatalf("tunneled page %+v", got)
	}
	for _, tc := range []struct {
		url      string
		tunneled bool
		owned    bool
	}{
		{local + "admin?x=1", true, true},
		{"http://127.0.0.1:" + strconv.Itoa(info.LocalPort) + "/", true, false}, // the same tunnel, another origin
		{"http://localhost:8888/tree", false, false},                            // a service of this computer
		{"https://mail.example.com/", false, false},
	} {
		page.url = tc.url
		if got := find(); got.URL != tc.url || got.Tunneled != tc.tunneled || (got.Session != "") != tc.owned {
			t.Errorf("%s: %+v", tc.url, got)
		}
	}
	// The tunnel closed, its port is no longer the server's.
	page.url = local
	c.tunnels.Close(info.ID)
	if got := find(); got.Tunneled {
		t.Fatalf("closed tunnel %+v", got)
	}
	// Its session gone, the tab, which stays under the name, is no
	// session's: not a new one's with the name, for screenshots or for
	// the latest preview.
	if got := find(); got.Session != "ph-app-1" {
		t.Fatalf("fixture: %+v", got)
	}
	h.a.forgetPermissions("ph-app-1")
	if got := find(); got.Session != "" {
		t.Fatalf("a gone session's tab %+v", got)
	}
	if _, err := offUI(t, h, func() (chana.ShotTarget, error) { return connectionShots{h.a, c}.FindPreview("", "ph-app-1") }); err == nil {
		t.Fatal("a gone session's tab is the new one's latest")
	}
}
