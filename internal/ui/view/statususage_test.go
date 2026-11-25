package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// TestStatusUsageChoice: every agent telling its usage offers its 5 hours
// and its 7 days, in the protocol's order; a choice read is cleaned and never
// the default; moving and removing keep it the settings' own (ADR-0114).
func TestStatusUsageChoice(t *testing.T) {
	want := []string{"claude.5h", "claude.7d", "codex.5h", "codex.7d", "agy.5h", "agy.7d"}
	if !slices.Equal(StatusUsageItems, want) {
		t.Fatalf("items %v", StatusUsageItems)
	}
	var s Settings
	if !slices.Equal(s.UsageItems(), want) || !s.UsageOn() {
		t.Fatalf("default %v", s.UsageItems())
	}
	if got := StatusUsageOf([]string{"codex.7d", "pi.5h", "claude.1h", "codex.7d", "claude.5h"}); !slices.Equal(got, []string{"codex.7d", "claude.5h"}) {
		t.Fatalf("cleaned %v", got)
	}
	if got := StatusUsageOf(nil); got == nil || len(got) != 0 {
		t.Fatalf("nothing read became %#v", got)
	}
	s.StatusUsage = StatusUsageOf(nil)
	if s.UsageOn() || len(s.UsageItems()) != 0 {
		t.Fatal("an emptied choice still shows")
	}
	if got := usagePlace([]string{"claude.5h", "codex.7d"}, "codex.7d", 0); !slices.Equal(got, []string{"codex.7d", "claude.5h"}) {
		t.Fatalf("moved %v", got)
	}
	if got := usagePlace([]string{"claude.5h"}, "agy.7d", 9); !slices.Equal(got, []string{"claude.5h", "agy.7d"}) {
		t.Fatalf("added %v", got)
	}
	if got := usageRemove([]string{"claude.5h"}, "claude.5h"); got == nil || len(got) != 0 {
		t.Fatalf("emptied %#v", got)
	}
	if got := usagePool([]string{"codex.7d", "claude.5h"}); !slices.Equal(got, []string{"claude.7d", "codex.5h", "agy.5h", "agy.7d"}) {
		t.Fatalf("pool %v", got)
	}
}

// TestUsageRuns: a chosen window without numbers takes no room, and an
// agent's windows next to one another make one segment, in the chosen order.
func TestUsageRuns(t *testing.T) {
	now := time.Date(2026, 11, 12, 13, 46, 0, 0, time.UTC)
	usage := usageSample(now) // Claude Code 5 hours and 7 days, Codex 7 days
	shape := func(runs []usageRun) []string {
		var out []string
		for _, r := range runs {
			for _, l := range r.Limits {
				out = append(out, usageItem{r.Usage.Agent, l.Window}.id())
			}
			out = append(out, "|")
		}
		return out
	}
	for _, tc := range []struct {
		items, want []string
	}{
		{StatusUsageItems, []string{"claude.5h", "claude.7d", "|", "codex.7d", "|"}},
		{[]string{"codex.7d", "codex.5h", "claude.7d", "agy.5h", "claude.5h"}, []string{"codex.7d", "|", "claude.7d", "claude.5h", "|"}},
		{[]string{"claude.5h", "codex.7d", "claude.7d"}, []string{"claude.5h", "|", "codex.7d", "|", "claude.7d", "|"}},
		{[]string{"agy.7d"}, nil},
		{[]string{}, nil},
	} {
		if got := shape(usageRuns(usage, tc.items)); !slices.Equal(got, tc.want) {
			t.Errorf("%v: %v, want %v", tc.items, got, tc.want)
		}
	}
}

