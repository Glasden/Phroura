package view

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The Git tab's writes (§9.8, ADR-0031): the changes against HEAD split
// into conflicts, staged and unstaged, each group and each row with its
// buttons, the hunks of the chosen file with theirs, the commit box, and
// the line of the last job. Every write is the user's click; discarding,
// the one that cannot be undone, asks first, naming the files of the click.

// diffGroup is one of the groups the changes split into.
type diffGroup int

const (
	groupConflicts diffGroup = iota
	groupStaged
	groupUnstaged
)

// fileGroup is the group f belongs to while Diff.Split.
func fileGroup(f DiffFile) diffGroup {
	switch {
	case f.Status == 'U':
		return groupConflicts
	case f.Staged:
		return groupStaged
	}
	return groupUnstaged
}

// groupFiles are the files of group g among files.
func groupFiles(files []DiffFile, g diffGroup) []DiffFile {
	var out []DiffFile
	for _, f := range files {
		if fileGroup(f) == g {
			out = append(out, f)
		}
	}
	return out
}

func groupLabel(tx locales.Messages, g diffGroup) string {
	switch g {
	case groupConflicts:
		return tx.GitGroupConflicts()
	case groupStaged:
		return tx.GitGroupStaged()
	}
	return tx.GitGroupUnstaged()
}

// gitConfirm is the discard the dialog asks about: files, or a hunk of the
// chosen file at path, in the worktree repo.
type gitConfirm struct {
	open  bool
	files []DiffFile
	hunk  *GitHunkRef
	path  string
	repo  string
}

// gitWrite sends kind on files of the worktree repo, as they are at the
// click.
func gitWrite(m *Model, id, repo string, kind ActionKind, files []DiffFile) {
	list := slices.Clone(files)
	m.do(Action{Kind: kind, Tab: id, Dir: repo, Changes: &list})
}

// gitBusy says a write runs in the tab: the buttons wait for it.
func (d *Diff) gitBusy() bool {
	return d.Job != nil && d.Job.State == GitJobRunning
}

// askDiscard opens the dialog for files, or for a hunk of the file at p.
func (d *Diff) askDiscard(files []DiffFile, hunk *GitHunkRef, p string) {
	d.confirm.ask(files, hunk, p, d.Repo)
}

// ask opens the dialog for files, or for a hunk of the file at p, of the worktree
// repo.
func (q *gitConfirm) ask(files []DiffFile, hunk *GitHunkRef, p, repo string) {
	*q = gitConfirm{open: true, files: slices.Clone(files), hunk: hunk, path: p, repo: repo}
}

// gitButtons are the buttons of group g, for its heading or one of its
// rows: what each does to files. show says they show; a hidden button
// takes no room from the others and no clicks.
func gitButtons(c *ui.Context, m *Model, d *Diff, id string, g diffGroup, files []DiffFile, all, show bool) {
	tx := locales.In(c.Locale())
	button := func(n icons.Name, label string, do func()) {
		b := widget.IconButton(c.Key(label), n, label, widget.Compact(), widget.Disabled(d.gitBusy())).Shrink(0)
		if !show {
			b.Opacity(0).IgnoreInput(true)
		}
		if b.Clicked() {
			do()
		}
	}
	switch g {
	case groupConflicts:
		label := tx.GitResolve()
		if all {
			label = tx.GitResolveAll()
		}
		button(icons.Check, label, func() { gitWrite(m, id, d.Repo, DoGitStage, files) })
	case groupStaged:
		label := tx.GitUnstage()
		if all {
			label = tx.GitUnstageAll()
		}
		button(icons.Minus, label, func() { gitWrite(m, id, d.Repo, DoGitUnstage, files) })
	default:
		discard, stage := tx.GitDiscard(), tx.GitStage()
		if all {
			discard, stage = tx.GitDiscardAll(), tx.GitStageAll()
		}
		button(icons.Undo2, discard, func() { d.askDiscard(files, nil, "") })
		button(icons.Plus, stage, func() { gitWrite(m, id, d.Repo, DoGitStage, files) })
	}
}

// gitButtonsWidth is the room gitButtons take for group g.
func gitButtonsWidth(t *theme.Tokens, g diffGroup) float32 {
	if g == groupUnstaged {
		return 2*t.Height.Compact + theme.Space(.5)
	}
	return t.Height.Compact
}

