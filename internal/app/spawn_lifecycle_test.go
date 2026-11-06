package app

import (
	"context"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

type spawnLifeFixture struct {
	a       *App
	p       *fakePlatform
	timers  []*fakeTimer
	now     time.Time
	calls   chan proto.TmuxKillSessionParams
	release chan struct{}
	fail    bool
	missing bool
}

func spawnLifeApp(t *testing.T) *spawnLifeFixture {
	t.Helper()
	f := &spawnLifeFixture{p: &fakePlatform{}, now: time.Unix(1000, 0), calls: make(chan proto.TmuxKillSessionParams, 8), release: make(chan struct{}, 8)}
	f.a = New(Options{Host: "test", Platform: f.p})
	a := f.a
	a.now = func() time.Time { return f.now }
	a.after = func(d time.Duration, fn func()) func() {
		tick := &fakeTimer{d: d, fn: fn}
		f.timers = append(f.timers, tick)
		return func() { tick.stopped = true }
	}
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{ctx: ctx, cancel: cancel}
	a.current = c
	a.connections = append(a.connections, c)
	dial := func(context.Context) (io.ReadWriteCloser, error) {
		client, server := net.Pipe()
		peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(ctx context.Context, req *proto.Request) (any, error) {
			switch req.Method {
			case proto.MethodHello:
				return proto.ServeHelloResult{Protocol: proto.Version, Tmux: proto.Tool{Available: true}}, nil
			case proto.MethodTmuxSubscribe:
				return proto.TmuxSnapshot{}, nil
			case proto.MethodPortsSubscribe:
				return proto.PortsSnapshot{}, nil
			case proto.MethodTmuxKillSession:
				var p proto.TmuxKillSessionParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.calls <- p
				select {
				case <-f.release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				if f.missing {
					return nil, proto.Errorf(proto.CodeNotFound, "session does not exist")
				}
				if f.fail {
					return nil, proto.Errorf(proto.CodeInternalError, "kill failed")
				}
				return nil, nil
			}
			return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
		}})
		go peer.Run()
		return client, nil
	}
	c.serve = chanb.Start(c.ctx, nil, chanb.Options{Dial: dial})
	until(t, f.p.drain, func() bool { _, ok := c.serve.Hello(); return ok })
	a.m.Settings.Subagents.AutoClose = 5 * time.Minute
	a.m.Host.State = view.ConnConnected
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); f.p.drain() })
	return f
}

func spawnLifeSnapshot(state string) proto.TmuxSnapshot {
	return proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{{
		Name: "ph-child-1", ID: "$7", Created: "2026-11-06T00:00:00Z", Path: "/srv/project",
		Spawn: &proto.TmuxSpawn{ID: "sp_0123456789abcdef", Name: "display child", State: state},
	}}}
}

func (f *spawnLifeFixture) snapshot(s proto.TmuxSnapshot) {
	f.a.tmux = &s
	f.a.syncSpawnExpiry()
}

func (f *spawnLifeFixture) timer(t *testing.T) *fakeTimer {
	t.Helper()
	for i := len(f.timers) - 1; i >= 0; i-- {
		if !f.timers[i].stopped {
			return f.timers[i]
		}
	}
	t.Fatal("no timer")
	return nil
}

