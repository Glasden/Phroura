package view

import (
	"path"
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

const (
	// diffListRows is how many changed files the list shows before it
	// scrolls, until the user drags it taller or shorter (§9.8); it then
	// shows half a row more, so that the cut says there are more.
	diffListRows = 6
	// diffListMinRows is the least the list can be dragged to, in rows.
	diffListMinRows = 1.5
	// diffBodyMin is the height dragging the list leaves the body.
	diffBodyMin = 120
	// diffHeadHeight is the height of each of the header's two rows.
	diffHeadHeight = 36
	// diffWorktreeRows is how many worktrees the popover shows before it
	// scrolls.
	diffWorktreeRows = 8
	// diffWorktreeRowsBranches is as many while the branches show under
	// them, a half to say there are more.
	diffWorktreeRowsBranches = 4.5
)

// diffSplitWidth is the body's width from which it shows the versions
// side by side; narrower, one over the other (§9.8).
const diffSplitWidth = 880

// diffView builds a diff tab (§9.8), the right island's tab id: the
// header, the changed files and the chosen one's change, or what stands
// for them.
func diffView(c *ui.Context, t *theme.Tokens, m *Model, id string, d *Diff) {
	tx := locales.In(c.Locale())
	act := func(k ActionKind) { m.do(Action{Kind: k, Tab: id}) }
	setWorktree := func(root string) { m.do(Action{Kind: DoDiffWorktree, Tab: id, Path: root}) }
	col := ui.Column(c.Key("diff-state")).Grow(1).Shrink(1).MinHeight(0)
	room := col.Bounds().H
	// The way back out of a commit is sent once the tab is built: the app
	// leaves the commit at once, and the rest of the frame is still its.
	back := false
	defer func() {
		if back {
			act(DoCompareClose)
		}
	}()
	col.Children(func() {
		// The dialog is the tab's whatever shows: it asks about the files
		// of the click, which may be gone from the list since.
		gitConfirmDialog(c, t, m, &d.confirm, d.Repo, id)
		gitBranchDialogs(c, t, m, d, id)
		// Files the user chooses open in the center: the list is all the tab
		// shows (ADR-0120 §3).
		d.listOnly = m.Settings.OpenIn == OpenInCenter
		if m.graph.open && m.graph.tab == id {
			// The full-window history shows the tab's commits and changes:
			// one list, one body, in one place at a time.
			return
		}
		switch d.State {
		case DiffLoading:
			ui.Column(c).Fill().Center().Children(func() {
				text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
			})
			return
		case DiffNotRepo:
			empty(c, t, icons.GitCompare, tx.DiffNotRepo(), "", "", nil)
			return
		case DiffNoGit:
			empty(c, t, icons.GitCompare, tx.DiffNoGit(), "", "", nil)
			return
		case DiffUnavailable:
			empty(c, t, icons.Unplug, tx.DiffUnavailable(), "", "", nil)
			return
		case DiffFailed:
			empty(c, t, icons.TriangleAlert, tx.DiffFailed(), "", tx.FileRetry(), func() { act(DoDiffRetry) })
			return
		}
		gitHead(c, t, m, id, d, act, setWorktree)
		open := func(hash string) { m.do(Action{Kind: DoHistoryOpen, Tab: id, Name: hash}) }
		// What lies over the list of files, which leaves the code its room.
		above := float32(2 * diffHeadHeight)
		switch {
		case d.Compare != nil:
			above += compareHead(c, t, m, d, func(k ActionKind) {
				if k == DoCompareClose {
					back = true
					return
				}
				act(k)
			}, true, id)
			if len(d.Files) == 0 {
				none := tx.CompareNoFiles()
				if d.Compare.Commit != nil {
					none = tx.CommitNoFiles()
				}
				empty(c, t, icons.GitCompare, none, "", "", nil)
				return
			}
		case d.Mode == DiffHistory:
			if !historyHead(c, t, m, d, act, id) {
				commits(c, t, m, d, id, act, open, "")
				// A switch, a pull or a push goes from the header in
				// History too: its line shows here.
				gitJobLine(c, t, m, d, id)
			}
			return
		default:
			diffHead(c, t, m, d, act, id)
			if len(d.Files) == 0 && d.Turn {
				// What the turn changed is all undone, or not in this repository.
				empty(c, t, icons.History, tx.DiffTurnClean(), "", "", nil)
				return
			}
			if len(d.Files) == 0 {
				diffClean(c, t, m, d, id, act, open)
				gitJobLine(c, t, m, d, id)
				return
			}
			// The commits that come in place of the changes are the
			// latest: from their top, wherever History was left.
			d.commitsTop, d.commitsWalk = true, -1
		}
		diffFiles(c, t, m, d, act, id, room, above)
		if !d.listOnly {
			diffBody(c, t, m, d, act, id)
		}
		// What lies under the body, which the list leaves room for: the
		// commit box, and the line of the last write, which the header's
		// branches and sync start whatever the list shows.
		under := ui.Column(c.Key("diff-under")).Shrink(0)
		d.underH = under.Bounds().H
		under.Children(func() {
			if d.Write && d.Compare == nil && d.Split {
				commitBox(c, t, m, d, id)
			}
			gitJobLine(c, t, m, d, id)
		})
	})
}

// diffClean stands for the changes while there are none (§9.8): what the
// agent narrowed the list to has none, or the working tree is clean, and
// then the latest commits show under the word, which is where the changes
// went.
func diffClean(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, act func(ActionKind), open func(string)) {
	tx := locales.In(c.Locale())
	if d.Filter != "" {
		// Not the tree: what the agent narrowed the list to.
		empty(c, t, icons.GitCompare, tx.DiffCleanUnder(textsafe.Line(d.Filter, 80)), "", tx.DiffFilterAll(), func() { act(DoDiffAll) })
		return
	}
	clean := tx.DiffClean()
	if len(d.History.Commits) == 0 {
		empty(c, t, icons.GitCompare, clean, "", "", nil)
		return
	}
	ui.Column(c).Shrink(0).Padding(theme.Space(5), theme.Space(4), theme.Space(4), theme.Space(4)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Children(func() {
		icon(c, icons.GitCompare, t.Icon.Large, t.Color.TextMuted)
		text(c, clean, t.Type.Heading, t.Color.Text)
	})
	ui.Row(c).Shrink(0).Padding(theme.Space(1), theme.Space(4)).Children(func() {
		text(c, tx.HistoryRecent(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
	})
	commits(c, t, m, d, id, act, open, "")
}

// diffHead is the header's second row over the changes (§9.8): what they
// are against, how often the view refreshes while the server polls, the
// lines added and removed, and whether the files show as a tree and long
// lines wrap.
func diffHead(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, act func(ActionKind), id string) {
	tx := locales.In(c.Locale())
	added, removed := 0, 0
	for _, f := range d.Files {
		added += f.Added
		removed += f.Removed
	}
	ui.Row(c).Height(diffHeadHeight).Shrink(0).Padding(0, theme.Space(2), 0, theme.Space(2)).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		diffBase(c, t, d, func(base string, fork bool) {
			kind := DoDiffBase
			if fork {
				kind = DoDiffFork
			}
			m.do(Action{Kind: kind, Tab: id, Name: base})
		}, func() { act(DoDiffTurn) }, func() { act(DoDiffRefs) })
		if d.Filter != "" {
			diffFilter(c, t, d.Filter, func() { act(DoDiffAll) })
		}
		if d.Poll > 0 {
			text(c, "· "+tx.DiffPoll(max(1, int(d.Poll.Seconds()+.5))), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		grow(c)
		counts(c, t, added, removed)
		diffOpenCenter(c, m, d, id)
		diffMdHead(c, d)
		treeToggle(c, t, &m.Settings.DiffTree)
		wrapToggle(c, t, m)
	})
}

// diffOpenCenter is the button of a Git tab's head that opens the chosen file's
// change as a change doc of the center, the keyboard going to it, while the body
// shows under the list (ADR-0120 §3); the list alone opens them as it is clicked.
func diffOpenCenter(c *ui.Context, m *Model, d *Diff, id string) {
	if d.listOnly || d.Chosen < 0 || d.Chosen >= len(d.Files) {
		return
	}
	if widget.IconButton(c, icons.PanelTop, locales.In(c.Locale()).DiffOpenInCenter(), widget.Compact()).Shrink(0).Clicked() {
		f := d.Files[d.Chosen]
		m.do(Action{Kind: DoChangeOpen, Tab: id, Path: f.Path, On: f.Staged, Item: 1})
	}
}

// chooseFile is the user's choosing file i of the list, key its row's: its change
// shows under the list, or, while the list is all the tab shows, opens as a change
// doc of the center, the keyboard staying in the list; choosing the chosen one
// again shows its doc (ADR-0120 §3).
func (d *Diff) chooseFile(m *Model, id string, i int, key string, act func(ActionKind)) {
	if i != d.Chosen {
		d.Chosen, d.listShown = i, key
		act(DoDiffChoose)
	}
	if d.listOnly {
		f := d.Files[i]
		m.do(Action{Kind: DoChangeOpen, Tab: id, Path: f.Path, On: f.Staged})
	}
}

// diffMd is the preview of a changed Markdown file's new version, which the user
// can choose over its change (ADR-0107 §1): show while chosen, for file, the entry
// it was chosen for; another entry shows its change again. buf, at, text and block
// keep the text it last read.
type diffMd struct {
	md    mdText
	show  bool
	file  string
	buf   *editor.Buffer
	at    uint64
	text  string
	block mdBlock
}

// markdown is the new version of f, whose change body is, which the user can
// choose to see as Markdown over its change, and why it cannot; ok is false unless
// the file is Markdown, loaded and not deleted.
func (p *diffMd) markdown(f DiffFile, body DiffBody) (s string, b mdBlock, ok bool) {
	if key := diffFileKey(f); key != p.file {
		p.file, p.show, p.md = key, false, mdText{}
	}
	if f.Status == 'D' || !mdIsFile(f.Path) || body.State != FileLoaded || body.Unknown || body.Code == nil || body.Code.New == nil {
		return "", mdOK, false
	}
	buf := body.Code.New
	if v := buf.Version() + 1; buf != p.buf || v != p.at {
		p.buf, p.at, p.text, p.block = buf, v, "", mdTooLong
		if buf.Len() <= chatMarkdownMost {
			p.text = buf.String()
			p.block = mdBlocked(p.text)
		}
	}
	return p.text, p.block, true
}

// markdown is diffMd's markdown for the chosen file.
func (d *Diff) markdown() (s string, b mdBlock, ok bool) {
	if d.Chosen < 0 || d.Chosen >= len(d.Files) {
		return "", mdOK, false
	}
	return d.md.markdown(d.Files[d.Chosen], d.Body)
}

// diffMdSwitch builds the control choosing between a Markdown file's change and
// the preview of its new version (ADR-0107 §1), the change first: the preview's
// segment disabled with why while why says it cannot show.
func diffMdSwitch(c *ui.Context, p *diffMd, why string) {
	tx := locales.In(c.Locale())
	p.md.seg = 0
	if p.show && why == "" {
		p.md.seg = 1
	}
	segs := []widget.IconSegment{
		{Icon: icons.GitCompare, Label: tx.MdDiff()},
		{Icon: icons.Eye, Label: tx.MdPreview(), Why: why},
	}
	track := widget.IconSegmented(c, &p.md.seg, segs).Label(tx.MdDiffView()).Shrink(0)
	if track.Changed() && (why == "" || p.md.seg == 0) {
		p.show = p.md.seg == 1
	}
}

// diffMdHead builds diffMdSwitch for the chosen file, if it is Markdown.
func diffMdHead(c *ui.Context, d *Diff) {
	if _, b, ok := d.markdown(); ok {
		diffMdSwitch(c, &d.md, mdWhy(locales.In(c.Locale()), b))
	}
}

// wrapToggle is the button a viewer's header has for whether long lines
// wrap (§9.11.3): one setting, for the file viewer and the changes alike.
func wrapToggle(c *ui.Context, t *theme.Tokens, m *Model) {
	s := &m.Settings
	b := widget.IconButton(c, icons.WrapText, locales.In(c.Locale()).PreviewWrap(), widget.Compact()).Checked(s.PreviewWrap).Shrink(0)
	if s.PreviewWrap {
		b.Background(t.Color.StateActive).TextColor(t.Color.Text)
	}
	if b.Clicked() {
		s.PreviewWrap = !s.PreviewWrap
	}
}

// diffWorktreeName is how the worktree w goes by in the chooser: its
// branch, or its commit while HEAD is detached.
func diffWorktreeName(w DiffWorktree) string {
	if w.Branch != "" {
		return textsafe.Line(w.Branch, 48)
	}
	return textsafe.Line(w.Head[:min(len(w.Head), 7)], 7)
}

// diffWorktreeLabel is diffWorktreeName, or what a worktree whose HEAD git
// could not read goes by, so that no row of the chooser is blank.
func diffWorktreeLabel(tx locales.Messages, w DiffWorktree) string {
	if name := diffWorktreeName(w); name != "" {
		return name
	}
	return tx.WorktreeHeadUnreadable()
}

// diffWorktreeKey is the worktree popover's state.
type diffWorktreeKey struct{}

// diffWorktree is the header's chooser of the repository's worktrees
// (§9.8), in the branch's place: the branch checked out where the tab
// looks, and a popover of them all, each with its branch, its changes and
// its path.
func diffWorktree(c *ui.Context, t *theme.Tokens, m *Model, id string, d *Diff, choose func(string)) {
	tx := locales.In(c.Locale())
	name := textsafe.Line(d.Branch, 48)
	for _, w := range d.Worktrees {
		if w.Path == d.Repo {
			name = diffWorktreeLabel(tx, w)
		}
	}
	b := ui.ButtonBase(c.Key("worktree")).Height(t.Chip.Height).Shrink(1).MinWidth(0).
		Margin(0, 0, 0, -theme.Space(1.5)).Padding(0, theme.Space(1.5)).Gap(theme.Space(1.5)).AlignItems(ui.Center).
		Radius(t.Chip.Radius).Label(tx.DiffWorktreeChoose()).Tooltip(textsafe.MiddlePath(d.Repo, 96))
	open := ui.Local(b, diffWorktreeKey{}, func() bool { return false })
	if b.Hovered() || *open {
		b.Background(t.Color.StateHover)
	}
	writes := d.Write || d.Runs
	if b.Clicked() {
		*open = !*open
		if *open && d.Runs {
			// The branches under the worktrees, read as it opens: they
			// are not kept up to date behind it.
			m.do(Action{Kind: DoDiffRefs, Tab: id})
		}
	}
	b.Children(func() {
		icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted).Shrink(0)
		mono(c, t, name, t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		icon(c, icons.ChevronDown, t.Icon.Small-2, t.Color.TextMuted).Shrink(0)
	})
	mainRoot := worktreeMainPath(d)
	widget.Popover(c, b, open, func(panel ui.Element) {
		panel.Width(t.Layout.DiffWorktree).Padding(theme.Space(1.5))
		ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
			text(c, tx.DiffWorktreeTitle(), t.Type.BodyStrong, t.Color.Text)
			grow(c)
			if writes && widget.Button(c, widget.Ghost, tx.WorktreeNew(), widget.Compact(), widget.Icon(icons.Plus)).
				Shrink(0).Clicked() {
				*open = false
				askNewWorktree(m, mainRoot, projectOfRepo(m, mainRoot), worktreeDefaultBase(d), id, false)
				c.Invalidate()
			}
		})
		rows := float32(diffWorktreeRows)
		if d.Runs {
			// The branches come under them: the two share the room.
			rows = diffWorktreeRowsBranches
		}
		ui.Scroll(c.Key("worktrees")).MaxHeight(rows * diffWorktreeRowHeight(t)).Children(func() {
			ui.Column(c).Children(func() {
				for _, w := range d.Worktrees {
					clicked, menuItem := diffWorktreeRow(c.Key(w.Path), t, tx, m, writes, w, w.Path == d.Repo)
					if clicked {
						*open = false
						if w.Path != d.Repo {
							choose(w.Path)
						}
					}
					if menuItem >= 0 {
						*open = false
						switch menuItem {
						case 0:
							if !m.NoTmux {
								openNewIn(m, diffNewAt{id}, w.Path)
							}
						case 1:
							m.do(Action{Kind: DoBrowseProject, Project: projectOfRepo(m, mainRoot), Dir: w.Path})
						case 2:
							c.WriteClipboard(w.Path)
						case 4:
							if !w.Main {
								askRemoveWorktree(m, mainRoot, id, w)
							}
						}
					}
				}
			})
		})
		if d.Runs {
			gitBranches(c, t, m, id, d, open, choose)
		}
	})
	// New session here, chosen in the popover, opens under the chooser.
	if m.forms.newAt == (diffNewAt{id}) {
		newSessionPopover(c, t, m, b, newFromWorktree)
	}
}

// diffNewAt is a Git tab's worktree chooser, the tab's id, as where the
// new-session popover opens from (sessionForms.newAt).
type diffNewAt struct{ tab string }

// diffWorktreeRowHeight is the height of a worktree's row in the popover.
func diffWorktreeRowHeight(t *theme.Tokens) float32 {
	return t.Height.MenuRow + theme.Space(5)
}

// diffWorktreeRow is one worktree in the popover: the check of the one
// shown, its branch, merge/session/change cues over its path, and an optional
// actions menu when writes are allowed. It returns whether the row was clicked
// and the menu index chosen (-1 for none).
func diffWorktreeRow(c *ui.Context, t *theme.Tokens, tx locales.Messages, m *Model, writable bool, w DiffWorktree, on bool) (bool, int) {
	name := diffWorktreeLabel(tx, w)
	shown := textsafe.MiddlePath(w.Path, 64)
	holder := ui.Row(c).Height(diffWorktreeRowHeight(t)).Shrink(0).AlignItems(ui.Center).
		Padding(0, theme.Space(1.5), 0, 0).Radius(t.Radius.Md)
	if holder.Hovered() {
		holder.Background(t.Color.StateHover)
	}
	clicked := false
	menuChosen := -1
	holder.Children(func() {
		row := ui.ButtonBase(c.Key("pick")).Grow(1).Shrink(1).MinWidth(0).Height(diffWorktreeRowHeight(t)).
			Padding(0, theme.Space(2), 0, theme.Space(2.5)).Gap(theme.Space(2)).
			AlignItems(ui.Center).Justify(ui.Start).Radius(t.Radius.Md).Label(name + " " + shown)
		if row.Hovered() {
			row.Background(t.Color.StateHover)
		}
		rowActive := holder.Hovered() || row.Hovered() || row.FocusVisible()
		mainCol := t.Color.TextMuted
		mergedCol := t.Color.Success
		sessionsCol := t.Color.TextMuted
		if rowActive {
			mainCol = t.Color.TextSecondary
			mergedCol = t.Color.TextSecondary
			sessionsCol = t.Color.TextSecondary
		}
		row.Children(func() {
			check := t.Color.Text
			if !on {
				check = ui.Transparent
			}
			icon(c, icons.Check, t.Icon.Small, check).Shrink(0)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.5)).Children(func() {
				ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
					mono(c, t, name, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
					if w.Main && !strings.EqualFold(name, tx.WorktreeMainBadge()) {
						text(c, tx.WorktreeMainBadge(), t.Type.Caption, mainCol).Shrink(0)
					} else if !w.Main && w.BaseKnown && w.Base != "" && w.Branch != "" && w.Branch != w.Base && w.BaseAhead == 0 {
						text(c, tx.WorktreeMerged(textsafe.Line(w.Base, 16)), t.Type.Caption, mergedCol).Shrink(0)
					}
					grow(c)
					if sessions := worktreeSessionCount(m, w.Path, w.Sessions); sessions > 0 {
						text(c, tx.WorktreeSessionsCount(sessions), t.Type.Caption, sessionsCol).Shrink(0)
					}
					switch {
					case w.Changes > 0:
						text(c, tx.DiffWorktreeChanges(w.Changes), t.Type.Caption, t.Color.TextSecondary).Shrink(0)
					case w.Changes == 0:
						text(c, tx.DiffWorktreeClean(), t.Type.Caption, t.Color.TextSecondary).Shrink(0)
					}
				})
				mono(c, t, shown, t.Type.Caption, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			})
		})
		clicked = row.Clicked()
		if writable {
			moreBtn := widget.IconButton(c.Key("more"), icons.Ellipsis, tx.WorktreeMenuMore(), widget.Compact()).Shrink(0)
			menuOpen := ui.Local(moreBtn, moreKey{}, func() bool { return false })
			if moreBtn.Clicked() {
				*menuOpen = !*menuOpen
			}
			menuChosen = widget.Menu(c, moreBtn, menuOpen, worktreeDiffMenuItems(tx, m, w.Main, writable))
		}
	})
	return clicked, menuChosen
}

