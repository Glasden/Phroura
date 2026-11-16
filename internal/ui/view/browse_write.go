package view

import (
	"fmt"
	"path"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The file browser's writes (§9.11.5, ADR-0059): a new file or folder and
// a new name typed in a row, the dialog before a removal, the permissions
// dialog, and the line telling of a removal running or a write that
// failed. All of them start from the user's click or key in the browser;
// nothing an agent does opens any of them (AGENTS.md invariant 4).

// browseProblemText says why a write did not happen.
func browseProblemText(tx locales.Messages, p BrowseProblem) string {
	switch p {
	case BrowseOK:
		return ""
	case BrowseBadName:
		return tx.BrowseProblemBadName()
	case BrowseLongName:
		return tx.BrowseProblemLongName()
	case BrowseExists:
		return tx.BrowseProblemExists()
	case BrowseDenied:
		return tx.BrowseProblemDenied()
	case BrowseGone:
		return tx.BrowseProblemGone()
	case BrowseOffline:
		return tx.BrowseProblemOffline()
	case BrowseNoHelper:
		return tx.BrowseProblemNoHelper()
	case BrowseBusy:
		return tx.BrowseProblemBusy()
	case BrowseTimeout:
		return tx.BrowseProblemTimeout()
	case BrowseLost:
		return tx.BrowseProblemLost()
	case BrowseLocalRead:
		return tx.BrowseProblemLocalRead()
	case BrowseLocalFolder:
		return tx.NoticeUploadFolder()
	}
	return tx.BrowseProblemOther()
}

// browseEditIn returns the name being typed when it is a new entry's in
// folder dir, nil otherwise.
func browseEditIn(b *Browse, dir string) *BrowseEdit {
	if e := b.Edit; e != nil && e.Kind != BrowseRename && e.Dir == dir {
		return e
	}
	return nil
}

// browseRenaming reports whether the name being typed is the new one of
// the entry at p.
func browseRenaming(b *Browse, p string) bool {
	e := b.Edit
	return e != nil && e.Kind == BrowseRename && path.Join(e.Dir, e.Old) == p
}

// browseEditLook is how the row of a name being typed is laid out, as the
// rows it lies among: in the list or in the tree.
type browseEditLook struct {
	height float32
	style  theme.TextStyle
	icon   float32 // the icon's size, and its column's width
	gap    float32 // between the icon and the field
	pad    float32 // the row's padding at both ends
}

// browseEditKey is the identity of a new entry's row in the list.
type browseEditKey struct{}

// browseEditRow builds the row of the name being typed (ADR-0059): what
// lead builds, the icon the name typed would get, and the field, height
// high; under it, why the name was not taken. Enter takes the name, Escape
// and leaving the field leave it. The field takes the focus as it comes:
// the user asked for it.
func browseEditRow(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, st *browseState, look browseEditLook, lead func()) {
	tx := locales.In(c.Locale())
	e := b.Edit
	if e.told && e.Name != e.shown {
		// Another name than the one refused.
		e.Problem, e.told = BrowseOK, false
	}
	if e.Problem != BrowseOK && !e.told {
		e.told, e.shown = true, e.Name
	}
	label := tx.BrowseEditNewName()
	shown := Entry{Name: e.Name, Dir: e.IsDir}
	switch e.Kind {
	case BrowseNewFile:
		label = tx.BrowseEditFileName()
	case BrowseNewDir:
		label, shown.Dir = tx.BrowseEditDirName(), true
	}
	cancel := func() {
		st.follow = true
		m.do(Action{Kind: DoBrowseEditCancel, Tab: id})
	}
	ui.Column(c).Children(func() {
		var in ui.Element
		ui.Row(c).Height(look.height).Padding(0, look.pad).AlignItems(ui.Center).Children(func() {
			if lead != nil {
				lead()
			}
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(look.gap).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(look.icon).Shrink(0).Center().Children(func() {
					icon(c, entryIcon(shown), look.icon, t.Color.TextSecondary)
				})
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Height(look.height-theme.Space(1)).Padding(0, theme.Space(1.5)).
					AlignItems(ui.Center).Radius(t.Radius.Sm).Background(t.Color.Raised).Border(1, t.Color.Border).Children(func() {
					in = ui.TextInputBase(c, &e.Name).Grow(1).Shrink(1).MinWidth(0).FontSize(look.style.Size).
						TextColor(t.Color.Text).Label(label)
					if e.Kind != BrowseRename {
						in.Placeholder(label)
					}
				})
			})
		})
		if why := browseProblemText(tx, e.Problem); why != "" {
			// Under the field, past what leads the row.
			ui.Row(c).Children(func() {
				if lead != nil {
					lead()
				}
				para(c, why, t.Type.Caption, t.Color.Danger).Grow(1).Shrink(1).MinWidth(0).
					Padding(theme.Space(.5), look.pad, theme.Space(1), look.pad+look.icon+look.gap)
			})
		}
		if !e.asked {
			in.Focus()
			e.asked = true
		}
		focused := in.Focused()
		switch {
		case in.Shortcut(0, ui.KeyEscape):
			cancel()
		case in.Submitted():
			if !e.Busy {
				m.do(Action{Kind: DoBrowseEditCommit, Tab: id})
			}
		case e.had && !focused && !e.Busy:
			// The user went elsewhere: nothing is made of a name half
			// typed.
			m.do(Action{Kind: DoBrowseEditCancel, Tab: id})
		}
		e.had = e.had || focused
		st.editFocus = focused
	})
}

