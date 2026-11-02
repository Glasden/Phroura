package app

import (
	"context"
	"testing"

	"glaterm/internal/chana"
	"glaterm/internal/proto"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/view"
)

// TestUnownedPreviews checks a preview for no session the window can tell
// (protocol §5.6 rule 1, DESIGN §9.11.7): it loads in the Unassigned tab,
// not the shown session's, which nothing marks; Open moves it, page and
// all, into the shown session and shows it; Clear closes the rest.
func TestUnownedPreviews(t *testing.T) {
	h := newHarness(t)
	h.a.m.Shown = "gt-app-1"
	h.frame()
	cwd := "/srv/tools"
	send := func(id string) (string, <-chan previewResult) {
		t.Helper()
		done := unownedPreview(h, context.Background(), chana.Preview{ID: id, URL: "http://localhost:39101/" + id, Title: id,
			Origin: proto.Origin{CWD: cwd, Agent: &proto.AgentOrigin{Kind: proto.AgentClaude}}})
		until(t, h.frame, func() bool { return h.a.previewIDs[id] != "" })
		tabID := h.a.previewIDs[id]
		h.a.previewTab(tabID).page.(*fakePage).load("", nil)
		if r := result(t, h, done); r.err != nil {
			t.Fatal(r.err)
		}
		return tabID, done
	}
	first, _ := send("one")
	if len(h.a.m.Right.Tabs) != 0 || h.a.m.Right.Chosen != -1 {
		t.Fatalf("an unassigned preview went to the shown session: %+v", h.a.m.Right)
	}
	if u := h.a.m.Unowned; len(u) != 1 || u[0].ID != first || u[0].Title != "one" || u[0].Agent != "Claude Code" || u[0].Mark != icons.Claude || u[0].Dir != cwd || u[0].Time.IsZero() {
		t.Fatalf("unowned %+v", u)
	}
	second, _ := send("two")

	h.a.do(view.Action{Kind: view.DoOpenUnowned, Tab: first})
	h.frame()
	if r := h.a.m.Right; len(r.Tabs) != 1 || r.Tabs[0].ID != first || r.Chosen != 0 || r.Inbox {
		t.Fatalf("after open: right %+v", r)
	}
	if tab := h.a.previewTab(first); tab == nil || tab.owner != "gt-app-1" || len(h.a.m.Unowned) != 1 || h.a.m.Unowned[0].ID != second {
		t.Fatalf("after open: unowned %+v", h.a.m.Unowned)
	}
	// Closed from the session now, as its other tabs.
	page := h.a.previewTab(first).page.(*fakePage)
	h.a.do(view.Action{Kind: view.DoCloseTab, Tab: first})
	if page.destroyed != 1 || h.a.previewTab(first) != nil {
		t.Fatal("the opened tab did not close with the session's")
	}

	other := h.a.previewTab(second).page.(*fakePage)
	h.a.do(view.Action{Kind: view.DoClearUnowned})
	h.frame()
	if other.destroyed != 1 || len(h.a.m.Unowned) != 0 || h.a.previewTab(second) != nil {
		t.Fatalf("clear all: destroyed %d, unowned %+v", other.destroyed, h.a.m.Unowned)
	}
}
