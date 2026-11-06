package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// withChildren has ph-app-1 with the keyboard, and a stack of its children beside it.
func withChildren(t *testing.T, v view.AutoSplit, names ...string) *harness {
	t.Helper()
	h := autoSplitHarness(t, nil)
	h.tt.SetSize(2560, 1392)
	h.a.m.Settings.AutoSplit = v
	h.settle()
	h.a.applyTmux(childSnapshot())
	h.a.spawnEvent(h.a.current, spawned(names...))
	for _, name := range names {
		h.a.terminals[name] = &terminalTab{} // what a connection with a client would attach
	}
	h.a.applyTmux(childSnapshot(names...))
	h.settle()
	if !h.tt.Focused("term ph-app-1") {
		t.Fatal("the terminal did not keep the keyboard")
	}
	return h
}

func (h *harness) mounted(name string) bool { return slices.Contains(h.a.m.Mounted, name) }

// Each child's tab goes with its session, and the stack with the last of them: the
// window goes back to what it was, and the row with the tab.
func TestEndedChildClosesItsTab(t *testing.T) {
	h := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2")
	h.a.applyTmux(childSnapshot("ph-work-2"))
	h.settle()
	if h.mounted("ph-work-1") || !h.mounted("ph-work-2") {
		t.Fatalf("mounted %v", h.a.m.Mounted)
	}
	if h.a.m.Layout == nil {
		t.Fatal("the stack went with a member left")
	}
	if h.a.terminals["ph-work-1"] != nil || h.a.hasRow("ph-work-1") {
		t.Error("the terminal or the row stayed")
	}
	h.a.applyTmux(childSnapshot())
	h.settle()
	if h.a.m.Layout != nil || !slices.Equal(h.a.m.Mounted, []string{"ph-app-1"}) {
		t.Fatalf("layout %+v, mounted %v", h.a.m.Layout, h.a.m.Mounted)
	}
	if h.a.hasRow("ph-work-2") {
		t.Error("the row stayed")
	}
}

// A batch ending in one snapshot goes in one go.
func TestEndedChildrenOfOneSnapshot(t *testing.T) {
	h := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2", "ph-work-3")
	h.a.applyTmux(childSnapshot())
	h.settle()
	if h.a.m.Layout != nil || !slices.Equal(h.a.m.Mounted, []string{"ph-app-1"}) {
		t.Fatalf("layout %+v, mounted %v", h.a.m.Layout, h.a.m.Mounted)
	}
	if !h.tt.Focused("term ph-app-1") {
		t.Error("the keyboard left its terminal")
	}
}

