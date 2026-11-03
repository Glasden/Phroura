package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
)

// tunnelsModel is the main window with its ports and three tunnels: the
// automatic one of 5173, an agent's on another local port, closing in
// 9:52, and the user's to a host outside loopback.
func tunnelsModel(t testing.TB, l lang, now time.Time) *Model {
	m := portsModel(t, l, now)
	m.PortPrompt = 0
	m.Ports[1].TunnelID = "t1"
	m.Tunnels = []Tunnel{
		{ID: "t1", RemoteHost: "localhost", Remote: 5173, Local: 5173, Source: TunnelAuto, Conns: 2},
		{ID: "t2", RemoteHost: "localhost", Remote: 8080, Local: 18080, Source: TunnelAgent, Session: "ph-atlas-1",
			ClosesAt: now.Add(9*time.Minute + 52*time.Second)},
		{ID: "t3", RemoteHost: "10.0.3.12", Remote: 9000, Local: 9000, Source: TunnelUser, Conns: 1},
	}
	return m
}

// TestTunnelPanel opens the panel from the status bar: each tunnel with
// its source, session and connections, an agent's counting down to its
// close by the second; it takes neither tab nor layout.
func TestTunnelPanel(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return tunnelsModel(t, "en", now) })
	tt.Frame()
	if tt.HasText(tx.TunnelNew()) {
		t.Fatal("the panel shows before it is opened")
	}
	if err := tt.Click(tx.TunnelsTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, s := range []string{":5173", ":8080", "18080", "10.0.3.12:9000", tx.TunnelSourceAuto(), tx.TunnelSourceAgent(),
		tx.TunnelSourceUser(), tx.TunnelConns(2), "ph-atlas-1 · " + tx.TunnelConns(0) + " · " + tx.TunnelClosesIn("9:52"), tx.TunnelNew()} {
		if !tt.HasText(s) {
			t.Fatalf("%q missing: %v", s, tt.Texts())
		}
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !tt.HasText("ph-atlas-1 · " + tx.TunnelConns(0) + " · " + tx.TunnelClosesIn("9:50")) {
		t.Errorf("the countdown did not go down: %v", tt.Texts())
	}
	if m.Right.Chosen != 0 || m.Panes.RightHidden || m.Drawer.Expanded {
		t.Error("the panel changed the layout")
	}
}

// TestTunnelClose closes a tunnel from its row and from its port's menu;
// while the connection is down the row is muted, cannot close, and has
// no countdown.
func TestTunnelClose(t *testing.T) {
	tx := locales.In("en")
	t.Run("row", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := tunnelsModel(t, "en", now)
			m.Tunnels = m.Tunnels[2:]
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		if err := tt.Click(tx.TunnelsTitle()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(tx.TunnelClose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !slices.Equal(got, []Action{{Kind: DoTunnelClose, ID: "t3"}}) {
			t.Fatalf("actions %v, want t3 closed", got)
		}
	})
	t.Run("port menu", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := tunnelsModel(t, "en", now)
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		// 6006 has no tunnel: its item does nothing.
		for _, port := range []string{"6006", "5173"} {
			if err := tt.Click(tx.PortMenu(port)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(tx.TunnelClose()); err != nil {
				t.Fatalf("%s: %v: %v", port, err, tt.Texts())
			}
			tt.Frame()
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
		}
		if !slices.Equal(got, []Action{{Kind: DoTunnelClose, ID: "t1"}}) {
			t.Fatalf("actions %v, want only t1 closed", got)
		}
	})
	t.Run("down", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := tunnelsModel(t, "en", now)
			m.Tunnels = m.Tunnels[1:2]
			m.Host.State, m.Host.Attempt, m.Host.RetryIn = ConnReconnecting, 2, 4*time.Second
			m.Do = func(a Action) { got = append(got, a) }
			return m
		})
		tt.Frame()
		if err := tt.Click(tx.TunnelsTitle()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText("ph-atlas-1 · " + tx.TunnelConns(0)) {
			t.Fatalf("the row went, or still counts down: %v", tt.Texts())
		}
		_ = tt.Click(tx.TunnelClose())
		tt.Frame()
		if len(got) != 0 {
			t.Fatalf("a tunnel closed while the connection is down: %v", got)
		}
	})
}

// TestTunnelForm opens a tunnel with the form: the port field has the
// focus, Enter opens localhost's port, the form goes once the app opened
// it and stays saying what went wrong otherwise. Connected without ports
// or tunnels, the panel is still there to open one.
func TestTunnelForm(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	fail := false
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		m.Do = func(a Action) {
			got = append(got, a)
			if a.Kind != DoTunnelCreate {
				return
			}
			if fail {
				m.TunnelForm = TunnelForm{Error: TunnelFailed}
				return
			}
			m.TunnelForm = TunnelForm{Pending: true}
		}
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.TunnelsTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.TunnelsEmpty()) {
		t.Fatalf("no empty panel: %v", tt.Texts())
	}
	if err := tt.Click(tx.TunnelNew()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.TunnelPort()) || !tt.HasText(tx.TunnelLoopbackNote()) {
		t.Fatalf("the form did not show with the port focused: %v", tt.Texts())
	}
	tt.Type("8080")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoTunnelCreate, Host: "localhost", Port: 8080}}) {
		t.Fatalf("actions %v, want localhost:8080", got)
	}
	if !tt.HasText(tx.TunnelOpening()) {
		t.Fatalf("not opening: %v", tt.Texts())
	}
	m.TunnelForm = TunnelForm{}
	m.Tunnels = []Tunnel{{ID: "t1", RemoteHost: "localhost", Remote: 8080, Local: 8080, Source: TunnelUser}}
	tt.Frame()
	tt.Frame()
	if tt.HasText(tx.TunnelLoopbackNote()) || !tt.HasText(tx.TunnelNew()) || !tt.HasText(":8080") {
		t.Fatalf("the form stayed after the tunnel opened: %v", tt.Texts())
	}

	fail, got = true, nil
	if err := tt.Click(tx.TunnelNew()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Type("9000")
	tt.Frame()
	if err := tt.Click(tx.TunnelOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.TunnelFailed()) || !tt.HasText(tx.TunnelLoopbackNote()) {
		t.Fatalf("the failure is not said: %v", tt.Texts())
	}
}

// TestAgentTunnelChoices offers the durations in order, never last, and
// keeps a value settings.json set.
func TestAgentTunnelChoices(t *testing.T) {
	tx := locales.In("en")
	var labels []string
	for _, o := range agentTunnelChoices(tx, 90*time.Second) {
		labels = append(labels, o.Label)
	}
	want := []string{tx.SettingsAfterMinutes(1), tx.SettingsAfterSeconds(90), tx.SettingsAfterMinutes(10),
		tx.SettingsAfterHours(1), tx.SettingsNeverClose()}
	if !slices.Equal(labels, want) {
		t.Errorf("choices %q, want %q", labels, want)
	}
	if n := len(agentTunnelChoices(tx, 10*time.Minute)); n != len(AgentTunnelCloseOptions) {
		t.Errorf("a preset value added a choice: %d", n)
	}
}
