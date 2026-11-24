package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
)

// TestServerCard checks the card asking which settings a server with none
// of its own takes (ADR-0086 §6): it heads the stream, above the first setup,
// without taking the focus; its buttons only say what the user chose.
func TestServerCard(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(setupModel(t, "en", now))
		m.ServerCard = &ServerCard{From: ServerChoice{Key: "gpu", Name: "gpu-box"}}
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	tt.Frame()
	uitest.Save(t, tt, "server-card")
	if !tt.Focused(termLabel) {
		t.Fatal("the card took the focus")
	}
	card, ok := tt.Find(tx.ServerCardTitle())
	setup, ok2 := tt.Find(tx.SetupTitle())
	if !ok || !ok2 || card.Y >= setup.Y {
		t.Fatalf("server card at %v, first setup at %v", card, setup)
	}
	if _, ok := tt.Find(tx.ServerCardBody("gpu-box")); !ok {
		t.Fatalf("no body in %q", tt.Texts())
	}
	if err := tt.Click(tx.ServerCardCopy("gpu-box")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.ServerCardDefaults()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoServerSettingsCopy, Name: "gpu"}, {Kind: DoServerSettingsDefault}}) {
		t.Fatalf("actions %v", got)
	}
	m.ServerCard = nil
	tt.Frame()
	if _, ok := tt.Find(tx.ServerCardTitle()); ok {
		t.Fatal("the card stayed after the question was decided")
	}
}

// TestServerSettingsScope checks that only the server's pages name it after
// their title, the navigation's heading naming it over them, and that none
// says "every server" any more (ADR-0105, in place of ADR-0086 §7); and "Copy
// from another server…": offered once a server is chosen and another has
// settings, it replaces this one's after a confirmation.
func TestServerSettingsScope(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := agentListModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	const here = "dev-hk"
	// The navigation's heading names the server on every page; its pages'
	// titles name it once more.
	for _, g := range localGroups {
		m.Settings.Group = g
		tt.Frame()
		tt.Frame()
		if n := countText(tt.Texts(), here); n != 1 {
			t.Errorf("local group %d: %d texts say %q, want the heading alone", g, n, here)
		}
	}
	for _, g := range serverGroups {
		m.Settings.Group = g
		tt.Frame()
		tt.Frame()
		if n := countText(tt.Texts(), here); n != 2 {
			t.Errorf("server group %d: %d texts say %q, want the heading and the title", g, n, here)
		}
	}
	m.Settings.Group = setAgents
	tt.Frame()
	if _, ok := tt.Find(tx.SettingsServerCopy()); ok {
		t.Fatal("copy offered while no other server has settings")
	}
	m.Settings.Servers = []ServerChoice{{Key: "gpu", Name: "gpu-box"}}
	tt.Frame()
	uitest.Save(t, tt, "server-settings-agents")
	if err := tt.Click(tx.SettingsServerCopy()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("gpu-box"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.SettingsServerCopyTitle("gpu-box", "dev-hk")); !ok {
		t.Fatalf("no confirmation in %q", tt.Texts())
	}
	uitest.Save(t, tt, "server-settings-copy")
	if len(got) != 0 {
		t.Fatal("copied before the confirmation")
	}
	if err := tt.Click(tx.SettingsServerCopyAction()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoServerSettingsCopy, Name: "gpu"}}) {
		t.Fatalf("actions %v", got)
	}

	m.Settings.Server = ""
	m.Host.Alias = ""
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.SettingsFirstServer()); !ok {
		t.Errorf("before any server the pages do not say the first one takes them: %q", tt.Texts())
	}
	if _, ok := tt.Find(tx.SettingsServerCopy()); ok {
		t.Error("copy offered before a server is chosen")
	}
}

func countText(texts []string, s string) int {
	n := 0
	for _, x := range texts {
		if x == s {
			n++
		}
	}
	return n
}