// Invariant 4's exception as ADR-0019 has it: the keyboard, the focus stack and what
// the other stacks show stay, and the member with the keyboard stays with it.
func TestEndedChildLeavesTheKeyboard(t *testing.T) {
	t.Run("in the parent, as the stack goes and the tree with it", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitTabs, "ph-work-1")
		h.a.applyTmux(childSnapshot())
		h.settle()
		if h.mounted("ph-work-1") || h.a.m.Shown != "ph-app-1" || !h.tt.Focused("term ph-app-1") {
			t.Errorf("mounted %v shown %q focused %v", h.a.m.Mounted, h.a.m.Shown, h.tt.Focused("term ph-app-1"))
		}
	})
	t.Run("in the parent, as the stack goes and a tree stays", func(t *testing.T) {
		l := panes.New([]string{"ph-app-1", "other"}, "ph-app-1")
		if _, ok := l.Insert([]string{"third"}, l.FocusStack().ID, panes.Bottom, panes.ViewTabs); !ok {
			t.Fatal("no third stack")
		}
		h := autoSplitHarness(t, l)
		h.tt.SetSize(2560, 1392)
		h.settle()
		h.a.applyTmux(childSnapshot())
		h.a.spawnEvent(h.a.current, spawned("ph-work-1"))
		h.a.applyTmux(childSnapshot("ph-work-1"))
		h.settle()
		focus := h.a.m.FocusStackID()
		h.a.applyTmux(childSnapshot())
		h.settle()
		if h.mounted("ph-work-1") || h.a.m.FocusStackID() != focus || !h.tt.Focused("term ph-app-1") {
			t.Errorf("mounted %v focus %q was %q focused %v", h.a.m.Mounted, h.a.m.FocusStackID(), focus, h.tt.Focused("term ph-app-1"))
		}
	})
	// Not the terminal's to take: the tree going builds it anew, and the focus stack's
	// id changes with it.
	t.Run("in a card in the right island, as the tree goes", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitTabs, "ph-work-1")
		h.a.m.Panes.RightHidden = false
		h.settle()
		keyboardInSecret(t, h, "ph-app-1")
		h.a.applyTmux(childSnapshot())
		h.settle()
		if h.mounted("ph-work-1") || h.a.m.Layout != nil {
			t.Errorf("mounted %v layout %+v", h.a.m.Mounted, h.a.m.Layout)
		}
		if !h.tt.Focused(secretField) {
			t.Errorf("the field lost the keyboard; terminal %v", h.tt.Focused("term ph-app-1"))
		}
	})
	t.Run("in a cell, as another goes", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2", "ph-work-3")
		h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-2"), "ph-work-2")
		h.settle()
		if !h.tt.Focused("term ph-work-2") {
			t.Fatal("the cell did not take the keyboard")
		}
		h.a.applyTmux(childSnapshot("ph-work-2", "ph-work-3"))
		h.settle()
		if h.mounted("ph-work-1") || h.a.m.Shown != "ph-work-2" || !h.tt.Focused("term ph-work-2") {
			t.Errorf("mounted %v shown %q focused %v", h.a.m.Mounted, h.a.m.Shown, h.tt.Focused("term ph-work-2"))
		}
	})
	t.Run("in a cell, as the last other goes", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2")
		h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-2"), "ph-work-2")
		h.settle()
		h.a.applyTmux(childSnapshot("ph-work-2"))
		h.settle()
		if h.mounted("ph-work-1") || !h.tt.Focused("term ph-work-2") {
			t.Errorf("mounted %v focused %v", h.a.m.Mounted, h.tt.Focused("term ph-work-2"))
		}
	})
	t.Run("in the tab that ended", func(t *testing.T) {
		for _, others := range [][]string{{"ph-work-1"}, {"ph-work-1", "ph-work-2"}} {
			h := withChildren(t, view.AutoSplitGrid, others...)
			h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-1"), "ph-work-1")
			h.settle()
			h.a.applyTmux(childSnapshot(others[1:]...))
			h.settle()
			if !h.mounted("ph-work-1") || h.a.m.Shown != "ph-work-1" {
				t.Errorf("%v: mounted %v shown %q", others, h.a.m.Mounted, h.a.m.Shown)
			}
			// The user closes it, as ever.
			h.a.m.CloseTab("ph-work-1")
			h.settle()
			if h.mounted("ph-work-1") {
				t.Error("the user could not close it")
			}
		}
	})
	t.Run("alone in the window, a tab behind the one shown", func(t *testing.T) {
		h := autoSplitHarness(t, nil)
		h.a.m.Settings.AutoSplit = view.AutoSplitOff
		h.a.applyTmux(childSnapshot("ph-work-1"))
		h.a.m.Mounted = append(h.a.m.Mounted, "ph-work-1")
		h.a.addSession("ph-work-1")
		h.settle()
		h.a.applyTmux(childSnapshot())
		h.settle()
		if h.mounted("ph-work-1") || h.a.m.Shown != "ph-app-1" || !h.tt.Focused("term ph-app-1") {
			t.Errorf("mounted %v shown %q focused %v", h.a.m.Mounted, h.a.m.Shown, h.tt.Focused("term ph-app-1"))
		}
	})
	t.Run("alone in the window, in the tab that ended", func(t *testing.T) {
		h := aloneInAStack(t, view.AutoSplitTabs)
		h.a.applyTmux(childSnapshot("ph-work-1"))
		h.settle()
		h.a.applyTmux(childSnapshot())
		h.settle()
		if !h.mounted("ph-work-1") || h.a.m.Shown != "ph-work-1" {
			t.Errorf("mounted %v shown %q", h.a.m.Mounted, h.a.m.Shown)
		}
	})
	t.Run("on an overview's card, with two left", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitOverview, "ph-work-1", "ph-work-2")
		h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-1"), "ph-work-1")
		h.settle()
		h.a.applyTmux(childSnapshot("ph-work-1"))
		h.settle()
		if !h.mounted("ph-work-2") {
			t.Errorf("the card in the keyboard's overview went: mounted %v", h.a.m.Mounted)
		}
		if s := h.a.m.Layout.StackOf("ph-work-1"); s == nil || s.Shows() != panes.ViewOverview {
			t.Errorf("the overview turned into %+v", s)
		}
	})
	t.Run("an overview elsewhere goes as any", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitOverview, "ph-work-1", "ph-work-2")
		h.a.applyTmux(childSnapshot("ph-work-1"))
		h.settle()
		if h.mounted("ph-work-2") || !h.tt.Focused("term ph-app-1") {
			t.Errorf("mounted %v focused %v", h.a.m.Mounted, h.tt.Focused("term ph-app-1"))
		}
	})
}

