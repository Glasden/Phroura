package app

import (
	"slices"
	"testing"

	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// overviewHarness has ph-app-1 and other in the window's one stack, showing its
// cards, ph-app-1 selected.
func overviewHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.a.addSession("other")
	h.a.m.Mounted, h.a.m.Shown = []string{"ph-app-1", "other"}, "ph-app-1"
	h.a.AfterFrame()
	if !h.a.m.SetStackView("", panes.ViewOverview) {
		t.Fatal("no overview")
	}
	h.a.AfterFrame()
	return h
}

// The member selected in an overview is not being looked at: its turn ending is
// news, and it asking for the user is worth a notification (ADR-0017).
func TestOverviewMemberIsOutOfSight(t *testing.T) {
	h := overviewHarness(t)
	h.a.applyStatus(status("ph-app-1", proto.StateRunning, "", ""))
	h.a.applyStatus(status("ph-app-1", proto.StateIdle, "", ""))
	if !h.a.row(t, "ph-app-1").Updated {
		t.Error("its turn ended unseen and nothing says so")
	}
	h.a.m.Settings.NotifyWaiting = true
	h.p.focused = true
	h.a.applyStatus(status("ph-app-1", proto.StateWaiting, "", ""))
	if len(h.p.notifications) != 1 {
		t.Errorf("notifications %d, want 1", len(h.p.notifications))
	}
	if !h.a.outOfSight("ph-app-1") {
		t.Error("in sight")
	}
}

// Going back to the tabs is seeing it, with Shown as it was: what came unseen is no
// longer news, and regrouping keeps it so only while it is seen.
func TestLeavingTheOverviewIsSeeing(t *testing.T) {
	h := overviewHarness(t)
	h.a.applyStatus(status("ph-app-1", proto.StateRunning, "", ""))
	h.a.applyStatus(status("ph-app-1", proto.StateIdle, "", ""))
	h.a.editSession("ph-app-1", func(s *widget.Session) { s.Unread = 2 })
	h.a.AfterFrame()
	if r := h.a.row(t, "ph-app-1"); !r.Updated || r.Unread != 2 {
		t.Fatalf("seen in the overview: %+v", r)
	}
	h.p.focused = true
	h.a.m.ForUser("ph-app-1")
	h.a.AfterFrame()
	if h.a.m.Shown != "ph-app-1" || h.a.m.Layout != nil {
		t.Fatalf("shown %q layout %+v", h.a.m.Shown, h.a.m.Layout)
	}
	if r := h.a.row(t, "ph-app-1"); r.Updated || r.Unread != 0 {
		t.Errorf("not seen: %+v", r)
	}
	h.a.applyStatus(status("ph-app-1", proto.StateRunning, "", ""))
	h.a.applyStatus(status("ph-app-1", proto.StateIdle, "", ""))
	if h.a.row(t, "ph-app-1").Updated {
		t.Error("its turn ended in front of the user")
	}
}

// A notification clicked is the user asking to see the session (ADR-0017).
func TestNotificationClickLeavesTheOverview(t *testing.T) {
	h := overviewHarness(t)
	h.a.terminals["other"] = &terminalTab{id: "other"}
	h.a.notificationClick("other", tmuxIdentity{}, false)
	if h.a.m.Layout != nil || h.a.m.Shown != "other" {
		t.Errorf("layout %+v shown %q", h.a.m.Layout, h.a.m.Shown)
	}
}

