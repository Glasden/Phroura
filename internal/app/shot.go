package app

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"math"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/chana"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The bounds of a screenshot's steps (protocol §5.5 preview.screenshot).
const (
	// shotLoadWait bounds the wait for the page to load, as preview.open
	// waits; a page still loading then is captured as it is.
	shotLoadWait = 15 * time.Second
	// shotFrames are the frames a page mounted for a screenshot is given
	// to lay out and paint, within shotFrameWait: a minimized window draws
	// none, and the capture then goes on to its own bound.
	shotFrames    = 2
	shotFrameWait = time.Second
	// shotCaptureWait bounds CapturePage, which does not return while its
	// web view is not built (spikes/02-background-web).
	shotCaptureWait = 5 * time.Second
)

// The bounds of a screenshot's steps that tests shorten. The CLI waits for
// the sum of the bounds (helper's shotBaseTimeout), so that what the
// terminal does for a call ends before the call does.
var (
	// shotTurnWait bounds the wait for the window's mount while another
	// screenshot holds it, for its frames and capture at most.
	shotTurnWait = 10 * time.Second
	// shotWriteWait bounds writing the PNG on the server.
	shotWriteWait = 10 * time.Second
)

// captureWait waits for the window to build the page of capture in
// shotFrames frames.
type captureWait struct {
	capture *view.Capture
	done    chan struct{}
}

// awaitFrames returns a channel closed once the window built the page of
// capture, just mounted, in shotFrames frames. UI thread.
func (a *App) awaitFrames(capture *view.Capture) <-chan struct{} {
	a.captureWait = &captureWait{capture, make(chan struct{})}
	a.o.Platform.Post(func() {}) // a frame
	return a.captureWait.done
}

// framed ends the frames wait once the window built its page in enough
// frames, asking for one more frame until then, and drops it once its
// capture is unmounted. AfterFrame also runs outside frames, from the
// app's own updates: only the frames view.Capture counts are frames. UI
// thread, from AfterFrame.
func (a *App) framed() {
	w := a.captureWait
	switch {
	case w == nil:
	case a.m.Capture != w.capture:
		a.captureWait = nil
	case w.capture.Frames >= shotFrames:
		close(w.done)
		a.captureWait = nil
	default:
		a.o.Platform.Post(func() {})
	}
}

// connectionShots captures the previews of c for its channel A
// (chana.Screenshotter).
type connectionShots struct {
	a *App
	c *connection
}

// onUI runs fn on the UI thread while c is the live connection and ctx
// goes on, and returns what it returns, or an error once ctx or c ends
// first. fn may still run after an error returned: what it leaves the
// caller undoes.
func onUI[T any](ctx context.Context, a *App, c *connection, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	a.o.Platform.Post(func() {
		if err := ctx.Err(); err != nil {
			done <- result{err: err}
			return
		}
		if !a.live(c) {
			done <- result{err: proto.ErrClosed}
			return
		}
		v, err := fn()
		done <- result{v, err}
	})
	var zero T
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-c.ctx.Done():
		return zero, proto.ErrClosed
	}
}

// errShotGone is a screenshot's preview closed while it was waited for.
var errShotGone = proto.Errorf(proto.CodeNotFound, "the preview was closed")

func (s connectionShots) FindPreview(previewID, session string) (chana.ShotTarget, error) {
	return onUI(s.c.ctx, s.a, s.c, func() (chana.ShotTarget, error) { return s.a.findShot(s.c, previewID, session) })
}

// findShot finds the preview previewID names, an ID c's channel gave, or
// with "" the open preview the agent of session opened or reused last
// (protocol §5.5 preview.screenshot). UI thread.
func (a *App) findShot(c *connection, previewID, session string) (chana.ShotTarget, error) {
	var tab *previewTab
	if previewID != "" {
		// An ID of a connection that ended names nothing (§5.5).
		if a.previewConns[previewID] == c {
			tab = a.previewTab(a.previewIDs[previewID])
		}
		if tab == nil {
			return chana.ShotTarget{}, proto.Errorf(proto.CodeNotFound, "no open preview has this ID on this connection")
		}
	} else if session != "" {
		for _, rt := range a.rightTabs {
			if t, ok := rt.(*previewTab); ok && t.agentOpened && t.owner == session && (tab == nil || t.agentSeq > tab.agentSeq) {
				tab = t
			}
		}
		if tab != nil {
			previewID = tab.agentID
		}
	}
	if tab == nil {
		return chana.ShotTarget{}, proto.Errorf(proto.CodeNotFound, "this session has no open preview")
	}
	return a.shotTarget(c, tab, previewID), nil
}

