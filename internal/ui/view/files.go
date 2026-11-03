package view

import (
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/widget"
)

// targetHold is how long the line a link went to keeps Code.Target before
// it fades to Code.TargetRest (§9.11.3).
const targetHold = time.Second

// fileView builds a file viewer (§9.11.3), the right island's tab id: the
// header, the notices under it, the code read-only, and its footer, or
// what stands for the code while it cannot show.
func fileView(c *ui.Context, t *theme.Tokens, m *Model, id string, f *File) {
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id, Path: f.Path}) }
	fileHead(c, t, m, id, f.Path, f.Root, f.Symlink, func() {
		if f.Line > 0 {
			chipText(c, t, t.Chip.Port, tx.FileLine(f.Line)).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).
				Margin(0, theme.Space(1), 0, 0)
		}
	})
	if f.State != FileLoaded || f.Code == nil {
		fileState(c, t, m, id, f.State, f.Kind, f.Failure, f.Size, act)
		return
	}
	// The notices, the change first: it is the newest.
	switch f.Change {
	case FileChanged:
		strip(c, t, icons.Info, t.Color.Info, tx.FileChanged(clock(c.Locale(), f.ChangedAt)), func() {
			if f.CanDiff && widget.Button(c, widget.Ghost, tx.FileShowChange(), widget.Compact()).Clicked() {
				act(DoFileDiff)
			}
			if widget.Button(c, widget.Ghost, tx.FileReload(), widget.Compact()).Clicked() {
				act(DoFileReload)
			}
		})
	case FileRemoved:
		strip(c, t, icons.Info, t.Color.Info, tx.FileRemoved(), nil)
	}
	if len(f.Hidden) > 0 {
		strip(c, t, icons.TriangleAlert, t.Color.Warning, tx.FileHidden(len(f.Hidden)), nil)
	}
	if f.Part != PartAll {
		shown := size(c.Locale(), int64(f.Code.Buffer.Len()))
		msg, other := tx.FilePartHead(shown, size(c.Locale(), f.Size)), tx.FileShowTail()
		if f.Part == PartTail {
			msg, other = tx.FilePartTail(shown, size(c.Locale(), f.Size)), tx.FileShowHead()
		}
		strip(c, t, icons.FileText, t.Color.TextMuted, msg, func() {
			if widget.Button(c, widget.Ghost, other, widget.Compact()).Clicked() {
				act(DoFilePart)
			}
		})
	}
	code(c, t, f)
	lang := f.Lang
	if lang == "" {
		lang = tx.FilePlainText()
	}
	eol := "LF"
	if f.CRLF {
		eol = "CRLF"
	}
	ui.Row(c).Height(28).Shrink(0).Padding(0, theme.Space(4)).AlignItems(ui.Center).Children(func() {
		text(c, tx.FileFooter(lang, eol, size(c.Locale(), f.Size)), t.Type.Caption, t.Color.TextMuted)
	})
}

