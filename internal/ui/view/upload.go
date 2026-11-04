package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// floatingCards stacks what floats at the terminal's bottom right: a paste
// upload's progress, over the oldest pending card while the right island is
// hidden (§3.1, §9.12). The card keeps its key as the progress comes and
// goes: building it anew would arm its buttons anew.
func floatingCards(c *ui.Context, t *theme.Tokens, m *Model) {
	var r *Request
	if m.Panes.RightHidden {
		r = m.floating()
	}
	up := m.Upload
	if up != nil && up.Session != m.Shown {
		up = nil
	}
	if r == nil && up == nil {
		return
	}
	cd := t.Card
	ui.Column(c.Key("floating-cards")).Absolute().Right(cd.Inset).Bottom(cd.Inset).Width(cd.Width).MaxWidthPercent(90).
		Gap(theme.Space(2)).Children(func() {
		if up != nil {
			uploadCard(c.Key("upload-card"), t, m, up)
		}
		if r != nil {
			ui.Box(c.Key("floating-card")).Children(func() { requestCard(c, t, m, r, cardFloating) })
		}
	})
}

// uploadCard is the progress of a paste upload (§9.12). It waits on no
// decision, so it has none of a request card's accent.
func uploadCard(c *ui.Context, t *theme.Tokens, m *Model, u *UploadCard) {
	tx := locales.In(c.Locale())
	cd := t.Card
	pad := theme.Space(3)
	var sent, size int64
	at := 0
	for i, f := range u.Files {
		sent += f.Done
		size += f.Size
		if f.Done >= f.Size && i < len(u.Files)-1 {
			at = i + 1
		}
	}
	progress := 0.0
	if size > 0 {
		progress = float64(sent) / float64(size)
	}
	t.Elevation.Pop.Apply(ui.Column(c).Padding(theme.Space(2), theme.Space(2), pad, pad).Gap(theme.Space(1.5)).
		Radius(cd.Radius).Background(t.Color.Overlay)).Children(func() {
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			icon(c, icons.Upload, t.Icon.Small, t.Color.TextMuted)
			text(c, tx.UploadTitle(), t.Type.Label, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
			if widget.IconButton(c, icons.X, tx.UploadCancel(), widget.Compact()).Clicked() {
				m.do(Action{Kind: DoUploadCancel})
			}
		})
		ui.Column(c).Padding(0, theme.Space(1), 0, 0).Gap(theme.Space(1.5)).Children(func() {
			if len(u.Files) > 0 {
				ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					// A name of the user's file, or of what an agent left there.
					text(c, textsafe.Line(u.Files[at].Name, 64), t.Type.Small, t.Color.TextSecondary).Grow(1).Shrink(1).MinWidth(0)
					if len(u.Files) > 1 {
						text(c, tx.UploadFileOf(at+1, len(u.Files)), t.Type.Caption, t.Color.TextMuted).Shrink(0)
					}
				})
			}
			widget.Progress(c, min(cd.Width, t.Layout.Dialog)-pad-theme.Space(3), progress)
			if u.Queued > 0 {
				text(c, tx.UploadQueued(u.Queued), t.Type.Caption, t.Color.TextMuted)
			}
		})
	})
}

// fileDrop lies over the terminal while files are dragged over it (§9.12):
// it says where they go, and takes them from the terminal's own handling,
// which would type this machine's paths into the input line. term shows the
// drag first, so that it stays out of the way until then; the frame after a
// drop still builds it, as dragging kept it, and it reads the files.
func fileDrop(c *ui.Context, t *theme.Tokens, m *Model, term ui.Element) {
	over := term.FileDragOver()
	if !over && !m.dropping {
		return
	}
	tx := locales.In(c.Locale())
	session := m.Shown
	layer := ui.Column(c.Key("term-drop")).Absolute().Top(t.Height.TabBar).Left(0).Right(0).Bottom(0).Center().
		Background(t.TerminalIsland.Offline).Transition(t.Motion.Fade())
	if files := layer.DroppedFiles(); len(files) > 0 {
		m.do(Action{Kind: DoUploadFiles, Session: session, Files: &files})
	}
	m.dropping = over || layer.FileDragOver()
	layer.Children(func() {
		ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Raised).Border(1, t.Color.Hairline).Shrink(1).MinWidth(0).
			Children(func() {
				icon(c, icons.Upload, t.Icon.Small, t.Color.TextSecondary)
				text(c, tx.UploadDrop(), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
			})
	})
}
