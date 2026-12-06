package view

import (
	"os"
	"path/filepath"
	"strings"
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

// zoomHeight is a function of how tall the text s shows on the screen: Find gives
// the window's DIPs.
func zoomHeight(t *testing.T, tt *ui.Tester, s string) func() float32 {
	return func() float32 {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
		return r.H
	}
}

// zoomWidth is like zoomHeight for a line's width: the Chat's text lays out at its
// own size, whose height snaps to the font's integer metrics while its width scales
// closely with the size.
func zoomWidth(t *testing.T, tt *ui.Tester, s string) func() float32 {
	return func() float32 {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
		return r.W
	}
}

func zoomNear(got, want float32) bool { return got-want < .5 && want-got < .5 }

// The texts the zoom tests measure: the directory under the Chat's box, and a session's
// row in the left column, the interface's.
const (
	zoomChatText = "~/atlas/web"
	zoomUIText   = "Paginate /orders"
)

// TestZoomKeysWhereTheKeyboardIs: Ctrl+=, Ctrl++, Ctrl+- and Ctrl+0 zoom what has the
// keyboard, saying which and to what (ADR-0029): the Chat with the keyboard in its
// box, its text growing on the screen and the interface's not; a terminal; and the
// interface on the settings page.
func TestZoomKeysWhereTheKeyboardIs(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(chatModel(t, "en", now)) })
	tt.Frame()
	tt.Frame()
	chat, side := zoomWidth(t, tt, zoomChatText), zoomHeight(t, tt, zoomUIText)
	chat100, side100 := chat(), side()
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
		if s := m.Settings; s.ChatZoom != tc.want || ZoomOf(s.Zoom) != DefaultZoom || ZoomOf(s.TerminalZoom) != DefaultZoom {
			t.Fatalf("%v+%v: Chat %d%%, interface %d%%, terminal %d%%; want the Chat's %d%%", tc.mods, tc.key, s.ChatZoom, s.Zoom, s.TerminalZoom, tc.want)
		}
		if !tt.HasText(tx.NoticeZoomChat(tc.want)) {
			t.Errorf("no toast of the Chat's %d%% in %q", tc.want, tt.Texts())
		}
	}
	// Within 3%: glyphs' advances round at the size the text lays out in.
	if got, want := chat(), chat100*1.1; got-want > want*.03 || want-got > want*.03 {
		t.Errorf("the Chat's line is %v wide at 110%%, want %v (%v at 100%%)", got, want, chat100)
	}
	if got := side(); !zoomNear(got, side100) {
		t.Errorf("the Chat's zoom took the left column's line from %v to %v", side100, got)
	}

	m.Page = PageSettings
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyEqual)
	tt.Frame()
	if m.Settings.Zoom != 110 || m.Settings.ChatZoom != 110 || !tt.HasText(tx.NoticeZoom(110)) {
		t.Fatalf("on the settings page: interface %d%%, Chat %d%%", m.Settings.Zoom, m.Settings.ChatZoom)
	}

	tt, m, _ = run(t, func(now time.Time) *Model { return labelTerminal(mainModel(t, "en", now, false)) })
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("the terminal has not the keyboard")
	}
	tt.Key(ui.Ctrl, ui.KeyMinus)
	tt.Frame()
	if s := m.Settings; s.TerminalZoom != 90 || ZoomOf(s.Zoom) != DefaultZoom || ZoomOf(s.ChatZoom) != DefaultZoom {
		t.Fatalf("in the terminal: terminal %d%%, interface %d%%, Chat %d%%", s.TerminalZoom, s.Zoom, s.ChatZoom)
	}
	if !tt.HasText(tx.NoticeZoomTerminal(90)) {
		t.Errorf("no toast of the terminal's 90%% in %q", tt.Texts())
	}
}

