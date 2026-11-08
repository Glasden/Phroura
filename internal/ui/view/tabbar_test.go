package view

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// TestTabTitle: a tab reads as its row does (§9.12), shorter, and keeps the
// tmux name as what it is for.
func TestTabTitle(t *testing.T) {
	m := &Model{Groups: []Group{{Sessions: []widget.Session{
		{Name: "ph-a-1"},
		{Name: "ph-a-2", Child: "review"},
		{Name: "ph-a-3", Child: "review", Title: strings.Repeat("x", 80)},
		{Name: "ph-a-4", Title: "a\u202Eb"},
		// A delegation names its round from the second on (ADR-0027).
		{Name: "ph-a-5", Child: "auth", Round: 1},
		{Name: "ph-a-6", Child: "auth", Round: 3},
		{Name: "ph-a-7", Child: strings.Repeat("y", 32), Round: 2},
	}}}}
	for name, want := range map[string]string{
		"ph-a-1":  "ph-a-1",
		"ph-a-2":  "review",
		"ph-a-3":  textsafe.Line(strings.Repeat("x", 80), 24),
		"ph-a-4":  textsafe.Line("a\u202Eb", 24),
		"ph-a-5":  "auth",
		"ph-a-6":  "auth · Round 3",
		"ph-a-7":  textsafe.Line(strings.Repeat("y", 32), 16) + " · Round 2",
		"ph-gone": "ph-gone",
	} {
		if got := m.tabTitle(locales.In("en"), name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// dragTo presses the middle of from and drags it, in steps, to x, y,
// where it lets go.
func dragTo(tt *ui.Tester, from ui.Rect, x, y float32) {
	sx, sy := from.X+from.W/2, from.Y+from.H/2
	tt.Move(sx, sy)
	tt.Press(sx, sy)
	for i := 1; i <= 8; i++ {
		f := float32(i) / 8
		tt.Move(sx+(x-sx)*f, sy+(y-sy)*f)
	}
	tt.Release(x, y)
	tt.Frame()
}

// TestTabsMove checks that the user reorders tabs by dragging them
// (§9.12): the terminal's, the session shown staying shown, and the right
// island's, the tab chosen staying chosen.
func TestTabsMove(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return mainModel(t, "en", now, false) })
	tt.Frame()
	// The first tab's title, cut short, which its row in the sidebar is not.
	// Dragged further than the second tab is wide (a session's name), it goes
	// past it.
	from, ok := tt.Find(m.tabTitle(locales.In("en"), "ph-atlas-1"))
	if !ok || from.X < float32(m.Panes.Left) {
		t.Fatalf("no terminal tab at %v in %v", from, tt.Texts())
	}
	dragTo(tt, from, from.X+from.W/2+140, from.Y+from.H/2)
	if !slices.Equal(m.Mounted, []string{"ph-atlas-2", "ph-atlas-1"}) || m.Shown != "ph-atlas-1" {
		t.Fatalf("terminal tabs %v, shown %q", m.Mounted, m.Shown)
	}

	tx := locales.In("en")
	from, ok1 := tt.Find(tx.TabDiffTitle("atlas-web"))
	to, ok2 := tt.Find("Search · tags")
	if !ok1 || !ok2 {
		t.Fatalf("no right tabs in %v", tt.Texts())
	}
	dragTo(tt, from, to.X+to.W*.1, to.Y+to.H/2)
	if got := []string{m.Right.Tabs[0].ID, m.Right.Tabs[1].ID}; !slices.Equal(got, []string{"diff-atlas", "preview-search"}) {
		t.Fatalf("right tabs %v", got)
	}
	if m.Right.Chosen != 1 {
		t.Fatalf("chosen %d, want the preview, now second", m.Right.Chosen)
	}
}

// TestTabBarOverflow checks that many tabs scroll inside their bar: what
// follows the bar stays in its island, and a tab chosen past the bar's
// end scrolls into view.
func TestTabBarOverflow(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		base := m.Right.Tabs[len(m.Right.Tabs)-1]
		for i := range 6 {
			tb := base
			tb.ID, tb.Title = fmt.Sprintf("f%d", i), fmt.Sprintf("file-number-%d.ts", i)
			m.Right.Tabs = append(m.Right.Tabs, tb)
		}
		for i := range 12 {
			m.Mounted = append(m.Mounted, fmt.Sprintf("ph-some-long-session-%d", i))
		}
		return m
	})
	tt.Frame()
	m.Right.Chosen = len(m.Right.Tabs) - 1
	tt.Frame()
	tt.Frame()
	const width = 1440
	plus, ok := tt.Find(locales.In("en").TabOpenMenu())
	if !ok || plus.X+plus.W > width || plus.W == 0 {
		t.Fatalf("the right island's + is out of the window: %v", plus)
	}
	last, ok := tt.Find("file-number-5.ts")
	if !ok || last.X+last.W > plus.X {
		t.Fatalf("the chosen tab did not scroll into view: %v, + at %v", last, plus)
	}
	branch, ok := tt.Find(m.Branch)
	if !ok || branch.X+branch.W > width-float32(m.Panes.Right) {
		t.Fatalf("the terminal tabs pushed the branch out of their island: %v", branch)
	}
	// A tab chosen while the island is hidden scrolls into view as it
	// shows.
	m.Panes.RightHidden = true
	tt.Frame()
	m.Right.Chosen = 0
	tt.Frame()
	tt.Frame()
	m.Panes.RightHidden = false
	for range 3 {
		tt.Frame()
	}
	first, ok := tt.Find("search.ts")
	if plus, _ = tt.Find(locales.In("en").TabOpenMenu()); !ok || first.X < width-float32(m.Panes.Right) || first.X+first.W > plus.X {
		t.Fatalf("the tab chosen while hidden is out of view: %v", first)
	}
}

// TestMenuIconRoom checks that a menu's rows without an icon line their
// labels up with those with one: the first ink in Close other tabs' row
// comes after an icon's room.
func TestMenuIconRoom(t *testing.T) {
	tx := locales.In("en")
	tt, _, tok := run(t, func(now time.Time) *Model { return fileModel(t, "en", now) })
	tt.Frame()
	if err := tt.RightClick("search.ts"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	row, ok := tt.Find(tx.TabCloseOthers())
	if !ok {
		t.Fatal("no Close other tabs")
	}
	img := tt.Image()
	scale := float32(img.Bounds().Dx()) / 1440
	bg := img.RGBAAt(int((row.X+2)*scale), int((row.Y+row.H/2)*scale))
	ink := -1
	for x := int(row.X * scale); x < int((row.X+row.W)*scale) && ink < 0; x++ {
		for y := int(row.Y * scale); y < int((row.Y+row.H)*scale); y++ {
			c := img.RGBAAt(x, y)
			if d := int(c.R) - int(bg.R); d > 40 || d < -40 {
				ink = x
				break
			}
		}
	}
	want := row.X + theme.Space(2.5) + tok.Icon.Medium
	if ink < 0 || float32(ink)/scale < want {
		t.Fatalf("label starts at %v, want after the icon's room at %v", float32(ink)/scale, want)
	}
}
