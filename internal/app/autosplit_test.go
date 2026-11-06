package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/chana"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

// autoSplitHarness has a window of the layout, or of ph-app-1 alone without one, with
// the setting on and the keyboard in ph-app-1's terminal.
func autoSplitHarness(t *testing.T, l *panes.Layout) *harness {
	t.Helper()
	h := newHarness(t)
	h.a.m.Settings.AutoSplit = view.AutoSplitGrid
	h.a.m.Panes.RightHidden = true // room for a second stack
	h.a.current = &connection{ctx: h.a.ctx, cancel: func() {}}
	if l == nil {
		h.a.m.Mounted, h.a.m.Shown = []string{"ph-app-1"}, "ph-app-1"
	} else {
		h.a.m.RestoreTabs(l, l.Members(), l.FocusStack().Active)
	}
	h.a.addSession("ph-app-1")
	h.a.m.Terminal = func(ctx *ui.Context, slot ui.Element, session string) ui.Element {
		var terminal ui.Element
		slot.Children(func() { terminal = ui.Box(ctx).Fill().Label("term " + session).Focusable() })
		return terminal
	}
	h.frame()
	h.frame()
	return h
}

// spawned is the event of a batch ph-app-1 asked for.
func spawned(sessions ...string) chana.Event {
	children := make([]proto.SpawnedChild, 0, len(sessions))
	for _, name := range sessions {
		children = append(children, proto.SpawnedChild{ID: "sp_" + name, Session: name, Name: name})
	}
	return chana.Event{Method: proto.MethodAgentSpawn, Spawn: &chana.SpawnEvent{
		Started: sessions, Children: children, Parent: "$3", ParentName: "ph-app-1",
	}}
}

func (h *harness) settle() {
	h.frame()
	h.frame()
}

func childSnapshot(names ...string) proto.TmuxSnapshot {
	s := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "ph-app-1", ID: "$3", Path: "/p"}}}
	for _, name := range names {
		s.Sessions = append(s.Sessions, proto.TmuxSession{Name: name, ID: "$" + name, Path: "/p",
			Spawn: &proto.TmuxSpawn{ID: "sp_" + name, Parent: "$3", Name: name, State: proto.SpawnStateRunning}})
	}
	return s
}

// Invariant 4's exception as ADR-0017 has it: the stack comes, and the keyboard, the
// focus stack and what every stack shows stay; a batch makes one change.
func TestAutoSplitDoesNotTakeFocus(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    func() *panes.Layout
	}{
		{"a window of one stack makes a tree", func() *panes.Layout { return nil }},
		{"beside the focus stack", func() *panes.Layout {
			return panes.New([]string{"ph-app-1", "tab"}, "ph-app-1")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := autoSplitHarness(t, tc.l())
			if !h.tt.Focused("term ph-app-1") {
				t.Fatal("the terminal did not start with the keyboard")
			}
			h.a.spawnEvent(h.a.current, spawned("ph-work-1", "ph-work-2"))
			if got := h.a.m.Shown; got != "ph-app-1" {
				t.Fatalf("shown %q", got)
			}
			s := h.a.m.Layout.StackOf("ph-work-1")
			if s == nil || !slices.Equal(s.Members, []string{"ph-work-1", "ph-work-2"}) || s.Active != "ph-work-1" || s.View != panes.ViewGrid {
				t.Fatalf("the stack %+v", s)
			}
			if h.a.m.Layout.FocusStack().ID == s.ID {
				t.Fatal("the focus went to the new stack")
			}
			h.settle()
			if !h.tt.Focused("term ph-app-1") {
				t.Error("the keyboard left its terminal")
			}
			if h.a.row(t, "ph-work-2").Name != "ph-work-2" {
				t.Error("no row")
			}
		})
	}
}

// The setting alone decides, and off is its value out of the box.
func TestAutoSplitOff(t *testing.T) {
	h := autoSplitHarness(t, nil)
	if got := defaultSettings().AutoSplit; got != view.AutoSplitOff {
		t.Fatalf("default %q", got)
	}
	h.a.m.Settings.AutoSplit = view.AutoSplitOff
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	if h.a.m.Layout != nil || len(h.a.spawnRounds) != 0 || slices.Contains(h.a.m.Mounted, "ph-work-1") {
		t.Fatalf("layout %+v, rounds %v, mounted %v", h.a.m.Layout, h.a.spawnRounds, h.a.m.Mounted)
	}
}

