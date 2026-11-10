package view

import (
	"path"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// imageZoomState is the full-window image view (§9.11.4). It shows the
// image of tab, fitted as it opens whatever the tab shows.
type imageZoomState struct {
	open, wasOpen bool
	tab           string
	actual        bool
	pan           ui.Point
}

// zoomKey keys the full-window view's overlay while it shows (AGENTS.md,
// overlays).
type zoomKey struct{}

// ZoomImage shows the image of the shown session's tab id over the window.
// It takes the focus (§8 rule 6): only for what the user asked for, never
// for what an agent did (AGENTS.md invariant 4).
func (m *Model) ZoomImage(id string) {
	m.zoom.open, m.zoom.tab = true, id
	m.zoom.actual, m.zoom.pan = false, ui.Point{}
}

// ZoomedImage is the tab the full-window view shows, "" while it is closed.
func (m *Model) ZoomedImage() string {
	if m.zoom.open {
		return m.zoom.tab
	}
	return ""
}

// PickedTab tells the view the user picked tb, which shows now: the first
// time it does, an image goes to the full-window view when AutoZoomImage is
// on. That is the tabs agents opened, which never show by themselves (§8
// rule 7); the images the user opens go there as they open.
func (m *Model) PickedTab(tb RightTab) {
	if tb.Image != nil && !tb.Image.Seen && m.Settings.AutoZoomImage {
		m.ZoomImage(tb.ID)
	}
}

// imageZoom shows the full-window view while it is open (§9.11.4): the
// image with its header, its actions and its caption in a panel filling the
// window, over the Scrim, on DialogBase, which gives the focus back as it
// closes. It closes with its tab, and when the image cannot show, which the
// tab says.
func imageZoom(c *ui.Context, t *theme.Tokens, m *Model) {
	st := &m.zoom
	var im *Image
	if st.open {
		if i := m.tabIndex(st.tab); i >= 0 {
			im = m.Right.Tabs[i].Image
		}
		if im == nil || im.State != FileLoading && (im.State != FileLoaded || im.Bitmap == nil) {
			st.open = false
		}
	}
	opening := st.open && !st.wasOpen
	dc := c
	if st.open {
		dc = c.Key(zoomKey{})
	}
	var closer ui.Element
	ui.DialogBase(dc, &st.open, func(backdrop, panel ui.Element) {
		// Under the title bar: the window's own buttons lie over everything
		// there, and a click meant for the view's Close would close the window.
		backdrop.Background(t.Color.Scrim).Transition(t.Motion.Fade()).
			Padding(t.Layout.TitleBar, theme.Space(4), theme.Space(4), theme.Space(4))
		t.Elevation.Pop.Apply(panel.Fill().Radius(t.Radius.Xl).Background(t.Color.Overlay)).Clip().
			Padding(0, 0, theme.Space(1), 0).Label(textsafe.Line(path.Base(im.Path), 80))
		panel.Children(func() { closer = imageZoomBody(c, t, m, backdrop, im) })
	})
	if opening && st.open && closer.Valid() {
		// After DialogBase noted the focus it came with, to give it back
		// (§8 rule 6). The focus must leave the terminal: Ctrl+C is the
		// view's here, and an interrupt there.
		closer.Focus()
	}
	st.wasOpen = st.open
}

// imageZoomBody builds the full-window view's content, and returns its close
// button.
func imageZoomBody(c *ui.Context, t *theme.Tokens, m *Model, backdrop ui.Element, im *Image) ui.Element {
	tx := locales.In(c.Locale())
	st := &m.zoom
	id := st.tab
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id, Path: im.Path}) }
	shown := im.State == FileLoaded && im.Bitmap != nil
	if shown && backdrop.OverlayShortcut(ui.Ctrl, ui.KeyC) {
		act(DoImageCopy)
	}
	if backdrop.OverlayShortcut(ui.Ctrl, ui.KeyS) {
		act(DoFileDownload)
	}
	var closer ui.Element
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(4)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Children(func() {
		headPath(c, t, im.Path, im.Root, "")
		// What comes and goes lies in a row of its own, always there: the
		// buttons after it keep their identity, the focus with it, as a
		// request comes or the image loads (AGENTS.md, elements without keys).
		ui.Row(c).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
			zoomPending(c, t, m, &st.open)
			if shown {
				if imageModes(c, tx, &st.actual) {
					st.pan = ui.Point{}
				}
				if widget.Button(c, widget.Ghost, tx.ImageCopy(), widget.Icon(icons.ClipboardCopy)).Clicked() {
					act(DoImageCopy)
				}
			}
		})
		if widget.Button(c, widget.Ghost, tx.FileDownload(), widget.Icon(icons.Download)).Clicked() {
			act(DoFileDownload)
		}
		if widget.IconButton(c, icons.Copy, tx.FileCopyPath()).Clicked() {
			c.WriteClipboard(im.Path)
		}
		if widget.IconButton(c, icons.FolderSearch, tx.FileReveal()).Clicked() {
			st.open = false
			act(DoFileReveal)
		}
		closer = widget.IconButton(c, icons.X, tx.ImageZoomClose())
		if closer.Clicked() {
			st.open = false
		}
	})
	if !shown {
		ui.Box(c.Key("loading")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
			Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Center().Children(func() {
			text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
		})
		return closer
	}
	imageChange(c, t, tx, im, act)
	stage, img, zoom := imageStage(c, t, im, st.actual, &st.pan)
	// A click off the image closes the view, as one on the backdrop does.
	if stage.Clicked() {
		w, h := im.Bitmap.Size()
		x, y, _ := stage.PointerPosition()
		if b := stage.Bounds(); !inRect(zoomedImage(ui.Rect{W: b.W, H: b.H}, w, h, st.actual, st.pan), x, y) {
			st.open = false
		}
	}
	imageMenu(c, stage, m, id, im, true)
	if img.Valid() {
		imageMenu(c, img, m, id, im, true)
	}
	ui.Row(c).Height(28).Shrink(0).Padding(0, theme.Space(4)).AlignItems(ui.Center).Children(func() {
		imageCaption(c, t, tx, im, zoom)
		grow(c)
		text(c, tx.ImageZoomHint(), t.Type.Caption, t.Color.TextMuted).Shrink(0)
	})
	return closer
}

