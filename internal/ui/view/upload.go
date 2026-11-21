package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// floatingCards stacks what floats at the bottom right of a stack's terminal:
// a paste upload's progress in the stack showing its session, over the oldest
// pending card in the focus stack while the right island is hidden (§3.1,
// §9.12). The card keeps its key as the progress comes and goes: building it
// anew would arm its buttons anew.
func floatingCards(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	var r *Request
	if m.Panes.RightHidden && s.focus {
		r = m.floating()
	}
	up, um := m.Upload, m
	cd := t.Card
	var at uploadSpot
	if up != nil {
		var ok bool
		if at, ok = m.uploadPlace(s, up.Session); !ok {
			up = nil
		}
	}
	// Other servers' uploads into this stack show here too, each its own
	// model's to cancel (ADR-0089 §2): each in its cell, or all over a request
	// in the stack's corner, which a card in a cell would lie under.
	type placed struct {
		m  *Model
		up *UploadCard
		at uploadSpot
	}
	var more []placed
	for _, om := range m.win().models {
		if om == m || om.Upload == nil {
			continue
		}
		if spot, ok := om.uploadPlace(s, om.Upload.Session); ok {
			if up == nil {
				up, um, at = om.Upload, om, spot
			} else {
				more = append(more, placed{om, om.Upload, spot})
			}
		}
	}
	cd0 := t.Card
	for _, p := range more {
		if r != nil {
			break
		}
		width := cd0.Width
		if p.at.cell > 0 {
			width = min(width, p.at.cell-2*cd0.Inset)
		}
		ui.Column(c.Key("floating-upload-" + p.m.server)).Absolute().Right(cd0.Inset + p.at.right).Bottom(cd0.Inset + p.at.bottom).
			Width(width).MaxWidthPercent(90).Children(func() {
			uploadCard(c.Key("upload-card"), t, p.m, p.up, width)
		})
	}
	if r == nil && up == nil {
		return
	}
	// With a request they share the stack's corner, one over the other.
	if r != nil {
		at = uploadSpot{}
	}
	width := cd.Width
	if at.cell > 0 {
		width = min(width, at.cell-2*cd.Inset)
	}
	ui.Column(c.Key("floating-cards")).Absolute().Right(cd.Inset + at.right).Bottom(cd.Inset + at.bottom).Width(width).MaxWidthPercent(90).
		Gap(theme.Space(2)).Children(func() {
		if up != nil {
			uploadCard(c.Key("upload-card"), t, um, up, width)
		}
		for _, p := range more {
			if r == nil {
				break
			}
			uploadCard(c.Key("upload-card-"+p.m.server), t, p.m, p.up, width)
		}
		if r != nil {
			ui.Box(c.Key("floating-card")).Children(func() { requestCard(c, t, m, r, cardFloating) })
		}
	})
}

// uploadSpot is where an upload's card goes: how far from the stack's corner, and the
// width of the cell it stays in, 0 with the stack to itself.
type uploadSpot struct{ right, bottom, cell float32 }

// uploadPlace says whether a stack shows the upload into session, and where: a grid
// has it in the session's cell (ADR-0017), whichever is selected.
func (m *Model) uploadPlace(s stackPane, session string) (uploadSpot, bool) {
	session = m.win().key(m, session)
	if s.view != panes.ViewGrid {
		return uploadSpot{}, session == s.active
	}
	cells := m.win().paneMetrics.Cells(s.rect, s.members, s.active).Cells
	var w, h float32
	for _, cell := range cells {
		w, h = max(w, cell.Rect.X+cell.Rect.W), max(h, cell.Rect.Y+cell.Rect.H)
	}
	for _, cell := range cells {
		if cell.Member == session {
			return uploadSpot{w - cell.Rect.X - cell.Rect.W, h - cell.Rect.Y - cell.Rect.H, cell.Rect.W}, true
		}
	}
	return uploadSpot{}, false
}

// uploadCard is the progress of a paste upload (§9.12), width wide. It waits on no
// decision, so it has none of a request card's accent.
func uploadCard(c *ui.Context, t *theme.Tokens, m *Model, u *UploadCard, width float32) {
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
			widget.Progress(c, min(width, t.Layout.Dialog)-pad-theme.Space(3), progress)
			if u.Queued > 0 {
				text(c, tx.UploadQueued(u.Queued), t.Type.Caption, t.Color.TextMuted)
			}
		})
	})
}

// fileDrop lies over a stack's terminal while files are dragged over it
// (§9.12): it says where they go, session, and takes them from the terminal's
// own handling, which would type this machine's paths into the input line.
// term shows the drag first, so that it stays out of the way until then; the
// frame after a drop still builds it, as dragging kept it, and it reads the
// files. slot, the terminal's, keeps that: each stack has its own, and it goes
// with the terminal.
func fileDrop(c *ui.Context, t *theme.Tokens, m *Model, slot, term ui.Element, session string, top float32) {
	over := term.FileDragOver()
	dropping := ui.Local(slot, "dropping", func() bool { return false })
	if !over && !*dropping {
		return
	}
	tx := locales.In(c.Locale())
	layer := ui.Column(c.Key("term-drop")).Absolute().Top(top).Left(0).Right(0).Bottom(0).Center().
		Background(t.TerminalIsland.Offline).Transition(t.Motion.Fade())
	if files := layer.DroppedFiles(); len(files) > 0 {
		m.do(Action{Kind: DoUploadFiles, Session: session, Files: &files})
	}
	*dropping = over || layer.FileDragOver()
	layer.Children(func() {
		ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Raised).Border(1, t.Color.Hairline).Shrink(1).MinWidth(0).
			Children(func() {
				icon(c, icons.Upload, t.Icon.Small, t.Color.TextSecondary)
				text(c, tx.UploadDrop(), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
			})
	})
}
