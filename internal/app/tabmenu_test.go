package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"glaterm/internal/ui/view"
)

func TestPinTabShownSessionOnly(t *testing.T) {
	a := newRightTabsApp(t)
	shown := addFileTab(t, a, "one", "shown", true)
	other := addFileTab(t, a, "other", "other", false)
	unowned := addFileTab(t, a, unownedOwner, "unowned", true)
	a.m.Right.Chosen = -1
	a.m.Right.Inbox = true
	for _, kind := range []view.ActionKind{view.DoPinTab, view.DoPinTab, view.DoUnpinTab, view.DoUnpinTab} {
		a.do(view.Action{Kind: kind, Tab: shown.id})
		if a.m.Right.Tabs[0].Pinned != (kind == view.DoPinTab) || a.m.Right.Chosen != -1 || !a.m.Right.Inbox {
			t.Fatal("pinning changed selection or failed to set the requested state")
		}
	}
	for _, id := range []string{other.id, unowned.id, "missing", ""} {
		for _, kind := range []view.ActionKind{view.DoPinTab, view.DoUnpinTab, view.DoCloseOtherTabs} {
			a.do(view.Action{Kind: kind, Tab: id})
		}
	}
	if a.rightPane("other").Tabs[0].Pinned || a.rightPane(unownedOwner).Tabs[0].Pinned ||
		shown.released != 0 || other.released != 0 || unowned.released != 0 || a.m.Right.Chosen != -1 || !a.m.Right.Inbox {
		t.Fatal("a foreign or missing target changed a pane")
	}
	// Showing a session can precede AfterFrame in the same UI frame.
	a.m.Shown = "other"
	a.do(view.Action{Kind: view.DoPinTab, Tab: other.id})
	if !a.m.Right.Tabs[0].Pinned || a.rightPane("one").Tabs[0].Pinned {
		t.Fatal("pinning did not follow the newly shown session")
	}
}

func TestCloseOtherTabsReleasesAndSelects(t *testing.T) {
	for _, at := range []int{0, 2, 4} {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			a := newRightTabsApp(t)
			var tabs []*fakeFileTab
			for i := range 5 {
				tabs = append(tabs, addFileTab(t, a, "one", fmt.Sprint(i), false))
			}
			a.m.Right.Tabs[1].Pinned = true
			target := tabs[at]
			other := addFileTab(t, a, "other", "other", false)
			unowned := addFileTab(t, a, unownedOwner, "unowned", true)
			preview, err := a.newPreview("one", previewForPort(30390), true)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan previewResult, 1)
			load := a.beginLoad(preview, preview.model.URL, done)
			a.previewIDs["closing"] = preview.id
			a.m.Right.Chosen, a.m.Right.Inbox = 5, true
			for range 2 {
				a.do(view.Action{Kind: view.DoCloseOtherTabs, Tab: target.id})
			}
			if len(a.m.Right.Tabs) != 2 || a.m.Right.Tabs[a.m.Right.Chosen].ID != target.id || a.m.Right.Inbox {
				t.Fatal("close others did not keep the target and pinned tab, or select the target")
			}
			for i, tab := range tabs {
				want := 1
				if i == at || i == 1 {
					want = 0
				}
				if tab.released != want || (a.rightTabs[tab.id] != nil) != (want == 0) {
					t.Fatalf("tab %s: released %d times, want %d", tab.id, tab.released, want)
				}
			}
			if other.released != 0 || unowned.released != 0 || len(a.m.Unowned) != 1 {
				t.Fatal("close others crossed session ownership")
			}
			if preview.page.(*fakePage).destroyed != 1 || a.rightTabs[preview.id] != nil || a.previewIDs["closing"] != "" || !load.finished {
				t.Fatal("close others leaked a preview resource")
			}
			select {
			case r := <-done:
				if !errors.Is(r.err, context.Canceled) {
					t.Fatalf("pending preview result: %v", r.err)
				}
			default:
				t.Fatal("close others left a preview request waiting")
			}
		})
	}
}

func TestPinProtectsAgentPreviewReuseAndEviction(t *testing.T) {
	h := newHarness(t)
	h.a.m.Mounted, h.a.m.Shown = []string{"gt-app-1"}, "gt-app-1"
	h.a.AfterFrame()
	raw := "http://localhost:30391/"
	pinned := openPreview(t, h, "first", raw)
	h.a.do(view.Action{Kind: view.DoPinTab, Tab: pinned})
	next := openPreview(t, h, "same-url", raw)
	if next == pinned || len(h.p.pages[0].urls) != 1 || len(h.a.m.Right.Tabs) != 2 {
		t.Fatalf("pinned preview reuse: first=%s next=%s loads=%d tabs=%d pinned=%v", pinned, next,
			len(h.p.pages[0].urls), len(h.a.m.Right.Tabs), h.a.m.Right.Tabs[0].Pinned)
	}
	for i := range 4 {
		openPreview(t, h, fmt.Sprint(i), fmt.Sprintf("http://localhost:30391/%d", i))
	}
	if len(h.a.m.Right.Tabs) != 5 || h.p.pages[0].destroyed != 0 || h.a.rightTabs[next] != nil {
		t.Fatal("agent eviction did not skip the pinned preview")
	}
	h.a.do(view.Action{Kind: view.DoUnpinTab, Tab: pinned})
	openPreview(t, h, "after-unpin", "http://localhost:30391/after-unpin")
	if h.p.pages[0].destroyed != 1 || h.a.rightTabs[pinned] != nil {
		t.Fatal("unpinning did not restore normal agent eviction")
	}
}