// A session not on screen moves nothing: its children only show on the left.
func TestAutoSplitOnlyBesideWhatShows(t *testing.T) {
	two := func() *panes.Layout {
		l := panes.New([]string{"ph-app-1", "tab"}, "tab")
		return l
	}
	t.Run("a hidden tab", func(t *testing.T) {
		h := autoSplitHarness(t, two())
		before := h.a.m.Layout.Clone()
		h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
		if !panes.Equal(before, h.a.m.Layout) {
			t.Fatalf("layout %+v", h.a.m.Layout)
		}
	})
	t.Run("an overview", func(t *testing.T) {
		l := panes.New([]string{"ph-app-1", "tab"}, "ph-app-1")
		l.SetView("s1", panes.ViewOverview)
		h := autoSplitHarness(t, l)
		before := h.a.m.Layout.Clone()
		h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
		if !panes.Equal(before, h.a.m.Layout) {
			t.Fatalf("layout %+v", h.a.m.Layout)
		}
	})
}

// With no room on either side the children only show on the left, and the round has
// not begun: the next batch tries again.
func TestAutoSplitNoRoom(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.tt.SetSize(640, 400)
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	if h.a.m.Layout != nil || len(h.a.spawnRounds) != 0 {
		t.Fatalf("layout %+v, rounds %v", h.a.m.Layout, h.a.spawnRounds)
	}
}

// Those of a later batch join the stack, which goes on showing what it did, and
// nothing else moves.
func TestAutoSplitJoinsItsStack(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	id := h.a.m.Layout.StackOf("ph-work-1").ID
	rects := h.a.m.Layout.Place(h.a.m.PaneArea(), h.a.m.PaneMetrics())
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	s := h.a.m.Layout.Stack(id)
	if s == nil || !slices.Equal(s.Members, []string{"ph-work-1", "ph-work-2"}) || s.Active != "ph-work-1" {
		t.Fatalf("the stack %+v", s)
	}
	if got := h.a.m.Layout.Place(h.a.m.PaneArea(), h.a.m.PaneMetrics()); got[id] != rects[id] {
		t.Errorf("its rectangle moved: %+v, was %+v", got[id], rects[id])
	}
	if !h.tt.Focused("term ph-app-1") || h.a.m.Shown != "ph-app-1" {
		t.Errorf("shown %q", h.a.m.Shown)
	}
	if n := len(h.a.m.Layout.Stacks()); n != 2 {
		t.Errorf("%d stacks", n)
	}
}