// TestZoomGesturesWhereThePointerIs: a pinch, which Windows sends for a touchpad's
// scrolling with Ctrl held, zooms what is under the pointer (ADR-0029): over the
// Chat its zoom, over the left column the interface's, a step for every 15%.
func TestZoomGesturesWhereThePointerIs(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(chatModel(t, "en", now)) })
	tt.Frame()
	tt.Frame()
	at := func(s string) (float32, float32) {
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q", s)
		}
		return r.X + r.W/2, r.Y + r.H/2
	}
	x, y := at(tx.ChatList())
	tt.Pinch(x, y, 1.2)
	tt.Pinch(x, y, 1.2)
	tt.Frame()
	if s := m.Settings; s.ChatZoom != 125 || ZoomOf(s.Zoom) != DefaultZoom {
		t.Fatalf("a pinch out over the Chat: Chat %d%%, interface %d%%", s.ChatZoom, s.Zoom)
	}
	x, y = at(zoomUIText)
	tt.Pinch(x, y, .8)
	tt.Frame()
	if s := m.Settings; s.Zoom != 90 || s.ChatZoom != 125 {
		t.Fatalf("a pinch in over the left column: interface %d%%, Chat %d%%", s.Zoom, s.ChatZoom)
	}
}

// TestZoomGestureTakesTheWheelWithCtrl: a notch of the wheel with Ctrl held is a step
// of the zoom, up for up; without Ctrl, or a touchpad's scrolling, it goes on to
// scroll what is under the pointer. mygo gives it to the handlers under the pointer
// before the scroll containers (ADR-0029); ui.Tester's wheel holds no modifiers.
func TestZoomGestureTakesTheWheelWithCtrl(t *testing.T) {
	m := &Model{}
	zoom := m.zoomGesture(ZoomChat)
	for _, tc := range []struct {
		ev    ui.InputEvent
		taken bool
		want  int
	}{
		{ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: -100}, true, 110},
		{ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: -100}, true, 125},
		{ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: 100}, true, 110},
		{ui.InputEvent{Kind: ui.InputScroll, DY: -100}, false, 110},
		{ui.InputEvent{Kind: ui.InputScroll, Mods: ui.Ctrl, DY: -100, Precise: true}, false, 110},
		{ui.InputEvent{Kind: ui.InputPointerMove, Mods: ui.Ctrl}, false, 110},
	} {
		if got := zoom(tc.ev); got != tc.taken || m.Settings.ChatZoom != tc.want {
			t.Fatalf("%+v: taken %v, Chat %d%%; want %v, %d%%", tc.ev, got, m.Settings.ChatZoom, tc.taken, tc.want)
		}
	}
	if ZoomOf(m.Settings.Zoom) != DefaultZoom || len(m.Notices) != 3 || m.Notices[2].Area != ZoomChat {
		t.Fatalf("interface %d%%, notices %+v", m.Settings.Zoom, m.Notices)
	}
}

// TestChatScalesWithItsZoom: the Chat shows as large as its zoom says whatever the
// interface's, the interface as large as its own, the one taking the other back out of
// what the window zooms (ADR-0029).
func TestChatScalesWithItsZoom(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(chatModel(t, "en", now)) })
	tt.Frame()
	tt.Frame()
	// The Chat's line by its width, which grows with the size of its text as its
	// height, rounded to the font's metrics, does only nearly.
	chat, side := zoomWidth(t, tt, zoomChatText), zoomHeight(t, tt, zoomUIText)
	chat100, side100 := chat(), side()
	for _, tc := range []struct{ ui, chat int }{{100, 150}, {125, 100}, {125, 150}, {80, 125}, {100, 100}} {
		m.Settings.Zoom, m.Settings.ChatZoom = tc.ui, tc.chat
		tt.Frame()
		tt.Frame()
		// Within 3%: glyphs' advances round at the size the text lays out in.
		if got, want := chat(), chat100*float32(tc.chat)/100; got-want > want*.03 || want-got > want*.03 {
			t.Errorf("interface %d%%, Chat %d%%: the Chat's line is %v wide, want %v", tc.ui, tc.chat, got, want)
		}
		if got, want := side(), side100*float32(tc.ui)/100; !zoomNear(got, want) {
			t.Errorf("interface %d%%, Chat %d%%: the left column's line is %v tall, want %v", tc.ui, tc.chat, got, want)
		}
	}
}

