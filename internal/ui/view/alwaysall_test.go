package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// TestCardAllowAlwaysAll: a card with a grant key offers both Always allow,
// with what they cover and where All sessions holds, and the second one
// decides for every session (ADR-0136); one without a key offers neither.
func TestCardAllowAlwaysAll(t *testing.T) {
	tx := locales.In("en")
	var done []Action
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, true)
		m.Pending = []Request{{ID: "rq_shot", Kind: ReqConfirm, Session: "ph-atlas-1", Agent: "Claude Code", Dir: "~/atlas-web",
			Arrived: now, Expires: now.Add(9 * time.Minute),
			Confirm: &Confirm{Method: ConfirmScreenshot, Target: "grafana.internal/d/atlas", Grant: "grafana.internal"}}}
		m.Do = func(a Action) { done = append(done, a) }
		return m
	})
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	for _, s := range []string{tx.CardAllowAlways(), tx.CardAllowAlwaysAll(), tx.CardGrant("grafana.internal"), tx.CardGrantAll(m.Host.Alias)} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	if m.Host.Alias == "" {
		t.Fatal("the fixture has no server name: the scope line proves nothing")
	}
	if err := tt.Click(tx.CardAllowAlwaysAll()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := (Action{Kind: DoAllowAlwaysAll, Request: "rq_shot"}); !slices.Contains(done, want) {
		t.Fatalf("did %v, want %v", done, want)
	}
}

// TestCardNoAlwaysAllWithoutGrant: downloads that open, executables and a
// card without a grant key ask every time: neither Always allow (ADR-0136).
func TestCardNoAlwaysAllWithoutGrant(t *testing.T) {
	tx := locales.In("en")
	for _, q := range []Confirm{
		{Method: ConfirmDownloadOpen, Target: "~/atlas-web/design/search.fig", Grant: "~/atlas-web/design"},
		{Method: ConfirmExecutable, Target: "~/atlas-web/dist/atlas-setup.exe", Grant: "~/atlas-web/dist"},
		{Method: ConfirmCloseTunnel, Target: "10.0.3.12:5432"},
	} {
		tt, _, tok := run(t, func(now time.Time) *Model {
			m := mainModel(t, "en", now, true)
			m.Pending = []Request{{ID: "rq_1", Kind: ReqConfirm, Session: "ph-atlas-1", Agent: "Claude Code", Dir: "~/atlas-web",
				Arrived: now, Expires: now.Add(9 * time.Minute), Confirm: &q}}
			return m
		})
		tt.Advance(tok.Card.ArmDelay)
		tt.Frame()
		if !tt.HasText(tx.CardAllow()) {
			t.Fatalf("%v: no card in %q", q.Method, tt.Texts())
		}
		if tt.HasText(tx.CardAllowAlways()) || tt.HasText(tx.CardAllowAlwaysAll()) {
			t.Errorf("%v offers to always allow", q.Method)
		}
	}
}

// TestAlwaysAllowedSettings: each grant shows with its server, method and
// scope, and Remove forgets it alone; none left is none (ADR-0136).
func TestAlwaysAllowedSettings(t *testing.T) {
	tx := locales.In("en")
	grants := []AlwaysAllowed{
		{Host: "dev-hk", Method: "preview.screenshot", Key: "grafana.internal"},
		{Host: "dev-hk", Method: "file.download", Key: "/home/u/atlas-web/reports"},
		{Host: "gpu-box", Method: "browser.attach", Key: "*"},
	}
	tt, m := runTall(t, func(now time.Time) *Model {
		m := subagentsModel(t, "en", now)
		m.Settings.Group = setPermissions
		m.Settings.AlwaysAllowed = slices.Clone(grants)
		return m
	})
	tt.Frame()
	for _, s := range []string{tx.SettingsAlwaysAllowed(), "gpu-box", "preview.screenshot", "grafana.internal", "/home/u/atlas-web/reports", "browser.attach"} {
		if !tt.HasText(s) {
			t.Errorf("no %q in %q", s, tt.Texts())
		}
	}
	if err := tt.Click(tx.SettingsAlwaysAllowedRemoveFor("grafana.internal", "dev-hk")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got, want := m.Settings.AlwaysAllowed, grants[1:]; !slices.Equal(got, want) {
		t.Fatalf("after removing one: %v, want %v", got, want)
	}
	for _, g := range grants[1:] {
		if err := tt.Click(tx.SettingsAlwaysAllowedRemoveFor(g.Key, g.Host)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if m.Settings.AlwaysAllowed != nil || !tt.HasText(tx.SettingsAlwaysAllowedEmpty()) {
		t.Fatalf("after removing all: %#v, %q", m.Settings.AlwaysAllowed, tt.Texts())
	}
}
