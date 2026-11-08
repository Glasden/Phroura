package view

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

func TestZoomSteps(t *testing.T) {
	for _, tc := range []struct{ z, steps, want int }{
		{0, 0, 100}, {100, 1, 110}, {110, -1, 100}, {100, -4, 67}, {67, -1, 67},
		{200, 1, 200}, {100, 50, 200}, {130, 0, 125}, {300, 0, 200}, {10, 0, 67},
	} {
		if got := ZoomBy(tc.z, tc.steps); got != tc.want {
			t.Errorf("ZoomBy(%d, %d) = %d, want %d", tc.z, tc.steps, got, tc.want)
		}
	}
}

// TestZoomKeys: Ctrl+=, Ctrl++, Ctrl+- and Ctrl+0 zoom the whole window, on the
// settings page too, saying to what; the view then lays out in a window 1/zoom its
// size (ADR-0026).
func TestZoomKeys(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(chatModel(t, "en", now)) })
	tt.Frame()
	// A line of text, which grows on the screen with the zoom.
	height := func() float32 {
		r, ok := tt.Find("~/atlas/web")
		if !ok {
			t.Fatal("no directory under the box")
		}
		return r.H
	}
	at100 := height()
	for _, tc := range []struct {
		mods ui.Modifiers
		key  ui.Key
		want int
	}{
		{ui.Ctrl, ui.KeyEqual, 110},
		{ui.Ctrl | ui.Shift, ui.KeyEqual, 125},
		{ui.Ctrl, ui.KeyMinus, 110},
		{ui.Ctrl, ui.Key0, 100},
		{ui.Ctrl, ui.KeyEqual, 110},
	} {
		tt.Key(tc.mods, tc.key)
		tt.Frame()
		tt.Frame()
		if m.Settings.Zoom != tc.want {
			t.Fatalf("%v+%v: zoom %d, want %d", tc.mods, tc.key, m.Settings.Zoom, tc.want)
		}
		if !tt.HasText(tx.NoticeZoom(tc.want)) {
			t.Errorf("no toast of %d%% in %q", tc.want, tt.Texts())
		}
	}
	if got, want := height(), at100*1.1; got-want > .5 || want-got > .5 {
		t.Errorf("a line is %v tall at 110%%, %v at 100%%", got, at100)
	}
	m.Page = PageSettings
	tt.Frame()
	tt.Key(ui.Ctrl, ui.Key0)
	tt.Frame()
	if m.Settings.Zoom != DefaultZoom {
		t.Fatalf("no zoom on the settings page: %d", m.Settings.Zoom)
	}
}

// TestZoomHeldByTheWindow: the window zooms no further than it holds its content at
// Layout.MinWindow, which 1440×900 does at 150%: a key stops there, a zoom set past it
// shows that much, and all of it as the window grows (ADR-0026).
func TestZoomHeldByTheWindow(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(chatModel(t, "en", now)) })
	tt.Frame()
	line := func() float32 {
		r, ok := tt.Find("~/atlas/web")
		if !ok {
			t.Fatal("no directory under the box")
		}
		return r.H
	}
	at100 := line()
	near := func(got, want float32) bool { return got-want < .5 && want-got < .5 }
	m.Settings.Zoom = 125
	for range 3 {
		tt.Key(ui.Ctrl, ui.KeyEqual)
		tt.Frame()
		tt.Frame()
	}
	if m.Settings.Zoom != 150 || !near(line(), at100*1.5) {
		t.Fatalf("keys zoomed to %d%%, a line %v tall; want 150%%, %v", m.Settings.Zoom, line(), at100*1.5)
	}
	// As the Appearance group sets it.
	m.Settings.Zoom = 200
	tt.Frame()
	tt.Frame()
	if !near(line(), at100*1.5) {
		t.Fatalf("200%% shows a line %v tall in 1440×900, want %v", line(), at100*1.5)
	}
	tt.SetSize(1920, 1200)
	tt.Frame()
	tt.Frame()
	if m.Settings.Zoom != 200 || !near(line(), at100*2) {
		t.Fatalf("grown, a line is %v tall, want %v", line(), at100*2)
	}
	tt.Key(ui.Ctrl, ui.KeyMinus)
	tt.Frame()
	if m.Settings.Zoom != 175 {
		t.Fatalf("Ctrl+- from 200%% went to %d%%", m.Settings.Zoom)
	}
}

// TestChatColumnKeepsItsWidthZoomed: zoomed, the conversation's column is as wide
// on the screen as it was, its text larger in it (ADR-0026): its width is in the
// screen's DIPs, what lies inside it in zoomed ones. The box's field is the column
// less the box's insets, which grow with the zoom.
func TestChatColumnKeepsItsWidthZoomed(t *testing.T) {
	tx := locales.In("en")
	for _, zoom := range []int{125, 150, 80} {
		t.Run(itoa(zoom), func(t *testing.T) {
			var m *Model
			var tok *theme.Tokens
			// Wide enough for the column at 80% too.
			tt := uitest.New(t, en, 2400, 1000, func(c *ui.Context, tk *theme.Tokens) {
				if m == nil {
					m = labelTerminal(chatModel(t, "en", c.Now()))
					m.Panes.RightHidden = true
				}
				tok = tk
				Window(c, m)
			})
			tt.Frame()
			// Find gives the window's DIPs, as the screen shows them.
			field := func() float32 {
				r, ok := tt.Find(tx.ChatComposer())
				if !ok {
					t.Fatal("no composer")
				}
				return r.W
			}
			insets := tok.Chat.Width - field()
			m.Settings.Zoom = zoom
			tt.Frame()
			tt.Frame()
			z := float32(zoom) / 100
			if got, want := field(), tok.Chat.Width-insets*z; got-want > 1 || want-got > 1 {
				t.Errorf("the field is %v wide on the screen at %d%%, want %v (insets %v)", got, zoom, want, insets)
			}
		})
	}
}