// diffGroupHead is the heading of group g over its rows: its name and how
// many files it has, and, while the tab writes, its buttons for all of
// them, which show as the pointer comes or the keyboard reaches them.
func diffGroupHead(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, g diffGroup, files []DiffFile, height float32) {
	tx := locales.In(c.Locale())
	label := groupLabel(tx, g)
	row := ui.Row(c.Key("group-"+strconv.Itoa(int(g)))).Height(height).Shrink(0).Padding(0, theme.Space(2)).
		Gap(theme.Space(1.5)).AlignItems(ui.Center).Label(label)
	show := row.Hovered() || row.FocusWithin()
	row.Children(func() {
		text(c, label, t.Type.Caption, t.Color.TextSecondary).FontWeight(theme.Medium).Shrink(1).MinWidth(0)
		mono(c, t, strconv.Itoa(len(files)), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		grow(c)
		if d.Write {
			ui.Row(c).Shrink(0).Gap(theme.Space(.5)).Children(func() {
				gitButtons(c, m, d, id, g, files, true, show)
			})
		}
	})
}

// diffRowEnd is the end of a changed file's row while the tab writes: the
// lines added and removed, or in their place the row's buttons as the
// pointer comes or the keyboard is on the row.
func diffRowEnd(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, f DiffFile, row ui.Element) {
	g := fileGroup(f)
	show := row.Hovered() || row.FocusWithin()
	rowEnd(c, t, gitButtonsWidth(t, g), show, func() { counts(c, t, f.Added, f.Removed) }, func() {
		gitButtons(c, m, d, id, g, []DiffFile{f}, false, show)
	})
}

// rowEnd is the end of a row in the groups: what counts draws, or over
// it, as the row shows them, the buttons buttons draws, which need width
// room. The counts stay in the layout, hidden, so that the row's end keeps
// its width: an absolute element is no wider than its container.
func rowEnd(c *ui.Context, t *theme.Tokens, room float32, show bool, counts, buttons func()) {
	ui.Row(c).Shrink(0).MinWidth(room).Height(t.Height.Compact).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		end := ui.Row(c).AlignItems(ui.Center)
		if show {
			end.Opacity(0).IgnoreInput(true)
		}
		end.Children(counts)
		if buttons != nil {
			ui.Row(c).Absolute().Top(0).Right(0).Gap(theme.Space(.5)).Children(buttons)
		}
	})
}

// gitConfirmDialog asks before a discard (ADR-0031): the files of the click
// by name, the first few and how many more, with the untracked ones, which
// it deletes, counted; or the hunk's file and lines.
func gitConfirmDialog(c *ui.Context, t *theme.Tokens, m *Model, q *gitConfirm, repo, id string) {
	tx := locales.In(c.Locale())
	if q.open && q.repo != repo {
		// The tab turned to another worktree: what it asked about is not
		// there.
		q.open = false
	}
	if !q.open {
		return
	}
	title := tx.GitDiscardTitle(len(q.files))
	if q.hunk != nil {
		title = tx.GitDiscardHunkTitle()
	}
	widget.Dialog(c, &q.open, title, func() ui.Element {
		if q.hunk != nil {
			h := q.hunk
			name := textsafe.MiddlePath(q.path, 64)
			where := tx.GitDiscardHunkLines(name, h.NewStart+1, h.NewEnd)
			if h.NewEnd == h.NewStart {
				where = tx.GitDiscardHunkRemoved(name, h.NewStart)
			}
			widget.DialogText(c, where)
		} else {
			const shown = 6
			ui.Column(c).Gap(theme.Space(1)).Padding(theme.Space(2), theme.Space(3)).Radius(t.Radius.Md).Background(t.Color.Stage).
				Border(1, t.Color.Hairline).Children(func() {
				untracked := 0
				for i, f := range q.files {
					if f.Status == '?' {
						untracked++
					}
					if i < shown {
						ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
							mono(c, t, string(f.Status), t.Type.Caption, statusColor(t, f.Status)).Width(theme.Space(3)).Shrink(0)
							mono(c, t, textsafe.MiddlePath(f.Path, 72), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
						})
					}
				}
				if len(q.files) > shown {
					text(c, tx.GitDiscardMore(len(q.files)-shown), t.Type.Caption, t.Color.TextSecondary)
				}
				if untracked > 0 {
					text(c, tx.GitDiscardUntracked(untracked), t.Type.Caption, t.Color.Danger).Margin(theme.Space(1), 0, 0, 0)
				}
			})
		}
		widget.DialogText(c, tx.GitDiscardForGood())
		var cancel, discard ui.Element
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			discard = widget.Button(c, widget.DangerSolid, tx.GitDiscardAction())
		})
		if cancel.Clicked() {
			q.open = false
		}
		if discard.Clicked() {
			q.open = false
			if q.hunk != nil {
				h := *q.hunk
				m.do(Action{Kind: DoGitHunk, Tab: id, Dir: q.repo, Hunk: &h, Path: q.path})
			} else {
				gitWrite(m, id, q.repo, DoGitDiscard, q.files)
			}
		}
		// Enter must not destroy: Cancel has the focus.
		return cancel
	})
}

