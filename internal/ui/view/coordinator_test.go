package view

import (
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// TestCoordinatorCard: the new-session popover has a coordinator card after the
// agent's own only for an agent that can coordinate (ADR-0130 §1); a click makes a
// coordinator session where the form says, and does nothing while the card is off.
func TestCoordinatorCard(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name  string
		edit  func(m *Model)
		makes bool
	}{
		{"available", func(m *Model) {}, true},
		{"sub-agents off", func(m *Model) { m.Settings.Subagents.Off = true }, false},
		{"unsynced", func(m *Model) { m.CoordinatorSynced = false }, false},
		{"no tmux", func(m *Model) { m.NoTmux = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var did []Action
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := coordinatorMainModel(t, "en", now)
				tc.edit(m)
				m.Do = func(a Action) { did = append(did, a) }
				return m
			})
			tt.Frame()
			label := tx.NewSessionCoordinatorLabel("Claude Code")
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("no coordinator card in %q", tt.Texts())
			}
			if _, ok := tt.Find(tx.NewSessionCoordinatorLabel("Codex")); ok {
				t.Fatal("Codex has a coordinator card")
			}
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			got := chatActed(&did, DoNewCoordinatorSession)
			if !tc.makes {
				if len(got) != 0 || !m.forms.newOpen[newFromTabBar] {
					t.Fatalf("the card, off, made %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Agent != proto.AgentClaude || got[0].Dir != m.Groups[0].Dir || m.forms.newOpen[newFromTabBar] {
				t.Fatalf("the card made %+v", got)
			}
			if len(chatActed(&did, DoNewSession)) != 0 {
				t.Fatal("the coordinator card made a plain session too")
			}
		})
	}
}

// TestCoordinatorMark: a coordinator session's row has the mark, others don't; a
// resumable coordinator conversation resumes with its role.
func TestCoordinatorMark(t *testing.T) {
	tx := locales.In("en")
	var did []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := coordinatorMainModel(t, "en", now)
		m.forms.newOpen[newFromTabBar] = false
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tt.Frame()
	if _, ok := tt.Find(tx.SessionCoordinator()); !ok {
		t.Fatal("no coordinator mark")
	}
	m.SessionRoles = nil
	tt.Frame()
	if _, ok := tt.Find(tx.SessionCoordinator()); ok {
		t.Fatal("a mark without the role")
	}
}

// TestCoordinatorSettings: the section saves the draft only by Save, restores the
// default by Restore default, and follows the settings while the draft is as it was.
func TestCoordinatorSettings(t *testing.T) {
	tx := locales.In("en")
	var did []Action
	tt, m := runTall(t, func(now time.Time) *Model {
		m := coordinatorSettingsModel(t, "en", now)
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tt.Frame()
	page := &m.Settings.SubagentsPage
	if page.coordDraft != proto.DefaultCoordinatorSystem || !tt.HasText(tx.SettingsCoordinatorIsDefault()) {
		t.Fatalf("the draft is %q", page.coordDraft)
	}
	if err := tt.Click(tx.SettingsCoordinatorSave()); err == nil {
		tt.Frame()
	}
	if len(did) != 0 {
		t.Fatalf("Save, nothing changed, did %+v", did)
	}
	page.coordDraft = "Coordinate."
	tt.Frame()
	if err := tt.Click(tx.SettingsCoordinatorSave()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(&did, DoSetCoordinatorSystem); len(got) != 1 || got[0].System != "Coordinate." {
		t.Fatalf("Save did %+v", did)
	}
	// The app took it: the draft stays as it is.
	m.Settings.CoordinatorSystem, m.Settings.CoordinatorDefault = "Coordinate.", false
	tt.Frame()
	if page.coordDraft != "Coordinate." {
		t.Fatalf("the draft is %q", page.coordDraft)
	}
	if err := tt.Click(tx.SettingsCoordinatorRestore()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(&did, DoResetCoordinatorSystem); len(got) != 1 || page.coordDraft != proto.DefaultCoordinatorSystem {
		t.Fatalf("Restore did %+v, the draft %q", did, page.coordDraft)
	}
	// The app took it; then, changed elsewhere, an untouched draft follows.
	m.Settings.CoordinatorSystem, m.Settings.CoordinatorDefault = proto.DefaultCoordinatorSystem, true
	tt.Frame()
	m.Settings.CoordinatorSystem, m.Settings.CoordinatorDefault = "Elsewhere.", false
	tt.Frame()
	if page.coordDraft != "Elsewhere." {
		t.Fatalf("an untouched draft didn't follow: %q", page.coordDraft)
	}
}