// diffFilter is the header's chip of the path an agent's diff.open
// narrowed the list to (§9.8), which would otherwise pass for all the
// changes: clicking it lists them all.
func diffFilter(c *ui.Context, t *theme.Tokens, filter string, all func()) {
	label := locales.In(c.Locale()).DiffFilterAll()
	st := t.Chip.Port
	b := ui.ButtonBase(c).Label(label).Tooltip(label).Height(t.Chip.Height).Shrink(1).MinWidth(0).
		Padding(0, theme.Space(1.5), 0, theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Chip.Radius).Background(st.Background).Transition(t.Motion.Colors())
	if b.Hovered() {
		b.Background(t.Color.StateActive)
	}
	if b.Clicked() {
		all()
	}
	b.Children(func() {
		icon(c, icons.ListFilter, t.Icon.Small, st.Text).Shrink(0)
		mono(c, t, textsafe.Line(filter, 80), t.Type.Caption, st.Text).Shrink(1).MinWidth(0)
		icon(c, icons.X, t.Icon.Small, st.Text).Shrink(0)
	})
}

// diffBaseState is the base popover's state: whether it shows, what is
// typed, whether that is no revision, and whether its field is to take
// the focus.
type diffBaseState struct {
	open, bad, focus bool
	typed            string
}