// code builds the file's text in a box on Stage, inset in the island
// (§9.11.3): the editor read-only, in the terminal's colors (§5.4), the
// placeholders of hidden characters filled, and the line a link went to
// marked.
func code(c *ui.Context, t *theme.Tokens, f *File) {
	st := f.Code
	st.ReadOnly = true
	st.Theme = t.Code.Theme
	st.Font = ui.Font{Family: t.Font.Mono, Size: t.Type.Small.Size, Features: "calt=0, liga=0"}
	st.NoFolding = true
	// A viewer stops at the last line: going to a line near the end
	// shows the lines above it rather than room below.
	st.NoScrollPastEnd = true
	// A tail's lines are numbered from where it starts, not from the
	// file's first line, which is not known: no numbers (§9.11.3).
	st.LineNumbers = editor.LineNumbersOn
	if f.Part == PartTail {
		st.LineNumbers = editor.LineNumbersOff
	}
	st.Label = path.Base(f.Path)
	if len(st.TextBackgrounds) != len(f.Hidden) {
		st.TextBackgrounds = make([]editor.TextBackground, len(f.Hidden))
		for i, h := range f.Hidden {
			st.TextBackgrounds[i] = editor.TextBackground{Start: h.Start, End: h.End, Color: t.Code.Hidden}
		}
	}
	st.LineBackgrounds = st.LineBackgrounds[:0]
	if f.KeepTop > 0 && st.Buffer != nil {
		// By its line: the new text's lines are not measured before its
		// first frame, so a height in DIPs would land elsewhere.
		st.ScrollTo(min(f.KeepTop, st.Buffer.LineCount()) - 1)
		f.KeepTop = 0
		f.tailShown = st
	}
	if f.Part == PartTail && f.Line == 0 && f.tailShown != st && st.Buffer != nil {
		// A tail is read for its newest lines, as a log's: show them.
		f.tailShown = st
		st.GoTo(editor.Pos{Line: max(st.Buffer.LineCount()-1, 0)})
	}
	if f.Line > 0 {
		if f.Target {
			// The first frame with the text: go to the line, its middle
			// (§9.11.3).
			f.Target = false
			f.targetAt = c.Now()
			st.GoTo(editor.Pos{Line: f.Line - 1, Col: byteColumn(st.Buffer, f.Line-1, f.Column)})
		}
		st.LineBackgrounds = append(st.LineBackgrounds, editor.LineBackground{
			First: f.Line - 1, Last: f.Line - 1, Color: targetColor(c, t, f.targetAt),
		})
	}
	ui.Box(c).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5)).Padding(theme.Space(2), 0).
		Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip().Children(func() {
		editor.View(c, st).Fill()
	})
}

// byteColumn is where column, from 1 in characters, falls on line of
// buf, in bytes from the line's start as editor.Pos counts; past the end,
// the end. 0 is the line's start.
func byteColumn(buf *editor.Buffer, line, column int) int {
	if buf == nil || column <= 1 {
		return 0
	}
	s := buf.Line(line)
	n := 1
	for i := range s {
		if n == column {
			return i
		}
		n++
	}
	return len(s)
}

// targetColor is the color of the line a link went to at since: Target,
// fading to TargetRest after targetHold.
func targetColor(c *ui.Context, t *theme.Tokens, since time.Time) ui.Color {
	if since.IsZero() {
		return t.Code.TargetRest
	}
	fade := t.Motion.Slow.Duration
	gone := c.Now().Sub(since)
	switch {
	case gone < targetHold:
		c.After(targetHold - gone)
		return t.Code.Target
	case gone < targetHold+fade:
		c.After(time.Second / 60)
		return colorx.Mix(t.Code.Target, t.Code.TargetRest, float64(gone-targetHold)/float64(fade))
	}
	return t.Code.TargetRest
}

// fileHead is a file's or an image's header (§9.11.3): the path, from the
// project when it is in it, its directory muted and its name in Text, a
// symlink's target after it, what extra builds, and copying the path and
// revealing it in the file browser.
func fileHead(c *ui.Context, t *theme.Tokens, m *Model, id, p, root, link string, extra func()) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(36).Shrink(0).Padding(0, theme.Space(1.5), 0, theme.Space(3.5)).Gap(theme.Space(.5)).
		AlignItems(ui.Center).Children(func() {
		dir, base := shownPath(p, root)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
			if dir != "" {
				mono(c, t, dir, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			}
			mono(c, t, base, t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(0).MaxWidth(320)
			if link != "" {
				mono(c, t, " → "+textsafe.MiddlePath(link, 48), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			}
		})
		extra()
		if widget.IconButton(c, icons.Copy, tx.FileCopyPath(), widget.Compact()).Clicked() {
			c.WriteClipboard(p)
		}
		if widget.IconButton(c, icons.FolderSearch, tx.FileReveal(), widget.Compact()).Clicked() {
			m.do(Action{Kind: DoFileReveal, Tab: id, Path: p})
		}
	})
}

