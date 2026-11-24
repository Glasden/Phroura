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
	// A tail's lines are not numbered from the file's first (code), so the
	// line a link went to is nowhere in it.
	line := f.Line
	if f.Part == PartTail {
		line = 0
	}
	// A Markdown file shows its preview (ADR-0107 §3), but where lines count: opened
	// at a line, read in part, or edited.
	md, block, isMD := f.markdown()
	if isMD && f.Target && f.Line > 0 {
		f.md.Source = true
	}
	why := mdWhy(tx, block)
	if isMD && why == "" && f.Part != PartAll {
		why = tx.MdPartial()
	}
	preview := isMD && f.Edit == nil && !f.md.Source && why == ""
	fileHead(c, t, m, id, f.Path, f.Root, f.Symlink, func() {
		if line > 0 && !preview {
			chipText(c, t, t.Chip.Port, tx.FileLine(line)).Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).
				Margin(0, theme.Space(1), 0, 0)
		}
		if f.State == FileLoaded && f.Code != nil {
			if isMD && f.Edit == nil {
				mdSwitch(c, &f.md, why).Margin(0, theme.Space(1.5), 0, theme.Space(1))
			}
			if !preview {
				wrapToggle(c, t, m)
			}
			fileEditButtons(c, t, m, id, f)
		}
	})
	if f.State != FileLoaded || f.Code == nil {
		fileState(c, t, m, id, f.State, f.Kind, f.Failure, f.Size, act)
		return
	}
	// The notices: why the text was not saved, then the change, the newest.
	fileSaveNotice(c, t, m, id, f)
	switch f.Change {
	case FileChanged:
		strip(c, t, icons.Info, t.Color.Info, tx.FileChanged(clock(c.Locale(), f.ChangedAt)), func() {
			if f.CanDiff && widget.Button(c, widget.Ghost, tx.FileShowChange(), widget.Compact()).Clicked() {
				act(DoFileDiff)
			}
			if widget.Button(c, widget.Ghost, tx.FileReload(), widget.Compact()).Clicked() {
				if f.Dirty() {
					// Reading it again would lose what was typed: ask.
					m.paneOf(id).askLeave(id, leaveReload)
				} else {
					act(DoFileReload)
				}
			}
		})
	case FileRemoved:
		strip(c, t, icons.Info, t.Color.Info, tx.FileRemoved(), nil)
	}
	if len(f.Hidden) > 0 {
		strip(c, t, icons.TriangleAlert, t.Color.Warning, tx.FileHidden(len(f.Hidden)), nil)
	}
	if f.Part == PartHead && line > f.Code.Buffer.LineCount() {
		strip(c, t, icons.Info, t.Color.Info, tx.FileLineBeyond(line), nil)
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
	switch {
	case preview:
		mdPage(c, t, &f.md, md, 0, 0, func(link string) { m.mdFileLink(&f.md, id, f.Path, md, link) })
	case code(c, t, f, m.Settings.PreviewWrap) && f.Dirty() && !f.Edit.Saving:
		act(DoFileSave)
	}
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
		if f.Edit != nil {
			grow(c)
			switch {
			case f.Edit.Saving:
				text(c, tx.FileSaving(), t.Type.Caption, t.Color.TextMuted)
			case f.Dirty():
				text(c, tx.FileUnsaved(), t.Type.Caption, t.Color.TextSecondary)
			}
		}
	})
}

