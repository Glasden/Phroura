package view

import (
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatZoomState is the full-window view of the images a segment of a Chat
// read (ADR-0039), as the right pane's images have theirs (§9.11.4): one at a
// time, the segment's others a key away. It belongs to the window, not to the
// Chat, and reads in the window's tokens.
type chatZoomState struct {
	open, wasOpen bool
	session       string
	refs          []chatImageRef
	index         int
	actual        bool
	pan           ui.Point
	// full is the image the view last asked the app to decode whole, asked
	// whether it did since the view opened.
	full  ChatImageKey
	asked bool
}

// chatZoomKey keys the view's overlay while it shows (AGENTS.md, overlays).
type chatZoomKey struct{}

// openChatZoom shows image i of refs, the images of a segment of name's Chat,
// over the window. It takes the focus (§8 rule 6): only the user opens it,
// never an agent (AGENTS.md invariant 4).
func (m *Model) openChatZoom(name string, refs []chatImageRef, i int) {
	m.chatZoom = chatZoomState{open: true, session: name, refs: slices.Clone(refs), index: i}
}

// ChatZoomed is the image the full-window view of a Chat's images shows, for
// tests; ok is false while it is closed.
func (m *Model) ChatZoomed() (session string, key ChatImageKey, ok bool) {
	st := &m.chatZoom
	if !st.open || st.index < 0 || st.index >= len(st.refs) {
		return "", ChatImageKey{}, false
	}
	return st.session, st.refs[st.index].key, true
}

// chatImageZoom shows the full-window view while it is open: the image with
// its header and caption in a panel filling the window, over the Scrim, on
// DialogBase, which gives the focus back as it closes. It closes with its
// Chat. It asks the app for the image whole as it shows, and lets go of it
// as it closes.
func chatImageZoom(c *ui.Context, t *theme.Tokens, m *Model) {
	st := &m.chatZoom
	var p *ChatPane
	var im *ChatImage
	var r chatImageRef
	if st.open {
		p = m.Chats[st.session]
		if p == nil || st.index < 0 || st.index >= len(st.refs) {
			st.open = false
		} else {
			r = st.refs[st.index]
			k := r.key
			switch im = p.Images[k]; {
			case im == nil:
				m.do(Action{Kind: DoChatImage, Session: st.session, Image: &k})
			case im.State == ChatImageReady && im.Full == nil && (!st.asked || st.full != k):
				st.full, st.asked = k, true
				m.do(Action{Kind: DoChatImageFull, Session: st.session, Image: &k})
			}
		}
	}
	opening := st.open && !st.wasOpen
	dc := c
	if st.open {
		dc = c.Key(chatZoomKey{})
	}
	var closer ui.Element
	ui.DialogBase(dc, &st.open, func(backdrop, panel ui.Element) {
		// Under the title bar, as the right pane's view: the window's own buttons
		// lie over everything there.
		backdrop.Background(t.Color.Scrim).Transition(t.Motion.Fade()).
			Padding(t.Layout.TitleBar, theme.Space(4), theme.Space(4), theme.Space(4))
		t.Elevation.Pop.Apply(panel.Fill().Radius(t.Radius.Xl).Background(t.Color.Overlay)).Clip().
			Padding(0, 0, theme.Space(1), 0).Label(chatZoomTitle(locales.In(c.Locale()), p, r))
		panel.Children(func() { closer = chatZoomBody(c, t, m, backdrop, p, im, r) })
	})
	if opening && st.open && closer.Valid() {
		closer.Focus()
	}
	if st.wasOpen && !st.open {
		m.do(Action{Kind: DoChatImageFull, Session: st.session})
	}
	st.wasOpen = st.open
}

// chatZoomTitle is what the view calls the image: its file's name, or what any
// image the agent read is.
func chatZoomTitle(tx locales.Messages, p *ChatPane, r chatImageRef) string {
	if r.label == "" || p == nil {
		return tx.ChatShotLabel()
	}
	return path.Base(chatShotName(tx, p, r))
}

// chatZoomBody builds the view's content and returns its close button.
func chatZoomBody(c *ui.Context, t *theme.Tokens, m *Model, backdrop ui.Element, p *ChatPane, im *ChatImage, r chatImageRef) ui.Element {
	tx := locales.In(c.Locale())
	st := &m.chatZoom
	n := len(st.refs)
	shown := p != nil && im != nil && im.State == ChatImageReady && im.Full != nil
	go_ := func(i int) {
		if i >= 0 && i < n && i != st.index {
			st.index, st.pan = i, ui.Point{}
		}
	}
	if backdrop.OverlayShortcut(0, ui.KeyLeft) {
		go_(st.index - 1)
	}
	if backdrop.OverlayShortcut(0, ui.KeyRight) {
		go_(st.index + 1)
	}
	copyImage := func() {
		k := r.key
		m.do(Action{Kind: DoChatImageCopy, Session: st.session, Image: &k})
	}
	if shown && backdrop.OverlayShortcut(ui.Ctrl, ui.KeyC) {
		copyImage()
	}
	var closer ui.Element
	ui.Row(c).Height(t.Height.Row).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(4)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Children(func() {
		title := chatZoomTitle(tx, p, r)
		whole := title
		if p != nil && r.label != "" {
			whole = chatShotName(tx, p, r)
		}
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			icon(c, icons.Image, t.Icon.Small, t.Color.TextMuted)
			text(c, title, t.Type.BodyStrong, t.Color.Text).Shrink(1).MinWidth(0).Tooltip(whole)
		})
		// What comes and goes lies in a row of its own, always there: the
		// buttons after it keep their identity, the focus with it.
		ui.Row(c).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
			if n > 1 {
				if widget.IconButton(c, icons.ChevronLeft, tx.ChatZoomPrevious(), widget.Disabled(st.index == 0)).Clicked() {
					go_(st.index - 1)
				}
				text(c, tx.ChatZoomCount(i18n.FormatNumber(c.Locale(), st.index+1, i18n.NumberOptions{}), i18n.FormatNumber(c.Locale(), n, i18n.NumberOptions{})), t.Type.Small, t.Color.TextSecondary).FontFeatures(t.Type.Tabular...)
				if widget.IconButton(c, icons.ChevronRight, tx.ChatZoomNext(), widget.Disabled(st.index == n-1)).Clicked() {
					go_(st.index + 1)
				}
			}
			if shown {
				if imageModes(c, tx, &st.actual) {
					st.pan = ui.Point{}
				}
				if widget.Button(c, widget.Ghost, tx.ImageCopy(), widget.Icon(icons.ClipboardCopy)).Clicked() {
					copyImage()
				}
			}
		})
		closer = widget.IconButton(c, icons.X, tx.ImageZoomClose())
		if closer.Clicked() {
			st.open = false
		}
	})
	if !shown {
		words := tx.ChatZoomLoading()
		if im != nil && im.State == ChatImageFailed {
			words = tx.ChatShotFailed()
		}
		ui.Box(c.Key("loading")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
			Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Center().Children(func() {
			text(c, words, t.Type.Small, t.Color.TextMuted)
		})
		return closer
	}
	img := &Image{State: FileLoaded, Bitmap: im.Full, Format: im.Format, Size: im.Size, Width: im.Width, Height: im.Height}
	stage, _, zoom := imageStage(c, t, img, st.actual, &st.pan)
	// A click off the image closes the view, as one on the backdrop does.
	if stage.Clicked() {
		w, h := im.Full.Size()
		x, y, _ := stage.PointerPosition()
		if b := stage.Bounds(); !inRect(zoomedImage(ui.Rect{W: b.W, H: b.H}, w, h, st.actual, st.pan), x, y) {
			st.open = false
		}
	}
	ui.Row(c).Height(28).Shrink(0).Padding(0, theme.Space(4)).AlignItems(ui.Center).Children(func() {
		w, h := im.Full.Size()
		text(c, tx.ImageCaption(w, h, size(c.Locale(), im.Size), strings.ToUpper(im.Format), zoom), t.Type.Caption, t.Color.TextMuted)
		grow(c)
		text(c, tx.ChatZoomHint(), t.Type.Caption, t.Color.TextMuted).Shrink(0)
	})
	return closer
}