// TestChatSourceStaysScalable: what draws in the Chat spaces with its tokens' Space,
// which its zoom scales, never the package's (ADR-0029), and sets no tracking: Latin
// text, and Markdown's code, which inherits it, read loose (ADR-0029 over ADR-0028).
func TestChatSourceStaysScalable(t *testing.T) {
	files, err := filepath.Glob("chat*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no chat files: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, bad := range []string{"theme.Space(", "LetterSpacing("} {
				if strings.Contains(line, bad) {
					t.Errorf("%s:%d: %s", f, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
}

// TestZoomHeldByTheWindow: the interface zooms no further than the window holds its
// content at Layout.MinWindow, which 1440×900 does at 150%: a key stops there, a zoom
// set past it shows that much, and all of it as the window grows (ADR-0026). On the
// settings page, where the keys zoom the interface.
func TestZoomHeldByTheWindow(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return labelTerminal(chatModel(t, "en", now)) })
	m.Page = PageSettings
	tt.Frame()
	line := zoomHeight(t, tt, locales.In("en").SettingsAppearance())
	at100 := line()
	m.Settings.Zoom = 125
	for range 3 {
		tt.Key(ui.Ctrl, ui.KeyEqual)
		tt.Frame()
		tt.Frame()
	}
	if m.Settings.Zoom != 150 || !zoomNear(line(), at100*1.5) {
		t.Fatalf("keys zoomed to %d%%, a line %v tall; want 150%%, %v", m.Settings.Zoom, line(), at100*1.5)
	}
	// As the Appearance group sets it.
	m.Settings.Zoom = 200
	tt.Frame()
	tt.Frame()
	if !zoomNear(line(), at100*1.5) {
		t.Fatalf("200%% shows a line %v tall in 1440×900, want %v", line(), at100*1.5)
	}
	tt.SetSize(1920, 1200)
	tt.Frame()
	tt.Frame()
	if m.Settings.Zoom != 200 || !zoomNear(line(), at100*2) {
		t.Fatalf("grown, a line is %v tall, want %v", line(), at100*2)
	}
	tt.Key(ui.Ctrl, ui.KeyMinus)
	tt.Frame()
	if m.Settings.Zoom != 175 {
		t.Fatalf("Ctrl+- from 200%% went to %d%%", m.Settings.Zoom)
	}
}

// TestChatColumnKeepsItsWidthZoomed: zoomed, the conversation's column is as wide
// on the screen as it was (ADR-0026): its width is in the screen's DIPs. The box's
// field is the column less the box's insets, which grow with the Chat's zoom, and
// with the interface's not at all (ADR-0029).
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
			field := func() float32 {
				r, ok := tt.Find(tx.ChatComposer())
				if !ok {
					t.Fatal("no composer")
				}
				return r.W
			}
			insets := tok.Chat.Width - field()
			z := float32(zoom) / 100
			for _, tc := range []struct {
				ui, chat int
				insets   float32
			}{{zoom, DefaultZoom, insets}, {DefaultZoom, zoom, insets * z}, {zoom, zoom, insets * z}} {
				m.Settings.Zoom, m.Settings.ChatZoom = tc.ui, tc.chat
				tt.Frame()
				tt.Frame()
				if got, want := field(), tok.Chat.Width-tc.insets; got-want > 1.5 || want-got > 1.5 {
					t.Errorf("interface %d%%, Chat %d%%: the field is %v wide on the screen, want %v (insets %v)", tc.ui, tc.chat, got, want, insets)
				}
			}
		})
	}
}
