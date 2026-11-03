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
	"strings"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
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

func allowAll(string) error { return nil }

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

	shoot := func(target chana.ShotTarget, out string, check func(string) error) error {
		_, err := offUI(t, h, func() (proto.PreviewScreenshotResult, error) {
			return shots.Screenshot(context.Background(), target, 0, out, check)
		})
		return err
	}
	// Where the check refuses the page now, nothing mounts or captures.
	denied := proto.Errorf(proto.CodePolicyDenied, "moved")
	var checked string
	if err := shoot(target, path.Join(home, "b.png"), func(now string) error { checked = now; return denied }); !errors.Is(err, denied) {
		t.Fatalf("check: %v", err)
	}
	if checked != "http://localhost:3000/" || len(captured) != 1 || h.a.m.Capture != nil {
		t.Fatalf("checked %q, %d captures, capture %+v", checked, len(captured), h.a.m.Capture)
	}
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
}