// fileEditButtons are the header's buttons for editing (§9.11.3, ADR-0059):
// Edit while the text is read, disabled with why when it cannot be edited;
// Save and Done while it is edited.
func fileEditButtons(c *ui.Context, t *theme.Tokens, m *Model, id string, f *File) {
	tx := locales.In(c.Locale())
	if f.Edit == nil {
		tip := tx.FileEdit()
		switch f.ReadOnly {
		case FileEditable:
		case FileReadOnlyPart:
			tip = tx.FileEditNoLarge()
		case FileReadOnlyHidden:
			tip = tx.FileEditNoHidden()
		case FileReadOnlyExact:
			tip = tx.FileEditNoExact()
		default:
			// Not a text to edit here at all: no button.
			return
		}
		if widget.IconButton(c, icons.Pencil, tip, widget.Compact(), widget.Disabled(f.ReadOnly != FileEditable)).Shrink(0).Clicked() {
			m.do(Action{Kind: DoFileEdit, Tab: id})
		}
		return
	}
	dirty := f.Dirty()
	if widget.Button(c, widget.Primary, tx.FileSave(), widget.Compact(), widget.Disabled(!dirty || f.Edit.Saving)).Shrink(0).Clicked() {
		m.do(Action{Kind: DoFileSave, Tab: id})
	}
	if widget.Button(c, widget.Ghost, tx.FileEditDone(), widget.Compact(), widget.Disabled(f.Edit.Saving)).Shrink(0).
		Margin(0, theme.Space(1), 0, 0).Clicked() {
		if dirty {
			m.paneOf(id).askLeave(id, leaveEnd)
		} else {
			m.do(Action{Kind: DoFileEditEnd, Tab: id})
		}
	}
}

// fileSaveNotice says why the text was not saved, and what can be done
// (§9.11.3): nothing is written over what the user has not seen unless they
// say so.
func fileSaveNotice(c *ui.Context, t *theme.Tokens, m *Model, id string, f *File) {
	if f.Edit == nil || f.Edit.Problem == FileSaveOK {
		return
	}
	tx := locales.In(c.Locale())
	button := func(label string, k ActionKind) func() {
		return func() {
			if widget.Button(c, widget.Ghost, label, widget.Compact(), widget.Disabled(f.Edit.Saving)).Clicked() {
				m.do(Action{Kind: k, Tab: id})
			}
		}
	}
	switch f.Edit.Problem {
	case FileSaveChanged:
		strip(c, t, icons.TriangleAlert, t.Color.Warning, tx.FileSaveChanged(), func() {
			button(tx.FileSaveOverwrite(), DoFileSaveOver)()
			if widget.Button(c, widget.Ghost, tx.FileReload(), widget.Compact(), widget.Disabled(f.Edit.Saving)).Clicked() {
				m.paneOf(id).askLeave(id, leaveReload)
			}
		})
	case FileSaveGone:
		strip(c, t, icons.TriangleAlert, t.Color.Warning, tx.FileSaveGone(), button(tx.FileSaveAnyway(), DoFileSaveOver))
	case FileSaveDenied:
		strip(c, t, icons.Lock, t.Color.Warning, tx.FileSaveDenied(), nil)
	case FileSaveOffline:
		strip(c, t, icons.Unplug, t.Color.Warning, tx.FileSaveOffline(), button(tx.FileSaveRetry(), DoFileSave))
	case FileSavePartial:
		strip(c, t, icons.CircleX, t.Color.Danger, tx.FileSavePartial(), button(tx.FileSaveRetry(), DoFileSaveOver))
	default:
		strip(c, t, icons.CircleX, t.Color.Danger, tx.FileSaveFailed(), button(tx.FileSaveRetry(), DoFileSave))
	}
}

// leaveWhy is what was asked for that would lose a file's unsaved changes.
type leaveWhy int

const (
	leaveClose  leaveWhy = iota // closing its tab
	leaveEnd                    // leaving editing
	leaveReload                 // reading it again
)

// fileLeave is the dialog asking what becomes of the unsaved changes of
// the tab id.
type fileLeave struct {
	open bool
	id   string
	why  leaveWhy
}

// askLeave opens that dialog.
func (rp *RightPane) askLeave(id string, why leaveWhy) {
	rp.leave = fileLeave{open: true, id: id, why: why}
}

