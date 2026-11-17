package app

import (
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// The app icon follows the left column's markers (DESIGN §9.18, ADR-0070):
// an agent waiting lights it, a turn ended unseen alone gives the gray dot,
// and seeing the session puts that out. A minimized window draws no frame,
// so none of this waits for one.
func TestAppIconSessions(t *testing.T) {
	h := newHarness(t)
	h.a.addSession("other")
	h.a.m.Mounted, h.a.m.Shown = []string{"ph-app-1", "other"}, "ph-app-1"
	h.a.AfterFrame()
	h.a.m.Host.State = view.ConnConnected
	for _, g := range h.a.m.Groups {
		for i := range g.Sessions {
			g.Sessions[i].Offline = false
		}
	}
	h.p.icons = nil

	h.a.applyStatus(status("other", proto.StateRunning, "", ""))
	h.p.drain()
	wantIcons(t, h)
	h.a.applyStatus(status("other", proto.StateWaiting, "", ""))
	h.p.drain()
	wantIcons(t, h, IconLit)
	if h.p.activations != 0 {
		t.Fatal("the icon activated the window")
	}

	// Back to work, it asks nothing; its turn over out of sight is news,
	// the gray dot.
	h.a.applyStatus(status("other", proto.StateRunning, "", ""))
	h.p.drain()
	wantIcons(t, h, IconLit, IconIdle)
	h.a.applyStatus(status("other", proto.StateIdle, "", ""))
	h.p.drain()
	wantIcons(t, h, IconLit, IconIdle, IconUpdated)

	// The session shown, with the window behind others, is out of sight
	// too; the window coming to the front sees it, and only it.
	h.a.applyStatus(status("ph-app-1", proto.StateRunning, "", ""))
	h.a.applyStatus(status("ph-app-1", proto.StateIdle, "", ""))
	h.p.drain()
	if !h.a.row(t, "ph-app-1").Updated {
		t.Fatal("the shown session's turn ended with the window in the background, and nothing says so")
	}
	h.p.focused = true
	h.a.WindowFocused()
	if h.a.row(t, "ph-app-1").Updated || !h.a.row(t, "other").Updated {
		t.Fatalf("focus saw %+v and %+v", h.a.row(t, "ph-app-1"), h.a.row(t, "other"))
	}
	wantIcons(t, h, IconLit, IconIdle, IconUpdated)

	// Going to the other one sees the last news.
	h.a.m.Shown = "other"
	h.a.AfterFrame()
	h.p.drain()
	wantIcons(t, h, IconLit, IconIdle, IconUpdated, IconIdle)

	// Offline, an agent waiting may be so no longer; what came unseen holds.
	h.a.applyStatus(status("ph-app-1", proto.StateWaiting, "", ""))
	h.p.drain()
	wantIcons(t, h, IconLit, IconIdle, IconUpdated, IconIdle, IconLit)
	h.a.editSession("ph-app-1", func(s *widget.Session) { s.Unread = 1 })
	h.a.disconnect()
	h.p.drain()
	wantIcons(t, h, IconLit, IconIdle, IconUpdated, IconIdle, IconLit, IconUpdated)
}