// browseNewButton is the header's New button (§9.11.5): its menu makes a
// file or a folder in the folder shown.
func browseNewButton(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, st *browseState) {
	tx := locales.In(c.Locale())
	btn := widget.IconButton(c, icons.FilePlus, tx.BrowseNew(), widget.Compact(), widget.Disabled(b.State != BrowseLoaded)).Shrink(0)
	if st.newMenu {
		btn.Background(t.Color.StateActive).TextColor(t.Color.Text)
	}
	if btn.Clicked() {
		st.newMenu = !st.newMenu
	}
	items, do := browseNewItems(c, m, id, b.Dir)
	if i := widget.Menu(c, btn, &st.newMenu, items); i >= 0 {
		do(i)
	}
}

// browseNewItems are the menu items making a file or a folder in dir.
func browseNewItems(c *ui.Context, m *Model, id, dir string) ([]widget.MenuItem, func(int)) {
	tx := locales.In(c.Locale())
	items := []widget.MenuItem{
		{Icon: icons.FilePlus, Label: tx.BrowseNewFile()},
		{Icon: icons.FolderPlus, Label: tx.BrowseNewDir()},
		{Separator: true},
		{Icon: icons.Upload, Label: tx.BrowseUploadHere()},
	}
	return items, func(i int) {
		switch i {
		case 0:
			m.do(Action{Kind: DoBrowseNewFile, Tab: id, Path: dir})
		case 1:
			m.do(Action{Kind: DoBrowseNewDir, Tab: id, Path: dir})
		case 3:
			m.do(Action{Kind: DoBrowseUpload, Tab: id, Path: dir})
		}
	}
}

// askRemove asks before removing the entry e at p.
func askRemove(m *Model, id, p string, e Entry) {
	m.do(Action{Kind: DoBrowseRemoveAsk, Tab: id, Items: &[]BrowseItem{e.Item(p)}})
}

// browseDialogs builds the browser's dialogs while they show: the one
// before a removal and the permissions.
func browseDialogs(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	browseRemoveDialog(c, t, m, id, b)
	browsePermDialog(c, t, m, id, b)
}

