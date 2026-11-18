package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"phroura/internal/fsx"
	"phroura/internal/ui/view"
)

// fakeUpdates is a dev channel whose server answers what the test says.
type fakeUpdates struct {
	mu        sync.Mutex
	answer    UpdateCheck
	err       error
	checks    int
	installs  int
	relaunch  int
	install   func(ctx context.Context, progress func(done, total int64)) error
	installed chan struct{}
}

func (f *fakeUpdates) Check(context.Context, *fsx.Client) (UpdateCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks++
	return f.answer, f.err
}

func (f *fakeUpdates) Relaunch() { f.relaunch++ }

func (f *fakeUpdates) count(n *int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *n
}

// offer is a newer build whose Install runs f.install.
func (f *fakeUpdates) offer(version string) *UpdateOffer {
	return &UpdateOffer{Version: version, Notes: "- a change (abc1234)", Install: func(ctx context.Context, progress func(int64, int64)) error {
		f.mu.Lock()
		f.installs++
		install := f.install
		f.mu.Unlock()
		if install == nil {
			progress(50, 100)
			progress(100, 100)
			return nil
		}
		return install(ctx, progress)
	}}
}

// updateHarness is a harness with the dev channel, connected as far as
// its helper's check.
func updateHarness(t *testing.T, f *fakeUpdates) (*harness, *connection) {
	t.Helper()
	h := newHarness(t)
	h.a.o.Updates = f
	h.a.m.Update.State = view.UpdateUnknown
	ctx, cancel := context.WithCancel(h.a.ctx)
	c := &connection{ctx: ctx, cancel: cancel}
	h.a.current = c
	h.a.m.Host.State = view.ConnConnected
	h.a.updateConnected(c)
	return h, c
}

func TestUpdateOfferedIsInstalledOnlyOnTheUsersClick(t *testing.T) {
	f := &fakeUpdates{}
	f.answer.Offer = f.offer("0.1.0-main.512")
	h, _ := updateHarness(t, f)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable })
	if h.a.m.Update.Version != "0.1.0-main.512" || h.a.m.Update.Notes == "" {
		t.Fatalf("offer not shown: %+v", h.a.m.Update)
	}
	// The status bar's entry opens About, which checks again as it opens
	// (DESIGN §11.2), and installs nothing.
	if err := h.tt.Click("New build 0.1.0-main.512"); err != nil {
		t.Fatal(err)
	}
	h.frame()
	if h.a.m.Page != view.PageSettings || f.count(&f.installs) != 0 {
		t.Fatalf("page=%v installs=%d", h.a.m.Page, f.count(&f.installs))
	}
	until(t, h.frame, func() bool { return f.count(&f.checks) == 2 && !h.a.update.checking })
	if f.count(&f.installs) != 0 || h.a.m.Update.State != view.UpdateAvailable {
		t.Fatalf("About's check installed: installs=%d state=%v", f.count(&f.installs), h.a.m.Update.State)
	}
	// A check again, as the timer's, installs nothing either.
	h.a.checkUpdate()
	until(t, h.frame, func() bool { return f.count(&f.checks) == 3 && !h.a.update.checking })
	if f.count(&f.installs) != 0 || h.a.m.Update.State != view.UpdateAvailable {
		t.Fatalf("a check installed: installs=%d state=%v", f.count(&f.installs), h.a.m.Update.State)
	}
	if err := h.tt.Click("Install and restart"); err != nil {
		t.Fatal(err)
	}
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateRestarting })
	if f.count(&f.installs) != 1 || f.relaunch != 1 {
		t.Fatalf("installs=%d relaunch=%d", f.count(&f.installs), f.relaunch)
	}
}

func TestUpdateCheckStates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer UpdateCheck
		err    error
		want   view.UpdateState
	}{
		{"current", UpdateCheck{}, nil, view.UpdateCurrent},
		{"unpublished", UpdateCheck{Unpublished: true}, nil, view.UpdateUnpublished},
		{"failed", UpdateCheck{}, errors.New("sftp: no route"), view.UpdateCheckFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeUpdates{answer: tc.answer, err: tc.err}
			h, _ := updateHarness(t, f)
			until(t, h.frame, func() bool { return !h.a.update.checking })
			if h.a.m.Update.State != tc.want {
				t.Fatalf("state %v, want %v", h.a.m.Update.State, tc.want)
			}
			// It checks again later, on a timer of updateInterval.
			var timer *fakeTimer
			for _, tm := range h.timers {
				if tm.d == updateInterval && !tm.stopped {
					timer = tm
				}
			}
			if timer == nil {
				t.Fatal("no next check")
			}
			timer.fn()
			until(t, h.frame, func() bool { return f.count(&f.checks) == 2 && !h.a.update.checking })
		})
	}
}

