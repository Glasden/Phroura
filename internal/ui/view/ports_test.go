package view

import (
	"slices"
	"testing"
	"time"

	"glaterm/internal/ui/locales"
)

// portsModel is the main window with six ports, two new, the prompt for
// 8080.
func portsModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	m.Ports = []Port{
		{Remote: 3000, Local: 3000, LocalURL: "http://localhost:3000", Process: "node", Dir: "/home/dev/atlas-api"},
		{Remote: 5173, Local: 5173, LocalURL: "http://localhost:5173", Process: "vite", Dir: "/home/dev/atlas-web", Previewing: true},
		{Remote: 6006, Process: "storybook"},
		{Remote: 8000, Process: "python3"},
		{Remote: 8080, Local: 18080, LocalURL: "http://localhost:18080", Process: "vite", Dir: "/home/dev/atlas-admin", New: true},
		{Remote: 9229, Process: "node"},
	}
	m.PortPrompt = 8080
	return m
}

// TestPortPrompt checks the new port prompt (DESIGN §9.11.6): it comes
// without taking the focus or changing the layout (§8), its buttons send
// their actions, and it goes after 8 seconds, leaving the chip new.
func TestPortPrompt(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		button string
		want   ActionKind
	}{
		{tx.PortPreview(), DoPortPreview},
		{tx.PortIgnore(), DoPortIgnore},
		{tx.PortMute(), DoPortMute},
	} {
		t.Run(tc.button, func(t *testing.T) {
			var got []Action
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := labelTerminal(portsModel(t, "en", now))
				m.Do = func(a Action) { got = append(got, a) }
				return m
			})
			tt.Frame()
			tt.Frame()
			if !tt.HasText(tx.PortMute()) || !tt.HasText("vite · /home/dev/atlas-admin") {
				t.Fatalf("no prompt: %v", tt.Texts())
			}
			if !tt.Focused(termLabel) || m.Right.Chosen != 0 || m.Drawer.Expanded || m.Panes.RightHidden {
				t.Fatal("the prompt took the focus or changed the layout")
			}
			if err := tt.Click(tc.button); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !slices.Contains(got, Action{Kind: tc.want, Port: 8080}) {
				t.Errorf("actions %v, want %v for 8080", got, tc.want)
			}
		})
	}

	t.Run("expires", func(t *testing.T) {
		var got []Action
		tt, _, _ := run(t, func(now time.Time) *Model {
			m := portsModel(t, "en", now)
			m.Do = func(a Action) {
				got = append(got, a)
				if a.Kind == DoPortDismissPrompt {
					m.PortPrompt = 0
				}
			}
			return m
		})
		tt.Frame()
		tt.Advance(portPromptFor - time.Second)
		tt.Frame()
		if len(got) != 0 || !tt.HasText(tx.PortMute()) {
			t.Fatalf("the prompt went early: %v", got)
		}
		tt.Advance(2 * time.Second)
		tt.Frame()
		tt.Frame()
		if !slices.Equal(got, []Action{{Kind: DoPortDismissPrompt, Port: 8080}}) {
			t.Fatalf("actions %v, want the prompt dismissed", got)
		}
		if tt.HasText(tx.PortMute()) || !tt.HasText(tx.PortNew()) {
			t.Error("the prompt stayed, or the chip is no longer new")
		}
	})
}

// TestPortChips checks the chips: four at most, the prompt's and new ports
// among them, the rest under "+n"; a chip's menu previews its port and
// copies its local address only once forwarded.
func TestPortChips(t *testing.T) {
	tx := locales.In("en")
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := portsModel(t, "en", now)
		m.PortPrompt = 0
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tt.Frame()
	for _, s := range []string{":5173", ":8080 → 18080", ":3000", ":6006", "+2"} {
		if !tt.HasText(s) {
			t.Fatalf("chip %q missing: %v", s, tt.Texts())
		}
	}
	if tt.HasText(":8000") || tt.HasText(":9229") {
		t.Fatalf("more than four chips: %v", tt.Texts())
	}

	if err := tt.Click(tx.PortMenu("6006")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.PortCopyAddress()) {
		t.Fatalf("no menu: %v", tt.Texts())
	}
	if err := tt.Click(tx.PortPreview()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoPortPreview, Port: 6006}}) {
		t.Fatalf("actions %v, want a preview of 6006", got)
	}

	got = nil
	if err := tt.Click(tx.PortMore(2)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.PortPreviewNamed(":9229") + " · node"); err != nil {
		t.Fatalf("%v: %v", err, tt.Texts())
	}
	tt.Frame()
	if !slices.Equal(got, []Action{{Kind: DoPortPreview, Port: 9229}}) {
		t.Fatalf("actions %v, want a preview of 9229", got)
	}
	if m.Right.Chosen != 0 {
		t.Error("a port's menu changed the right island")
	}
}

func TestSplitPorts(t *testing.T) {
	ports := []Port{{Remote: 1}, {Remote: 2}, {Remote: 3, Previewing: true}, {Remote: 4}, {Remote: 5, New: true}, {Remote: 6}}
	shown, rest := splitPorts(ports, 6)
	remote := func(ps []Port) (out []int) {
		for _, p := range ps {
			out = append(out, p.Remote)
		}
		return out
	}
	if got := remote(shown); !slices.Equal(got, []int{1, 3, 5, 6}) {
		t.Errorf("shown %v, want [1 3 5 6]", got)
	}
	if got := remote(rest); !slices.Equal(got, []int{2, 4}) {
		t.Errorf("rest %v, want [2 4]", got)
	}
	if shown, rest := splitPorts(ports[:4], 0); len(shown) != 4 || rest != nil {
		t.Errorf("four ports folded: %v / %v", shown, rest)
	}
}