func TestSpawnAutoCloseAfterDeadlineOffUIThread(t *testing.T) {
	for _, state := range []string{proto.SpawnStateIdle, proto.SpawnStateExited} {
		t.Run(state, func(t *testing.T) {
			f := spawnLifeApp(t)
			f.snapshot(spawnLifeSnapshot(state))
			tick := f.timer(t)
			if tick.d != 5*time.Minute {
				t.Fatal("wrong initial deadline")
			}
			f.a.syncSettings()
			if len(f.timers) != 1 {
				t.Fatal("unchanged frame rearmed timer")
			}
			f.now = f.now.Add(5 * time.Minute)
			// KillSession waits for release. This callback must still return on the
			// UI thread, and that thread must remain free to drain unrelated work.
			tick.fn()
			until(t, f.p.drain, func() bool { return len(f.calls) == 1 })
			// By its identity: the name may be another session's by now.
			if got := <-f.calls; got != (proto.TmuxKillSessionParams{Name: "ph-child-1", ID: "$7", Created: "2026-11-06T00:00:00Z"}) {
				t.Fatalf("killed %+v", got)
			}
			posted := false
			f.p.Post(func() { posted = true })
			f.p.drain()
			if !posted || len(f.a.tmux.Sessions) != 1 {
				t.Fatal("UI blocked or removed session before RPC reply")
			}
			f.release <- struct{}{}
			until(t, f.p.drain, func() bool { return len(f.a.tmux.Sessions) == 0 })
			if len(f.a.m.Notices) != 0 {
				t.Fatal("automatic close made a toast")
			}
		})
	}
}

func TestSpawnAutoCloseBlockedAndStaleTimers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		block func(*spawnLifeFixture, *proto.TmuxSnapshot)
	}{
		{"running", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Sessions[0].Spawn.State = proto.SpawnStateRunning }},
		{"layout", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { f.a.m.ShowTab(s.Sessions[0].Name) }},
		{"card", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) {
			f.a.m.Pending = []view.Request{{Session: s.Sessions[0].Name}}
		}},
		{"attached", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Sessions[0].Attached = 1 }},
		{"off", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { f.a.m.Settings.Subagents.Off = true }},
		{"zero", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { f.a.m.Settings.Subagents.AutoClose = 0 }},
		{"no signal", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) {
			s.Sessions[0].Spawn.Reason = proto.SpawnReasonNoSignal
		}},
		{"disconnected", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { f.a.current.cancel() }},
		{"gone", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Sessions = nil }},
		{"new tmux ID", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Sessions[0].ID = "$8" }},
		{"new spawn ID", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Sessions[0].Spawn.ID = "sp_1123456789abcdef" }},
		{"new created", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Sessions[0].Created = "2026-11-06T01:00:00Z" }},
		{"new socket", func(f *spawnLifeFixture, s *proto.TmuxSnapshot) { s.Socket = "/other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := spawnLifeApp(t)
			f.snapshot(spawnLifeSnapshot(proto.SpawnStateIdle))
			old := f.timer(t)
			f.now = f.now.Add(5 * time.Minute)
			s := spawnLifeSnapshot(proto.SpawnStateIdle)
			tc.block(f, &s)
			// Change the latest snapshot without running reconciliation: the timer
			// itself must check it again before calling KillSession.
			f.a.tmux = &s
			old.fn()
			if !old.stopped || len(f.calls) != 0 {
				t.Fatal("stale timer closed an ineligible or replaced session")
			}
		})
	}
}

func TestSpawnAutoCloseStateAndSettingRecalculate(t *testing.T) {
	f := spawnLifeApp(t)
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateIdle))
	old := f.timer(t)
	f.now = f.now.Add(2 * time.Minute)
	// Even changing between the two finished states restarts the clock.
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateExited))
	next := f.timer(t)
	if !old.stopped || next == old || next.d != 5*time.Minute {
		t.Fatal("state change did not restart clock")
	}
	f.now = f.now.Add(time.Minute)
	f.a.m.Settings.Subagents.AutoClose = 15 * time.Minute
	f.a.syncSettings()
	recalculated := f.timer(t)
	if !next.stopped || recalculated.d != 14*time.Minute {
		t.Fatal("duration change did not keep elapsed eligible time")
	}
	f.a.m.Settings.Subagents.Off = true
	f.a.syncSettings()
	f.now = f.now.Add(time.Hour)
	recalculated.fn()
	if len(f.calls) != 0 || len(f.a.spawnExpiries) != 0 {
		t.Fatal("off did not forget elapsed time")
	}
	f.a.m.Settings.Subagents.Off = false
	f.a.syncSettings()
	if f.timer(t).d != 15*time.Minute {
		t.Fatal("re-enable counted disabled time")
	}
}