// The user closing the stack is an answer for this round, which ends with the last
// child alive in a snapshot. A stack of the user's taking its id is not the one.
func TestAutoSplitRound(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	h.a.applyTmux(childSnapshot("ph-work-1"))
	h.settle()
	h.a.m.CloseTab("ph-work-1")
	h.settle()
	if h.a.m.Layout != nil {
		t.Fatalf("layout %+v", h.a.m.Layout)
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if h.a.m.Layout != nil {
		t.Fatalf("a second stack in the round: %+v", h.a.m.Layout)
	}
	if slices.Contains(h.a.m.Mounted, "ph-work-2") {
		t.Errorf("mounted %v", h.a.m.Mounted)
	}
	// The left column shows it, as the snapshot does.
	h.a.applyTmux(childSnapshot("ph-work-2"))
	if h.a.row(t, "ph-work-2").Name != "ph-work-2" {
		t.Error("no row for the child")
	}
	// Its stack's id on another, the user's.
	h.a.m.Mounted = append(h.a.m.Mounted, "tab")
	if !h.a.m.SplitTab("tab", "", panes.Right) {
		t.Fatal("no split")
	}
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
	h.settle()
	if h.a.m.Layout.StackOf("ph-work-3") != nil {
		t.Fatalf("it joined the user's stack: %+v", h.a.m.Layout)
	}
	h.a.m.CloseTab("tab")
	h.settle()
	h.a.applyTmux(childSnapshot("ph-work-2", "ph-work-3"))
	if h.a.spawnRounds["$3"] == nil {
		t.Fatal("the round ended with children alive")
	}
	h.a.applyTmux(childSnapshot())
	if h.a.spawnRounds["$3"] != nil {
		t.Fatal("the round outlived its children")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-4"))
	if h.a.m.Layout == nil || h.a.m.Layout.StackOf("ph-work-4") == nil {
		t.Fatalf("the next round opens none: %+v", h.a.m.Layout)
	}
}

// A snapshot taken before the launch says nothing of a round just begun, unless it
// goes on that way: a child that ended before any snapshot saw it.
func TestAutoSplitRoundWaitsForASnapshot(t *testing.T) {
	h := autoSplitHarness(t, nil)
	now := time.Now()
	h.a.now = func() time.Time { return now }
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.a.applyTmux(childSnapshot())
	if h.a.spawnRounds["$3"] == nil {
		t.Fatal("a stale snapshot ended the round")
	}
	now = now.Add(spawnRoundGrace + time.Second)
	h.a.applyTmux(childSnapshot())
	if h.a.spawnRounds["$3"] != nil {
		t.Fatal("the round outlived the wait")
	}
}

// What the agent cannot say: an event's names go by the same check as any session's,
// and one with nothing started moves nothing.
func TestAutoSplitChecksNames(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.spawnEvent(h.a.current, spawned("bad:name"))
	h.a.spawnEvent(h.a.current, spawned())
	if h.a.m.Layout != nil || len(h.a.spawnRounds) != 0 {
		t.Fatalf("layout %+v, rounds %v", h.a.m.Layout, h.a.spawnRounds)
	}
}

// The search bar has the keyboard: the stack opening leaves it there.
func TestAutoSplitLeavesTheSearch(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyF)
	h.settle()
	if !h.a.m.Search.Open {
		t.Fatal("search did not open")
	}
	if h.tt.Focused("term ph-app-1") {
		t.Fatal("search did not take focus")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	if h.tt.Focused("term ph-app-1") {
		t.Error("automatic split stole focus from search")
	}
	if h.a.m.Layout != nil {
		t.Error("the stack opened with the search bar's element to build anew")
	}
}

// And a member joining, which builds the stack's terminal anew in a cell.
func TestAutoSplitJoinLeavesTheSearch(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.tt.SetSize(2560, 1392)
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	s := h.a.m.Layout.StackOf("ph-work-1")
	h.a.m.ActivateTab(s.ID, "ph-work-1")
	h.settle()
	h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyF)
	h.settle()
	if !h.a.m.Search.Open || h.tt.Focused("term ph-work-1") {
		t.Fatal("search did not take focus")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if h.tt.Focused("term ph-work-1") {
		t.Error("automatic join stole focus from search")
	}
}

// A snapshot came before the event: the round still ends as the children go, and the
// stack the user closed in it stops no later one.
func TestAutoSplitRoundAfterAnEarlierSnapshot(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.applyTmux(childSnapshot("ph-work-1"))
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	h.a.m.CloseTab("ph-work-1")
	h.settle()
	h.a.applyTmux(childSnapshot())
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if h.a.m.Layout == nil {
		t.Error("new round suppressed although last child disappeared")
	}
}

// One member shows in its tabs: a second, in a stack set to cards, leaves the terminal
// the user is in.
func TestAutoSplitJoinLeavesTheTerminal(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.m.Settings.AutoSplit = view.AutoSplitOverview
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	s := h.a.m.Layout.StackOf("ph-work-1")
	h.a.m.ActivateTab(s.ID, "ph-work-1")
	h.settle()
	if _, ok := h.tt.Find("term ph-work-1"); !ok {
		t.Fatal("first child not shown")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if _, ok := h.tt.Find("term ph-work-1"); !ok {
		t.Error("automatic join removed terminal user was viewing")
	}
}

// A button of the window has the keyboard, for either way a stack changes.
func TestAutoSplitLeavesTheToolbar(t *testing.T) {
	for _, joining := range []bool{false, true} {
		t.Run(map[bool]string{false: "first split", true: "joining"}[joining], func(t *testing.T) {
			h := autoSplitHarness(t, nil)
			h.tt.SetSize(2560, 1392)
			h.settle()
			target := "ph-app-1"
			if joining {
				h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
				h.settle()
				h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-1"), "ph-work-1")
				h.settle()
				target = "ph-work-1"
			}
			toggle := locales.In("en").TitleToggleSidebar()
			if err := h.tt.Click(toggle); err != nil {
				t.Fatal(err)
			}
			h.settle()
			if !h.tt.Focused(toggle) {
				t.Fatal("toolbar did not take focus")
			}
			h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
			h.settle()
			if !h.tt.Focused(toggle) {
				t.Errorf("toolbar lost focus; terminal %q focused=%v", target, h.tt.Focused("term "+target))
			}
		})
	}
}

// Invariant 4 where it matters most: what is being typed stays out of the terminals.
func TestAutoSplitLeavesTheSecretField(t *testing.T) {
	for _, joining := range []bool{false, true} {
		t.Run(map[bool]string{false: "first split", true: "joining"}[joining], func(t *testing.T) {
			h := autoSplitHarness(t, nil)
			h.tt.SetSize(2560, 1392)
			h.settle()
			target := "ph-app-1"
			if joining {
				h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
				h.settle()
				h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-1"), "ph-work-1")
				h.settle()
				target = "ph-work-1"
			}
			keyboardInSecret(t, h, target)
			h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
			h.settle()
			if !h.tt.Focused(secretField) {
				t.Errorf("secret field lost focus; terminal %q focused=%v", target, h.tt.Focused("term "+target))
			}
			if joining && !slices.Contains(h.a.m.Mounted, "ph-work-2") {
				t.Errorf("a card kept the child out: %v", h.a.m.Mounted)
			}
		})
	}
}

// A rename while the batch launched: the session is the same, and shows.
func TestAutoSplitFollowsARename(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.applyTmux(childSnapshot())
	h.settle()
	next := childSnapshot()
	next.Sessions[0].Name = "ph-renamed-1"
	h.a.applyTmux(next)
	h.settle()
	if h.a.m.Shown != "ph-renamed-1" {
		t.Fatal("parent rename did not apply")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	if h.a.m.Layout == nil {
		t.Error("visible parent with same tmux ID gets no child group after rename")
	}
}

// What a connection gone since started changes nothing here.
func TestAutoSplitOfARetiredConnection(t *testing.T) {
	h := autoSplitHarness(t, nil)
	ctx, cancel := context.WithCancel(h.a.ctx)
	cancel()
	old := &connection{ctx: ctx, cancel: cancel}
	h.a.connectionEvent(old, spawned("ph-work-1"))
	h.settle()
	if h.a.m.Layout != nil {
		t.Error("retired connection event still changed current layout")
	}
}

const secretField = "A_FIELD"

// keyboardInSecret has a secret request over target, and the keyboard in its field.
func keyboardInSecret(t *testing.T, h *harness, target string) {
	t.Helper()
	h.a.m.Pending = []view.Request{{ID: "field", Kind: view.ReqSecret, Session: target, Arrived: h.tt.Now().Add(-time.Minute), Expires: h.tt.Now().Add(time.Minute), Secret: &view.Secret{Names: []view.SecretName{{Name: secretField}}}}}
	h.settle()
	h.tt.Advance(time.Second)
	h.settle()
	eye, ok := h.tt.Find(locales.In("en").SecretReveal())
	if !ok {
		t.Fatal("no eye")
	}
	h.tt.ClickAt(eye.X-40, eye.Y+eye.H/2)
	h.settle()
	if !h.tt.Focused(secretField) {
		t.Fatal("secret field did not take focus")
	}
}

// aloneInAStack has ph-work-1 the only member of the only stack of the view, the
// parent's gone: with its tabs that is no tree.
func aloneInAStack(t *testing.T, v view.AutoSplit) *harness {
	t.Helper()
	h := autoSplitHarness(t, nil)
	h.tt.SetSize(2560, 1392)
	h.a.m.Settings.AutoSplit = v
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	h.a.m.CloseTab("ph-app-1")
	h.settle()
	if h.a.m.Mounted[0] != "ph-work-1" || len(h.a.m.Mounted) != 1 || h.a.m.Shown != "ph-work-1" {
		t.Fatalf("mounted %v shown %q", h.a.m.Mounted, h.a.m.Shown)
	}
	return h
}

// The stack left when the tree goes is the one the round opened: what comes next joins
// it, until it goes in turn.
func TestAutoSplitJoinsTheStackLeftAlone(t *testing.T) {
	h := aloneInAStack(t, view.AutoSplitTabs)
	if h.a.m.Layout != nil {
		t.Fatalf("a tree: %+v", h.a.m.Layout)
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if !slices.Equal(h.a.m.Mounted, []string{"ph-work-1", "ph-work-2"}) || h.a.m.Shown != "ph-work-1" {
		t.Fatalf("mounted %v shown %q", h.a.m.Mounted, h.a.m.Shown)
	}
	h.a.m.CloseTab("ph-work-1")
	h.a.m.CloseTab("ph-work-2")
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
	h.settle()
	if len(h.a.m.Mounted) != 0 {
		t.Errorf("the closed stack came back: %v", h.a.m.Mounted)
	}
}

// A second member has a stack set to cards go back to its tabs, the user being in its
// terminal, and that leaves no tree: the keyboard stays, and the stack is still the
// round's.
func TestAutoSplitJoinLeavesTheTreeWithTheKeyboard(t *testing.T) {
	h := aloneInAStack(t, view.AutoSplitOverview)
	if h.a.m.Layout == nil {
		t.Fatal("no tree")
	}
	h.tt.Click("term ph-work-1")
	h.settle()
	if !h.tt.Focused("term ph-work-1") {
		t.Fatal("the keyboard is not in the terminal")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if h.a.m.Layout != nil {
		t.Fatalf("a tree: %+v", h.a.m.Layout)
	}
	if !h.tt.Focused("term ph-work-1") {
		t.Error("the keyboard left the terminal")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
	h.settle()
	if !slices.Contains(h.a.m.Mounted, "ph-work-3") {
		t.Errorf("the stack took for closed: %v", h.a.m.Mounted)
	}
}

// The same with a card in the keyboard's way: leaving the tree would build it anew,
// so that the batch waits in the left column, and the next one goes in (OpenBeside).
func TestAutoSplitJoinLeavesTheCardOverTheOnlyStack(t *testing.T) {
	h := aloneInAStack(t, view.AutoSplitOverview)
	keyboardInSecret(t, h, "ph-work-1")
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if !h.tt.Focused(secretField) {
		t.Errorf("the field lost the keyboard; terminal %v", h.tt.Focused("term ph-work-1"))
	}
	if slices.Contains(h.a.m.Mounted, "ph-work-2") {
		t.Errorf("mounted %v", h.a.m.Mounted)
	}
	h.a.m.Pending = nil
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
	h.settle()
	if !slices.Contains(h.a.m.Mounted, "ph-work-3") {
		t.Errorf("the next batch stayed out: %v", h.a.m.Mounted)
	}
}

// A grid taking a second member builds the search bar anew: it takes no keyboard it
// did not have, and keeps one it had.
func TestAutoSplitJoinRebuildsTheSearchBar(t *testing.T) {
	bar := locales.In("en").SearchHistory()
	for _, inBar := range []bool{false, true} {
		t.Run(map[bool]string{false: "the keyboard in a card", true: "the keyboard in the bar"}[inBar], func(t *testing.T) {
			h := autoSplitHarness(t, nil)
			h.tt.SetSize(2560, 1392)
			h.settle()
			h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
			h.settle()
			h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-1"), "ph-work-1")
			h.settle()
			h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyF)
			h.settle()
			if !h.tt.Focused(bar) {
				t.Fatal("the bar opened without the keyboard")
			}
			if !inBar {
				keyboardInSecret(t, h, "ph-work-1")
			}
			h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
			h.settle()
			if inBar && !h.tt.Focused(bar) {
				t.Error("the bar lost the keyboard")
			}
			if !inBar && !h.tt.Focused(secretField) {
				t.Errorf("the field lost the keyboard; bar %v", h.tt.Focused(bar))
			}
			if !slices.Contains(h.a.m.Mounted, "ph-work-2") {
				t.Errorf("the bar kept the child out: %v", h.a.m.Mounted)
			}
		})
	}
}

// The session that asked is gone by the latest snapshot: another under its name is no
// place to open beside.
func TestAutoSplitParentGone(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.applyTmux(childSnapshot())
	h.settle()
	next := childSnapshot()
	next.Sessions[0].ID = "$99"
	h.a.applyTmux(next)
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	if h.a.m.Layout != nil || len(h.a.spawnRounds) != 0 {
		t.Errorf("layout %+v, rounds %v", h.a.m.Layout, h.a.spawnRounds)
	}
}

// A snapshot with a child of an earlier batch says nothing of this one: the snapshot
// after it, from before the launch, does not end the round the user closed the stack of.
func TestAutoSplitEarlierBatchLeavesTheRound(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.applyTmux(childSnapshot("ph-old-1"))
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	h.a.m.CloseTab("ph-work-1")
	h.settle()
	h.a.applyTmux(childSnapshot())
	h.a.applyTmux(childSnapshot("ph-work-1"))
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if h.a.m.Layout != nil {
		t.Errorf("the round the user closed opened again: %+v", h.a.m.Layout)
	}
}

// A batch's child renamed by the time the batch is out goes by the name it has, which
// the snapshot gives by its spawn id: attaching to the old one would show it ended.
func TestAutoSplitChildRenamedBeforeTheEvent(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.a.applyTmux(childSnapshot("ph-work-1"))
	h.settle()
	next := childSnapshot("ph-work-1")
	next.Sessions[1].Name = "ph-renamed-1"
	h.a.applyTmux(next)
	h.settle()
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	if slices.Contains(h.a.m.Mounted, "ph-work-1") || !slices.Contains(h.a.m.Mounted, "ph-renamed-1") {
		t.Errorf("mounted %v", h.a.m.Mounted)
	}
}

// A notification clicked behind a dialog: the dialog keeps the keyboard, and closing it
// leaves what the click chose, with no going back to the cell it came from.
func TestNotificationBehindADialogInAGrid(t *testing.T) {
	l := panes.New([]string{"ph-app-1", "ph-work-1"}, "ph-app-1")
	l.SetView("s1", panes.ViewGrid)
	h := autoSplitHarness(t, l)
	h.tt.SetSize(2560, 1392)
	h.settle()
	h.a.addSession("ph-work-1")
	h.a.terminals["ph-work-1"] = &terminalTab{id: "t-work"}
	h.a.m.Closing = true
	h.settle()
	h.a.notificationClick("ph-work-1", tmuxIdentity{}, false)
	h.settle()
	if h.tt.Focused("term ph-work-1") || h.tt.Focused("term ph-app-1") {
		t.Error("the keyboard left the dialog")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	h.settle()
	if h.a.m.Shown != "ph-work-1" || !h.tt.Focused("term ph-work-1") {
		t.Errorf("shown %q, keyboard in the first %v, in the second %v", h.a.m.Shown, h.tt.Focused("term ph-app-1"), h.tt.Focused("term ph-work-1"))
	}
}

// The window's one stack growing a tree again, for showing its cards, is the same stack.
func TestAutoSplitJoinsAfterAViewChange(t *testing.T) {
	h := aloneInAStack(t, view.AutoSplitTabs)
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if err := h.tt.Click(locales.In("en").PaneViewOverview()); err != nil {
		t.Fatal(err)
	}
	h.settle()
	if h.a.m.Layout.FocusStack().Shows() != panes.ViewOverview {
		t.Fatal("no cards")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
	h.settle()
	if !slices.Contains(h.a.m.Mounted, "ph-work-3") {
		t.Errorf("the stack took for closed: %v", h.a.m.Mounted)
	}
}

// A dialog gives the keyboard back to the terminal it came from, which making a tree
// would have taken away: the batch waits in the left column.
func TestAutoSplitLeavesWhatADialogGoesBackTo(t *testing.T) {
	h := autoSplitHarness(t, nil)
	h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyP)
	h.settle()
	palette := locales.In("en").PalettePlaceholder()
	if !h.tt.Focused(palette) {
		t.Fatal("no palette")
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	if !h.tt.Focused(palette) {
		t.Fatal("the palette lost the keyboard")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	if !h.tt.Focused("term ph-app-1") {
		t.Error("the keyboard did not come back")
	}
	if h.a.m.Layout != nil {
		t.Errorf("layout %+v", h.a.m.Layout)
	}
}

// The same for a grid's one member, which a second builds anew in a cell: the batch
// waits in the left column, and the next finds the way clear. With cells already there
// nothing is built anew, and it joins.
func TestAutoSplitJoinLeavesWhatADialogGoesBackTo(t *testing.T) {
	palette := locales.In("en").PalettePlaceholder()
	open := func(t *testing.T, h *harness) {
		t.Helper()
		h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-1"), "ph-work-1")
		h.settle()
		if !h.tt.Focused("term ph-work-1") {
			t.Fatal("the cell did not take the keyboard")
		}
		h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyP)
		h.settle()
		if !h.tt.Focused(palette) {
			t.Fatal("no palette")
		}
	}
	shut := func(t *testing.T, h *harness) {
		t.Helper()
		h.tt.Key(0, ui.KeyEscape)
		h.settle()
		if !h.tt.Focused("term ph-work-1") {
			t.Errorf("the keyboard did not come back; mounted %v", h.a.m.Mounted)
		}
	}
	t.Run("one member", func(t *testing.T) {
		h := autoSplitHarness(t, nil)
		h.tt.SetSize(2560, 1392)
		h.settle()
		h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
		h.settle()
		open(t, h)
		h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
		h.settle()
		if !h.tt.Focused(palette) {
			t.Error("the palette lost the keyboard")
		}
		if slices.Contains(h.a.m.Mounted, "ph-work-2") {
			t.Errorf("mounted %v", h.a.m.Mounted)
		}
		shut(t, h)
		h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
		h.settle()
		if !slices.Contains(h.a.m.Mounted, "ph-work-3") {
			t.Errorf("the next batch stayed out: %v", h.a.m.Mounted)
		}
		if !h.tt.Focused("term ph-work-1") {
			t.Error("the next batch took the keyboard")
		}
	})
	t.Run("cells already", func(t *testing.T) {
		h := autoSplitHarness(t, nil)
		h.tt.SetSize(2560, 1392)
		h.settle()
		h.a.spawnEvent(h.a.current, spawned("ph-work-1", "ph-work-2"))
		h.settle()
		open(t, h)
		h.a.spawnEvent(h.a.current, spawned("ph-work-3"))
		h.settle()
		if !slices.Contains(h.a.m.Mounted, "ph-work-3") {
			t.Errorf("mounted %v", h.a.m.Mounted)
		}
		if !h.tt.Focused(palette) {
			t.Error("the palette lost the keyboard")
		}
		shut(t, h)
	})
}

// Nothing changing sends no snapshot: the next batch finds the round of children no
// snapshot saw over by the wait, and the user having closed its stack stops it no more.
func TestAutoSplitRoundEndsWithNoNewSnapshot(t *testing.T) {
	h := autoSplitHarness(t, nil)
	now := time.Now()
	h.a.now = func() time.Time { return now }
	h.a.applyTmux(childSnapshot())
	h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
	h.settle()
	h.a.m.CloseTab("ph-work-1")
	h.settle()
	now = now.Add(spawnRoundGrace + time.Second)
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if !slices.Contains(h.a.m.Mounted, "ph-work-2") {
		t.Errorf("mounted %v", h.a.m.Mounted)
	}
}

// A notification clicked behind a dialog, and its session replaced on the server: the
// keyboard waiting for it goes to no other as the dialog closes.
func TestNotificationBehindADialogLosesItsSession(t *testing.T) {
	l := panes.New([]string{"ph-app-1", "ph-work-1", "ph-other-1"}, "ph-app-1")
	l.Split("ph-work-1", "s1", panes.Right)
	l.Split("ph-other-1", "s2", panes.Right)
	l.SetFocus("s1")
	h := autoSplitHarness(t, l)
	h.tt.SetSize(2560, 1392)
	h.settle()
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Name: "ph-app-1", ID: "$3", Path: "/p"}, {Name: "ph-work-1", ID: "$4", Path: "/p"}, {Name: "ph-other-1", ID: "$5", Path: "/p"}}}
	h.a.applyTmux(snap)
	h.settle()
	h.a.terminals["ph-work-1"] = &terminalTab{id: "work"}
	h.a.m.Closing = true
	h.settle()
	identity, known := h.a.sessionIdentity("ph-work-1")
	h.a.notificationClick("ph-work-1", identity, known)
	h.settle()
	snap.Sessions = []proto.TmuxSession{{Name: "ph-work-1", ID: "$3", Path: "/p"}, {Name: "ph-other-1", ID: "$5", Path: "/p"}}
	h.a.applyTmux(snap)
	h.settle()
	h.tt.Key(0, ui.KeyEscape)
	h.settle()
	h.settle()
	if h.tt.Focused("term ph-other-1") {
		t.Errorf("the keyboard went to the session left showing; shown %q", h.a.m.Shown)
	}
}