// browseRemoveDialog asks before a removal (ADR-0059): the entries of the
// click by name, the first few and how many more, where they lie, and
// what removing a folder or a link means. Cancel has the focus.
func browseRemoveDialog(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	r := b.Remove
	if r == nil || len(r.Items) == 0 {
		return
	}
	tx := locales.In(c.Locale())
	title := tx.BrowseRemoveTitleMany(len(r.Items))
	if len(r.Items) == 1 {
		title = tx.BrowseRemoveTitleOne(textsafe.Line(path.Base(r.Items[0].Path), 48))
	}
	widget.Dialog(c.Key("browse-remove"), &r.Open, title, func() ui.Element {
		const shown = 6
		dirs, links := 0, 0
		text(c, tx.BrowseRemoveIn(textsafe.MiddlePath(tilde(b.Home, path.Dir(r.Items[0].Path)), 56)), t.Type.Caption, t.Color.TextMuted)
		ui.Column(c).Gap(theme.Space(1)).Padding(theme.Space(2), theme.Space(3)).Radius(t.Radius.Md).Background(t.Color.Stage).
			Border(1, t.Color.Hairline).Children(func() {
			for i, it := range r.Items {
				ic := icons.File
				switch it.Kind {
				case BrowseItemDir:
					ic = icons.Folder
					dirs++
				case BrowseItemLink:
					ic = icons.Link
					links++
				}
				if i >= shown {
					continue
				}
				ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
					icon(c, ic, t.Icon.Small, t.Color.TextMuted)
					mono(c, t, textsafe.MiddlePath(path.Base(it.Path), 64), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
				})
			}
			if len(r.Items) > shown {
				text(c, tx.BrowseRemoveMore(len(r.Items)-shown), t.Type.Caption, t.Color.TextSecondary)
			}
		})
		// A sentence a line: what goes with a folder, what a link is, and
		// that none of it comes back.
		var notes []string
		if dirs > 0 {
			notes = append(notes, tx.BrowseRemoveFolder())
			if len(r.Items) == 1 && r.Counted {
				if r.Capped {
					notes = append(notes, tx.BrowseRemoveInsideCapped(r.Inside))
				} else if r.Inside > 0 {
					notes = append(notes, tx.BrowseRemoveInside(r.Inside))
				}
			}
		}
		if links > 0 {
			notes = append(notes, tx.BrowseRemoveLink())
		}
		notes = append(notes, tx.BrowseRemoveForGood())
		ui.Column(c).Gap(theme.Space(1)).Children(func() {
			for _, s := range notes {
				widget.DialogText(c, s)
			}
		})
		var cancel, remove ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			remove = widget.Button(c, widget.DangerSolid, tx.BrowseRemove())
		})
		if cancel.Clicked() {
			r.Open = false
		}
		if remove.Clicked() {
			r.Open = false
			m.do(Action{Kind: DoBrowseRemove, Tab: id})
		}
		// Enter must not destroy: Cancel has the focus.
		return cancel
	})
}

// ask opens the permissions dialog on the entry e at p.
func (p *browsePerm) ask(full string, e Entry) {
	perm := e.Perm & 0o777
	*p = browsePerm{open: true, path: full, name: e.Name, dir: e.Dir, perm: perm, octal: octal(perm)}
}

// octal writes permission bits as three octal digits.
func octal(perm uint32) string { return fmt.Sprintf("%03o", perm&0o777) }

// parseOctal reads three octal digits, as 644.
func parseOctal(s string) (uint32, bool) {
	if len(s) != 3 {
		return 0, false
	}
	var perm uint32
	for _, r := range s {
		if r < '0' || r > '7' {
			return 0, false
		}
		perm = perm<<3 | uint32(r-'0')
	}
	return perm, true
}

// browsePermDialog is the permissions dialog (§9.11.5, ADR-0059): owner,
// group and others by read, write and execute, and the same bits as three
// octal digits, each following the other. Apply sets them on the one
// entry.
func browsePermDialog(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	p := &b.perm
	if p.path == "" {
		return
	}
	tx := locales.In(c.Locale())
	widget.Dialog(c.Key("browse-perm"), &p.open, tx.BrowsePermTitle(textsafe.Line(p.name, 48)), func() ui.Element {
		perm, valid := parseOctal(p.octal)
		if valid {
			p.perm = perm
		}
		who := []string{tx.BrowsePermOwner(), tx.BrowsePermGroup(), tx.BrowsePermOther()}
		what := []string{tx.BrowsePermRead(), tx.BrowsePermWrite(), tx.BrowsePermExec()}
		col := theme.Space(18)
		ui.Column(c).Gap(theme.Space(1)).Padding(theme.Space(2), theme.Space(3)).Radius(t.Radius.Md).Background(t.Color.Stage).
			Border(1, t.Color.Hairline).Children(func() {
			ui.Row(c).Height(t.Height.Compact).AlignItems(ui.Center).Children(func() {
				grow(c)
				for _, w := range what {
					text(c, w, t.Type.Caption, t.Color.TextMuted).Width(col).Shrink(0)
				}
			})
			for i, w := range who {
				ui.Row(c.Key(i)).Height(t.Height.Control).AlignItems(ui.Center).Children(func() {
					text(c, w, t.Type.Body, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
					for j, x := range what {
						bit := uint32(1) << (8 - 3*i - j)
						on := p.perm&bit != 0
						ui.Row(c.Key(j)).Width(col).Shrink(0).Children(func() {
							if widget.Checkbox(c, &on, "").Label(tx.BrowsePermBox(w, x)).Changed() {
								p.perm ^= bit
								p.octal = octal(p.perm)
								valid = true
							}
						})
					}
				})
			}
		})
		var in ui.Element
		ui.Row(c).Gap(theme.Space(3)).AlignItems(ui.Center).Children(func() {
			text(c, tx.BrowsePermOctal(), t.Type.Body, t.Color.TextSecondary).Shrink(0)
			ui.Row(c).Width(theme.Space(20)).Shrink(0).Children(func() {
				in = textField(c, t, &p.octal, tx.BrowsePermOctal(), "", true)
			})
			if p.dir {
				para(c, tx.BrowsePermDirNote(), t.Type.Small, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
			}
		})
		var cancel, apply ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			apply = widget.Button(c, widget.Primary, tx.BrowsePermApply(), widget.Disabled(!valid))
		})
		if cancel.Clicked() {
			p.open = false
		}
		if valid && (apply.Clicked() || in.Submitted()) {
			p.open = false
			m.do(Action{Kind: DoBrowseChmod, Tab: id, Path: p.path, Perm: p.perm})
		}
		return in
	})
}

