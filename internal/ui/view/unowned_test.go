package view

import (
	"testing"

	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
)

// unownedItems are two previews agents opened for no session the window
// could tell.
func unownedItems() []Unowned {
	return []Unowned{
		{ID: "p_7", Kind: TabPreview, Title: "Storybook", Agent: "Claude Code", Mark: icons.Claude, Dir: "/home/dev/atlas-ui", Time: at(14, 5)},
		{ID: "p_9", Kind: TabPreview, Title: "localhost", Dir: "/srv/tools", Time: at(14, 7)},
	}
}

// TestUnowned checks the Unassigned tab (§9.11.7): it shows while
// something is unassigned, after the session's tabs; choosing it lists the
// items; a tab an agent opens meanwhile leaves it chosen (§3.2 rule 4);
// Open and Clear send the item and take it off the list; with the last
// gone the tab goes and the island shows the session's tab chosen before.
func TestUnowned(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m := formsModel(t, &got)
	if tt.HasText(tx.TabUnowned(2)) {
		t.Fatal("an Unassigned tab with nothing unassigned")
	}
	m.Unowned = unownedItems()
	m.Right.Chosen = 0
	tt.Frame()
	if err := tt.Click(tx.TabUnowned(2)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Right.Inbox || m.Right.Chosen != 0 || !tt.HasText(tx.UnownedHint()) || !tt.HasText("Storybook") || !tt.HasText(tx.UnownedUnknownAgent()) {
		t.Fatalf("inbox %v, chosen %d, texts %q", m.Right.Inbox, m.Right.Chosen, tt.Texts())
	}

	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "p_10", Kind: TabPreview, Title: "Agent page", Agent: true})
	tt.Frame()
	if !m.Right.Inbox || !tt.HasText(tx.UnownedHint()) {
		t.Fatal("a tab an agent opened took the island off the Unassigned tab")
	}

	if err := tt.Click(tx.UnownedOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoOpenUnowned, Tab: "p_7"}) || len(m.Unowned) != 1 || !tt.HasText(tx.TabUnowned(1)) {
		t.Fatalf("open: actions %v, unowned %v", got, m.Unowned)
	}
	if err := tt.Click(tx.UnownedClear()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 2 || got[1] != (Action{Kind: DoClearUnowned, Tab: "p_9"}) || len(m.Unowned) != 0 {
		t.Fatalf("clear: actions %v, unowned %v", got, m.Unowned)
	}
	if m.Right.Inbox || tt.HasText(tx.UnownedHint()) || tt.HasText(tx.TabUnowned(0)) {
		t.Error("the Unassigned tab stayed with nothing in it")
	}

	// Clear all.
	got = nil
	m.Unowned = unownedItems()
	m.Right.Inbox = true
	tt.Frame()
	if err := tt.Click(tx.UnownedClearAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoClearUnowned}) || len(m.Unowned) != 0 || m.Right.Inbox {
		t.Errorf("clear all: actions %v, unowned %v, inbox %v", got, m.Unowned, m.Right.Inbox)
	}
}
