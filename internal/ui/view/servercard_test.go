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

// TestServerSettingsScope checks that each section of the settings kept per
// server says whose they are, the others where every server shares them
// (ADR-0086 §7), and "Copy from another server…": offered once a server is
// chosen and another has settings, it replaces this one's after a
// confirmation.
func TestServerSettingsScope(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := agentsModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	here := tx.SettingsThisServerNamed("dev-hk")
	// The shortcuts and the launch, besides enabling Phroura, which reads
	// the server's files.
	if n := countText(tt.Texts(), here); n != 3 {
		t.Errorf("agents page: %d sections say %q, want 3", n, here)
	}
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
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.SettingsFirstServer()); !ok {
		t.Error("before any server the sections do not say the first one takes them")
	}
	if _, ok := tt.Find(tx.SettingsServerCopy()); ok {
		t.Error("copy offered before a server is chosen")
	}

	m.Settings.Server = "dev-hk"
	for _, page := range []struct {
		group       int
		here, every int
	}{
		{setTunnels, 0, 0},   // this computer's only (ADR-0094)
		{setSubagents, 2, 1}, // presets and visibility; dispatching
	} {
		m.Settings.Group = page.group
		tt.Frame()
		tt.Frame()
		texts := tt.Texts()
		if countText(texts, here) != page.here || countText(texts, tx.SettingsEveryServer()) != page.every {
			t.Errorf("group %d: %d say this server, %d every server", page.group, countText(texts, here), countText(texts, tx.SettingsEveryServer()))
		}
	}
	uitest.Save(t, tt, "server-settings-subagents")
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