// zoomPending says how many requests wait behind a full-window view, which
// hides their cards, and closes it, *open, for them to show. It takes
// nothing from the user as one comes (§8 rule 1).
func zoomPending(c *ui.Context, t *theme.Tokens, m *Model, open *bool) {
	n := 0
	for _, r := range m.Pending {
		if !r.Expired {
			n++
		}
	}
	if n == 0 {
		return
	}
	tx := locales.In(c.Locale())
	st, ch := t.Chip.NewPort, t.Chip
	b := ui.ButtonBase(c).Height(ch.Height).Shrink(0).Padding(0, theme.Space(2)).Margin(0, theme.Space(2)).
		AlignItems(ui.Center).Radius(ch.Radius).Background(st.Background).TextColor(st.Text).Label(tx.DrawerPending(n))
	if b.Clicked() {
		*open = false
	}
	b.Children(func() { text(c, tx.DrawerPending(n), t.Type.Caption, st.Text) })
}

// zoomedImage is where the image of w×h pixels lies in a stage at r: fitted,
// or at 100%, centered and dragged by pan.
func zoomedImage(r ui.Rect, w, h int, actual bool, pan ui.Point) ui.Rect {
	if !actual {
		return fittedImage(r, w, h)
	}
	dw, dh := float32(w), float32(h)
	return ui.Rect{X: r.X + (r.W-dw)/2 + pan.X, Y: r.Y + (r.H-dh)/2 + pan.Y, W: dw, H: dh}
}

// inRect reports whether (x, y) lies in r.
func inRect(r ui.Rect, x, y float32) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}