// shownPath splits the server's path p as the header shows it: from root
// when it is in it, else whole; the directory ends with a slash, elided in
// its middle, and the name is a line.
func shownPath(p, root string) (dir, base string) {
	shown := p
	if root != "" && root != "/" && strings.HasPrefix(p, root+"/") {
		shown = strings.TrimPrefix(p, root+"/")
	}
	dir, base = path.Split(shown)
	if dir != "" {
		dir = textsafe.MiddlePath(dir, 56)
	}
	return dir, textsafe.Line(base, 80)
}

// strip is a notice under a viewer's header (§9.11.3): a status icon in
// col, what it says, and its buttons at the right. It lies on col's tint,
// but for TextMuted, which lies on Base.
func strip(c *ui.Context, t *theme.Tokens, n icons.Name, col ui.Color, s string, buttons func()) {
	bg := t.Color.Base
	if col != t.Color.TextMuted {
		bg = colorTint(t, col)
	}
	ui.Row(c).Shrink(0).MinHeight(t.Height.Control+theme.Space(1)).Margin(0, theme.Space(2.5), theme.Space(2), theme.Space(2.5)).
		Padding(0, theme.Space(1), 0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).Radius(t.Radius.Md).
		Background(bg).Children(func() {
		icon(c, n, t.Icon.Small, col)
		para(c, s, t.Type.Small, t.Color.Text).Grow(1).Shrink(1).MinWidth(0).Padding(theme.Space(1.5), 0)
		if buttons != nil {
			buttons()
		}
	})
}

// fileState is what stands for a file or an image while it does not show
// (§9.11.3): reading it, or why not, and what can be done.
func fileState(c *ui.Context, t *theme.Tokens, m *Model, id string, st FileState, kind, failure string, n int64, act func(ActionKind)) {
	tx := locales.In(c.Locale())
	sz := size(c.Locale(), n)
	ui.Column(c.Key("state")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		switch st {
		case FileLoading:
			ui.Column(c).Fill().Center().Children(func() {
				text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
			})
		case FileNotRegular:
			empty(c, t, icons.File, tx.FileNotRegular(fileKind(tx, kind)), "", "", nil)
		case FileBinary:
			empty(c, t, icons.File, tx.FileBinary(sz), "", tx.FileDownload(), func() { act(DoFileDownload) })
		case FileUnknownEncoding:
			empty(c, t, icons.FileText, tx.FileUnknownEncoding(sz), "", tx.FileDownload(), func() { act(DoFileDownload) })
		case FileTooLarge:
			empty(c, t, icons.Image, tx.ImageTooLarge(sz), "", tx.FileDownload(), func() { act(DoFileDownload) })
		case FileNoPermission:
			empty(c, t, icons.Lock, tx.FileNoPermission(), "", "", nil)
		case FileNotFound:
			empty(c, t, icons.SearchX, tx.FileNotFound(), "", "", nil)
		case FileNoSFTP:
			empty(c, t, icons.Unplug, tx.FileNoSFTP(), "", "", nil)
		default:
			empty(c, t, icons.TriangleAlert, tx.FileFailed(), textsafe.Line(failure, 200), tx.FileRetry(), func() { act(DoFileReload) })
		}
	})
}

// fileKind words a FileNotRegular file's kind.
func fileKind(tx locales.Messages, kind string) string {
	switch kind {
	case "FIFO":
		return tx.FileKindFIFO()
	case "socket":
		return tx.FileKindSocket()
	case "device":
		return tx.FileKindDevice()
	}
	return tx.FileKindOther()
}

