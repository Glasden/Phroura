package view

import (
	"path"
	"slices"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// imageZoomState is the full-window image view (§9.11.4): one view, for the
// image of a tab of the right pane, for the images a segment of a Chat read
// (ADR-0039) or a message of the user's carries, and for the images attached in
// a Chat's box (ADR-0041). It shows one of them at a time, the others a key or a
// click on a side away. It belongs to the window, and opens fitted.
type imageZoomState struct {
	open, wasOpen bool
	// tab is the shown session's image tab it shows, "" when it shows a Chat's.
	tab string
	// refs are the images of a segment or a message of session's Chat it shows,
	// or attach the IDs of the images attached in its box; index is the one it
	// shows now.
	session string
	// pane is the record of session's whose images refs are: its conversation's,
	// or that of a subagent its subagents tab showed then.
	pane   *ChatPane
	refs   []chatImageRef
	attach []int
	index  int
	actual bool
	pan    ui.Point
	// held is the session whose record decodes an image whole for the view, in
	// its subagents tab heldTab if that is not "", full the image the view last
	// asked it for: held lets go of it as the view closes or shows something else.
	held, heldTab string
	full          ChatImageKey
}

// zoomKey keys the full-window view's overlay while it shows (AGENTS.md,
// overlays).
type zoomKey struct{}

// ZoomImage shows the image of the shown session's tab id over the window.
// It takes the focus (§8 rule 6): only for what the user asked for, never
// for what an agent did (AGENTS.md invariant 4).
func (m *Model) ZoomImage(id string) {
	m.showZoom(imageZoomState{tab: id})
}

// openChatZoom shows image i of refs, the images of a segment of p, a record of
// name's, over the window. It takes the focus as ZoomImage does: only the user opens
// it, never an agent (AGENTS.md invariant 4).
func (m *Model) openChatZoom(name string, p *ChatPane, refs []chatImageRef, i int) {
	m.showZoom(imageZoomState{session: name, pane: p, refs: slices.Clone(refs), index: i})
}

// openAttachZoom shows the image attached as id in name's Chat's box over the
// window, its other images attached a key away. It takes the focus as
// ZoomImage does: only the user opens it.
func (m *Model) openAttachZoom(name string, p *ChatPane, id int) {
	var ids []int
	for _, a := range p.Attachments {
		if a.Image && a.Thumb != nil {
			ids = append(ids, a.ID)
		}
	}
	if i := slices.Index(ids, id); i >= 0 {
		m.showZoom(imageZoomState{session: name, attach: ids, index: i})
	}
}

// showZoom opens the view on z, fitted. What the view noted across frames
// stays: whether it showed, which the focus goes in by, and the whole image it
// holds, which it lets go of itself.
func (m *Model) showZoom(z imageZoomState) {
	z.open, z.wasOpen, z.held, z.heldTab, z.full = true, m.zoom.wasOpen, m.zoom.held, m.zoom.heldTab, m.zoom.full
	m.zoom = z
}

// zoomCount is how many images the view goes through: a segment's or a
// message's, or those attached; a tab's is one.
func (st *imageZoomState) zoomCount() int {
	if st.attach != nil {
		return len(st.attach)
	}
	return len(st.refs)
}

// ZoomedImage is the tab the full-window view shows, "" while it is closed or
// shows a Chat's image.
func (m *Model) ZoomedImage() string {
	if m.zoom.open {
		return m.zoom.tab
	}
	return ""
}

// ChatZoomed is the Chat's image the full-window view shows, for tests; ok is
// false while it is closed or shows a tab's.
func (m *Model) ChatZoomed() (session string, key ChatImageKey, ok bool) {
	st := &m.zoom
	if !st.open || st.tab != "" || st.attach != nil || st.index < 0 || st.index >= len(st.refs) {
		return "", ChatImageKey{}, false
	}
	return st.session, st.refs[st.index].key, true
}

// AttachZoomed is the attachment the full-window view shows, for tests; ok is
// false while it is closed or shows something else.
func (m *Model) AttachZoomed() (session string, id int, ok bool) {
	st := &m.zoom
	if !st.open || st.attach == nil || st.index < 0 || st.index >= len(st.attach) {
		return "", 0, false
	}
	return st.session, st.attach[st.index], true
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

// zoomShown is what the full-window view shows in a frame, wherever the image
// comes from.
type zoomShown struct {
	// path is the image's path, from root, "" when a Chat doesn't know it; name
	// is what the view calls the image.
	path, root, name string
	// im is the image as the stage paints it, nil while it does not show, and
	// wait what stands for it meanwhile.
	im   *Image
	wait string
	// file is the tab's image, whose file can be downloaded, shown in the file
	// browser, and change; nil for a Chat's, whose bytes come from the record and
	// whose file may be gone (ADR-0039).
	file *Image
	// copy puts the image shown on the clipboard.
	copy func()
}

// attachShows is what the view shows of an image attached in a Chat's box: the
// bitmap its card shows, decoded whole on this machine. ok is false once it is
// gone from the box, or has no bitmap.
func (m *Model) attachShows() (z zoomShown, ok bool) {
	st := &m.zoom
	p := m.Chats[st.session]
	if p == nil || st.index < 0 || st.index >= len(st.attach) {
		return z, false
	}
	name, id := st.session, st.attach[st.index]
	i := slices.IndexFunc(p.Attachments, func(a ChatAttachment) bool { return a.ID == id })
	if i < 0 || p.Attachments[i].Thumb == nil {
		return z, false
	}
	a := p.Attachments[i]
	w, h := a.Thumb.Size()
	return zoomShown{name: textsafe.Line(a.Name, chatAttachNameMost),
		im:   &Image{State: FileLoaded, Bitmap: a.Thumb, Format: a.Format, Size: a.Size, Width: w, Height: h},
		copy: func() { m.do(Action{Kind: DoChatAttachCopy, Session: name, Item: id}) }}, true
}

// zoomShows is what the view shows: ok is false when nothing can show any more,
// its tab or its Chat gone, or the tab's image unable to show, which the tab
// says. It asks for a Chat's image as it comes to show, and for it whole.
func (m *Model) zoomShows(tx locales.Messages) (z zoomShown, ok bool) {
	st := &m.zoom
	if st.tab != "" {
		i := m.tabIndex(st.tab)
		if i < 0 {
			return z, false
		}
		im := m.Right.Tabs[i].Image
		if im == nil || im.State != FileLoading && (im.State != FileLoaded || im.Bitmap == nil) {
			return z, false
		}
		id := st.tab
		z = zoomShown{path: im.Path, root: im.Root, name: textsafe.Line(path.Base(im.Path), 80), wait: tx.FileLoading(), file: im,
			copy: func() { m.do(Action{Kind: DoImageCopy, Tab: id, Path: im.Path}) }}
		if im.State == FileLoaded {
			z.im = im
		}
		return z, true
	}
	if st.attach != nil {
		return m.attachShows()
	}
	p := st.pane
	if !m.chatPaneHeld(st.session, p) || st.index < 0 || st.index >= len(st.refs) {
		return z, false
	}
	name, r, tab := st.session, st.refs[st.index], p.InTab
	k := r.key
	z = zoomShown{name: chatShotName(tx, p, r), wait: tx.ChatZoomLoading(),
		copy: func() { m.do(Action{Kind: DoChatImageCopy, Session: name, Tab: tab, Image: &k}) }}
	if r.label != "" {
		z.path = chatShotName(tx, p, r)
		z.name = path.Base(z.path)
	}
	switch im := p.Images[k]; {
	case im == nil:
		m.do(Action{Kind: DoChatImage, Session: name, Tab: tab, Image: &k})
	case im.State == ChatImageFailed:
		z.wait = tx.ChatShotFailed()
	case im.State != ChatImageReady:
	case im.Full != nil:
		z.im = &Image{State: FileLoaded, Bitmap: im.Full, Format: im.Format, Size: im.Size, Width: im.Width, Height: im.Height}
	case st.held != name || st.heldTab != tab || st.full != k:
		if st.held != "" && (st.held != name || st.heldTab != tab) {
			m.do(Action{Kind: DoChatImageFull, Session: st.held, Tab: st.heldTab})
		}
		st.held, st.heldTab, st.full = name, tab, k
		m.do(Action{Kind: DoChatImageFull, Session: name, Tab: tab, Image: &k})
	}
	return z, true
}

// imageZoom shows the full-window view while it is open (§9.11.4): the
// image with its header, its actions and its caption in a panel filling the
// window, over the Scrim, on DialogBase, which gives the focus back as it
// closes. It closes when what it shows is gone (zoomShows), and lets go of a
// Chat's whole image as it closes.
func imageZoom(c *ui.Context, t *theme.Tokens, m *Model) {
	st := &m.zoom
	var z zoomShown
	if st.open {
		z, st.open = m.zoomShows(locales.In(c.Locale()))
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
			Padding(0, 0, theme.Space(1), 0).Label(z.name)
		panel.Children(func() { closer = imageZoomBody(c, t, m, backdrop, z) })
	})
	if opening && st.open && closer.Valid() {
		// After DialogBase noted the focus it came with, to give it back
		// (§8 rule 6). The focus must leave the terminal: Ctrl+C is the
		// view's here, and an interrupt there.
		closer.Focus()
	}
	if st.held != "" && (!st.open || st.tab != "" || st.held != st.session || st.pane == nil || st.heldTab != st.pane.InTab) {
		m.do(Action{Kind: DoChatImageFull, Session: st.held, Tab: st.heldTab})
		st.held, st.heldTab = "", ""
	}
	st.wasOpen = st.open
}

// imageZoomBody builds the full-window view's content, and returns its close
// button.
func imageZoomBody(c *ui.Context, t *theme.Tokens, m *Model, backdrop ui.Element, z zoomShown) ui.Element {
	tx := locales.In(c.Locale())
	st := &m.zoom
	n := st.zoomCount()
	step := func(i int) {
		if i >= 0 && i < n && i != st.index {
			st.index, st.pan = i, ui.Point{}
		}
	}
	if n > 1 && backdrop.OverlayShortcut(0, ui.KeyLeft) {
		step(st.index - 1)
	}
	if n > 1 && backdrop.OverlayShortcut(0, ui.KeyRight) {
		step(st.index + 1)
	}
	file, shown := z.file, z.im != nil
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: st.tab, Path: file.Path}) }
	if shown && backdrop.OverlayShortcut(ui.Ctrl, ui.KeyC) {
		z.copy()
	}
	if file != nil && backdrop.OverlayShortcut(ui.Ctrl, ui.KeyS) {
		act(DoFileDownload)
	}
	var closer ui.Element
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(4)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Children(func() {
		if z.path != "" {
			headPath(c, t, z.path, z.root, "").Tooltip(textsafe.Line(z.path, chatShotLabelMost))
		} else {
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
				text(c, z.name, t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(1).MinWidth(0)
			})
		}
		// What comes and goes lies in a row of its own, always there, and the
		// close button is keyed: the buttons keep their identity, the focus with
		// it, as a request comes or the image loads (AGENTS.md, elements without
		// keys).
		ui.Row(c).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
			zoomPending(c, t, m, &st.open)
			if n > 1 {
				if widget.IconButton(c, icons.ChevronLeft, tx.ChatZoomPrevious(), widget.Disabled(st.index == 0)).Clicked() {
					step(st.index - 1)
				}
				text(c, tx.ChatZoomCount(i18n.FormatNumber(c.Locale(), st.index+1, i18n.NumberOptions{}), i18n.FormatNumber(c.Locale(), n, i18n.NumberOptions{})), t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
				if widget.IconButton(c, icons.ChevronRight, tx.ChatZoomNext(), widget.Disabled(st.index == n-1)).Clicked() {
					step(st.index + 1)
				}
			}
			if shown {
				if imageModes(c, tx, &st.actual) {
					st.pan = ui.Point{}
				}
				if widget.Button(c, widget.Ghost, tx.ImageCopy(), widget.Icon(icons.ClipboardCopy)).Clicked() {
					z.copy()
				}
			}
		})
		if file != nil {
			if widget.Button(c, widget.Ghost, tx.FileDownload(), widget.Icon(icons.Download)).Clicked() {
				act(DoFileDownload)
			}
			if widget.IconButton(c, icons.Copy, tx.FileCopyPath()).Clicked() {
				c.WriteClipboard(file.Path)
			}
			if widget.IconButton(c, icons.FolderSearch, tx.FileReveal()).Clicked() {
				st.open = false
				act(DoFileReveal)
			}
		}
		closer = widget.IconButton(c.Key("zoom-close"), icons.X, tx.ImageZoomClose())
		if closer.Clicked() {
			st.open = false
		}
	})
	if shown && file != nil {
		imageChange(c, t, tx, file, act)
	}
	// The stage, and the buttons at its sides over it, which show while the
	// pointer is over either.
	view := ui.Column(c.Key("zoom-view")).Grow(1).Shrink(1).MinHeight(0)
	near := view.Hovered()
	var stage, img ui.Element
	zoom := 100
	view.Children(func() {
		if shown {
			stage, img, zoom = imageStage(c, t, z.im, st.actual, &st.pan)
		} else {
			ui.Box(c.Key("loading")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
				Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Center().Children(func() {
				text(c, z.wait, t.Type.Small, t.Color.TextMuted)
			})
		}
		if n > 1 {
			zoomSides(c, t, tx, near, st.index, n, step)
		}
	})
	if !shown {
		return closer
	}
	// A click off the image closes the view, as one on the backdrop does.
	if stage.Clicked() {
		w, h := z.im.Bitmap.Size()
		x, y, _ := stage.PointerPosition()
		if b := stage.Bounds(); !inRect(zoomedImage(ui.Rect{W: b.W, H: b.H}, w, h, st.actual, st.pan), x, y) {
			st.open = false
		}
	}
	if file != nil {
		imageMenu(c, stage, m, st.tab, file, true)
		if img.Valid() {
			imageMenu(c, img, m, st.tab, file, true)
		}
	}
	hint := tx.ImageZoomHint()
	switch {
	case file != nil:
	case n > 1:
		hint = tx.ChatZoomHint()
	default:
		hint = tx.ChatZoomHintOne()
	}
	ui.Row(c).Height(28).Shrink(0).Padding(0, theme.Space(4)).AlignItems(ui.Center).Children(func() {
		imageCaption(c, t, tx, z.im, zoom)
		grow(c)
		text(c, hint, t.Type.Caption, t.Color.TextMuted).Shrink(0)
	})
	return closer
}