// fileLeaveDialog asks before the unsaved changes of a file of rp are lost
// (ADR-0059): save them and go on, go on without, or stay; key tells its
// dialog from the other panes'. Save has the focus: Enter loses nothing.
// Reading the file again cannot save first.
func fileLeaveDialog(c *ui.Context, m *Model, rp *RightPane, key string) {
	l := &rp.leave
	i := -1
	if l.id != "" {
		for k := range rp.Tabs {
			if rp.Tabs[k].ID == l.id && rp.Tabs[k].File != nil {
				i = k
			}
		}
	}
	if i < 0 {
		// The tab went meanwhile.
		*l = fileLeave{}
		return
	}
	tx := locales.In(c.Locale())
	id, name := l.id, textsafe.Line(path.Base(rp.Tabs[i].File.Path), 48)
	title := tx.FileLeaveTitle(name)
	if l.why == leaveReload {
		title = tx.FileReloadTitle(name)
	}
	widget.Dialog(c.Key("file-leave"+key), &l.open, title, func() ui.Element {
		widget.DialogText(c, tx.FileLeaveBody())
		var cancel, discard, save ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			if l.why == leaveReload {
				discard = widget.Button(c, widget.DangerSolid, tx.FileReloadDiscard())
				return
			}
			discard = widget.Button(c, widget.Secondary, tx.FileLeaveDiscard())
			save = widget.Button(c, widget.Primary, tx.FileSave())
		})
		switch {
		case cancel.Clicked():
			l.open = false
		case discard.Clicked():
			l.open = false
			switch l.why {
			case leaveClose:
				if k := rp.index(id); k >= 0 {
					rp.Close(k)
				}
				m.do(Action{Kind: DoCloseTab, Tab: id})
			case leaveEnd:
				m.do(Action{Kind: DoFileEditEnd, Tab: id})
			default:
				m.do(Action{Kind: DoFileReload, Tab: id})
			}
		case save.Valid() && save.Clicked():
			l.open = false
			k := DoFileSaveEnd
			if l.why == leaveClose {
				k = DoFileSaveClose
			}
			m.do(Action{Kind: k, Tab: id})
		}
		if save.Valid() {
			return save
		}
		return cancel
	})
}

// index is where the tab id is among the pane's, -1 when it is not.
func (rp *RightPane) index(id string) int {
	for k := range rp.Tabs {
		if rp.Tabs[k].ID == id {
			return k
		}
	}
	return -1
}

// unsavedDialog asks before what the user chose loses the unsaved changes
// of files (Model.Unsaved): Cancel has the focus.
func unsavedDialog(c *ui.Context, m *Model) {
	u := m.Unsaved
	if u == nil || len(u.Names) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	t := theme.Of(c)
	widget.Dialog(c.Key("unsaved"), &u.Open, tx.UnsavedTitle(len(u.Names)), func() ui.Element {
		const shown = 6
		ui.Column(c).Gap(theme.Space(1)).Padding(theme.Space(2), theme.Space(3)).Radius(t.Radius.Md).Background(t.Color.Stage).
			Border(1, t.Color.Hairline).Children(func() {
			for i, name := range u.Names {
				if i >= shown {
					break
				}
				ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					icon(c, icons.File, t.Icon.Small, t.Color.TextMuted)
					mono(c, t, textsafe.MiddlePath(name, 64), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
				})
			}
			if len(u.Names) > shown {
				text(c, tx.UnsavedMore(len(u.Names)-shown), t.Type.Caption, t.Color.TextSecondary)
			}
		})
		widget.DialogText(c, tx.UnsavedBody())
		var cancel, discard ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			discard = widget.Button(c, widget.DangerSolid, tx.UnsavedDiscard())
		})
		if cancel.Clicked() {
			u.Open = false
		}
		if discard.Clicked() {
			u.Open = false
			m.do(Action{Kind: DoUnsavedDiscard})
		}
		return cancel
	})
}