func TestUpdateCheckFailureKeepsTheOffer(t *testing.T) {
	f := &fakeUpdates{}
	f.answer.Offer = f.offer("0.1.0-main.512")
	h, _ := updateHarness(t, f)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable })
	f.mu.Lock()
	f.answer, f.err = UpdateCheck{}, errors.New("timeout")
	f.mu.Unlock()
	h.a.checkUpdate()
	until(t, h.frame, func() bool { return !h.a.update.checking })
	if h.a.m.Update.State != view.UpdateAvailable || h.a.update.offer == nil {
		t.Fatalf("offer lost: %+v", h.a.m.Update)
	}
}

func TestUpdateInstallFailureLeavesTheBuild(t *testing.T) {
	f := &fakeUpdates{}
	f.answer.Offer = f.offer("0.1.0-main.512")
	f.install = func(context.Context, func(int64, int64)) error {
		return errors.New("the update is not signed with the app's key")
	}
	h, _ := updateHarness(t, f)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable })
	h.a.do(view.Action{Kind: view.DoInstallUpdate})
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateInstallFailed })
	if f.relaunch != 0 {
		t.Fatal("relaunched after a failed install")
	}
	// Trying again installs again.
	h.a.do(view.Action{Kind: view.DoInstallUpdate})
	until(t, h.frame, func() bool { return f.count(&f.installs) == 2 && h.a.m.Update.State == view.UpdateInstallFailed })
}

func TestUpdateOfferIsLostWithItsConnection(t *testing.T) {
	f := &fakeUpdates{}
	f.answer.Offer = f.offer("0.1.0-main.512")
	h, c := updateHarness(t, f)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable })
	h.a.disconnect()
	c.cancel()
	if h.a.m.Update.State != view.UpdateUnknown || h.a.update.offer != nil {
		t.Fatalf("offer kept offline: %+v", h.a.m.Update)
	}
	for _, tm := range h.timers {
		if tm.d == updateInterval && !tm.stopped {
			t.Fatal("the next check survived the connection")
		}
	}
	h.a.do(view.Action{Kind: view.DoInstallUpdate})
	h.frame()
	if f.count(&f.installs) != 0 {
		t.Fatal("installed over a closed connection")
	}
	// The next connection checks afresh.
	ctx, cancel := context.WithCancel(h.a.ctx)
	t.Cleanup(cancel)
	next := &connection{ctx: ctx, cancel: cancel}
	h.a.current = next
	h.a.updateConnected(next)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable })
	if f.count(&f.checks) != 2 {
		t.Fatalf("checks=%d", f.count(&f.checks))
	}
}

func TestUpdateInstallLostWithTheConnectionChecksAgain(t *testing.T) {
	f := &fakeUpdates{}
	f.answer.Offer = f.offer("0.1.0-main.512")
	started := make(chan struct{})
	f.install = func(ctx context.Context, _ func(int64, int64)) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	h, c := updateHarness(t, f)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable })
	h.a.do(view.Action{Kind: view.DoInstallUpdate})
	<-started
	h.a.disconnect()
	c.cancel()
	if h.a.m.Update.State != view.UpdateInstalling {
		t.Fatalf("state %v while the install ends", h.a.m.Update.State)
	}
	// Reconnected before the install gave up: the check waits for it.
	ctx, cancel := context.WithCancel(h.a.ctx)
	t.Cleanup(cancel)
	next := &connection{ctx: ctx, cancel: cancel}
	h.a.current = next
	f.mu.Lock()
	f.install = nil
	f.mu.Unlock()
	h.a.updateConnected(next)
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateAvailable && f.count(&f.checks) == 2 })
	h.a.do(view.Action{Kind: view.DoInstallUpdate})
	until(t, h.frame, func() bool { return h.a.m.Update.State == view.UpdateRestarting })
}

func TestNoUpdatesWithoutTheChannel(t *testing.T) {
	h := newHarness(t)
	if h.a.m.Update.State != view.UpdateOff {
		t.Fatalf("state %v", h.a.m.Update.State)
	}
	c := &connection{ctx: h.a.ctx, cancel: func() {}}
	h.a.current = c
	h.a.updateConnected(c)
	h.a.do(view.Action{Kind: view.DoCheckUpdate})
	h.frame()
	if h.a.m.Update.State != view.UpdateOff {
		t.Fatalf("state %v", h.a.m.Update.State)
	}
}

func TestUpdatesBlockedWhereTheBuildCannotReplaceItself(t *testing.T) {
	p := &fakePlatform{}
	a := New(Options{Host: "it", Session: "ph-app-1", Platform: p, UpdatesBlocked: true})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	if a.m.Update.State != view.UpdateBlocked {
		t.Fatalf("state %v", a.m.Update.State)
	}
	c := &connection{ctx: a.ctx, cancel: func() {}}
	a.current = c
	a.updateConnected(c)
	a.do(view.Action{Kind: view.DoCheckUpdate})
	p.drain()
	if a.m.Update.State != view.UpdateBlocked {
		t.Fatalf("state %v", a.m.Update.State)
	}
}