// What is typed over the window's stacks stays: the stack that would build it anew
// stays too, for the user. A member with others left does not take it along.
func TestEndedChildLeavesWhatIsTyped(t *testing.T) {
	bar := locales.In("en").SearchHistory()
	palette := locales.In("en").PalettePlaceholder()
	for _, tc := range []struct {
		name, focused string
		open          func(*testing.T, *harness)
	}{
		{"a card", secretField, func(t *testing.T, h *harness) { keyboardInSecret(t, h, "ph-app-1") }},
		{"the search bar", bar, func(t *testing.T, h *harness) { h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyF) }},
		{"the palette", palette, func(t *testing.T, h *harness) { h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyP) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2")
			tc.open(t, h)
			h.settle()
			if !h.tt.Focused(tc.focused) {
				t.Fatal("it did not take the keyboard")
			}
			h.a.applyTmux(childSnapshot("ph-work-2"))
			h.settle()
			if h.mounted("ph-work-1") {
				t.Errorf("the member with another left stayed: %v", h.a.m.Mounted)
			}
			if !h.tt.Focused(tc.focused) {
				t.Error("a member going took the keyboard")
			}
			h.a.applyTmux(childSnapshot())
			h.settle()
			if !h.mounted("ph-work-2") || h.a.m.Layout == nil {
				t.Errorf("the stack went under it: mounted %v layout %+v", h.a.m.Mounted, h.a.m.Layout)
			}
			if !h.tt.Focused(tc.focused) {
				t.Error("the last member's session ending took the keyboard")
			}
		})
	}
}

func TestEndedChildSettingKeepsTheTab(t *testing.T) {
	for name, set := range map[string]func(*view.Subagents){
		"kept": func(s *view.Subagents) { s.KeepEndedTabs = true },
		"off":  func(s *view.Subagents) { s.Off = true },
	} {
		t.Run(name, func(t *testing.T) {
			h := withChildren(t, view.AutoSplitGrid, "ph-work-1")
			set(&h.a.m.Settings.Subagents)
			h.a.applyTmux(childSnapshot())
			h.settle()
			if !h.mounted("ph-work-1") || h.a.m.Layout == nil {
				t.Errorf("mounted %v layout %+v", h.a.m.Mounted, h.a.m.Layout)
			}
			if h.a.terminals["ph-work-1"] == nil || !h.a.hasRow("ph-work-1") {
				t.Error("the terminal or the row went")
			}
		})
	}
}