// A failed close tries again on its own: the helper sends no snapshot while nothing
// changes on the server, so nothing else would ask. Frames and repeats of the same
// snapshot do not hurry it, and it stays quiet.
func TestSpawnAutoCloseFailureRetries(t *testing.T) {
	f := spawnLifeApp(t)
	f.fail = true
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateExited))
	f.now = f.now.Add(5 * time.Minute)
	f.timer(t).fn()
	until(t, f.p.drain, func() bool { return len(f.calls) == 1 })
	<-f.calls
	f.release <- struct{}{}
	until(t, f.p.drain, func() bool { return !f.a.spawnExpiries["sp_0123456789abcdef"].running })
	retry := f.timer(t)
	if retry.d != spawnCloseRetry {
		t.Fatalf("retry after %s", retry.d)
	}
	before := len(f.timers)
	f.a.syncSettings()
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateExited))
	if len(f.timers) != before || retry.stopped || len(f.calls) != 0 {
		t.Fatal("a frame or a snapshot hurried the retry")
	}
	if len(f.a.m.Notices) != 0 || len(f.a.tmux.Sessions) != 1 {
		t.Fatal("failure made a toast or removed the session")
	}
	f.fail = false
	f.now = f.now.Add(spawnCloseRetry)
	retry.fn()
	until(t, f.p.drain, func() bool { return len(f.calls) == 1 })
	<-f.calls
	f.release <- struct{}{}
	until(t, f.p.drain, func() bool { return len(f.a.tmux.Sessions) == 0 })
	if len(f.a.spawnExpiries) != 0 {
		t.Fatal("clock outlived the close")
	}
}

// Opened while the call was on its way, the session stays in the model: its tab
// says it ended, as one closed from the server does, and the next snapshot settles it.
func TestSpawnAutoCloseOpenedOnTheWay(t *testing.T) {
	f := spawnLifeApp(t)
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateIdle))
	f.now = f.now.Add(5 * time.Minute)
	f.timer(t).fn()
	until(t, f.p.drain, func() bool { return len(f.calls) == 1 })
	<-f.calls
	e := f.a.spawnExpiries["sp_0123456789abcdef"]
	f.a.m.ShowTab("ph-child-1")
	f.a.syncSpawnExpiry()
	f.release <- struct{}{}
	until(t, f.p.drain, func() bool { return !e.running })
	if len(f.a.tmux.Sessions) != 1 || !slices.Contains(f.a.m.Mounted, "ph-child-1") {
		t.Fatal("the reply took away what the user had just opened")
	}
	if len(f.timers) != 1 || len(f.a.spawnExpiries) != 0 {
		t.Fatal("an open session kept a clock")
	}
}

// not_found is the helper saying the session this clock was for is gone. The name
// may be someone else's now, so only the next snapshot may take anything away.
func TestSpawnAutoCloseMissingLeavesItToTheSnapshot(t *testing.T) {
	f := spawnLifeApp(t)
	f.missing = true
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateIdle))
	f.now = f.now.Add(5 * time.Minute)
	f.timer(t).fn()
	until(t, f.p.drain, func() bool { return len(f.calls) == 1 })
	<-f.calls
	e := f.a.spawnExpiries["sp_0123456789abcdef"]
	f.release <- struct{}{}
	until(t, f.p.drain, func() bool { return !e.running })
	if len(f.a.tmux.Sessions) != 1 || len(f.a.spawnExpiries) != 0 {
		t.Fatal("not_found dropped a session or kept its clock")
	}
	if len(f.a.m.Notices) != 0 {
		t.Fatal("not_found made a toast")
	}
}

