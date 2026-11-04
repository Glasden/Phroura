package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
)

// zoomFixture shows a wide image in its tab and records the actions.
func zoomFixture(t *testing.T, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := wideImageModel(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		if edit != nil {
			edit(m)
		}
		return m
	})
	tt.Frame()
	tt.Frame()
	return tt, m, &got
}

// tabStage is a point of the tab's stage, under its header, away from the
// fitted image.
func tabStage(t *testing.T, tt *ui.Tester) (x, y float32) {
	t.Helper()
	tx := locales.In("en")
	r, ok := tt.Find(tx.ImageActual())
	if !ok {
		t.Fatalf("no image header: %v", tt.Texts())
	}
	return r.X, r.Y + r.H + 40
}

// zoomActual is the point of the view's 100%, beside its Copy image: the tab
// behind it has a 100% too, which Tester.Click would find first.
func zoomActual(t *testing.T, tt *ui.Tester) (x, y float32) {
	t.Helper()
	r, ok := tt.Find(locales.In("en").ImageCopy())
	if !ok {
		t.Fatalf("no Copy image: %v", tt.Texts())
	}
	return r.X - 45, r.Y + r.H/2
}

// actionKinds lists the kinds of got.
func actionKinds(got []Action) []ActionKind {
	kinds := make([]ActionKind, len(got))
	for i, a := range got {
		kinds[i] = a.Kind
	}
	return kinds
}