// hunkSite is where a hunk's buttons act (gitHunkBar): the tab, or the change
// doc, that the writes name, its worktree, the body the hunk is of, whether a
// write runs, and the dialog a discard asks in.
type hunkSite struct {
	id, repo string
	body     DiffBody
	busy     bool
	confirm  *gitConfirm
}

// gitHunkBar fills the bar mygo places on the hunk under the pointer, or
// the caret's, of the file f shown (G-hunk): opaque, so that the code
// under it at 360 wide does not show through, with the hunk's buttons.
func gitHunkBar(c *ui.Context, t *theme.Tokens, m *Model, s hunkSite, f DiffFile, bar ui.Element, a *editor.DiffHunkActions) {
	tx := locales.In(c.Locale())
	h := a.Hunk
	busy := s.busy
	button := func(key string, kind widget.ButtonKind, label string, ic icons.Name, keys, op string) {
		b := widget.Button(c.Key(key), kind, label, widget.Compact(), widget.Icon(ic), widget.Disabled(busy)).
			Tooltip(tx.GitHunkKeyTip(label, keys))
		if b.Clicked() {
			s.act(m, f, h, op)
		}
	}
	bar.Gap(theme.Space(1)).Padding(theme.Space(.5)).Radius(t.Radius.Md).Background(t.Color.Overlay).Border(1, t.Color.Border).
		Children(func() {
			if f.Staged {
				button("unstage", widget.Ghost, tx.GitHunkUnstage(), icons.Minus, "Alt+U", proto.GitRunUnstage)
				return
			}
			button("discard", widget.Ghost, tx.GitHunkDiscard(), icons.Undo2, "Alt+D", proto.GitRunDiscard)
			button("stage", widget.Secondary, tx.GitHunkStage(), icons.Plus, "Alt+S", proto.GitRunStage)
		})
}

// act runs op on the hunk h of the file f shown, as its button in the bar
// or its key does: a discard asks first; nothing while a write runs.
func (s hunkSite) act(m *Model, f DiffFile, h editor.DiffHunk, op string) {
	if s.busy {
		return
	}
	ref := &GitHunkRef{Op: op, OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd,
		OldID: s.body.OldID, NewID: s.body.NewID}
	if op == proto.GitRunDiscard {
		s.confirm.ask(nil, ref, f.Path, s.repo)
		return
	}
	m.do(Action{Kind: DoGitHunk, Tab: s.id, Dir: s.repo, Hunk: ref, Path: f.Path})
}

// hunkWrite is what a change body's hunks act through while it writes: the
// model, where the writes go, and the file shown.
type hunkWrite struct {
	m    *Model
	site hunkSite
	f    DiffFile
}

// gitHunkKeys are the keys on the change body v, of dv, acting on the hunk
// the caret is in as the bar's buttons do, which Tab does not reach in
// mygo's bar: Alt+S stages, Alt+D discards (asking first), and Alt+U
// unstages in a staged file's body. A screen reader is told them with the
// body; pressed with the caret outside every hunk, a key says so.
func gitHunkKeys(c *ui.Context, v ui.Element, dv *editor.DiffState, w *hunkWrite) {
	tx := locales.In(c.Locale())
	op := ""
	if w.f.Staged {
		v.Description(tx.GitHunkKeysStaged())
		if v.Shortcut(ui.Alt, ui.KeyU) {
			op = proto.GitRunUnstage
		}
	} else {
		v.Description(tx.GitHunkKeys())
		switch {
		case v.Shortcut(ui.Alt, ui.KeyS):
			op = proto.GitRunStage
		case v.Shortcut(ui.Alt, ui.KeyD):
			op = proto.GitRunDiscard
		}
	}
	if op == "" {
		return
	}
	hunks := dv.Hunks()
	i, inside := dv.CurrentHunk()
	if !inside || i < 0 || i >= len(hunks) {
		c.Announce(tx.GitHunkNone())
		return
	}
	w.site.act(w.m, w.f, hunks[i], op)
}