// browseOpLine is the line under the list telling of a write (§9.11.5):
// a removal running, with how much it removed and Stop; a write that
// failed, with why, until it is dismissed.
func browseOpLine(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	op := b.Op
	if op == nil {
		return
	}
	tx := locales.In(c.Locale())
	what, why, failed, ic := browseOpText(c, tx, op)
	col := t.Color.TextSecondary
	if failed {
		col = t.Color.Danger
	}
	line := ui.Column(c.Key("browse-op")).Shrink(0).Margin(0, theme.Space(2.5), theme.Space(1.5), theme.Space(2.5)).
		Padding(theme.Space(1), theme.Space(1), theme.Space(1), theme.Space(2.5)).Radius(t.Radius.Md).Background(t.Color.Base).
		Border(1, t.Color.Hairline)
	line.Children(func() {
		ui.Row(c).MinHeight(t.Height.Control).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			if op.State == BrowseOpRunning {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, op.Started, false).Shrink(0)
			} else {
				icon(c, ic, t.Icon.Small, col).Shrink(0)
			}
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).GapX(theme.Space(1.5)).GapY(theme.Space(.5)).AlignItems(ui.Baseline).Wrap().Children(func() {
				text(c, what, t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(1).MinWidth(0)
				if why != "" {
					para(c, why, t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
				}
			})
			if op.State == BrowseOpRunning {
				if widget.Button(c.Key("stop"), widget.Ghost, tx.BrowseOpStop(), widget.Compact()).Shrink(0).Clicked() {
					m.do(Action{Kind: DoBrowseOpCancel, Tab: id})
				}
				return
			}
			if widget.IconButton(c.Key("dismiss"), icons.X, tx.BrowseOpDismiss(), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoBrowseOpDismiss, Tab: id})
			}
		})
		if op.State == BrowseOpRunning || len(op.Failures) == 0 {
			return
		}
		ui.Column(c).Padding(0, theme.Space(1), theme.Space(1), theme.Space(6)).Gap(theme.Space(.5)).Children(func() {
			for _, f := range op.Failures {
				mono(c, t, textsafe.MiddlePath(f, 56), t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			}
		})
	})
}