// zoomSides are the buttons over the sides of the view going to the image
// before and after image index of n. They show while the pointer is over the
// view, near, fading in and out, the one past an end not at all, and take no
// focus and no place in Tab's order: the arrow keys and the header's buttons
// are the keyboard's way.
func zoomSides(c *ui.Context, t *theme.Tokens, tx locales.Messages, near bool, index, n int, step func(int)) {
	d := t.Height.Control + t.Space(3)
	inset := t.Space(2.5) + t.Space(3)
	reveal := ui.ElementTransition{Duration: t.Motion.Fast.Duration, Ease: t.Motion.Fast.Ease, Enter: &ui.Motion{}, Exit: &ui.Motion{}}
	side := func(key string, to int, glyph icons.Name, label string) {
		if !near || to < 0 || to >= n {
			return
		}
		edge := ui.Column(c.Key(key)).Absolute().Top(0).Bottom(0).Justify(ui.Center).PassThrough().Transition(reveal)
		if to < index {
			edge.Left(inset)
		} else {
			edge.Right(inset)
		}
		edge.Children(func() {
			// On Overlay, ringed, to show on any image; StateHover is a tint,
			// which in place of Overlay would let the image show through. No
			// tooltip: the pointer rests on the button between clicks, and Esc
			// would close the tooltip, not the view.
			b := ui.Box(c).Size(d, d).Radius(t.Radius.Pill).Background(t.Color.Overlay).Border(1, t.Color.Border).
				Center().Cursor(ui.CursorPointer).Label(label)
			t.Elevation.Pop.Apply(b)
			hover, fg := ui.Transparent, t.Color.TextSecondary
			if b.Hovered() {
				hover, fg = t.Color.StateHover, t.Color.Text
			}
			b.Children(func() {
				ui.Box(c).Absolute().Fill().Radius(t.Radius.Pill).Background(hover).Transition(t.Motion.Colors()).PassThrough()
				icon(c, glyph, t.Icon.Large, fg)
			})
			if b.Clicked() {
				step(to)
			}
		})
	}
	side("zoom-previous", index-1, icons.ChevronLeft, tx.ChatZoomPrevious())
	side("zoom-next", index+1, icons.ChevronRight, tx.ChatZoomNext())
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
	st, ch := t.Chip.Pending, t.Chip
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