// commitBox is the commit box under the changes (§9.8): the message, the
// switch to amend the last commit while it was not pushed, and the button,
// which says what it commits: the staged files, or all of them while none
// is staged. Ctrl+Enter in the message commits too.
func commitBox(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string) {
	tx := locales.In(c.Locale())
	conflicts, staged, unstaged := 0, 0, 0
	for _, f := range d.Files {
		switch fileGroup(f) {
		case groupConflicts:
			conflicts++
		case groupStaged:
			staged++
		default:
			unstaged++
		}
	}
	box := &d.Commit
	if !box.Amendable {
		box.Amend = false
	}
	label := tx.GitCommitStaged(staged)
	switch {
	case conflicts > 0:
		label = tx.GitCommitConflicts(conflicts)
	case box.Amend && staged > 0:
		label = tx.GitCommitAmendWith(staged)
	case box.Amend:
		label = tx.GitCommitAmend()
	case staged == 0:
		label = tx.GitCommitAll(unstaged)
	}
	busy := d.gitBusy()
	ready := !busy && conflicts == 0 && hasText(box.Message) && (box.Amend || staged+unstaged > 0)
	commit := func() {
		if ready {
			m.do(Action{Kind: DoGitCommit, Tab: id, Dir: d.Repo})
		}
	}
	ui.Column(c.Key("commit-box")).Shrink(0).Padding(theme.Space(2), theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
		Gap(theme.Space(2)).Children(func() {
		if d.AgentHere {
			ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
				icon(c, icons.Bot, t.Icon.Small, t.Color.TextMuted).Shrink(0)
				text(c, tx.GitCommitAgent(), t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			})
		}
		field := ui.Column(c).Background(t.Color.Base).Radius(t.Radius.Md).Padding(theme.Space(1.5), theme.Space(2))
		border := t.Color.Border
		if field.FocusWithin() {
			border = t.Color.FocusRing
		}
		field.Border(1, border).Children(func() {
			in := ui.TextAreaBase(c.Key("commit-message"), &box.Message).Lines(2, 6).FontSize(t.Type.Small.Size).
				LineHeight(t.Type.LineHeight).FocusRing(false).Placeholder(tx.GitCommitMessage()).Label(tx.GitCommitMessage()).
				ReadOnly(busy)
			in.OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == ui.Ctrl {
					commit()
					return true
				}
				return false
			})
		})
		ui.Row(c).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			if box.Amendable {
				was := box.Amend
				widget.Switch(c, &box.Amend, tx.GitCommitAmend(), widget.Disabled(busy)).Shrink(1).MinWidth(0)
				if box.Amend && !was {
					m.do(Action{Kind: DoGitAmend, Tab: id})
				}
			}
			grow(c)
			b := widget.Button(c, widget.Primary, label, widget.Compact(), widget.Disabled(!ready)).Shrink(1).MinWidth(0)
			if b.Clicked() {
				commit()
			}
		})
	})
}

// hasText says s holds more than blanks: git takes no empty message.
func hasText(s string) bool {
	for _, r := range s {
		if r != ' ' && r != '\t' && r != '\n' && r != '\r' {
			return true
		}
	}
	return false
}

