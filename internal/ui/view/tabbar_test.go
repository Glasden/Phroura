package view

import (
	"fmt"
	"testing"
	"time"

	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
)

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
			m.Mounted = append(m.Mounted, fmt.Sprintf("gt-some-long-session-%d", i))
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