// Only a child, and only one that ended, as the snapshots tell it.
func TestEndedChildOnlyAChildsEnd(t *testing.T) {
	t.Run("an ordinary session stays as ADR-0015 has it", func(t *testing.T) {
		h := autoSplitHarness(t, panes.New([]string{"ph-app-1", "ph-other-1"}, "ph-app-1"))
		h.a.terminals["ph-other-1"] = &terminalTab{}
		next := childSnapshot()
		next.Sessions = append(next.Sessions, proto.TmuxSession{Name: "ph-other-1", ID: "$8", Path: "/p"})
		h.a.applyTmux(next)
		h.settle()
		h.a.applyTmux(childSnapshot())
		h.settle()
		if !h.mounted("ph-other-1") || h.a.m.Shown != "ph-app-1" {
			t.Errorf("mounted %v shown %q", h.a.m.Mounted, h.a.m.Shown)
		}
	})
	t.Run("a rename takes the tab along", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitGrid, "ph-work-1")
		next := childSnapshot("ph-work-1")
		next.Sessions[1].Name = "ph-renamed-1"
		h.a.applyTmux(next)
		h.settle()
		if !h.mounted("ph-renamed-1") || h.mounted("ph-work-1") {
			t.Errorf("mounted %v", h.a.m.Mounted)
		}
	})
	t.Run("another session under the name keeps the tab", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitGrid, "ph-work-1")
		next := childSnapshot("ph-work-1")
		next.Sessions[1].ID = "$new"
		h.a.applyTmux(next)
		h.settle()
		if !h.mounted("ph-work-1") {
			t.Errorf("mounted %v", h.a.m.Mounted)
		}
	})
	t.Run("a child still in tmux stays", func(t *testing.T) {
		h := withChildren(t, view.AutoSplitGrid, "ph-work-1")
		next := childSnapshot("ph-work-1")
		next.Sessions[1].Spawn.State = "exited"
		h.a.applyTmux(next)
		h.settle()
		if !h.mounted("ph-work-1") {
			t.Errorf("mounted %v", h.a.m.Mounted)
		}
	})
}

// A stack going this way is nobody's closing it: the round's next batch opens one, and
// the id of the old one, which can come back on another stack, is forgotten. The
// user's closing it still holds for the round.
func TestEndedChildStackIsNotTheUsersClosing(t *testing.T) {
	// A child of the parent that lives on elsewhere keeps the round going.
	h := withChildren(t, view.AutoSplitGrid, "ph-work-1")
	h.a.applyTmux(childSnapshot("ph-work-1", "ph-side-1"))
	h.settle()
	h.a.applyTmux(childSnapshot("ph-side-1"))
	h.settle()
	if h.a.m.Layout != nil {
		t.Fatalf("the stack stayed: %+v", h.a.m.Layout)
	}
	h.a.spawnEvent(h.a.current, spawned("ph-work-2"))
	h.settle()
	if !h.mounted("ph-work-2") || h.a.m.Layout == nil {
		t.Errorf("the next batch opened no stack: mounted %v layout %+v", h.a.m.Mounted, h.a.m.Layout)
	}

	u := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2")
	u.a.m.CloseTab("ph-work-1")
	u.a.m.CloseTab("ph-work-2")
	u.settle()
	u.a.applyTmux(childSnapshot("ph-work-2"))
	u.settle()
	u.a.spawnEvent(u.a.current, spawned("ph-work-3"))
	u.settle()
	if u.mounted("ph-work-3") {
		t.Errorf("the batch after the user closed the stack opened one: %v", u.a.m.Mounted)
	}

	// The user's closing with no frame since, as another child's tab goes: still theirs.
	f := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-side-1")
	f.a.m.MoveTab("ph-side-1", f.a.m.StackIDOf("ph-app-1"), 1)
	f.a.m.ActivateTab(f.a.m.StackIDOf("ph-app-1"), "ph-app-1")
	f.settle()
	f.a.m.CloseTab("ph-work-1")
	f.a.applyTmux(childSnapshot("ph-live-1"))
	f.settle()
	if f.mounted("ph-side-1") {
		t.Fatalf("the other child's tab stayed: %v", f.a.m.Mounted)
	}
	f.a.spawnEvent(f.a.current, spawned("ph-work-2"))
	f.settle()
	if f.mounted("ph-work-2") {
		t.Errorf("the batch after the user closed the stack opened one: %v", f.a.m.Mounted)
	}
}