// gitJobLine is the line of the last write at the tab's bottom (§9.8):
// running with Stop; a commit's hash and files once made; a failure with
// why, the way out where there is one, and its output to show. A write
// that went as asked otherwise leaves no line: the list says it.
func gitJobLine(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string) {
	j := d.Job
	if j == nil || j.State == GitJobDone && !gitJobDoneLine(j.Op) {
		return
	}
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id}) }
	what, why, col, ic := "", "", t.Color.TextSecondary, icons.Info
	switch j.State {
	case GitJobRunning:
		what = map[string]string{proto.GitRunStage: tx.GitJobStage(), proto.GitRunUnstage: tx.GitJobUnstage(),
			proto.GitRunDiscard: tx.GitJobDiscard(), proto.GitRunCommit: tx.GitJobCommit(),
			proto.GitRunWorktreeAdd: tx.GitJobWorktreeAdd(), proto.GitRunWorktreeRemove: tx.GitJobWorktreeRemove(),
			proto.GitRunSwitch: tx.GitJobSwitch(), proto.GitRunBranchCreate: tx.GitJobBranchCreate(),
			proto.GitRunBranchDelete: tx.GitJobBranchDelete(), proto.GitRunFetch: tx.GitJobFetch(),
			proto.GitRunPull: tx.GitJobPull(), proto.GitRunPush: tx.GitJobPush()}[j.Op]
	case GitJobDone:
		col, ic = t.Color.Success, icons.CircleCheck
		what, why = gitJobDoneWords(tx, d, j)
	case GitJobCanceled:
		what = tx.GitJobCanceled()
	case GitJobLost:
		what, col, ic = tx.GitJobLost(), t.Color.Warning, icons.TriangleAlert
	default:
		what = map[string]string{proto.GitRunStage: tx.GitJobStageFailed(), proto.GitRunUnstage: tx.GitJobUnstageFailed(),
			proto.GitRunDiscard: tx.GitJobDiscardFailed(), proto.GitRunCommit: tx.GitJobCommitFailed(),
			proto.GitRunWorktreeAdd: tx.GitJobWorktreeAddFailed(), proto.GitRunWorktreeRemove: tx.GitJobWorktreeRemoveFailed(),
			proto.GitRunSwitch: tx.GitJobSwitchFailed(), proto.GitRunBranchCreate: tx.GitJobBranchCreateFailed(),
			proto.GitRunBranchDelete: tx.GitJobBranchDeleteFailed(), proto.GitRunFetch: tx.GitJobFetchFailed(),
			proto.GitRunPull: tx.GitJobPullFailed(), proto.GitRunPush: tx.GitJobPushFailed()}[j.Op]
		col, ic = t.Color.Danger, icons.CircleX
		branchOp := j.Op == proto.GitRunSwitch || j.Op == proto.GitRunBranchCreate || j.Op == proto.GitRunBranchDelete
		switch {
		case j.Reason == proto.GitJobUnmerged && j.Op == proto.GitRunBranchDelete:
			why = tx.GitJobBranchUnmerged()
		case j.Reason == proto.GitJobChanged && branchOp:
			why = tx.GitJobRefChanged()
		case j.Reason == proto.GitJobOperation:
			why = tx.GitJobOperation()
		case j.Reason == proto.GitJobUpstream:
			why = tx.GitJobUpstream()
		case j.Reason == proto.GitJobDetached:
			why = tx.GitJobDetached()
		case j.Reason == proto.GitJobDiverged:
			why = tx.GitJobDiverged()
		case j.Reason == proto.GitJobAuth:
			why = tx.GitJobAuth()
		case j.Reason == proto.GitJobSign:
			why = tx.GitJobSign()
		case j.Reason == proto.GitJobChanged:
			why = tx.GitJobChanged()
		case j.Reason == proto.GitJobPushed:
			why = tx.GitJobPushed()
		case j.Reason == proto.GitJobDirty:
			why = tx.GitJobDirty()
		case j.Reason == proto.GitJobUnmerged:
			why = tx.GitJobUnmerged()
		case j.Reason == proto.GitJobTimeout:
			why = tx.GitJobTimeout()
		case j.Reason == "in_use":
			why = tx.GitJobWorktreeInUse()
		case j.Reason == "busy":
			why = tx.GitJobBusy()
		case j.ServeEnv:
			why = tx.GitJobServeEnv()
		case j.Exit >= 0:
			why = tx.GitJobExit(j.Exit)
		}
	}
	line := ui.Column(c.Key("git-job")).Shrink(0).Margin(0, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
		Padding(theme.Space(1), theme.Space(1), theme.Space(1), theme.Space(2.5)).Radius(t.Radius.Md).Background(t.Color.Base).
		Border(1, t.Color.Hairline)
	line.Children(func() {
		ui.Row(c).MinHeight(t.Height.Control).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
			if j.State == GitJobRunning {
				widget.Spinner(c, t.Icon.Small, t.Color.TextMuted, j.Started, false).Shrink(0)
			} else {
				icon(c, ic, t.Icon.Small, col).Shrink(0)
			}
			ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1.5)).AlignItems(ui.Baseline).Children(func() {
				text(c, what, t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(0)
				if why != "" {
					// Cut short in a narrow pane: the whole of it on hover.
					text(c, why, t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0).Tooltip(why)
				}
			})
			switch {
			case j.State == GitJobRunning:
				if widget.Button(c.Key("stop"), widget.Ghost, tx.GitJobCancel(), widget.Compact()).Clicked() {
					act(DoGitCancel)
				}
				return
			case j.Terminal:
				if widget.Button(c.Key("terminal"), widget.Secondary, tx.GitJobTerminal(), widget.Compact(), widget.Icon(icons.SquareTerminal)).Shrink(0).Clicked() {
					act(DoGitTerminal)
				}
			case j.State == GitJobFailed && j.Op == proto.GitRunBranchDelete && j.Reason == proto.GitJobUnmerged &&
				j.Branch != "" && j.BranchHash != "":
				if widget.Button(c.Key("force"), widget.Danger, tx.GitJobDeleteAnyway(), widget.Compact()).Shrink(0).Clicked() {
					d.branch.askDelete(id, d, j.Branch, j.BranchHash)
				}
			}
			if j.Output != "" && j.State == GitJobFailed {
				chev := icons.ChevronDown
				if j.open {
					chev = icons.ChevronUp
				}
				b := widget.IconButton(c.Key("output"), chev, tx.GitJobOutput(), widget.Compact()).Expanded(j.open).Shrink(0)
				if b.Clicked() {
					j.open = !j.open
				}
			}
			if widget.IconButton(c.Key("dismiss"), icons.X, tx.GitJobDismiss(), widget.Compact()).Shrink(0).Clicked() {
				act(DoGitDismiss)
			}
		})
		if !j.open || j.Output == "" {
			return
		}
		if j.Cut {
			text(c, tx.GitJobOutputCut(), t.Type.Caption, t.Color.TextMuted).Margin(theme.Space(1), 0, 0, 0)
		}
		out, _ := textsafe.Code(j.Output)
		ui.Scroll(c.Key("git-job-output")).MaxHeight(theme.Space(50)).Margin(theme.Space(1), theme.Space(1), theme.Space(1), 0).Children(func() {
			ui.Column(c).Selectable().Children(func() {
				ui.Text(c, out).Font(t.Font.Mono).FontSize(t.Type.Caption.Size).LineHeight(t.Type.LineHeight).
					TextColor(t.Color.TextSecondary)
			})
		})
	})
}

