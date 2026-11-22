package view

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"phroura/internal/ui/locales"
)

// TestPortsTakeNoRoomInTheBar checks that ports listening on the server
// show nowhere until the tunnel panel opens (ADR-0094): the status bar has
// the tunnel button only.
func TestPortsTakeNoRoomInTheBar(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := run(t, func(now time.Time) *Model { return tunnelsModel(t, "en", now) })
	tt.Frame()
	for _, s := range []string{":3000", ":6006", tx.PortsTitle()} {
		if tt.HasText(s) {
			t.Fatalf("%q shows with the panel closed: %v", s, tt.Texts())
		}
	}
	if err := tt.Click(tx.TunnelsTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.PortsTitle()) || !tt.HasText(":3000") {
		t.Fatalf("the panel lists no ports: %v", tt.Texts())
	}
}

// TestPanelPorts checks the panel's ports: those with a tunnel are its
// rows instead, and a port's click asks the app for its preview, putting
// the panel away; the tab is the app's to open.
func TestPanelPorts(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := tunnelsModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.TunnelsTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, s := range []string{":3000", "storybook · /home/dev/atlas-web", ":8000", ":9229", ":24678"} {
		if !tt.HasText(s) {
			t.Fatalf("%q missing: %v", s, tt.Texts())
		}
	}
	for _, port := range []string{":5173", ":8080"} {
		if err := tt.Click(tx.PortPreviewNamed(port)); err == nil {
			t.Fatalf("%s listed as a port and as a tunnel", port)
		}
	}
	if err := tt.Click(tx.PortPreviewNamed(":6006")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoPortPreview, Port: 6006}}) {
		t.Fatalf("actions %v, want a preview of 6006", got)
	}
	if m.tunnels.open || tt.HasText(tx.PortsTitle()) {
		t.Error("the panel stayed open")
	}
	if m.Right.Chosen != 0 {
		t.Error("the click chose a tab before the app did")
	}
}

// TestPanelPortsScroll fills the server with ports: they scroll in the
// panel, which stays inside a short window with New tunnel… in reach.
func TestPanelPortsScroll(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := tunnelsModel(t, "en", now)
		m.Ports = nil
		for i := range 30 {
			m.Ports = append(m.Ports, Port{Remote: 3000 + i, Process: "node"})
		}
		return m
	})
	tt.SetSize(1440, 560)
	tt.Frame()
	if err := tt.Click(tx.TunnelsTitle()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	add, ok := tt.Find(tx.TunnelNew())
	if !ok || add.Y < 0 || add.Y+add.H > 560 {
		t.Fatalf("New tunnel… at %+v, outside the window", add)
	}
	last, ok := tt.Find(fmt.Sprintf(":%d", 3029))
	if ok && last.Y < add.Y {
		t.Errorf("the last port at %+v shows above New tunnel… at %+v: the ports did not scroll", last, add)
	}
	if err := tt.Click(tx.TunnelNew()); err != nil {
		t.Error(err)
	}
}