// code builds the file's text in a box on Stage, inset in the island
// (§9.11.3): the editor read-only, in the terminal's colors (§5.4), the
// placeholders of hidden characters filled, and the line a link went to
// marked. Long lines wrap as the settings say (§9.11.3). While the user
// edits it (File.Edit) it is not read-only, and code reports their asking to
// save it, with Ctrl+S.
func code(c *ui.Context, t *theme.Tokens, f *File, wrap bool) bool {
	st := f.Code
	st.ReadOnly = f.Edit == nil
	st.SoftWrap = wrap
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
	if f.Part == PartTail && f.tailShown != st && st.Buffer != nil {
		// A tail is read for its newest lines, as a log's: show them.
		f.tailShown = st
		st.GoTo(editor.Pos{Line: max(st.Buffer.LineCount()-1, 0)})
	}
	if f.Line > 0 && f.Part != PartTail {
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
	box := ui.Box(c).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5)).Padding(theme.Space(2), 0).
		Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip()
	save := f.Edit != nil && box.Shortcut(ui.Ctrl, ui.KeyS)
	box.Children(func() {
		editor.View(c, st).Fill()
	})
	return save
}

// mdPage builds a Markdown file as it reads (ADR-0107): in a box as the code lies
// in, top and bottom under and over what is around it, as wide as a column of
// text reads well at most, in the middle of a wide viewer.
func mdPage(c *ui.Context, t *theme.Tokens, d *mdText, s string, top, bottom float32, link func(string)) {
	box := ui.Box(c).Grow(1).Shrink(1).MinHeight(0).Margin(top, theme.Space(2.5), bottom, theme.Space(2.5)).
		Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip()
	box.Children(func() {
		ui.Scroll(c.Key("md-preview")).Fill().Children(func() {
			ui.Row(c).Justify(ui.Center).Padding(theme.Space(4), theme.Space(5)).Children(func() {
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).MaxWidth(chatWidth(c, t)).Children(func() {
					mdView(c, t, d, s, false, t.Chat.Markdown, t.Color.Text, link)
				})
			})
		})
	})
}

// mdFileLink follows a link clicked in the preview d of the server's Markdown
// file at file, whose text is s (ADR-0107 §2): a heading's anchor scrolls to it; a
// web address opens in the system's browser, asking first when the link's text
// does not show its host, as the Chat does; a path of the server's opens as the
// user's opening, from the project of tab, the tab showing it (ADR-0108 §1).
func (m *Model) mdFileLink(d *mdText, tab, file, s, link string) {
	switch kind, to := mdFileLink(file, link); kind {
	case mdLinkAnchor:
		o := d.opts()
		o.Anchor = to
		o.AnchorVersion++
	case mdLinkWeb:
		if host, asks := chatLinkAsks(s, to); asks {
			m.mdLink = mdLinkAsk{open: true, url: to, host: host}
			return
		}
		m.do(Action{Kind: DoChatLink, Path: to})
	case mdLinkPath:
		m.do(Action{Kind: DoOpenPath, Path: to, Tab: tab})
	}
}

// mdLinkAsk is the question before a web address clicked in a file's preview
// opens, its text not showing its host.
type mdLinkAsk struct {
	open      bool
	url, host string
}

// mdLinkDialog asks about the address mdLink holds, as chatLinkDialog does.
func mdLinkDialog(c *ui.Context, m *Model) {
	if !m.mdLink.open {
		return
	}
	tx := locales.In(c.Locale())
	if widget.ConfirmDialog(c.Key("md-link"), &m.mdLink.open, widget.Confirm{
		Title:  tx.ChatLinkTitle(),
		Body:   tx.ChatLinkBody(m.mdLink.host),
		Action: tx.ChatLinkOpen(),
	}) {
		m.do(Action{Kind: DoChatLink, Path: m.mdLink.url})
	}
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
		headPath(c, t, p, root, link)
		extra()
		if widget.IconButton(c, icons.Copy, tx.FileCopyPath(), widget.Compact()).Clicked() {
			c.WriteClipboard(p)
		}
		if widget.IconButton(c, icons.FolderSearch, tx.FileReveal(), widget.Compact()).Clicked() {
			m.do(Action{Kind: DoFileReveal, Tab: id, Path: p})
		}
	})
}