// TestImageZoomOpens checks what opens the full-window view: the header's
// button and a click on the fitted image's stage, but not a click at 100%,
// where the pointer drags (§9.11.4).
func TestImageZoomOpens(t *testing.T) {
	tx := locales.In("en")
	t.Run("button", func(t *testing.T) {
		tt, m, _ := zoomFixture(t, nil)
		if err := tt.Click(tx.ImageZoom()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if m.ZoomedImage() != "image-wide" || !tt.HasText(tx.ImageZoomHint()) {
			t.Fatalf("not open: %q %v", m.ZoomedImage(), tt.Texts())
		}
	})
	t.Run("stage", func(t *testing.T) {
		tt, m, _ := zoomFixture(t, nil)
		x, y := tabStage(t, tt)
		tt.ClickAt(x, y)
		tt.Frame()
		if m.ZoomedImage() != "image-wide" {
			t.Fatal("a click on the stage did not open it")
		}
	})
	t.Run("not at 100%", func(t *testing.T) {
		tt, m, _ := zoomFixture(t, nil)
		x, y := tabStage(t, tt)
		if err := tt.Click(tx.ImageActual()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		tt.ClickAt(x, y)
		tt.Frame()
		if m.ZoomedImage() != "" {
			t.Fatal("a click at 100% opened it")
		}
		tt.Press(x, y)
		tt.Move(x-120, y)
		tt.Move(x-200, y)
		tt.Release(x-200, y)
		tt.Frame()
		if m.ZoomedImage() != "" {
			t.Fatal("a drag at 100% opened it")
		}
		if im := m.Right.Tabs[len(m.Right.Tabs)-1].Image; im.pan.X >= 0 {
			t.Fatalf("the drag did not pan: %+v", im.pan)
		}
	})
}

// TestImageZoomCloses checks Esc, the close button, the backdrop and a click
// beside the image; the focus goes in as the view opens and back as it
// closes (§8 rule 6). A click on the image and a drag at 100% leave it open.
func TestImageZoomCloses(t *testing.T) {
	tx := locales.In("en")
	open := func(t *testing.T) (*ui.Tester, *Model) {
		tt, m, _ := zoomFixture(t, nil)
		if err := tt.Click(tx.ImageZoom()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if !tt.Focused(tx.ImageZoomClose()) {
			t.Fatal("the view did not take the focus")
		}
		return tt, m
	}
	closed := func(t *testing.T, tt *ui.Tester, m *Model) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if m.ZoomedImage() != "" || tt.HasText(tx.ImageZoomHint()) {
			t.Fatal("still open")
		}
		if !tt.Focused(tx.ImageZoom()) {
			t.Fatal("the focus did not come back")
		}
	}
	t.Run("escape", func(t *testing.T) {
		tt, m := open(t)
		tt.Key(0, ui.KeyEscape)
		closed(t, tt, m)
	})
	t.Run("button", func(t *testing.T) {
		tt, m := open(t)
		if err := tt.Click(tx.ImageZoomClose()); err != nil {
			t.Fatal(err)
		}
		closed(t, tt, m)
	})
	t.Run("backdrop", func(t *testing.T) {
		tt, m := open(t)
		tt.ClickAt(4, 400)
		closed(t, tt, m)
	})
	t.Run("beside the image", func(t *testing.T) {
		tt, m := open(t)
		tt.ClickAt(720, 100) // over the wide image, on the stage
		closed(t, tt, m)
	})
	t.Run("on the image", func(t *testing.T) {
		tt, m := open(t)
		tt.ClickAt(720, 450)
		tt.Frame()
		if m.ZoomedImage() == "" {
			t.Fatal("a click on the image closed it")
		}
	})
	t.Run("drag at 100%", func(t *testing.T) {
		tt, m := open(t)
		tt.ClickAt(zoomActual(t, tt))
		tt.Frame()
		tt.Frame()
		if !m.zoom.actual {
			t.Fatal("not at 100%")
		}
		tt.Press(720, 450)
		tt.Move(600, 450)
		tt.Move(400, 450)
		tt.Release(400, 450)
		tt.Frame()
		if m.ZoomedImage() == "" {
			t.Fatal("a drag closed it")
		}
		if m.zoom.pan.X >= 0 {
			t.Fatalf("the drag did not pan: %+v", m.zoom.pan)
		}
	})
}

// TestImageZoomActions checks the buttons and keys of the full-window view;
// its Fit and 100% are its own, the tab's stay.
func TestImageZoomActions(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := zoomFixture(t, func(m *Model) { m.ZoomImage("image-wide") })
	tt.Frame()
	if err := tt.Click(tx.ImageCopy()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(tx.FileDownload()); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Key(ui.Ctrl, ui.KeyS)
	tt.Frame()
	want := []ActionKind{DoImageCopy, DoFileDownload, DoImageCopy, DoFileDownload}
	if !slices.Equal(actionKinds(*got), want) {
		t.Fatalf("actions %v, want %v", actionKinds(*got), want)
	}
	for _, a := range *got {
		if a.Tab != "image-wide" {
			t.Fatalf("action for %q", a.Tab)
		}
	}
	if m.ZoomedImage() == "" {
		t.Fatal("copying or downloading closed the view")
	}
	// Showing it in the file browser is in the tab's island, behind the view.
	// The tab's header has that button too: the view's is left of its Close.
	r, ok := tt.Find(tx.ImageZoomClose())
	if !ok {
		t.Fatal("no Close")
	}
	tt.ClickAt(r.X-r.W/2, r.Y+r.H/2)
	tt.Frame()
	if m.ZoomedImage() != "" || (*got)[len(*got)-1].Kind != DoFileReveal {
		t.Fatalf("reveal: %q %v", m.ZoomedImage(), actionKinds(*got))
	}
	// 100% here leaves the tab at Fit, and each open starts fitted.
	m.ZoomImage("image-wide")
	tt.Frame()
	tt.Frame()
	tt.ClickAt(zoomActual(t, tt))
	tt.Frame()
	im := m.Right.Tabs[m.Right.Chosen].Image
	if !m.zoom.actual || im.Actual {
		t.Fatalf("view %v, tab %v", m.zoom.actual, im.Actual)
	}
	m.ZoomImage("image-wide")
	if m.zoom.actual {
		t.Fatal("did not start fitted")
	}
}

// TestImageMenu checks the image's menu in its tab, at Fit and at 100%, and
// in the full-window view (§9.16).
func TestImageMenu(t *testing.T) {
	tx := locales.In("en")
	for _, actual := range []bool{false, true} {
		tt, m, got := zoomFixture(t, func(m *Model) { m.Right.Tabs[len(m.Right.Tabs)-1].Image.Actual = actual })
		tt.Frame()
		x, y := tabStage(t, tt)
		tt.RightClickAt(x, y)
		tt.Frame()
		tt.Frame()
		if err := tt.Click(tx.FileDownload()); err != nil {
			t.Fatalf("actual=%v: %v in %v", actual, err, tt.Texts())
		}
		tt.Frame()
		if !slices.Equal(actionKinds(*got), []ActionKind{DoFileDownload}) || m.ZoomedImage() != "" {
			t.Fatalf("actual=%v: %v", actual, actionKinds(*got))
		}
	}
	for _, actual := range []bool{false, true} {
		tt, m, got := zoomFixture(t, func(m *Model) {
			m.ZoomImage("image-wide")
			m.zoom.actual = actual
		})
		tt.Frame()
		tt.RightClickAt(720, 450)
		tt.Frame()
		tt.Frame()
		if m.ZoomedImage() == "" {
			t.Fatalf("actual=%v: the secondary click closed the view", actual)
		}
		r, ok := tt.Find("Ctrl+C")
		if !ok {
			t.Fatalf("actual=%v: no menu with its keys: %v", actual, tt.Texts())
		}
		tt.ClickAt(r.X, r.Y+r.H/2)
		tt.Frame()
		if !slices.Equal(actionKinds(*got), []ActionKind{DoImageCopy}) || m.ZoomedImage() == "" {
			t.Fatalf("actual=%v: menu: %v %q", actual, actionKinds(*got), m.ZoomedImage())
		}
		// Esc closes the menu on top, and only then the view.
		tt.RightClickAt(720, 450)
		tt.Frame()
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Frame()
		if _, ok := tt.Find("Ctrl+C"); ok || m.ZoomedImage() == "" {
			t.Fatalf("actual=%v: Esc with the menu open: %q", actual, m.ZoomedImage())
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if m.ZoomedImage() != "" {
			t.Fatalf("actual=%v: Esc did not close the view", actual)
		}
	}
}

// TestImageZoomFollowsTab checks that the view loads with its tab, closes
// when the image cannot show, which the tab says, and when the tab closes.
func TestImageZoomFollowsTab(t *testing.T) {
	tx := locales.In("en")
	loading := func(m *Model) {
		im := m.Right.Tabs[len(m.Right.Tabs)-1].Image
		im.State, im.Bitmap = FileLoading, nil
		m.ZoomImage("image-wide")
	}
	t.Run("loads", func(t *testing.T) {
		tt, m, _ := zoomFixture(t, loading)
		tt.Frame()
		if !tt.HasText(tx.FileLoading()) || !tt.Focused(tx.ImageZoomClose()) || tt.HasText(tx.ImageCopy()) {
			t.Fatalf("while loading: %v", tt.Texts())
		}
		bmp, err := ui.DecodeBitmap(testPNG(t, 2560, 1080))
		if err != nil {
			t.Fatal(err)
		}
		im := m.Right.Tabs[len(m.Right.Tabs)-1].Image
		im.State, im.Bitmap = FileLoaded, bmp
		tt.Frame()
		tt.Frame()
		if !tt.HasText(tx.ImageCopy()) || m.ZoomedImage() == "" || !tt.Focused(tx.ImageZoomClose()) {
			t.Fatalf("loaded: %v", tt.Texts())
		}
	})
	t.Run("too large", func(t *testing.T) {
		tt, m, _ := zoomFixture(t, loading)
		m.Right.Tabs[len(m.Right.Tabs)-1].Image.State = FileTooLarge
		tt.Frame()
		tt.Frame()
		if m.ZoomedImage() != "" || !tt.HasText(tx.ImageTooLarge("81.6 KB")[:9]) {
			t.Fatalf("too large: %q %v", m.ZoomedImage(), tt.Texts())
		}
	})
	t.Run("tab closes", func(t *testing.T) {
		tt, m, _ := zoomFixture(t, func(m *Model) { m.ZoomImage("image-wide") })
		m.Right.Tabs = m.Right.Tabs[:len(m.Right.Tabs)-1]
		m.Right.Chosen = 0
		tt.Frame()
		tt.Frame()
		if m.ZoomedImage() != "" {
			t.Fatal("still open without its tab")
		}
	})
}

// TestAutoZoomFirstPick checks the setting on the tabs an agent opened: they
// stay in the background until the user first picks one, which enlarges it,
// and only once; with the setting off, never (§9.11.4).
func TestAutoZoomFirstPick(t *testing.T) {
	for _, on := range []bool{true, false} {
		tt, m, _ := zoomFixture(t, func(m *Model) {
			m.Settings.AutoZoomImage = on
			tb := &m.Right.Tabs[len(m.Right.Tabs)-1]
			tb.Agent = true
			m.Right.Chosen = 0
		})
		tt.Frame()
		if m.ZoomedImage() != "" {
			t.Fatal("an agent's tab enlarged by itself")
		}
		if err := tt.Click("dashboard.png"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if (m.ZoomedImage() != "") != on {
			t.Fatalf("on=%v: picked: %q", on, m.ZoomedImage())
		}
		if !m.Right.Tabs[m.Right.Chosen].Image.Seen {
			t.Fatal("not marked seen")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		tt.Frame()
		first := m.Right.Tabs[0].Title
		if err := tt.Click(first); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("dashboard.png"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if m.ZoomedImage() != "" {
			t.Fatal("picking the tab again enlarged it")
		}
	}
}

// TestImageZoomRequests checks that a request coming in while the view shows
// takes nothing: the focus and the view stay, and the view says it waits;
// a click on that closes the view for its card (§8 rule 1).
func TestImageZoomRequests(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := zoomFixture(t, func(m *Model) { m.ZoomImage("image-wide") })
	tt.Frame()
	if tt.HasText(tx.DrawerPending(1)) {
		t.Fatal("a chip without a request")
	}
	if !tt.Focused(tx.ImageZoomClose()) {
		t.Fatal("not focused")
	}
	m.Pending = []Request{tunnelRequest("en", time.Now())}
	tt.Frame()
	tt.Frame()
	if m.ZoomedImage() == "" || !tt.Focused(tx.ImageZoomClose()) {
		t.Fatal("the request took over")
	}
	if err := tt.Click(tx.DrawerPending(1)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.ZoomedImage() != "" || !tt.HasText(tx.CardAllow()) {
		t.Fatalf("no card after the chip: %q %v", m.ZoomedImage(), tt.Texts())
	}
}

// TestImageZoomSmallest checks that the header's actions stay in the window at
// its smallest (960×600), in the language whose words run longest, and clear
// of the title bar.
func TestImageZoomSmallest(t *testing.T) {
	env := uitest.Env{Locale: "en-XA"}
	tx := locales.In(env.Locale)
	var m *Model
	var tok *theme.Tokens
	tt := uitest.New(t, env, 960, 600, func(c *ui.Context, tk *theme.Tokens) {
		tok = tk
		if m == nil {
			m = wideImageModel(t, "en-XA", c.Now())
			m.Pending = []Request{tunnelRequest("en-XA", c.Now())}
			m.ZoomImage("image-wide")
		}
		Window(c, m)
	})
	tt.Frame()
	tt.Frame()
	copyButton, ok := tt.Find(tx.ImageCopy())
	if !ok {
		t.Fatalf("no Copy image: %v", tt.Texts())
	}
	closer, ok := tt.Find(tx.ImageZoomClose())
	if !ok {
		t.Fatal("no Close")
	}
	if closer.X+closer.W > 960 || closer.X <= copyButton.X || copyButton.X < 0 {
		t.Fatalf("the header overflows: copy %+v, close %+v", copyButton, closer)
	}
	// The window's own buttons lie over the title bar: nothing of the view's
	// may be under them, least of all its Close beside the window's.
	if closer.Y < tok.Layout.TitleBar || copyButton.Y < tok.Layout.TitleBar {
		t.Fatalf("the header lies under the title bar: copy %+v, close %+v", copyButton, closer)
	}
}

// TestToastOverImageZoom checks that a download's toast shows over the view
// and its action answers: the view is modal, the toasts are not behind it.
func TestToastOverImageZoom(t *testing.T) {
	tx := locales.In("en")
	tt, m, got := zoomFixture(t, func(m *Model) { m.ZoomImage("image-wide") })
	tt.Frame()
	m.Notices = append(m.Notices, Notice{Level: NoticeInfo, Text: NoticeDownloaded, Arg: `C:\Users\dev\Downloads\dashboard.png`, Key: "d1"})
	tt.Frame()
	tt.Frame()
	if err := tt.Click(tx.NoticeShowInFolder()); err != nil {
		t.Fatalf("%v in %v", err, tt.Texts())
	}
	tt.Frame()
	if !slices.Equal(actionKinds(*got), []ActionKind{DoRevealDownload}) || m.ZoomedImage() == "" {
		t.Fatalf("toast action: %v %q", actionKinds(*got), m.ZoomedImage())
	}
}