// browseOpText is what the line under the list says of op: what it is at
// or how it ended, and after it how far it is or why it failed; failed
// tells a failure, and ic is its icon.
func browseOpText(c *ui.Context, tx locales.Messages, op *BrowseOp) (what, why string, failed bool, ic icons.Name) {
	name := textsafe.Line(op.Name, 40)
	// one picks the words for the one entry named, or for several.
	one := func(named func(string) string, many func(int) string) string {
		if op.Name != "" {
			return named(name)
		}
		return many(op.Count)
	}
	ic = icons.Info
	far := ""
	switch {
	case op.Kind == BrowseOpUpload && op.Total > 0:
		far = tx.BrowseOpUploadProgress(size(c.Locale(), op.Bytes), size(c.Locale(), op.Total))
	case op.Kind == BrowseOpCopy && op.Entries > 0:
		far = tx.BrowseOpCopied(int(op.Entries), size(c.Locale(), op.Bytes))
	case op.Kind == BrowseOpRemove && op.Entries > 0:
		far = tx.BrowseOpRemoved(int(op.Entries))
	}
	switch op.State {
	case BrowseOpRunning:
		switch op.Kind {
		case BrowseOpMove:
			what = one(tx.BrowseOpMoving, tx.BrowseOpMovingMany)
		case BrowseOpCopy:
			what = one(tx.BrowseOpCopying, tx.BrowseOpCopyingMany)
		case BrowseOpUpload:
			what = one(tx.BrowseOpUploading, tx.BrowseOpUploadingMany)
		default:
			what = one(tx.BrowseOpRemoving, tx.BrowseOpRemovingMany)
		}
		return what, far, false, ic
	case BrowseOpNoted:
		return tx.BrowseOpCopySkipped(op.Skipped), "", false, ic
	case BrowseOpCanceled:
		switch op.Kind {
		case BrowseOpMove:
			return tx.BrowseOpMoveCanceled(), "", false, ic
		case BrowseOpCopy:
			return tx.BrowseOpCopyCanceled(), far, false, ic
		case BrowseOpUpload:
			return tx.BrowseOpUploadCanceled(), tx.BrowseOpUploadNothing(), false, ic
		}
		return tx.BrowseOpRemoveCanceled(), far, false, ic
	}
	// It failed.
	failed, ic = true, icons.CircleX
	left := tx.BrowseOpRemoveLeft
	switch op.Kind {
	case BrowseOpChmod:
		return tx.BrowseOpChmodFailed(name), browseProblemText(tx, op.Problem), failed, ic
	case BrowseOpUpload:
		// All of it or nothing: what was written is removed again.
		why = tx.BrowseOpUploadNothing()
		if op.Problem != BrowseOK && op.Problem != BrowseOtherProblem {
			why = browseProblemText(tx, op.Problem) + " " + why
		}
		return one(tx.BrowseOpUploadFailed, tx.BrowseOpUploadFailedMany), why, failed, ic
	case BrowseOpMove:
		what, left = one(tx.BrowseOpMoveFailed, tx.BrowseOpMoveFailedMany), tx.BrowseOpMoveLeft
	case BrowseOpCopy:
		what, left = one(tx.BrowseOpCopyFailed, tx.BrowseOpCopyFailedMany), tx.BrowseOpCopyLeft
	default:
		what = one(tx.BrowseOpRemoveFailed, tx.BrowseOpRemoveFailedMany)
	}
	switch {
	case op.Problem != BrowseOK:
		why = browseProblemText(tx, op.Problem)
		if op.Kind != BrowseOpRemove {
			// The words of these are a removal's.
			switch op.Problem {
			case BrowseNoHelper:
				why = tx.BrowseProblemNoHelperCopy()
			case BrowseBusy:
				why = tx.BrowseProblemBusyJobs()
			case BrowseTimeout:
				why = tx.BrowseProblemTimeoutCopy()
			case BrowseLost:
				why = tx.BrowseProblemLostCopy()
			}
		}
	case op.Failed > 0:
		why = left(op.Failed)
		if s := browseFailureText(tx, op.FailedWhy); s != "" {
			why += " · " + s
		}
	}
	return what, why, failed, ic
}

// browseFailureText is why entries were left as they were, "" for
// several reasons or one without words.
func browseFailureText(tx locales.Messages, why BrowseFailure) string {
	switch why {
	case BrowseFailChanged:
		return tx.BrowseFailChanged()
	case BrowseFailMount:
		return tx.BrowseFailMount()
	case BrowseFailProtected:
		return tx.BrowseFailProtected()
	case BrowseFailPermission:
		return tx.BrowseFailPermission()
	case BrowseFailInUse:
		return tx.BrowseFailInUse()
	case BrowseFailExists:
		return tx.BrowseFailExists()
	case BrowseFailInside:
		return tx.BrowseFailInside()
	case BrowseFailSpecial:
		return tx.BrowseFailSpecial()
	case BrowseFailSpace:
		return tx.BrowseFailSpace()
	case BrowseFailGone:
		return tx.BrowseFailGone()
	case BrowseFailCross:
		return tx.BrowseFailCross()
	}
	return ""
}