// headPath is a viewer header's path: from the project when it is in it,
// its directory muted and its name in Text, a symlink's target after it. It
// takes the room the header leaves, and returns its row.
func headPath(c *ui.Context, t *theme.Tokens, p, root, link string) ui.Element {
	dir, base := shownPath(p, root)
	return ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
		if dir != "" {
			mono(c, t, dir, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		mono(c, t, base, t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(0).MaxWidth(320)
		if link != "" {
			mono(c, t, " → "+textsafe.MiddlePath(link, 48), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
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

// imageView builds an image's tab (§9.11.4): the header with Fit and 100%
// and the button enlarging it, the image on Stage over a light checkerboard
// where it is transparent, and its caption. Fitted, a click on the stage
// enlarges it; at 100% the pointer drags it.
func imageView(c *ui.Context, t *theme.Tokens, m *Model, id string, im *Image) {
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id, Path: im.Path}) }
	im.Seen = true
	shown := im.State == FileLoaded && im.Bitmap != nil
	fileHead(c, t, m, id, im.Path, im.Root, "", func() {
		if !shown {
			return
		}
		if imageModes(c, tx, &im.Actual) {
			im.pan = ui.Point{}
		}
		if widget.IconButton(c, icons.Maximize, tx.ImageZoom(), widget.Compact()).Clicked() {
			m.ZoomImage(id)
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
	imageChange(c, t, tx, im, act)
	stage, img, zoom := imageStage(c, t, im, im.Actual, &im.pan)
	if !im.Actual {
		stage.Cursor(ui.CursorPointer).Label(tx.ImageZoom())
		if stage.Clicked() {
			m.ZoomImage(id)
		}
	}
	imageMenu(c, stage, m, id, im, false)
	if img.Valid() {
		imageMenu(c, img, m, id, im, false)
	}
	ui.Row(c).Height(28).Shrink(0).Padding(0, theme.Space(4)).AlignItems(ui.Center).Children(func() {
		imageCaption(c, t, tx, im, zoom)
	})
}

// imageModes builds the control between Fit and 100%, and reports whether
// it changed *actual.
func imageModes(c *ui.Context, tx locales.Messages, actual *bool) bool {
	mode := 0
	if *actual {
		mode = 1
	}
	if !widget.Segmented(c, &mode, []string{tx.ImageFit(), tx.ImageActual()}).Margin(0, theme.Space(1)).Changed() {
		return false
	}
	*actual = mode == 1
	return true
}

// imageChange is the notice under an image's header that its file changed
// or went away.
func imageChange(c *ui.Context, t *theme.Tokens, tx locales.Messages, im *Image, act func(ActionKind)) {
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
}

// imageCaption is the line under an image: its size in pixels and in bytes,
// its format and the zoom it shows at.
func imageCaption(c *ui.Context, t *theme.Tokens, tx locales.Messages, im *Image, zoom int) {
	w, h := im.Bitmap.Size()
	text(c, tx.ImageCaption(w, h, size(c.Locale(), im.Size), strings.ToUpper(im.Format), zoom), t.Type.Caption, t.Color.TextMuted)
}

// imagePad is the room between a fitted image and its stage.
var imagePad = theme.Space(4)

// imageStage builds the stage showing im's bitmap, fitted to it, which only
// makes it smaller, or at 100%, as large as its pixels and centered, where
// the pointer drags it by *pan within the stage. It returns the stage, the
// image at 100%, which takes the pointer from the stage (none when fitted),
// and the zoom it shows at.
func imageStage(c *ui.Context, t *theme.Tokens, im *Image, actual bool, pan *ui.Point) (ui.Element, ui.Element, int) {
	w, h := im.Bitmap.Size()
	checker := im.Format != "jpeg" && im.Format != "bmp"
	stage := ui.Box(c.Key("stage")).Grow(1).Shrink(1).MinHeight(0).Margin(0, theme.Space(2.5)).
		Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip()
	if actual {
		b := stage.Bounds()
		dx, dy := max(float32(w)-b.W, 0)/2, max(float32(h)-b.H, 0)/2
		var img ui.Element
		stage.Center().Children(func() {
			img = ui.Box(c.Key("actual")).Size(float32(w), float32(h)).Shrink(0).
				Draggable(pan, ui.DraggableOptions{Bounds: &ui.Rect{X: -dx, Y: -dy, W: 2 * dx, H: 2 * dy}, Rigid: true}).
				Draw(func(p *ui.Painter, r ui.Rect) { paintImage(p, t, im.Bitmap, r, checker) })
			if dx > 0 || dy > 0 {
				img.Cursor(ui.CursorGrab)
			}
		})
		return stage, img, 100
	}
	zoom := 100
	if b := stage.Bounds(); b.W > 0 && b.H > 0 {
		zoom = int(min(1, (b.W-2*imagePad)/float32(w), (b.H-2*imagePad)/float32(h)) * 100)
	}
	stage.Padding(imagePad).Draw(func(p *ui.Painter, r ui.Rect) {
		if d := fittedImage(r, w, h); d.W > 0 {
			paintImage(p, t, im.Bitmap, d, checker)
		}
	})
	return stage, ui.Element{}, zoom
}

// fittedImage is where an image of w×h pixels shows fitted in a stage at r:
// empty when the stage has no room.
func fittedImage(r ui.Rect, w, h int) ui.Rect {
	r = ui.Rect{X: r.X + imagePad, Y: r.Y + imagePad, W: r.W - 2*imagePad, H: r.H - 2*imagePad}
	s := min(1, r.W/float32(w), r.H/float32(h))
	if s <= 0 {
		return ui.Rect{}
	}
	dw, dh := float32(w)*s, float32(h)*s
	return ui.Rect{X: r.X + (r.W-dw)/2, Y: r.Y + (r.H-dh)/2, W: dw, H: dh}
}

// imageMenu gives stage the menu of what can be done with the image shown
// (§9.16): enlarging it from its tab, copying and downloading it, copying
// its path, showing it in the file browser. In the full-window view (zoomed)
// items name their keys, and showing it in the browser closes that view.
func imageMenu(c *ui.Context, stage ui.Element, m *Model, id string, im *Image, zoomed bool) {
	tx := locales.In(c.Locale())
	var items []widget.MenuItem
	var acts []func()
	add := func(it widget.MenuItem, f func()) {
		items = append(items, it)
		acts = append(acts, f)
	}
	send := func(k ActionKind) func() {
		return func() { m.do(Action{Kind: k, Tab: id, Path: im.Path}) }
	}
	copyKey, downloadKey := "", ""
	if zoomed {
		copyKey, downloadKey = "Ctrl+C", "Ctrl+S"
	} else {
		add(widget.MenuItem{Icon: icons.Maximize, Label: tx.ImageZoom()}, func() { m.ZoomImage(id) })
	}
	add(widget.MenuItem{Icon: icons.ClipboardCopy, Label: tx.ImageCopy(), Shortcut: copyKey}, send(DoImageCopy))
	add(widget.MenuItem{Icon: icons.Download, Label: tx.FileDownload(), Shortcut: downloadKey}, send(DoFileDownload))
	add(widget.MenuItem{Icon: icons.Copy, Label: tx.FileCopyPath()}, func() { c.WriteClipboard(im.Path) })
	add(widget.MenuItem{Icon: icons.FolderSearch, Label: tx.FileReveal()}, func() {
		m.zoom.open = false
		send(DoFileReveal)()
	})
	if j := widget.ContextMenu(c, stage, items); j >= 0 {
		acts[j]()
	}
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