// TestStatusBarShowsTheChoice: the status bar shows the chosen windows, an
// agent twice where another parts it, and none with nothing chosen.
func TestStatusBarShowsTheChoice(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Usage = usageSample(now)
		return m
	})
	claude, codex := tx.UsageOpenPage("Claude Code"), tx.UsageOpenPage("Codex")
	tt.Frame()
	if _, ok := tt.Find(claude); !ok {
		t.Fatal("the default leaves out Claude Code")
	}
	if _, ok := tt.Find(codex); !ok {
		t.Fatal("the default leaves out Codex")
	}
	m.Settings.StatusUsage = []string{"codex.7d", "agy.5h"}
	tt.Frame()
	if _, ok := tt.Find(claude); ok {
		t.Fatal("Claude Code shows, not chosen")
	}
	if _, ok := tt.Find(codex); !ok {
		t.Fatal("Codex is chosen, yet does not show")
	}
	m.Settings.StatusUsage = []string{"claude.5h", "codex.7d", "claude.7d"}
	tt.Frame()
	first, ok1 := tt.Find(claude)
	middle, ok2 := tt.Find(codex)
	if !ok1 || !ok2 || first.X >= middle.X {
		t.Fatalf("Claude Code at %v, Codex at %v", first, middle)
	}
	m.Settings.StatusUsage = []string{}
	tt.Frame()
	if _, ok := tt.Find(codex); ok {
		t.Fatal("nothing chosen, yet Codex shows")
	}
}

// TestUsageStatusEditor drives the status bar's section of the usage page:
// a click takes a chip off the strip and brings it back at the end, a drag
// puts it before another and back in the tray, the menu moves it, Reset
// leaves the default, and an empty strip and preview say so.
func TestUsageStatusEditor(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := usageGroupModel(t, "en", now)
		// Without the account whose window says "Reset", as the button does.
		m.UsagePage.Sections[0].Accounts = m.UsagePage.Sections[0].Accounts[:1]
		return m
	})
	name := func(agent string, w time.Duration) string {
		return tx.UsageItemName(AgentInfoOf(agent).Name, usageName(tx, w))
	}
	five, week := 5*time.Hour, 7*24*time.Hour
	claude5, codex7, agy7 := name("claude", five), name("codex", week), name("agy", week)
	tt.Frame()
	if !tt.HasText(tx.UsageStatusPoolEmpty()) {
		t.Fatal("by default the tray is not empty")
	}
	if err := tt.Click(claude5); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := []string{"claude.7d", "codex.5h", "codex.7d", "agy.5h", "agy.7d"}; !slices.Equal(m.Settings.StatusUsage, want) {
		t.Fatalf("clicked off: %v", m.Settings.StatusUsage)
	}
	x, y := middle(t, tt, codex7)
	drag(t, tt, claude5, x, y)
	if want := []string{"claude.7d", "codex.5h", "claude.5h", "codex.7d", "agy.5h", "agy.7d"}; !slices.Equal(m.Settings.StatusUsage, want) {
		t.Fatalf("dragged before Codex's 7 days: %v", m.Settings.StatusUsage)
	}
	// Onto the tray, all of them on the strip: off it.
	x, y = middle(t, tt, tx.UsageStatusPoolEmpty())
	drag(t, tt, agy7, x, y)
	if want := []string{"claude.7d", "codex.5h", "claude.5h", "codex.7d", "agy.5h"}; !slices.Equal(m.Settings.StatusUsage, want) {
		t.Fatalf("dragged to the tray: %v", m.Settings.StatusUsage)
	}
	if err := tt.RightClick(codex7); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(tx.SettingsQuickLeft()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := []string{"claude.7d", "codex.5h", "codex.7d", "claude.5h", "agy.5h"}; !slices.Equal(m.Settings.StatusUsage, want) {
		t.Fatalf("moved left: %v", m.Settings.StatusUsage)
	}
	if err := tt.Click(tx.SettingsReset()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Settings.StatusUsage != nil {
		t.Fatalf("reset left %v", m.Settings.StatusUsage)
	}
	m.Settings.StatusUsage = []string{}
	tt.Frame()
	if !tt.HasText(tx.SettingsBarDropHere()) || !tt.HasText(tx.UsageStatusNone()) {
		t.Fatal("an empty choice says nothing")
	}
	// Chosen, yet without numbers: the preview shows sample ones.
	m.Settings.StatusUsage = []string{"codex.5h"}
	tt.Frame()
	if !tt.HasText(tx.UsageStatusSample()) {
		t.Fatal("no sample for a choice without numbers")
	}
}