// gitJobDoneLine says a write that went as asked leaves a line: a commit,
// a branch made or deleted (with the commit that brings it back), and the
// network's three, whose outcome the list does not show. A switch shows in
// the header, the rest in the list.
func gitJobDoneLine(op string) bool {
	switch op {
	case proto.GitRunCommit, proto.GitRunBranchCreate, proto.GitRunBranchDelete:
		return true
	}
	return proto.GitRunSync(op)
}

// gitJobDoneWords are what a done job's line says, and the muted words
// after it.
func gitJobDoneWords(tx locales.Messages, d *Diff, j *GitJob) (what, why string) {
	short := func(h string) string { return textsafe.Line(h[:min(7, len(h))], 7) }
	name := textsafe.Line(j.Branch, 48)
	switch j.Op {
	case proto.GitRunCommit:
		return tx.GitJobCommitted(short(j.Hash), j.Files), ""
	case proto.GitRunBranchCreate:
		return tx.GitJobBranchCreated(name), ""
	case proto.GitRunBranchDelete:
		if j.BranchHash != "" {
			why = tx.GitJobBranchWas(short(j.BranchHash))
		}
		return tx.GitJobBranchDeleted(name), why
	case proto.GitRunFetch:
		return tx.GitJobFetched(), ""
	case proto.GitRunPull:
		return tx.GitJobPulled(), ""
	case proto.GitRunPush:
		if p := j.Push; p != nil {
			target := textsafe.Line(p.Remote+"/"+strings.TrimPrefix(p.Ref, "refs/heads/"), 64)
			if p.SetUpstream {
				return tx.GitJobPublished(target), ""
			}
			return tx.GitJobPushDone(target), ""
		}
		return tx.GitJobPushDone(textsafe.Line(d.Upstream, 64)), ""
	}
	return "", ""
}

// diffFolderEnd is the end of a folder's row in a group's tree while the
// tab writes: the lines added and removed in it, or in their place the
// buttons acting on the group's files under it.
func diffFolderEnd(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, r diffRow, row ui.Element) {
	var g diffGroup
	var files []DiffFile
	for _, f := range d.Files {
		if strings.HasPrefix(f.Path, r.dir+"/") && d.treePrefix(fileGroup(f))+r.dir == r.path {
			g, files = fileGroup(f), append(files, f)
		}
	}
	show := row.Hovered() || row.FocusWithin()
	var buttons func()
	if len(files) > 0 {
		buttons = func() { gitButtons(c, m, d, id, g, files, false, show) }
	}
	rowEnd(c, t, gitButtonsWidth(t, g), show && buttons != nil, func() { counts(c, t, r.added, r.removed) }, buttons)
}
