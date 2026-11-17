package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Both the immediately shown tab and the deferred tabs must only attach,
// whether listing failed or the session disappeared after a successful list.
func TestRestoreRememberedTabsDoNotRecreateMissingSessions(t *testing.T) {
	for _, listFails := range []bool{false, true} {
		for _, shown := range []string{"gone", "kept"} {
			label := shown
			if listFails {
				label += "-list-failed"
			}
			t.Run(label, func(t *testing.T) {
				s := newReconnectSSH(t)
				s.running, s.missing, s.listDrop = []string{"gone", "kept"}, "gone", listFails
				h := newReconnectApp(t, s.dial)
				h.snap = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("kept", "/p", 1)}}
				h.a.o.LoadTabs = func(done func(localstate.Tabs)) {
					done(localstate.Tabs{Sessions: []string{"gone", "kept"}, Shown: shown})
				}
				h.a.Start()
				until(t, h.p.drain, func() bool {
					for _, timer := range h.timers {
						if timer.d == 2*time.Second && !timer.stopped {
							timer.fn()
							timer.stopped = true
						}
					}
					kept := h.a.terminals["kept"]
					return h.a.m.Ended["gone"] && kept != nil && kept.term != nil
				})
				commands := s.sent()
				for _, name := range []string{"gone", "kept"} {
					found := false
					for _, cmd := range commands {
						if strings.Contains(cmd, " new-session ") {
							t.Fatal("remembered tab recreated a session")
						}
						if strings.Contains(cmd, " attach-session -t "+shellQuote("="+name)) {
							found = true
						}
					}
					if !found {
						t.Fatalf("remembered %s was not attached", name)
					}
				}
			})
		}
	}
}

func TestRestoreExplicitOpeningStillCreatesSession(t *testing.T) {
	for _, mode := range []string{"default", "given", "opened-while-loading", "opened-offline"} {
		t.Run(mode, func(t *testing.T) {
			s := newReconnectSSH(t)
			s.running = []string{"kept"}
			h := newReconnectApp(t, s.dial)
			h.snap = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("kept", "/p", 1)}}
			switch mode {
			case "given":
				h.a.o.Session, h.a.o.SessionGiven = "kept", true
				h.a.o.LoadTabs = func(done func(localstate.Tabs)) { done(localstate.Tabs{Sessions: []string{"kept"}, Shown: "kept"}) }
			case "opened-while-loading":
				h.a.o.LoadTabs = func(done func(localstate.Tabs)) {
					h.a.openSession("kept")
					done(localstate.Tabs{Sessions: []string{"kept"}, Shown: "kept"})
				}
			case "opened-offline":
				// A remembered hidden tab has not yet got a terminal when the user
				// explicitly opens it while disconnected. The next connection may create it.
				client, err := s.dial(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				ctx, cancel := context.WithCancel(h.a.ctx)
				cancel()
				h.a.current = &connection{ctx: ctx, client: client}
				h.a.restoreOnly = map[string]bool{"kept": true}
				h.a.openSession("kept")
				if h.a.restoreOnly["kept"] {
					t.Fatal("user opening kept restore-only provenance")
				}
				nextCtx, nextCancel := context.WithCancel(h.a.ctx)
				defer nextCancel()
				c := &connection{ctx: nextCtx, client: client, helperChecked: true}
				h.a.current = c
				h.a.m.Host.State = view.ConnConnected
				h.a.restoreTabs(c)
			}
			if mode != "opened-offline" {
				h.a.Start()
			}
			until(t, h.p.drain, func() bool {
				return len(s.sent()) > 0 && strings.Contains(strings.Join(s.sent(), "\n"), " new-session -A ")
			})
		})
	}
}

func TestRestoreRememberedTabsSurviveConnectionLossBeforeOpening(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	client, err := s.dial(h.a.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	lostCtx, lostCancel := context.WithCancel(h.a.ctx)
	lostCancel()
	lost := &connection{ctx: lostCtx, client: client}
	h.a.current = lost
	h.a.reopenTabs(lost, localstate.Tabs{Sessions: []string{"focus", "hidden"}, Shown: "focus"}, nil)
	if len(h.a.terminals) != 0 {
		t.Fatal("lost connection unexpectedly opened remembered terminals")
	}
	// A rename while no terminal exists must carry its attach-only provenance.
	h.a.renameView("hidden", "renamed")
	ctx, cancel := context.WithCancel(h.a.ctx)
	defer cancel()
	next := &connection{ctx: ctx, client: client}
	h.a.current = next
	next.serveBarrier()
	next.finishServeAttempt()
	h.a.restoreTabs(next)
	until(t, h.p.drain, func() bool {
		return h.a.terminals["focus"] != nil && h.a.terminals["focus"].term != nil && h.a.terminals["renamed"] != nil && h.a.terminals["renamed"].term != nil
	})
	commands := s.sent()
	if len(commands) != 2 {
		t.Fatal("unexpected remembered PTY count")
	}
	for _, cmd := range commands {
		if !strings.Contains(cmd, " attach-session -t ") {
			t.Fatal("connection loss lost attach-only provenance")
		}
	}
}