// The view is what is remembered of a stack alone in the window too, and comes back:
// no tree is left for the tabs, and old files have no view (ADR-0017).
func TestTabMemoryHoldsTheView(t *testing.T) {
	h := newHarness(t)
	h.a.addSession("other")
	h.a.m.Mounted, h.a.m.Shown = []string{"ph-app-1", "other"}, "ph-app-1"
	h.a.tabsReady = true
	var saved []localstate.Tabs
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { saved = append(saved, tabs) }
	h.a.syncTabMemory()
	if len(saved) != 1 || saved[0].Panes != nil {
		t.Fatalf("no tree for the tabs: %+v", saved)
	}
	h.a.m.SetStackView("", panes.ViewOverview)
	h.a.syncTabMemory()
	if len(saved) != 2 || saved[1].Panes.FocusStack().View != panes.ViewOverview {
		t.Fatalf("the view not saved: %+v", saved)
	}
	mem := saved[1]
	h.a.m.RestoreTabs(mem.Panes, mem.Sessions, mem.Shown)
	if h.a.m.Layout == nil || h.a.m.Layout.FocusStack().Shows() != panes.ViewOverview {
		t.Fatalf("not restored: %+v", h.a.m.Layout)
	}
	h.a.m.ShowTab(mem.Shown)
	if h.a.m.Layout.FocusStack().Shows() != panes.ViewOverview {
		t.Error("showing it as restoring does ended the overview")
	}
	h.a.m.SetStackView(h.a.m.FocusStackID(), panes.ViewTabs)
	h.a.syncTabMemory()
	if last := saved[len(saved)-1]; last.Panes != nil || !slices.Equal(last.Sessions, []string{"ph-app-1", "other"}) {
		t.Errorf("back to the tabs: %+v", last)
	}
	if h.a.m.Page != view.PageMain {
		t.Error("page")
	}
}

// What agents read as visible follows the view: none of an overview's, the selected
// card having no terminal to look at. A grid's cells are VisibleSessions' (the view's
// TestGridOwnsOneFocus), which needs the metrics of a frame this harness has not.
func TestVisibleFollowsTheView(t *testing.T) {
	h := overviewHarness(t)
	for _, name := range []string{"ph-app-1", "other"} {
		h.a.terminals[name] = &terminalTab{id: "t_" + name}
	}
	h.a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("ph-app-1", "/p", 1), tmuxSession("other", "/p", 2)}}
	h.a.AfterFrame()
	if h.a.routes.infos["ph-app-1"].Visible || h.a.routes.infos["other"].Visible {
		t.Errorf("an overview: %+v", h.a.routes.infos)
	}
	if !h.a.m.SetStackView(h.a.m.FocusStackID(), panes.ViewTabs) {
		t.Fatal("no tabs")
	}
	h.a.AfterFrame()
	if !h.a.routes.infos["ph-app-1"].Visible || h.a.routes.infos["other"].Visible {
		t.Errorf("tabs: %+v", h.a.routes.infos)
	}
}

// The quotes a waiting status gets are for the agent's own words: its name has none,
// from a hook with no message or from a child's snapshot.
func TestWaitingStatusIsTheAgentsWords(t *testing.T) {
	h := newHarness(t)
	row := widget.Session{Name: "ph-app-1"}
	h.a.showStatus(&row, agentStatus{kind: proto.AgentCodex, state: proto.StateWaiting})
	if row.State != widget.SessionWaiting || row.Status != "" {
		t.Errorf("no message: state %v, status %q", row.State, row.Status)
	}
	h.a.showStatus(&row, agentStatus{kind: proto.AgentCodex, state: proto.StateWaiting, message: "needs you"})
	if row.Status != "needs you" {
		t.Errorf("a message: status %q", row.Status)
	}
	h.a.showStatus(&row, agentStatus{kind: proto.AgentCodex, state: proto.StateRunning})
	if row.Status != "Codex" {
		t.Errorf("running: status %q", row.Status)
	}
	child := proto.TmuxSession{Name: "ph-app-2", Spawn: &proto.TmuxSpawn{State: proto.SpawnStateWaiting}, Windows: []proto.TmuxWindow{{
		Active: true, Panes: []proto.TmuxPane{{Active: true, Command: "codex", Agent: &proto.PaneAgent{Kind: proto.AgentCodex}}},
	}}}
	if got := sessionRow(child); got.State != widget.SessionWaiting || got.Status != "" {
		t.Errorf("a child: state %v, status %q", got.State, got.Status)
	}
	child.Spawn.State = proto.SpawnStateRunning
	if got := sessionRow(child); got.Status != "Codex" {
		t.Errorf("a running child: status %q", got.Status)
	}
}
