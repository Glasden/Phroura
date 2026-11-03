package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// protocol §5.5 preview.screenshot, spikes/02-background-web: a preview a
// screenshot captures is built once a frame, where it shows or else
// mounted at the right island's size under the panes, which hide it.
func TestCaptureMount(t *testing.T) {
	builds := map[string]int{}
	var tok *theme.Tokens
	page := func(id string) func(*ui.Context, ui.Element) {
		return func(c *ui.Context, slot ui.Element) {
			builds[id]++
			// The web view fills its slot, as the platform's does.
			slot.Label("page " + id).Children(func() {
				ui.Box(c).Fill().Background(tok.Color.Danger).Label("web " + id)
			})
		}
	}
	// No page has shown yet: none is chosen.
	m := &Model{Page: PageMain, Shown: "ph-a-1", Right: RightPane{Chosen: -1, Tabs: []RightTab{
		{ID: "p_a", Kind: TabPreview, Agent: true, Title: "a", Preview: &Preview{URL: "http://localhost:1/", Page: page("a")}},
		{ID: "p_b", Kind: TabPreview, Agent: true, Title: "b", Preview: &Preview{URL: "http://localhost:2/", Page: page("b")}},
	}}}
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 900, func(c *ui.Context, tk *theme.Tokens) {
		tok = tk
		Window(c, m)
	})
	frame := func() {
		clear(builds)
		tt.Frame()
	}
	same := func(what string, a, b ui.Rect) {
		t.Helper()
		if abs(a.X-b.X) > 0.5 || abs(a.Y-b.Y) > 0.5 || abs(a.W-b.W) > 0.5 || abs(a.H-b.H) > 0.5 {
			t.Fatalf("%s: mounted web view at %+v, it shows at %+v", what, a, b)
		}
	}
	// Before any page showed, the mount is the size the island leaves a
	// page: what it shows at once chosen.
	m.Capture = &Capture{Tab: "p_a", Page: page("a")}
	frame()
	early, ok := tt.Find("web a")
	if !ok || m.captured != "p_a" {
		t.Fatalf("fixture: captured %q", m.captured)
	}
	m.Capture, m.Right.Chosen = nil, 0
	frame()
	shown, ok := tt.Find("web a")
	if !ok || builds["a"] != 1 || builds["b"] != 0 {
		t.Fatalf("fixture: builds %v", builds)
	}
	same("before any showed", early, shown)

	// A background tab mounts, hidden under the panes, at the size pages
	// show at; the tab chosen stays.
	m.Capture = &Capture{Tab: "p_b", Page: page("b")}
	frame()
	mounted, ok := tt.Find("web b")
	if !ok || builds["a"] != 1 || builds["b"] != 1 || m.captured != "p_b" || m.Right.Chosen != 0 || m.Capture.Frames != 1 {
		t.Fatalf("background: builds %v, captured %q, chosen %d, frames %d", builds, m.captured, m.Right.Chosen, m.Capture.Frames)
	}
	same("background", mounted, shown)
	// Under the terminal island, with the right island hidden, nothing of
	// it shows.
	m.Panes.RightHidden = true
	frame()
	if mounted, ok = tt.Find("page b"); !ok || builds["b"] != 1 {
		t.Fatalf("island hidden: builds %v", builds)
	}
	img := tt.Image()
	danger := tok.Color.Danger
	for _, p := range [][2]float32{{0.1, 0.1}, {0.5, 0.5}, {0.9, 0.9}} {
		x, y := int(mounted.X+mounted.W*p[0]), int(mounted.Y+mounted.H*p[1])
		if px := img.RGBAAt(x, y); px.R == danger.R && px.G == danger.G && px.B == danger.B {
			t.Fatalf("the mounted page shows at %d,%d", x, y)
		}
	}
	m.Panes.RightHidden = false

	// The tab shown captures where it is: nothing mounts.
	m.Capture = &Capture{Tab: "p_a", Page: page("a")}
	frame()
	if builds["a"] != 1 || m.captured != "" || m.Capture.Frames != 1 {
		t.Fatalf("shown: builds %v, captured %q, frames %d", builds, m.captured, m.Capture.Frames)
	}
	// The right island hidden builds its tab hidden: the capture mounts
	// it in its place, built once.
	m.Panes.RightHidden = true
	frame()
	if builds["a"] != 1 || m.captured != "p_a" {
		t.Fatalf("island hidden: builds %v, captured %q", builds, m.captured)
	}
	// The settings page: no island at all.
	m.Panes.RightHidden = false
	m.Page = PageSettings
	frame()
	if builds["a"] != 1 || m.captured != "p_a" {
		t.Fatalf("settings: builds %v, captured %q", builds, m.captured)
	}
	m.Page, m.Capture = PageMain, nil
	frame()
	tt.Advance(time.Second)
	if builds["a"] != 1 || builds["b"] != 0 || m.captured != "" {
		t.Fatalf("after: builds %v, captured %q", builds, m.captured)
	}

	// A frame the user chooses another tab in builds that one, though the
	// capture's showed as the frame began: the capture counts only the
	// frames its page was built in, however many the click takes.
	m.Capture = &Capture{Tab: "p_a", Page: page("a")}
	frame()
	if err := tt.Click("b"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Right.Chosen != 1 || builds["b"] == 0 || m.Capture.Frames != builds["a"] {
		t.Fatalf("chose another: chosen %d, builds %v, frames %d", m.Right.Chosen, builds, m.Capture.Frames)
	}
}

func abs(v float32) float32 { return max(v, -v) }