// imageView builds an image's tab (§9.11.4): the header with Fit and 100%,
// the image on Stage over a light checkerboard where it is transparent,
// and its caption.
func imageView(c *ui.Context, t *theme.Tokens, m *Model, id string, im *Image) {
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id, Path: im.Path}) }
	shown := im.State == FileLoaded && im.Bitmap != nil
	fileHead(c, t, m, id, im.Path, im.Root, "", func() {
		if !shown {
			return
		}
		mode := 0
		if im.Actual {
			mode = 1
		}
		if widget.Segmented(c, &mode, []string{tx.ImageFit(), tx.ImageActual()}).Margin(0, theme.Space(1)).Changed() {
			im.Actual = mode == 1
			im.pan = ui.Point{}
		}
	})
	if !shown {
		st := im.State
		if st == FileLoaded || st == FileFailed {
			// Read, but not decoded.
			ui.Column(c.Key("state")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
				empty(c, t, icons.Image, tx.ImageFailed(), textsafe.Line(im.Failure, 200), tx.FileRetry(), func() { act(DoFileReload) })
			})
			return
		}
		fileState(c, t, m, id, st, "", im.Failure, im.Size, act)
		return
	}
	switch im.Change {
	case FileChanged:
		strip(c, t, icons.Info, t.Color.Info, tx.FileChanged(clock(c.Locale(), im.ChangedAt)), func() {
			if widget.Button(c, widget.Ghost, tx.FileReload(), widget.Compact()).Clicked() {
				act(DoFileReload)
			}
		})
	case FileRemoved:
		strip(c, t, icons.Info, t.Color.Info, tx.FileRemoved(), nil)
	}
	w, h := im.Bitmap.Size()
	checker := im.Format != "jpeg" && im.Format != "bmp"
	stage := ui.Box(c.Key("stage")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5)).
		Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip()
	zoom := 100
	if im.Actual {
		// At 100% the image is as large as its pixels, centered, and the
		// pointer drags it within the stage.
		b := stage.Bounds()
		dx, dy := max(float32(w)-b.W, 0)/2, max(float32(h)-b.H, 0)/2
		stage.Center().Children(func() {
			ui.Box(c.Key("actual")).Size(float32(w), float32(h)).Shrink(0).
				Draggable(&im.pan, ui.DraggableOptions{Bounds: &ui.Rect{X: -dx, Y: -dy, W: 2 * dx, H: 2 * dy}, Rigid: true}).
				Draw(func(p *ui.Painter, r ui.Rect) { paintImage(p, t, im.Bitmap, r, checker) })
		})
	} else {
		pad := theme.Space(4)
		if b := stage.Bounds(); b.W > 0 && b.H > 0 {
			zoom = int(min(1, (b.W-2*pad)/float32(w), (b.H-2*pad)/float32(h)) * 100)
		}
		stage.Padding(pad).Draw(func(p *ui.Painter, r ui.Rect) {
			r = ui.Rect{X: r.X + pad, Y: r.Y + pad, W: r.W - 2*pad, H: r.H - 2*pad}
			s := min(1, r.W/float32(w), r.H/float32(h))
			if s <= 0 {
				return
			}
			dw, dh := float32(w)*s, float32(h)*s
			paintImage(p, t, im.Bitmap, ui.Rect{X: r.X + (r.W-dw)/2, Y: r.Y + (r.H-dh)/2, W: dw, H: dh}, checker)
		})
	}
	ui.Row(c).Height(28).Shrink(0).Padding(0, theme.Space(4)).AlignItems(ui.Center).Children(func() {
		text(c, tx.ImageCaption(w, h, size(c.Locale(), im.Size), strings.ToUpper(im.Format), zoom), t.Type.Caption, t.Color.TextMuted)
	})
}

// checkerCell is the side of the checkerboard's squares, in DIPs.
const checkerCell = 8