type diffBaseKey struct{}

// diffBaseRows is how many branches the base's popover shows before they
// scroll.
const diffBaseRows = 6

// diffBase is the header's "against HEAD", a button opening what to
// compare with (§9.8): HEAD; the branch's upstream, which is what a push
// would send; the commit where the branch forked from the repository's
// main one, which is all the branch did; or a branch, tag or commit typed
// or picked among the repository's branches, which what is typed narrows.
// A revision must be one protocol §6.8 lets go to git. Under HEAD, the turn
// of the session's Chat's latest card while there is one (ADR-0040), which
// setTurn chooses. refs asks for the branches as the popover opens.
func diffBase(c *ui.Context, t *theme.Tokens, d *Diff, setBase func(base string, fork bool), setTurn, refs func()) {
	tx := locales.In(c.Locale())
	base := d.Base
	if base == "" {
		base = "HEAD"
	}
	// A commit chosen as the base, from History, shows as its short hash.
	label := tx.DiffBase(textsafe.Line(short(base), 32))
	switch {
	case d.Turn:
		label = tx.DiffBaseTurn()
	case d.Fork:
		label = tx.DiffBaseFork(textsafe.Line(short(base), 32))
	}
	b := ui.ButtonBase(c.Key("base")).Height(t.Chip.Height).Shrink(1).MinWidth(0).Padding(0, theme.Space(1.5)).
		Gap(theme.Space(1)).AlignItems(ui.Center).Radius(t.Chip.Radius).Label(tx.DiffBaseChoose())
	st := ui.Local(b, diffBaseKey{}, func() diffBaseState { return diffBaseState{} })
	if b.Hovered() || st.open {
		b.Background(t.Color.StateHover)
	}
	if b.Clicked() {
		st.open = !st.open
		st.typed, st.bad, st.focus = "", false, st.open
		if st.open {
			refs()
		}
	}
	b.Children(func() {
		text(c, label, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		icon(c, icons.ChevronDown, t.Icon.Small-2, t.Color.TextMuted)
	})
	choose := func(rev string, fork bool) {
		if !proto.ValidGitRevision(rev) {
			st.bad = true
			return
		}
		st.open = false
		// Out of the last turn, back to a revision, even the one waiting.
		if d.Turn || rev != base || fork != d.Fork {
			setBase(rev, fork)
		}
	}
	// row is a row of the popover named name, checked while on, that does
	// pick as it is clicked.
	row := func(key, name string, on bool, pick func()) {
		row := ui.ButtonBase(c.Key(key)).Height(t.Height.MenuRow).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).
			AlignItems(ui.Center).Justify(ui.Start).Radius(t.Radius.Md).Label(name)
		if row.Hovered() {
			row.Background(t.Color.StateHover)
		}
		row.Children(func() {
			check := t.Color.Text
			if !on {
				check = ui.Transparent
			}
			icon(c, icons.Check, t.Icon.Small, check)
			text(c, name, t.Type.Body, t.Color.Text).Shrink(1).MinWidth(0)
		})
		if row.Clicked() {
			pick()
		}
	}
	// option is a row that chooses rev, checked while it is what the changes
	// are against.
	option := func(key, name, rev string, fork bool) {
		row(key, name, !d.Turn && base == rev && fork == d.Fork, func() { choose(rev, fork) })
	}
	var in ui.Element
	widget.Popover(c, b, &st.open, func(panel ui.Element) {
		panel.Width(t.Layout.DiffBase).Padding(theme.Space(1.5))
		ui.Column(c).Children(func() {
			ui.Row(c).Padding(theme.Space(2), theme.Space(2.5)).Children(func() {
				text(c, tx.DiffBaseTitle(), t.Type.BodyStrong, t.Color.Text)
			})
			option("head", tx.DiffBaseHead(), "HEAD", false)
			if d.Turn || d.TurnOffered {
				row("turn", tx.DiffBaseTurnOption(), d.Turn, func() {
					st.open = false
					if !d.Turn {
						setTurn()
					}
				})
			}
			if up := d.Upstream; up != "" && proto.ValidGitRevision(up) {
				option("upstream", tx.DiffBaseUpstream(textsafe.Line(up, 48)), up, false)
			}
			if main := d.Refs.Default; main != "" && main != d.Branch && proto.ValidGitRevision(main) {
				option("fork", tx.DiffBaseForkOf(textsafe.Line(main, 48)), main, true)
			}
			ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1.5), 0).Background(t.Color.Hairline)
			ui.Column(c).Padding(theme.Space(1), theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).Gap(theme.Space(2.5)).Children(func() {
				formField(c, t, tx.DiffBaseRev(), func() {
					in = textField(c, t, &st.typed, tx.DiffBaseRev(), "main", true)
					if in.Changed() {
						st.bad = false
					}
				})
				if st.bad {
					hint(c, t, tx.DiffBaseInvalid())
				}
				ui.Row(c).Children(func() {
					grow(c)
					apply := widget.Button(c, widget.Primary, tx.DiffBaseApply(), widget.Compact(), widget.Disabled(strings.TrimSpace(st.typed) == ""))
					if strings.TrimSpace(st.typed) != "" && (apply.Clicked() || in.Submitted()) {
						choose(strings.TrimSpace(st.typed), false)
					}
				})
			})
			diffBaseBranches(c, t, d, strings.TrimSpace(st.typed), func(name string) { choose(name, false) })
		})
	})
	if st.open && st.focus && in.Valid() {
		in.Focus()
		st.focus = false
	}
}