// The reply of a close from a connection that has gone must not take the mark of
// one the user has made since: that session would come back as resumable.
func TestSpawnAutoCloseRetiredReplyKeepsNewMark(t *testing.T) {
	f := spawnLifeApp(t)
	f.snapshot(spawnLifeSnapshot(proto.SpawnStateIdle))
	f.now = f.now.Add(5 * time.Minute)
	f.timer(t).fn()
	until(t, f.p.drain, func() bool { return len(f.calls) == 1 })
	<-f.calls
	e := f.a.spawnExpiries["sp_0123456789abcdef"]
	f.a.markClosing("ph-child-1")
	f.a.current.cancel()
	f.release <- struct{}{}
	until(t, f.p.drain, func() bool { return !e.running })
	if f.a.closing["ph-child-1"] != 1 {
		t.Fatalf("closing %d, want the user's one", f.a.closing["ph-child-1"])
	}
	f.a.closed("ph-child-1")
	if _, left := f.a.closing["ph-child-1"]; left {
		t.Fatal("the last close left its mark")
	}
}

// Until channel A exists the server may hold its token and nothing can clean it
// out, so a notification names no session of the server's.
func TestNotificationWithoutChannelNamesNothing(t *testing.T) {
	f := spawnLifeApp(t)
	s := spawnLifeSnapshot(proto.SpawnStateIdle)
	f.a.tmux = &s
	f.a.notifySession("ph-child-1", "body")
	if len(f.p.notifications) != 1 || f.p.notifications[0].Title != "Phroura" {
		t.Fatalf("notifications: %+v", f.p.notifications)
	}
}

// The other half of the last check before a spawn (chana's
// TestSpawnSettingsReadUnderPolicyLock): settings wait for it to finish.
func TestSpawnSettingsPublishedUnderPolicyLock(t *testing.T) {
	a := newHarness(t).a
	a.syncSpawnSettings()
	held, release := make(chan struct{}), make(chan struct{})
	go a.permissions.Publish(func() {
		close(held)
		<-release
	})
	<-held
	a.m.Settings.Subagents.Off = true
	done := make(chan struct{})
	go func() {
		a.syncSpawnSettings()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("settings published past the policy's lock")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-done
	if !(connectionSpawner{app: a}).Settings().Off {
		t.Fatal("settings were not published")
	}
}

func TestSpawnNoSignalNotifications(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		enabled, focused, visible bool
		want                      int
	}{
		{"hidden", true, true, false, 1},
		{"unfocused", true, false, true, 1},
		{"disabled", false, false, false, 0},
		{"visible", true, true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			a, p := h.a, h.p
			a.m.Settings.NotifyWaiting, p.focused = tc.enabled, tc.focused
			a.m.Page = view.PageMain
			if tc.visible {
				a.m.Shown = "ph-child-1"
			}
			mounted := slices.Clone(a.m.Mounted)
			s := spawnLifeSnapshot(proto.SpawnStateStarting)
			a.applyTmux(s)
			s.Sessions[0].Spawn.Reason = proto.SpawnReasonNoSignal
			a.applyTmux(s)
			a.applyTmux(s)
			s.Sessions[0].Spawn.Reason = ""
			a.applyTmux(s)
			s.Sessions[0].Spawn.Reason = proto.SpawnReasonNoSignal
			a.applyTmux(s)
			if len(p.notifications) != tc.want {
				t.Fatalf("notifications: %+v", p.notifications)
			}
			if tc.want > 0 && (p.notifications[0].Title != locales.In(i18n.Locale()).NotifyAgentTitle("display child") ||
				p.notifications[0].Body != locales.In(i18n.Locale()).NotifyWaitingBody()) {
				t.Fatal("notification did not use display name and waiting body")
			}
			// Changing visibility or enabling notifications later is no new event.
			a.m.Settings.NotifyWaiting, p.focused = true, false
			a.applyTmux(s)
			if len(p.notifications) != tc.want {
				t.Fatal("same spawn notified twice")
			}
			s.Sessions[0].Spawn.ID = "sp_1123456789abcdef"
			a.applyTmux(s)
			if len(p.notifications) != tc.want+1 {
				t.Fatal("new spawn did not notify")
			}
			if p.activations != 0 || !slices.Equal(a.m.Mounted, mounted) {
				t.Fatal("notification took over")
			}
		})
	}
}