// What was on its way into the tab's terminal goes with the tab, and the queue moves on.
func TestEndedChildDropsItsPastes(t *testing.T) {
	h := withChildren(t, view.AutoSplitGrid, "ph-work-1", "ph-work-2")
	tab := h.a.terminals["ph-work-1"]
	ctx, cancel := context.WithCancel(h.a.ctx)
	defer cancel()
	h.a.pastes = []*pasteBatch{{tab: tab, connection: h.a.current, ctx: ctx, cancel: cancel}}
	h.a.applyTmux(childSnapshot("ph-work-2"))
	h.settle()
	if len(h.a.pastes) != 0 {
		t.Errorf("pastes left: %d", len(h.a.pastes))
	}
}

// A dialog goes back to the terminal it came from, as long as that stands: a cell
// taken from its stack's neighbours stays, and the last but one going would rebuild it.
func TestEndedChildLeavesWhatADialogGoesBackTo(t *testing.T) {
	palette := locales.In("en").PalettePlaceholder()
	for _, tc := range []struct {
		name    string
		members []string
		left    []string
	}{
		{"three cells", []string{"ph-work-1", "ph-work-2", "ph-work-3"}, []string{"ph-work-2", "ph-work-3"}},
		{"two cells", []string{"ph-work-1", "ph-work-2"}, []string{"ph-work-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := withChildren(t, view.AutoSplitGrid, tc.members...)
			h.a.m.ActivateTab(h.a.m.StackIDOf("ph-work-2"), "ph-work-2")
			h.settle()
			if !h.tt.Focused("term ph-work-2") {
				t.Fatal("the cell did not take the keyboard")
			}
			h.tt.Key(ui.Ctrl|ui.Shift, ui.KeyP)
			h.settle()
			if !h.tt.Focused(palette) {
				t.Fatal("no palette")
			}
			h.a.applyTmux(childSnapshot(tc.left...))
			h.settle()
			if !h.tt.Focused(palette) {
				t.Error("the palette lost the keyboard")
			}
			h.tt.Key(0, ui.KeyEscape)
			h.settle()
			if !h.tt.Focused("term ph-work-2") {
				t.Errorf("the keyboard did not come back; mounted %v", h.a.m.Mounted)
			}
		})
	}
}

// A status that came after its session went stands for the wait, and only for that:
// no snapshot need come to end it, as nothing changes in tmux.
func TestLateStatusOfAnEndedSessionEnds(t *testing.T) {
	h := newHarness(t)
	now := time.Now()
	h.a.now = func() time.Time { return now }
	plain := tmuxSession("ph-web-4", "/home/u/web", 0, window(true, pane("%4", "claude", "claude", true)))
	h.a.terminals["ph-web-4"] = &terminalTab{}
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{plain}})
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{}})
	waits := func() (live []*fakeTimer) {
		for _, timer := range h.timers {
			if !timer.stopped && timer.d > statusGrace {
				live = append(live, timer)
			}
		}
		return live
	}
	before := len(waits())
	h.a.applyStatus(status("ph-web-4", proto.StateRunning, "claude", ""))
	if r := h.a.row(t, "ph-web-4"); r.State != widget.SessionRunning {
		t.Fatalf("within the grace: %+v", r)
	}
	if len(waits()) != before+1 {
		t.Fatalf("waits: %d, had %d", len(waits()), before)
	}
	// The latest status is the one to wait for.
	now = now.Add(time.Second)
	h.a.applyStatus(status("ph-web-4", proto.StateWaiting, "claude", ""))
	live := waits()
	if len(live) != before+1 {
		t.Fatalf("a second wait: %d, had %d", len(live), before)
	}
	now = now.Add(statusGrace + time.Second)
	live[len(live)-1].fn()
	if r := h.a.row(t, "ph-web-4"); r.State == widget.SessionRunning || r.State == widget.SessionWaiting {
		t.Fatalf("after the grace: %+v", r)
	}
	if _, ok := h.a.statuses["ph-web-4"]; ok {
		t.Error("the status stayed")
	}

	// A session the snapshot has needs no wait.
	h.a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{plain}})
	had := len(waits())
	h.a.applyStatus(status("ph-web-4", proto.StateRunning, "claude", ""))
	if len(waits()) != had {
		t.Error("a live session's status waits")
	}
}