// shotTarget is the page of tab as a screenshot's policy sees it now
// (protocol §5.5): its URL; the session whose agent opened it, while the
// page is on the origin the agent opened, as the owner follows the
// session's renames; and whether the URL is on a local port of one of c's
// tunnels, the server's page, not a service of the user's computer. An
// Unassigned tab the user moved into a session was no agent's of it. UI
// thread.
func (a *App) shotTarget(c *connection, tab *previewTab, previewID string) chana.ShotTarget {
	target := chana.ShotTarget{Tab: tab.id, PreviewID: previewID, URL: tab.page.URL()}
	if target.URL == "" {
		target.URL = tab.model.URL
	}
	if tab.agentOpened && tab.agentOrigin != "" && pageOrigin(target.URL) == tab.agentOrigin {
		target.Session = tab.owner
	}
	u, err := url.Parse(target.URL)
	if err != nil || !proto.IsLoopbackHost(u.Hostname()) || c.tunnels == nil {
		return target
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		return target
	}
	for _, e := range c.tunnels.Entries() {
		if e.LocalPort == port {
			target.Tunneled = true
		}
	}
	return target
}

// pageOrigin is the origin of a page's URL, its scheme, host and port,
// with the port its scheme implies spelled out; "" for no URL with a host.
func pageOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// Screenshot waits for the page to load and for delay, then, if check
// allows the page where it is then, captures it: as it shows, or mounted
// unseen for the capture when it does not (view.Capture), one capture at a
// time. A page check no longer allows once captured is not written: it
// may have gone elsewhere while the capture ran. It writes the PNG to out,
// or to the default shots directory.
func (s connectionShots) Screenshot(ctx context.Context, target chana.ShotTarget, delay time.Duration, out string,
	check func(chana.ShotTarget) error) (proto.PreviewScreenshotResult, error) {
	a, c := s.a, s.c
	var res proto.PreviewScreenshotResult
	settled, err := onUI(ctx, a, c, func() (<-chan struct{}, error) {
		tab := a.previewTab(target.Tab)
		if tab == nil {
			return nil, errShotGone
		}
		if tab.load != nil && !tab.load.finished {
			return tab.load.settled, nil
		}
		return nil, nil
	})
	if err != nil {
		return res, err
	}
	if settled != nil {
		// Past the bound the page is captured as it is.
		if err := waitFor(ctx, c, settled, shotLoadWait); err != nil && !errors.Is(err, errWaitOver) {
			return res, err
		}
	}
	if err := waitFor(ctx, c, nil, delay); err != nil {
		return res, err
	}
	// The window mounts one page for a capture, held until the page is
	// captured and checked: not while the PNG is written.
	turn := time.NewTimer(shotTurnWait)
	defer turn.Stop()
	select {
	case a.shotTurn <- struct{}{}:
	case <-turn.C:
		return res, proto.Errorf(proto.CodeNotReady, "another screenshot is being taken; try again")
	case <-ctx.Done():
		return res, ctx.Err()
	case <-c.ctx.Done():
		return res, proto.ErrClosed
	}
	held := true
	release := func() {
		if held {
			held = false
			<-a.shotTurn
		}
	}
	defer release()
	// This capture's mount, and only it, is taken down: on every way out,
	// including a mount whose answer came after its wait ended.
	mount := &view.Capture{Tab: target.Tab}
	unmountLocked := func() {
		if a.m.Capture == mount {
			a.m.Capture = nil
		}
	}
	unmount := func() { a.o.Platform.Post(unmountLocked) }
	defer unmount()
	type ready struct {
		page   Page
		at     time.Time
		frames <-chan struct{}
	}
	r, err := onUI(ctx, a, c, func() (ready, error) {
		tab := a.previewTab(target.Tab)
		if tab == nil {
			return ready{}, errShotGone
		}
		if tab.model.State == view.PreviewFailed {
			return ready{}, proto.Errorf(proto.CodeLoadFailed, "the page failed to load")
		}
		// What the policy allowed was the page where it was then.
		if err := check(a.shotTarget(c, tab, target.PreviewID)); err != nil {
			return ready{}, err
		}
		mount.Page = tab.page.View
		a.m.Capture = mount
		return ready{tab.page, a.now(), a.awaitFrames(mount)}, nil
	})
	if err != nil {
		return res, err
	}
	if err := waitFor(ctx, c, r.frames, shotFrameWait); err != nil && !errors.Is(err, errWaitOver) {
		return res, err
	}
	data, dip, err := capturePage(ctx, r.page, shotCaptureWait)
	if err != nil {
		return res, err
	}
	// The page where it is once captured: one that went elsewhere while
	// the capture ran is no capture of what was allowed.
	after, err := onUI(ctx, a, c, func() (chana.ShotTarget, error) {
		unmountLocked()
		tab := a.previewTab(target.Tab)
		if tab == nil {
			return chana.ShotTarget{}, errShotGone
		}
		now := a.shotTarget(c, tab, target.PreviewID)
		return now, check(now)
	})
	// Unmounted, unless the step ended first: then the next capture's
	// mount replaces this one, and this one's unmount spares it.
	release()
	if err != nil {
		return res, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return res, proto.Errorf(proto.CodeNotReady, "the page's capture is no image")
	}
	res = proto.PreviewScreenshotResult{Width: cfg.Width, Height: cfg.Height, Scale: 1, URL: after.URL}
	if dip > 0 {
		res.Scale = math.Round(float64(cfg.Width)/dip*100) / 100
	}
	res.Path, err = writeShot(ctx, c.files, out, r.at.Format("20060102-150405")+"-"+target.PreviewID+".png", data)
	if err != nil {
		return proto.PreviewScreenshotResult{}, err
	}
	return res, nil
}