// diffBaseBranches is the base popover's list of the repository's branches
// but the one checked out, those with typed in their names while something
// is typed, the newest first as the server lists them; nothing while there
// are none. choose is given the one clicked.
func diffBaseBranches(c *ui.Context, t *theme.Tokens, d *Diff, typed string, choose func(string)) {
	tx := locales.In(c.Locale())
	var shown []DiffBranch
	for _, b := range d.Refs.Branches {
		if b.Name == d.Branch && !b.Remote || !proto.ValidGitRevision(b.Name) {
			continue
		}
		if typed == "" || strings.Contains(strings.ToLower(b.Name), strings.ToLower(typed)) {
			shown = append(shown, b)
		}
	}
	if len(shown) == 0 {
		return
	}
	ui.Box(c).Height(1).Shrink(0).Margin(0, 0, theme.Space(1.5), 0).Background(t.Color.Hairline)
	ui.Row(c).Padding(theme.Space(1), theme.Space(2.5)).Children(func() {
		text(c, tx.DiffBaseBranches(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
	})
	row := t.Height.Control
	ui.Scroll(c.Key("branches")).MaxHeight((diffBaseRows + .5) * row).Children(func() {
		ui.Column(c).Children(func() {
			for _, b := range shown {
				name := textsafe.Line(b.Name, 96)
				key := "branch:" + b.Name
				if b.Remote {
					key = "remote:" + b.Name
				}
				r := ui.ButtonBase(c.Key(key)).Height(row).Shrink(0).Padding(0, theme.Space(2.5)).Gap(theme.Space(2)).
					AlignItems(ui.Center).Radius(t.Radius.Md).Label(name)
				if r.Hovered() {
					r.Background(t.Color.StateHover)
				}
				r.Children(func() {
					fg := t.Color.Text
					if b.Remote {
						fg = t.Color.TextSecondary
					}
					mono(c, t, name, t.Type.Small, fg).Grow(1).Shrink(1).MinWidth(0)
					text(c, commitWhen(c, tx, b.Time), t.Type.Caption, t.Color.TextSecondary).Shrink(0)
				})
				if r.Clicked() {
					choose(b.Name)
				}
			}
		})
	})
}

// diffFiles is the list of changed files (§9.8), each a row of git's
// letter, the path, its directory muted, and the lines added and removed,
// and the handle under it: diffListRows high until the user drags it,
// never higher than its rows and never leaving the body less than
// diffBodyMin of room, the diff tab's height, under the above of the
// header. While Split, each group has a heading over its rows, and while
// the tab writes, each row and heading its buttons (gitwrite.go). Choosing
// a file shows its change.
func diffFiles(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, act func(ActionKind), id string, room, above float32) {
	tx := locales.In(c.Locale())
	row, gap := t.Height.Control, theme.Space(.5)
	pad := theme.Space(.5)
	// The groups that have files, in their order; one of all for no Split.
	groups := []diffGroup{groupUnstaged}
	if d.Split {
		groups = groups[:0]
		for _, g := range []diffGroup{groupConflicts, groupStaged, groupUnstaged} {
			if slices.ContainsFunc(d.Files, func(f DiffFile) bool { return fileGroup(f) == g }) {
				groups = append(groups, g)
			}
		}
	}
	listed, listRows := len(d.Files), float32(diffListRows)
	var tree [][]diffRow
	if m.Settings.DiffTree {
		d.openToChosen()
		tree = make([][]diffRow, len(groups))
		listed = 0
		for i, g := range groups {
			tree[i] = d.groupTree(g)
			listed += len(tree[i])
		}
		row, gap, listRows = t.Height.Compact, 0, diffTreeListRows
	}
	if d.Split {
		listed += len(groups)
	}
	high := func(rows float32) float32 { return rows*row + (rows-1)*gap + 2*pad }
	rows := high(float32(listed))
	least := min(rows, high(diffListMinRows))
	most := high(listRows + .5)
	if m.Panes.DiffList > 0 {
		most = m.Panes.DiffList
	}
	split := theme.Space(2)
	// What else lies between the head and the code, and under the code.
	notes := d.underH
	if d.Truncated {
		notes += theme.Space(1) + t.Type.Caption.Size*t.Type.LineHeight
	}
	if b := d.Body; b.Hidden > 0 && b.State == FileLoaded {
		notes += t.Height.Control + theme.Space(1) + theme.Space(2) + theme.Space(2)
	}
	// Room is the last frame's: there is none yet on the first.
	fit := func(h float32) float32 {
		if room > 0 {
			h = min(h, room-above-split-notes-diffBodyMin)
		}
		return max(least, h)
	}
	shown := fit(min(most, rows))
	list := ui.Scroll(c.Key("diff-files")).Shrink(0).Height(shown).
		Margin(0, theme.Space(2))
	if d.listOnly {
		// The body's room is the list's: no handle to share it.
		list.Height(0).Grow(1).Shrink(1).MinHeight(0)
	}
	// What a row's menu chose, done once the rows are built: a write may
	// change the list at once.
	var menu func()
	defer func() {
		if menu != nil {
			menu()
		}
	}()
	list.Children(func() {
		ui.Column(c).Padding(pad, 0).Gap(gap).Children(func() {
			for gi, g := range groups {
				if d.Split {
					diffGroupHead(c, t, m, d, id, g, groupFiles(d.Files, g), row)
				}
				if m.Settings.DiffTree {
					diffTreeFiles(c, t, m, d, id, tree[gi], row, act, &menu)
					continue
				}
				for i, f := range d.Files {
					if d.Split && fileGroup(f) != g {
						continue
					}
					diffFileRow(c, t, m, d, id, i, row, act, &menu)
				}
			}
		})
	})
	if d.Truncated {
		ui.Row(c).Shrink(0).Padding(theme.Space(1), theme.Space(4), 0, theme.Space(4)).Children(func() {
			text(c, tx.DiffTruncated(len(d.Files)), t.Type.Caption, t.Color.TextMuted)
		})
	}
	if d.listOnly {
		return
	}
	// Past its rows the list stops, but the height dragged to is kept, for
	// a longer list.
	dragged := widget.RowSplitter(c, t, "diff-split", split, shown, func(h float32) {
		if h > 0 {
			h = fit(h)
		}
		m.Panes.DiffList = h
	})
	if dragged {
		m.do(Action{Kind: DoLayoutChanged})
	}
}

// diffFileKey is the identity of a changed file's row.
func diffFileKey(f DiffFile) string {
	if f.Staged {
		return f.Path + "\x00staged"
	}
	return f.Path
}

// diffFileRow is file i's row of the flat list, height high; what its menu
// chooses goes into menu, to be done once the rows are built.
func diffFileRow(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, id string, i int, height float32, act func(ActionKind), menu *func()) {
	f := d.Files[i]
	key := diffFileKey(f)
	b := ui.ButtonBase(c.Key(key)).Height(height).Shrink(0).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
		Gap(theme.Space(2)).AlignItems(ui.Center).Label(textsafe.MiddlePath(f.Path, 96))
	on := i == d.Chosen
	switch {
	case on:
		b.Background(t.Color.StateActive)
	case b.Hovered():
		b.Background(t.Color.StateHover)
	}
	if on && d.listShown != key {
		d.listShown = key
		b.ScrollIntoView()
	}
	if b.Clicked() && (!on || d.listOnly) {
		d.chooseFile(m, id, i, key, act)
	}
	b.Children(func() {
		mono(c, t, string(f.Status), t.Type.Caption, statusColor(t, f.Status)).Width(theme.Space(3)).Shrink(0)
		diffPath(c, t, f, on)
		if d.Split && d.Write {
			diffRowEnd(c, t, m, d, id, f, b)
		} else {
			counts(c, t, f.Added, f.Removed)
		}
	})
	fileRowMenu(c, m, d, id, f, b, menu)
}

// diffPath is a changed file's path in the list: its directory muted and
// its name in Text, weight 500 while chosen; a renamed file's old path
// before it, muted.
func diffPath(c *ui.Context, t *theme.Tokens, f DiffFile, on bool) {
	ui.Row(c).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
		if f.Old != "" {
			mono(c, t, textsafe.MiddlePath(f.Old, 40)+" → ", t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		dir, base := path.Split(f.Path)
		if dir != "" {
			mono(c, t, textsafe.MiddlePath(dir, 56), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
		name := mono(c, t, textsafe.Line(base, 80), t.Type.Small, t.Color.Text).Shrink(0).MaxWidth(280)
		if on {
			name.FontWeight(theme.Medium)
		}
	})
}

// diffBody is the chosen file's change (§9.8): a notice of hidden
// characters, then the versions in a box on Stage as the file viewer's
// code (§9.11.3), one over the other, side by side from diffSplitWidth;
// or what stands for them.
func diffBody(c *ui.Context, t *theme.Tokens, m *Model, d *Diff, act func(ActionKind), id string) {
	if d.Chosen < 0 || d.Chosen >= len(d.Files) {
		grow(c)
		return
	}
	f := d.Files[d.Chosen]
	// The hunks take their own buttons while the tab writes and the server
	// says the file's bytes are the text shown (protocol §6.8).
	var hw *hunkWrite
	if d.Split && d.Write && d.Compare == nil && d.Body.Hunks && fileGroup(f) != groupConflicts {
		hw = &hunkWrite{m: m, site: hunkSite{id: id, repo: d.Repo, body: d.Body, busy: d.gitBusy(), confirm: &d.confirm}, f: f}
	}
	changeBody(c, t, m, id, d.Repo, f, d.Body, &d.md, 0, hw, func() { act(DoDiffChoose) })
}

// changeBody is the change body of the file f of the worktree repo, as a Git tab
// shows its chosen file's and a change doc its own (ADR-0120 §2), the tab or the
// doc id: a notice of hidden characters, then the versions, or the preview of a
// Markdown file's new version while md says so, or what stands for them; retry
// reads it again. inset is the room left and right of the code past the island's.
func changeBody(c *ui.Context, t *theme.Tokens, m *Model, id, repo string, f DiffFile, b DiffBody, md *diffMd, inset float32,
	hw *hunkWrite, retry func()) {
	tx := locales.In(c.Locale())
	// The handle above leaves room over the code, a notice none under it.
	var top float32
	if b.Hidden > 0 && b.State == FileLoaded {
		strip(c, t, icons.TriangleAlert, t.Color.Warning, tx.FileHidden(b.Hidden), nil)
		top = theme.Space(2)
	}
	key := "diff-body-" + diffFileKey(f)
	ui.Column(c.Key(key)).Grow(1).Shrink(1).MinHeight(0).Padding(0, inset).Children(func() {
		switch {
		case b.State == FileLoading:
			ui.Column(c).Fill().Center().Children(func() {
				text(c, tx.FileLoading(), t.Type.Small, t.Color.TextMuted)
			})
		case b.Unknown:
			empty(c, t, icons.History, tx.DiffTurnUnknown(), tx.DiffTurnUnknownWhy(), "", nil)
		case b.State == FileBinary:
			empty(c, t, icons.File, tx.DiffBinary(), "", "", nil)
		case b.State == FileTooLarge:
			empty(c, t, icons.FileText, tx.DiffTooLarge(), "", "", nil)
		case b.State != FileLoaded || b.Code == nil:
			empty(c, t, icons.TriangleAlert, tx.DiffFileFailed(), "", tx.FileRetry(), retry)
		default:
			if s, blk, ok := md.markdown(f, b); ok && md.show && blk == mdOK {
				// Its links go from where the file is in the worktree.
				file := path.Join(repo, f.Path)
				mdPage(c, t, &md.md, s, top, theme.Space(2.5), func(link string) { m.mdFileLink(&md.md, id, file, s, link) })
				return
			}
			diffCode(c, t, b.Code, f.Path, top, m.Settings.PreviewWrap, hw)
		}
	})
}

// diffCode lays out and themes the versions as the file viewer's code
// (§9.11.3), read only, in a box on Stage inset in the island, top under
// what is above it; bar, unless nil, fills the bar of the hunk under the
// pointer or the caret.
func diffCode(c *ui.Context, t *theme.Tokens, dv *editor.DiffState, name string, top float32, wrap bool, hw *hunkWrite) {
	box := ui.Box(c).Grow(1).Shrink(1).MinHeight(0).Margin(top, theme.Space(2.5), theme.Space(2.5), theme.Space(2.5)).
		Padding(theme.Space(1), 0).Radius(t.Radius.Lg).Background(t.Color.Stage).Border(1, t.Color.Hairline).Clip()
	dv.Editable = false
	dv.Wrap = wrap
	dv.Theme = t.Code.DiffTheme
	dv.Font = ui.Font{Family: t.Font.Mono, Size: t.Type.Small.Size, Features: "calt=0, liga=0"}
	dv.Indicators = editor.DiffClassic
	dv.HunkActions, dv.RenderHunkActions = hw != nil, nil
	if hw != nil {
		dv.RenderHunkActions = func(c *ui.Context, el ui.Element, a *editor.DiffHunkActions) {
			gitHunkBar(c, t, hw.m, hw.site, hw.f, el, a)
		}
	}
	dv.Layout = editor.DiffUnified
	if box.Bounds().W >= diffSplitWidth {
		dv.Layout = editor.DiffSplit
	}
	box.Label(path.Base(name)).Children(func() {
		v := editor.DiffView(c, dv).Fill()
		if hw != nil {
			gitHunkKeys(c, v, dv, hw)
		}
	})
}

// counts shows +added -removed in tabular digits.
func counts(c *ui.Context, t *theme.Tokens, added, removed int) {
	ui.Row(c).Gap(theme.Space(1.5)).Shrink(0).Children(func() {
		if added > 0 {
			mono(c, t, "+"+strconv.Itoa(added), t.Type.Caption, t.Diff.AddedCount)
		}
		if removed > 0 {
			mono(c, t, "-"+strconv.Itoa(removed), t.Type.Caption, t.Diff.RemovedCount)
		}
	})
}

// statusColor is the color of a git status letter (§5.4).
func statusColor(t *theme.Tokens, s byte) ui.Color {
	switch s {
	case 'M':
		return t.Diff.Modified
	case 'A':
		return t.Diff.Addition
	case 'D':
		return t.Diff.Deletion
	case 'R':
		return t.Diff.Renamed
	case 'U':
		return t.Diff.Conflict
	case '!':
		// A last turn's file whose earlier side is not known (ADR-0040).
		return t.Color.TextMuted
	}
	return t.Diff.Untracked
}