// paintImage paints bitmap b into r, over a light checkerboard when it
// may be transparent, painting only the squares that show.
func paintImage(p *ui.Painter, t *theme.Tokens, b *ui.Bitmap, r ui.Rect, checker bool) {
	if checker {
		p.Fill(r, t.Color.Raised, 0)
		v := p.Visible()
		x0, x1 := max(r.X, v.X), min(r.X+r.W, v.X+v.W)
		y0, y1 := max(r.Y, v.Y), min(r.Y+r.H, v.Y+v.H)
		for i := int((y0 - r.Y) / checkerCell); r.Y+float32(i)*checkerCell < y1; i++ {
			for j := int((x0 - r.X) / checkerCell); r.X+float32(j)*checkerCell < x1; j++ {
				if (i+j)%2 == 0 {
					continue
				}
				x, y := r.X+float32(j)*checkerCell, r.Y+float32(i)*checkerCell
				p.Fill(ui.Rect{X: x, Y: y, W: min(checkerCell, r.X+r.W-x), H: min(checkerCell, r.Y+r.H-y)}, t.Color.StateHover, 0)
			}
		}
	}
	p.Image(b, r, ui.FillBox)
}

// openState is the "+" menu's state: whether it shows, whether it showed
// the frame before, and the path typed.
type openState struct {
	open, was bool
	path      string
}

// opener builds the "+" at the right of the right island's tab bar and
// its menu (§9.11.1): a path to type, from the shown session's project,
// browsing the project's files, and its changes.
func opener(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	st := &m.open
	g := m.shownGroup()
	project := ""
	if g != nil {
		project = g.Project
	}
	b := widget.IconButton(c, icons.Plus, tx.TabOpenMenu(), widget.Compact()).Margin(0, theme.Space(1.5), 0, theme.Space(.5))
	if b.Clicked() {
		st.open = !st.open
	}
	opening := st.open && !st.was
	if opening {
		st.path = ""
	}
	var in ui.Element
	widget.Popover(c, b, &st.open, func(panel ui.Element) {
		panel.Width(t.Layout.MenuMin + theme.Space(30)).Padding(theme.Space(1)).Children(func() {
			ui.Row(c).Height(t.Height.Field).Margin(theme.Space(1), theme.Space(1), theme.Space(1.5), theme.Space(1)).
				Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).Padding(0, theme.Space(2.5)).
				Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
				icon(c, icons.Search, t.Icon.Small, t.Color.TextMuted)
				in = ui.TextInputBase(c, &st.path).Grow(1).Shrink(1).MinWidth(0).FontSize(t.Type.Small.Size).
					Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).TextColor(t.Color.Text).
					Label(tx.TabOpenMenu()).Placeholder(tx.OpenPathPlaceholder(project))
			})
			if in.Submitted() {
				if p := strings.TrimSpace(st.path); p != "" {
					st.open = false
					m.do(Action{Kind: DoOpenPath, Path: p})
				}
			}
			if g != nil && openRow(c, t, icons.FolderSearch, tx.OpenBrowseProject(textsafe.Line(project, 32))) {
				st.open = false
				m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: g.Dir})
			}
			if openRow(c, t, icons.GitCompare, tx.OpenChanges()) {
				st.open = false
				m.do(Action{Kind: DoOpenChanges})
			}
		})
	})
	if opening && st.open && in.Valid() {
		// The user opened it (§8 rule 6): typing goes to the path.
		in.Focus()
	}
	st.was = st.open
}

// openRow is one of the "+" menu's rows, as a menu's (§9.16), and reports
// whether it was clicked.
func openRow(c *ui.Context, t *theme.Tokens, n icons.Name, label string) bool {
	row := ui.ButtonBase(c).Label(label).Height(t.Height.MenuRow).Shrink(0).Padding(0, theme.Space(2.5)).
		Gap(theme.Space(2.5)).Radius(t.Radius.Md).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		icon(c, n, t.Icon.Medium, t.Color.TextSecondary)
		text(c, label, t.Type.Body, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
	})
	return row.Clicked()
}

// shownGroup is the shown session's project, nil for none.
func (m *Model) shownGroup() *Group {
	for i := range m.Groups {
		for _, s := range m.Groups[i].Sessions {
			if s.Name == m.Shown {
				return &m.Groups[i]
			}
		}
	}
	return nil
}