// shotEvent records an agent's screenshot in the activity stream, linked
// to its tab while that is open. UI thread.
func (a *App) shotEvent(e chana.Event) {
	act := view.Activity{Time: e.Time, Kind: view.ActShot}
	if e.Session != nil {
		act.Session = e.Session.Name
	}
	if e.Preview != nil {
		act.Detail = activityURL(e.Preview.URL)
		act.TabID = a.previewIDs[e.Preview.ID]
	}
	if e.Err != nil {
		act.Error = errorReason(e.Err)
	}
	a.addActivity(act)
}

// errWaitOver is a wait that ran to its bound.
var errWaitOver = errors.New("wait over")

// waitFor waits for done to close, if it is not nil, for at most d: past d
// it fails with errWaitOver when done is set, and succeeds when it is nil.
func waitFor(ctx context.Context, c *connection, done <-chan struct{}, d time.Duration) error {
	if done == nil && d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		if done != nil {
			return errWaitOver
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return proto.ErrClosed
	}
}

// capturePage captures p within wait. A capture past it is left to return
// whenever it does.
func capturePage(ctx context.Context, p Page, wait time.Duration) ([]byte, float64, error) {
	type result struct {
		data []byte
		dip  float64
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, dip, err := p.Capture()
		done <- result{data, dip, err}
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r := <-done:
		if r.err != nil || len(r.data) == 0 {
			return nil, 0, proto.Errorf(proto.CodeNotReady, "the page could not be captured")
		}
		return r.data, r.dip, nil
	case <-timer.C:
		return nil, 0, proto.Errorf(proto.CodeNotReady, "the page did not capture in time; it may not have painted yet")
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
}

// writeShot writes data to out on the server, or, without out, to name in
// the default shots directory, which it creates, and returns the path,
// within shotWriteWait.
func writeShot(ctx context.Context, files *fsx.Client, out, name string, data []byte) (string, error) {
	if files == nil {
		return "", proto.Errorf(proto.CodeNotReady, "the server's files are unavailable")
	}
	wctx, cancel := context.WithTimeout(ctx, shotWriteWait)
	defer cancel()
	if out == "" {
		home, err := files.Home(wctx)
		if err != nil {
			return "", shotWriteError(ctx, wctx, err)
		}
		dir := path.Join(home, proto.ShotsDir)
		if err := files.MkdirAll(wctx, dir); err != nil {
			return "", shotWriteError(ctx, wctx, err)
		}
		out = path.Join(dir, name)
	}
	if err := files.WriteFile(wctx, out, data); err != nil {
		return "", shotWriteError(ctx, wctx, err)
	}
	return out, nil
}

// shotWriteError is the protocol's error for a screenshot not written
// (§5.5), the request's context ctx and the write's wctx: fsx's errors
// name no path.
func shotWriteError(ctx, wctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case wctx.Err() != nil:
		return proto.Errorf(proto.CodeTransferFailed, "the screenshot was not written in time")
	case errors.Is(err, fsx.ErrNotFound), errors.Is(err, fsx.ErrNotDir):
		return proto.Errorf(proto.CodeNotFound, "out's directory does not exist")
	case errors.Is(err, fsx.ErrNotRegular):
		return proto.Errorf(proto.CodeInvalidParams, "out is a directory")
	case errors.Is(err, fsx.ErrClosed):
		return proto.ErrClosed
	}
	return proto.Errorf(proto.CodeTransferFailed, "the screenshot could not be written")
}
