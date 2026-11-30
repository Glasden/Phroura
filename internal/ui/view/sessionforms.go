package view

import (
	"cmp"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// sessionForms are what the user opens about sessions (§9.13): the
// dialogs confirming a close and taking a new name, the popover making a
// new session, and the folder picker it opens. They are the view's own
// state.
type sessionForms struct {
	closeOpen  bool
	closing    string
	renameOpen bool
	renaming   string
	rename     string // the name being typed
	// closeRemember is the close dialog's "don't ask again" (closeDialog).
	closeRemember bool
	// newOpen is the new-session popover, by the button it opened from,
	// and newWas whether it showed in the last frame.
	newOpen, newWas [newFroms]bool
	// newAt is which worktree's or project's popover it is while it opens
	// from newFromWorktree: a worktreeHeadKey for a worktree's header in the
	// left column, a projectNewAt for a project header's …, a diffNewAt for a
	// Git tab's worktree chooser.
	newAt    any
	form     newForm
	pick     dirPick
	project  projectForms
	worktree worktreeForms
}

// newFrom is a button that opens the new-session popover. The left
// column's + adds a project (ADR-0032).
type newFrom int

const (
	newFromTabBar newFrom = iota // the terminal tab bar's +
	newFromEmpty                 // the empty island's button
	// newFromWorktree: a worktree's New session here, from its header's + or
	// menu in the left column, or its menu in a Git tab's chooser; or a
	// project header's … (newAt).
	newFromWorktree
	newFroms
)

// newForm is what the new-session popover holds while it shows.
type newForm struct {
	dir string // where the session starts
	// picked is the folder last chosen in the folder picker, which the
	// dropdown offers beside the projects' until the popover closes.
	picked string
}

// dirPick is the folder picker (§9.13) from frame to frame: a dialog the
// popover gives way to, and comes back from as it closes.
type dirPick struct {
	open bool
	from newFrom // the button the popover opened from
	// project: the picker chooses a folder to add as a project (ADR-0032),
	// for the add-project popover opened from addFrom, not one to start a
	// session in.
	project bool
	addFrom addFrom
	added   bool // the folder chosen went to the projects
	// dest: the picker chooses where entries of the file browser are moved
	// or copied (ADR-0059), not a folder for a session or a project.
	dest   *pickDest
	crumbs crumbFold
	// path is the path field, and pathFor the folder it last followed: the
	// field shows where the picker is until the user types.
	path, pathFor string
	// follow gives the focus to the new folder's rows as they come, when the
	// keys took the user there: the row that had it is gone. focusPath gives it
	// to the path field: a click leaves no focus to see, for Enter to go on
	// from unseen.
	follow, focusPath bool
	// after is a folder to choose once the picker has looked at it: one
	// typed, which it goes to first to see whether it is there, or one it
	// made; afterSeq the picker's Seq as it was asked, before which what it
	// shows does not answer.
	after    string
	afterSeq uint64
	// create is the missing folder the confirmation over the picker asks to
	// make, while createOpen (§9.13).
	create     string
	createOpen bool
}

// newCardColumns is how many cards the new-session popover has in a row,
// and pickRows how many subfolders the folder picker shows at once.
const (
	newCardColumns = 3
	pickRows       = 9
)

func askClose(m *Model, name string) {
	m.forms.closing, m.forms.closeOpen = name, true
}

func askRename(m *Model, name string) {
	m.forms.renaming, m.forms.rename, m.forms.renameOpen = name, name, true
}

// toggleNew opens the new-session popover from from, or closes it: in the
// shown session's project, else the first project, else at home.
func toggleNew(m *Model, from newFrom) {
	if m.forms.newOpen[from] {
		m.forms.newOpen[from] = false
		return
	}
	f := newForm{dir: "~"}
	if g, ok := m.groupOf(m.Shown); ok && !g.Other && g.Dir != "" {
		f.dir = g.Dir
	} else if ps := m.projects(); len(ps) > 0 && ps[0].Dir != "" {
		f.dir = ps[0].Dir
	}
	m.forms.form = f
	m.forms.newOpen = [newFroms]bool{}
	m.forms.newOpen[from] = true
}

// openNewIn opens the new-session popover from the worktree or project at,
// under its + or …, or its Git tab's chooser, with dir chosen. What the session
// runs stays the user's to choose (§9.13): a header has no room for a button
// per agent, and the first card takes the focus, so Enter makes what the
// first button on the projects' rows would.
func openNewIn(m *Model, at any, dir string) {
	f := &m.forms
	f.form = newForm{dir: dir}
	f.newAt = at
	f.newOpen = [newFroms]bool{}
	f.newOpen[newFromWorktree] = true
	// Another worktree's may have shown in the last frame: this one opens
	// anew, and its first card takes the focus.
	f.newWas[newFromWorktree] = false
}

// toggleNewIn is openNewIn from at's +, which closes the popover as it
// shows from there.
func toggleNewIn(m *Model, at any, dir string) {
	if m.forms.newOpen[newFromWorktree] && m.forms.newAt == at {
		m.forms.newOpen[newFromWorktree] = false
		return
	}
	openNewIn(m, at, dir)
}

// newShowsAt reports whether the new-session popover shows from at, or gives
// way to its folder picker, which it comes back from: the buttons of a header
// it opened from stay while it does.
func newShowsAt(m *Model, at any) bool {
	f := &m.forms
	if f.newAt != at {
		return false
	}
	return f.newOpen[newFromWorktree] || f.pick.open && !f.pick.project && f.pick.dest == nil && f.pick.from == newFromWorktree
}

// groupOf returns the group of the session named name.
func (m *Model) groupOf(name string) (Group, bool) {
	for _, g := range m.Groups {
		for _, s := range g.Sessions {
			if s.Name == name {
				return g, true
			}
		}
	}
	return Group{}, false
}

// taken reports whether a session is named name.
func (m *Model) taken(name string) bool {
	_, ok := m.session(name)
	return ok
}

// sessionDialogs builds the dialogs about sessions while they show.
func sessionDialogs(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	f := &m.forms
	if widget.ConfirmDialog(c, &f.closeOpen, widget.Confirm{
		Title:  tx.SessionCloseTitle(textsafe.Line(f.closing, 64)),
		Body:   tx.SessionCloseBody(),
		Action: tx.SessionMenuClose(),
		Danger: true,
	}) {
		m.do(Action{Kind: DoCloseSession, Session: f.closing})
	}
	widget.Dialog(c, &f.renameOpen, tx.SessionRenameTitle(), func() ui.Element {
		problem := ""
		switch {
		case f.rename == f.renaming:
		case !proto.ValidNewSessionName(f.rename):
			problem = tx.SessionNameInvalid(proto.MaxSessionNameLen)
		case m.taken(f.rename):
			problem = tx.SessionNameTaken()
		}
		var in, cancel, ok ui.Element
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			in = textField(c, t, &f.rename, tx.SessionNameLabel(), "", true)
			hint(c, t, problem)
		})
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			ok = widget.Button(c, widget.Primary, tx.SessionRenameAction(), widget.Disabled(problem != ""))
		})
		if cancel.Clicked() {
			f.renameOpen = false
		}
		if problem == "" && (ok.Clicked() || in.Submitted()) {
			f.renameOpen = false
			if f.rename != f.renaming {
				m.do(Action{Kind: DoRenameSession, Session: f.renaming, Name: f.rename})
			}
		}
		return in
	})
	projectDialogs(c, t, m)
	worktreeDialogs(c, t, m)
	dirPickerDialog(c, t, m)
}

// newSessionPopover builds the new-session popover (§9.13) below anchor
// while it shows from from: the directory, and a card for each thing a
// session can run, a click on which makes it. The user opened it (§8 rule
// 6): the first card on the projects' rows takes the focus, so that Enter
// makes the session as it stands.
func newSessionPopover(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element, from newFrom) {
	open := &m.forms.newOpen[from]
	opening := *open && !m.forms.newWas[from]
	var first ui.Element
	widget.Popover(c, anchor, open, func(panel ui.Element) {
		panel.Width(t.Layout.NewSession).Padding(theme.Space(4)).Children(func() {
			ui.Column(c).Gap(theme.Space(3)).Children(func() {
				first = newSessionForm(c, t, m, from)
			})
		})
	})
	if opening && *open && first.Valid() {
		first.Focus()
	}
	m.forms.newWas[from] = *open
}

// newSessionForm builds the new-session popover's content, and returns the
// card to give the focus to.
func newSessionForm(c *ui.Context, t *theme.Tokens, m *Model, from newFrom) ui.Element {
	tx := locales.In(c.Locale())
	f := &m.forms.form
	text(c, tx.SidebarNewSession(), t.Type.Body, t.Color.Text).FontWeight(theme.Semibold)
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			fieldName(c, t, tx.NewSessionProject())
			grow(c)
			if widget.Button(c, widget.Ghost, tx.NewSessionOtherDir(), widget.Compact(), widget.Icon(icons.FolderOpen)).
				Shrink(0).Clicked() {
				startPick(m, from)
				c.Invalidate()
			}
		})
		projDir := f.dir
		grp := m.groupForSessionDir(f.dir)
		if grp != nil {
			projDir = grp.Dir
		}
		chosenProj := projDir
		widget.Select(c, &chosenProj, m.dirOptions(f)).Label(tx.NewSessionProject())
		if chosenProj != projDir {
			f.dir = chosenProj
			grp = m.groupForSessionDir(f.dir)
		}
		if grp != nil && (grp.CanWorktree || len(grp.Worktrees) > 1) {
			ui.Row(c).AlignItems(ui.Center).Margin(theme.Space(1.5), 0, 0, 0).Children(func() {
				fieldName(c, t, tx.WorktreeLabel())
				grow(c)
				if !m.NoTmux && grp.CanWorktree && widget.Button(c, widget.Ghost, tx.WorktreeNew(), widget.Compact(), widget.Icon(icons.Plus)).
					Shrink(0).Clicked() {
					m.forms.newOpen[from] = false
					askNewWorktree(m, mainPathOfGroup(*grp), grp.Project, grp.DefaultBranch, "", true)
					c.Invalidate()
				}
			})
			if len(grp.Worktrees) > 1 {
				widget.Select(c, &f.dir, worktreeOptions(tx, grp.Worktrees)).Label(tx.WorktreeLabel())
			}
		}
		// A click on a card makes the session, with nothing to confirm after
		// it: the path says where, which a project's name may not.
		where := textsafe.MiddlePath(f.dir, 40)
		line := mono(c, t, where, t.Type.Caption, t.Color.TextMuted)
		if where != f.dir {
			line.Tooltip(textsafe.Line(f.dir, 0))
		}
	})
	var first ui.Element
	formField(c, t, tx.NewSessionRun(), func() {
		first = newCards(c, t, m, from)
	})
	return first
}

// newCards builds the cards of what a session can run, in the order of the
// projects' rows, and returns the first card on them. They are one stop of
// Tab: Left and Right go along them, Up and Down from row to row.
func newCards(c *ui.Context, t *theme.Tokens, m *Model, from newFrom) ui.Element {
	tx := locales.In(c.Locale())
	f := &m.forms.form
	entries := quickAll(&m.Settings, tx)
	first := quickFirst(&m.Settings)
	grid := ui.Grid(c).Columns(newCardColumns).Gap(theme.Space(2)).FocusGroup(ui.Horizontal).Label(tx.NewSessionRun())
	down, up := grid.Shortcut(0, ui.KeyDown), grid.Shortcut(0, ui.KeyUp)
	cards := make([]ui.Element, 0, len(entries)+1)
	off := make([]bool, 0, len(entries)+1) // cards the arrows step over
	var chosen ui.Element
	at := -1
	grid.Children(func() {
		for _, e := range entries {
			card := newCard(c.Key("card-"+e.Kind), t, e, tx)
			cards, off = append(cards, card), append(off, false)
			if card.Focused() {
				at = len(cards) - 1
			}
			if e.Kind == first {
				chosen = card
			}
			if card.Clicked() {
				m.forms.newOpen[from] = false
				m.do(Action{Kind: DoNewSession, Project: f.project(m), Dir: f.dir, Agent: e.agent()})
			}
			// An agent that can coordinate has a card of its coordinator
			// session after its own (ADR-0130 §1).
			state, ok := m.CoordinatorEntry(e.Kind)
			if !ok {
				continue
			}
			card = newCoordinatorCard(c.Key("coordinator-"+e.Kind), t, e, tx, state, m.NoTmux)
			cards, off = append(cards, card), append(off, m.NoTmux || coordinatorWhy(tx, state) != "")
			if card.Focused() {
				at = len(cards) - 1
			}
			if card.Clicked() && state == CoordinatorAvailable && !m.NoTmux {
				m.forms.newOpen[from] = false
				m.do(Action{Kind: DoNewCoordinatorSession, Project: f.project(m), Dir: f.dir, Agent: e.Kind})
			}
		}
	})
	to := -1
	switch {
	case at < 0:
	case down && at/newCardColumns < (len(cards)-1)/newCardColumns:
		to = min(at+newCardColumns, len(cards)-1)
	case up && at >= newCardColumns:
		to = at - newCardColumns
	}
	// A card that is off takes no focus: the one before it in its row does, the
	// agent's own card before its coordinator's.
	for to > 0 && off[to] && to%newCardColumns > 0 {
		to--
	}
	if to >= 0 && !off[to] {
		cards[to].Focus()
	}
	return chosen
}

// newCard builds a card of the new-session popover: e's mark and name, on a
// tint of its own instead of an outline (§9.13), deeper under the pointer or
// the keyboard's focus.
func newCard(c *ui.Context, t *theme.Tokens, e quickEntry, tx locales.Messages) ui.Element {
	card := ui.ButtonBase(c).Column().Height(theme.Space(16)).MinWidth(0).Padding(0, theme.Space(1)).Gap(theme.Space(2)).
		Radius(t.Radius.Md).AlignItems(ui.Center).Justify(ui.Center).
		Label(e.newSessionLabel(tx)).Transition(t.Motion.Colors())
	pressed := card.Pressed()
	bg, scale := t.Color.StateHover, float32(1)
	if pressed || card.Hovered() || card.FocusVisible() {
		bg = t.Color.StateActive
	}
	if pressed {
		scale = t.Motion.PressScale
	}
	card.Background(bg).AnimatePose(ui.Pose{Scale: scale}, ui.Animation{Duration: t.Motion.Fast.Duration, Ease: t.Motion.Fast.Ease})
	return card.Children(func() {
		icon(c, e.Icon, t.Icon.Large, t.Color.Text)
		text(c, e.Name, t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
	})
}

// newCoordinatorCard builds the card of e's coordinator session: as e's card, its
// mark Network and its name the role's; off, faded, its tooltip saying why, while
// the entry can't start one (ADR-0130 §1).
func newCoordinatorCard(c *ui.Context, t *theme.Tokens, e quickEntry, tx locales.Messages, state CoordinatorAvailability, noTmux bool) ui.Element {
	label := tx.NewSessionCoordinatorLabel(e.Name)
	why := coordinatorWhy(tx, state)
	if noTmux {
		why = tx.SidebarNoTmuxDisabled()
	}
	off := why != ""
	card := ui.ButtonBase(c).Column().Height(theme.Space(16)).MinWidth(0).Padding(0, theme.Space(1)).Gap(theme.Space(2)).
		Radius(t.Radius.Md).AlignItems(ui.Center).Justify(ui.Center).Disabled(off).
		Label(label).Transition(t.Motion.Colors())
	tip := label
	if off {
		tip = why
	}
	card.Tooltip(tip)
	pressed := !off && card.Pressed()
	bg, scale := t.Color.StateHover, float32(1)
	if !off && (pressed || card.Hovered() || card.FocusVisible()) {
		bg = t.Color.StateActive
	}
	if pressed {
		scale = t.Motion.PressScale
	}
	if off {
		card.Opacity(t.Opacity.Dim)
	}
	card.Background(bg).AnimatePose(ui.Pose{Scale: scale}, ui.Animation{Duration: t.Motion.Fast.Duration, Ease: t.Motion.Fast.Ease})
	return card.Children(func() {
		icon(c, icons.Network, t.Icon.Large, t.Color.Text)
		text(c, tx.NewSessionCoordinator(), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
	})
}

// coordinatorWhy is why a coordinator session can't be started now, "" when it
// can.
func coordinatorWhy(tx locales.Messages, state CoordinatorAvailability) string {
	switch state {
	case CoordinatorOff:
		return tx.CoordinatorWhyOff()
	case CoordinatorUnsynced:
		return tx.CoordinatorWhyUnsynced()
	case CoordinatorOffline:
		return tx.CoordinatorWhyOffline()
	}
	return ""
}

// startPick closes the popover for the folder picker, which opens beside
// the form's directory.
func startPick(m *Model, from newFrom) {
	m.forms.newOpen[from] = false
	m.forms.pick = dirPick{open: true, from: from}
	m.Picker = nil
	m.do(Action{Kind: DoPickerGo, Path: pickStart(m, m.forms.form.dir)})
}

// pickStart is where the folder picker opens for a form in dir: its parent,
// where a new project most often is beside it; the home directory, "" to the
// app, for dir itself being it or not a path from "/".
func pickStart(m *Model, dir string) string {
	if !path.IsAbs(dir) {
		return ""
	}
	for _, g := range m.Groups {
		if g.Dir == dir && g.Project == "~" {
			return ""
		}
	}
	return path.Dir(dir)
}

// dirPickerDialog builds the folder picker (§9.13) while it shows: the
// folder's path from "/", its subfolders, a click on one going into it, and
// the path field, which takes a folder the list cannot show or list at all,
// as on a server without SFTP. Enter there goes to the path typed, and chooses
// it once the picker is there. The popover comes back as the dialog closes, in
// whatever way, with the folder chosen if one was.
func dirPickerDialog(c *ui.Context, t *theme.Tokens, m *Model) {
	s := &m.forms.pick
	was := s.open
	p := m.Picker
	var in, first ui.Element
	title := locales.In(c.Locale()).PickerTitle()
	if d := s.dest; d != nil && d.copying {
		title = locales.In(c.Locale()).BrowseCopyTitle(len(d.items))
	} else if d != nil {
		title = locales.In(c.Locale()).BrowseMoveTitle(len(d.items))
	}
	panel := widget.Dialog(c, &s.open, title, func() ui.Element {
		in, first = dirPickerContent(c, t, m, s, p)
		return in
	})
	if panel.Valid() {
		panel.Width(t.Layout.DirPicker)
	}
	switch {
	case !in.Valid():
	case s.focusPath:
		s.follow, s.focusPath = false, false
		in.Focus()
	case in.Focused():
		// The user went on to type: the rows do not take the focus from them.
		s.follow = false
	case s.follow && p != nil && p.State != BrowseLoading:
		s.follow = false
		if first.Valid() {
			first.Focus()
		} else {
			in.Focus()
		}
	}
	pickCreateDialog(c, m, s)
	if was && !s.open {
		m.Picker = nil
		switch {
		case s.dest != nil:
			// Opened from the file browser: nothing to come back to.
		case !s.project:
			m.forms.newOpen[s.from] = true
		case !s.added:
			// Given up: back to the folders it was chosen among.
			m.forms.project.addOpen[s.addFrom] = true
		}
		c.Invalidate()
	}
}

// dirPickerContent builds the folder picker's content, and returns its path
// field and its first subfolder's row.
func dirPickerContent(c *ui.Context, t *theme.Tokens, m *Model, s *dirPick, p *DirPicker) (in, first ui.Element) {
	tx := locales.In(c.Locale())
	goTo := func(dir string, keys bool) {
		s.follow, s.focusPath, s.after = keys, !keys, ""
		m.do(Action{Kind: DoPickerGo, Path: dir})
	}
	// A folder for a project or a session may be made; a destination of
	// the browser's may not.
	creates := s.dest == nil
	if p != nil && s.pathFor != p.Dir {
		s.pathFor, s.path = p.Dir, p.Dir
	}
	ui.Column(c).Shrink(1).MinHeight(0).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).Clip().Children(func() {
		ui.Row(c).Height(theme.Space(9)).Shrink(0).Padding(0, theme.Space(1)).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
			if p != nil && p.Dir != "" {
				crumbBar(c, t, appendCrumbs([]crumb{{label: "/", path: "/"}}, "/", p.Dir), &s.crumbs, func(dir string) {
					goTo(dir, false)
				})
			}
		})
		key := ""
		if p != nil {
			key = p.Dir
		}
		// A scroll of its own for each folder, which starts at the top.
		ui.Scroll(c.Key("dirs-" + key)).Height(pickRows*pickRowHeight + 2*theme.Space(1)).Shrink(1).MinHeight(0).Children(func() {
			rows := ui.Column(c).Padding(theme.Space(1)).Gap(theme.Space(.25)).FocusGroup(ui.Vertical)
			if rows.Shortcut(0, ui.KeyBackspace) && p != nil && p.Dir != "/" && p.Dir != "" {
				goTo(path.Dir(p.Dir), true)
			}
			rows.Children(func() {
				first = pickDirs(c, t, p, creates, goTo)
			})
		})
	})
	dir := cleanDir(s.path)
	home := ""
	if p != nil {
		home = p.Home
		dir = fromHome(dir, home)
	}
	valid := validDir(dir)
	// The folder the picker is in only once it listed it, or never can, or
	// found it missing, to be made: what it could not list for another
	// reason is not to be started in. One typed is the user's word for it,
	// as tmux.newSession checks it, once the picker has seen it is there.
	ready := valid && (p == nil || dir != p.Dir || p.State == BrowseLoaded || p.State == BrowseNoSFTP ||
		creates && p.State == BrowseNotFound)
	here := tx.PickerHere()
	if d := s.dest; d != nil {
		here = tx.BrowseMoveHere()
		if d.copying {
			here = tx.BrowseCopyHere()
		}
		// Moving entries to where they are is nothing to do.
		ready = ready && path.IsAbs(dir) && (d.copying || !d.same(dir))
	}
	var cancel, choose ui.Element
	ui.Row(c).Shrink(0).Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			in = textField(c, t, &s.path, tx.PickerPath(), "/", true)
		})
		cancel = widget.Button(c, widget.Secondary, tx.DialogCancel()).Shrink(0)
		choose = widget.Button(c, widget.Primary, here, widget.Disabled(!ready)).Shrink(0)
	})
	if s.path != "" && !valid {
		hint(c, t, tx.NewSessionDirInvalid())
	}
	if p != nil && p.Dir == dir && p.Problem != BrowseOK {
		hint(c, t, tx.PickerCreateFailed(browseProblemText(tx, p.Problem)))
	}
	pick := func(dir string) {
		s.open = false
		if s.dest != nil {
			s.dest.send(m, dir)
			return
		}
		if s.project {
			s.added = true
			m.forms.project.reveal = dir
			m.do(Action{Kind: DoAddProject, Dir: dir})
			return
		}
		f := &m.forms.form
		f.dir, f.picked = dir, dir
	}
	// take chooses the folder the field holds (§9.13): one typed, once the
	// picker went there and saw whether it is there; one it shows missing,
	// once the user said to make it. A destination is taken as typed.
	take := func() {
		switch {
		case creates && p != nil && dir != p.Dir && path.IsAbs(dir):
			s.follow, s.focusPath, s.after, s.afterSeq = false, false, dir, p.Seq
			m.do(Action{Kind: DoPickerGo, Path: dir})
		case creates && p != nil && dir == p.Dir && p.State == BrowseNotFound:
			s.create, s.createOpen = dir, true
		default:
			pick(dir)
		}
	}
	switch {
	case cancel.Clicked():
		s.open = false
	case choose.Clicked() && ready:
		take()
	case in.Submitted() && ready:
		if p != nil && dir != p.Dir && path.IsAbs(dir) {
			s.follow, s.after = false, ""
			m.do(Action{Kind: DoPickerGo, Path: dir})
		} else {
			take()
		}
	}
	// The folder it went to, to choose, once it has looked: missing, the
	// user is asked to make it; there, or not to be listed for another
	// reason, it is the user's word, as before it was looked at.
	if s.after != "" && p != nil && p.Seq > s.afterSeq && p.State != BrowseLoading {
		at := s.after
		s.after = ""
		switch {
		case p.Dir != at:
		case p.State != BrowseNotFound:
			pick(at)
		case p.Problem == BrowseOK:
			s.create, s.createOpen = at, true
		}
	}
	return in, first
}

// pickCreateDialog asks over the folder picker before it makes s.create,
// the missing folder chosen (§9.13): where it is, that the folders above it
// missing are made too, and for a project that it is added. The action has
// the focus: Enter goes on, as it chose the folder.
func pickCreateDialog(c *ui.Context, m *Model, s *dirPick) {
	if !s.open {
		s.createOpen = false
	}
	tx := locales.In(c.Locale())
	where := textsafe.MiddlePath(s.create, 64)
	q := widget.Confirm{Title: tx.PickerCreateTitle(textsafe.Line(path.Base(s.create), 48)), Body: tx.PickerCreateBody(where),
		Action: tx.PickerCreate()}
	if s.project {
		q.Body, q.Action = tx.PickerCreateProjectBody(where), tx.PickerCreateProject()
	}
	if widget.ConfirmDialog(c.Key("pick-create"), &s.createOpen, q) {
		s.after, s.afterSeq = s.create, 0
		if m.Picker != nil {
			s.afterSeq = m.Picker.Seq
		}
		m.do(Action{Kind: DoPickerMkdir, Path: s.create})
	}
}

// pickRowHeight is a row's height in the folder picker.
var pickRowHeight = theme.Space(7.5)

// pickDirs builds the picker's subfolders, or why it lists none: nothing
// while they load, for the first 300 ms, then a skeleton; a missing folder
// it says it makes when creates. It returns the first subfolder's row.
func pickDirs(c *ui.Context, t *theme.Tokens, p *DirPicker, creates bool, goTo func(dir string, keys bool)) ui.Element {
	tx := locales.In(c.Locale())
	if p == nil {
		// The app makes the picker as it starts.
		return ui.Element{}
	}
	var first ui.Element
	switch p.State {
	case BrowseLoading:
		if p.Skeleton {
			for i, w := range []float32{.5, .7, .4} {
				ui.Row(c.Key(i)).Height(pickRowHeight).Padding(0, theme.Space(2.5)).Gap(theme.Space(2.5)).
					AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(t.Icon.Small, t.Icon.Small).Radius(t.Radius.Xs).Background(t.Color.StateHover)
					ui.Box(c).Height(theme.Space(2.5)).Grow(w).Radius(theme.Space(1.25)).Background(t.Color.StateHover)
					ui.Box(c).Grow(1 - w)
				})
			}
		}
	case BrowseLoaded:
		if len(p.Dirs) == 0 {
			pickNote(c, t, icons.Folder, tx.PickerNoFolders(), "", nil)
		}
		for i, name := range p.Dirs {
			row := pickRow(c.Key("d-"+name), t, textsafe.Line(name, 120))
			if i == 0 {
				first = row
			}
			if row.Clicked() {
				goTo(path.Join(p.Dir, name), row.FocusVisible())
			}
		}
	case BrowseNoPermission:
		pickNote(c, t, icons.Lock, tx.BrowseNoPermission(), "", nil)
	case BrowseNotFound:
		note := tx.BrowseNotFound()
		if creates {
			note = tx.PickerMissing()
		}
		pickNote(c, t, icons.FolderSearch, note, "", nil)
	case BrowseNoSFTP:
		pickNote(c, t, icons.Info, tx.PickerNoSFTP(), "", nil)
	default:
		pickNote(c, t, icons.TriangleAlert, tx.BrowseFailed(), tx.FileRetry(), func() { goTo(p.Dir, false) })
	}
	return first
}

// pickRow builds a subfolder's row in the folder picker: an icon, its name,
// and an arrow while the pointer or the focus is on it.
func pickRow(c *ui.Context, t *theme.Tokens, name string) ui.Element {
	row := ui.ButtonBase(c).Height(pickRowHeight).Shrink(0).Padding(0, theme.Space(2.5)).Gap(theme.Space(2.5)).
		Radius(t.Radius.Md).AlignItems(ui.Center).Label(name).Transition(t.Motion.Colors())
	on := row.Hovered() || row.FocusVisible()
	if on {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		icon(c, icons.Folder, t.Icon.Small, t.Color.TextMuted)
		text(c, name, t.Type.Body, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
		if on {
			icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
		}
	})
	return row
}

// pickNote is why the folder picker lists no subfolders, with at most one
// button.
func pickNote(c *ui.Context, t *theme.Tokens, n icons.Name, s, action string, do func()) {
	ui.Column(c).Height(pickRows*pickRowHeight).AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space(2)).
		Padding(0, theme.Space(4)).Children(func() {
		icon(c, n, t.Icon.Medium, t.Color.TextMuted)
		para(c, s, t.Type.Small, t.Color.TextSecondary).TextAlign(ui.Center)
		if action != "" && widget.Button(c, widget.Secondary, action, widget.Compact()).Clicked() && do != nil {
			do()
		}
	})
}

// dirOptions are the folders a new session can start in (ADR-0032): the
// projects', pinned first, or the home directory while there is none, then
// the one chosen in the folder picker.
func (m *Model) dirOptions(f *newForm) []widget.Option[string] {
	type place struct{ dir, project string }
	var places []place
	names := map[string]int{}
	seen := map[string]bool{}
	add := func(dir, project string) {
		if dir != "" && !seen[dir] {
			seen[dir] = true
			names[project]++
			places = append(places, place{dir, project})
		}
	}
	projects := m.projects()
	for _, g := range projects {
		add(g.Dir, cmp.Or(g.Label, g.Project))
	}
	if len(projects) == 0 {
		add("~", "~")
	}
	if m.groupForSessionDir(f.picked) == nil {
		add(f.picked, dirProject(f.picked))
	}
	// Its project may have gone while the popover showed; don't emit a
	// duplicate option when f.dir is a linked worktree of an existing group.
	if m.groupForSessionDir(f.dir) == nil {
		add(f.dir, dirProject(f.dir))
	}
	opts := make([]widget.Option[string], len(places))
	for i, pl := range places {
		label := textsafe.Line(pl.project, 64)
		if names[pl.project] > 1 {
			// Two projects of one name: their directories tell them apart.
			label = textsafe.Line(pl.dir, 80)
		}
		opts[i] = widget.Option[string]{Value: pl.dir, Label: label}
	}
	return opts
}

func (m *Model) groupForSessionDir(dir string) *Group {
	if dir == "" {
		return nil
	}
	for i := range m.Groups {
		g := &m.Groups[i]
		if !g.Other && g.Dir == dir {
			return g
		}
	}
	for i := range m.Groups {
		g := &m.Groups[i]
		if g.Other {
			continue
		}
		for _, w := range g.Worktrees {
			if w.Path == dir {
				return g
			}
		}
	}
	return nil
}

// project is the name of the folder of the project the form's directory
// is, which names the session.
func (f *newForm) project(m *Model) string {
	if g := m.groupForSessionDir(f.dir); g != nil {
		return g.Project
	}
	return dirProject(f.dir)
}

// dirProject is the name of the project in dir, which no group has.
func dirProject(dir string) string {
	if dir == "" || dir == "~" {
		return "~"
	}
	return path.Base(dir)
}

// cleanDir tidies a directory as typed: no spaces around it, no trailing "/"
// or "..", with or without "~" in front.
func cleanDir(dir string) string {
	dir = strings.TrimSpace(dir)
	switch {
	case dir == "":
		return ""
	case dir == "~" || strings.HasPrefix(dir, "~/"):
		if rest := path.Clean(dir[1:] + "/"); rest != "/" {
			return "~" + rest
		}
		return "~"
	case path.IsAbs(dir):
		return path.Clean(dir)
	}
	return dir
}

// fromHome writes dir, cleaned, from "/" where it starts from "~" and home is
// known.
func fromHome(dir, home string) string {
	if home != "" && (dir == "~" || strings.HasPrefix(dir, "~/")) {
		return path.Join(home, dir[1:])
	}
	return dir
}

// validDir reports whether dir may be where a new session starts, as
// tmux.newSession takes it (protocol §6.5).
func validDir(dir string) bool {
	dir = strings.TrimSpace(dir)
	return (dir == "~" || strings.HasPrefix(dir, "~/") || path.IsAbs(dir)) && proto.ValidInputLine(dir)
}

// formField lays out a popover's field: its name above it.
func formField(c *ui.Context, t *theme.Tokens, name string, control func()) {
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		fieldName(c, t, name)
		control()
	})
}

// fieldName is the name of a popover's field.
func fieldName(c *ui.Context, t *theme.Tokens, name string) ui.Element {
	return text(c, name, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
}

// textField is a one-line field Height.Field high, in the monospace font
// for names and paths on the server, showing placeholder while empty. It
// returns the input.
func textField(c *ui.Context, t *theme.Tokens, v *string, label, placeholder string, monoFont bool) ui.Element {
	var in ui.Element
	ui.Row(c).Height(t.Height.Field).Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).
		Padding(0, theme.Space(2.5)).AlignItems(ui.Center).Children(func() {
		in = ui.TextInputBase(c, v).Grow(1).Shrink(1).MinWidth(0).FontSize(t.Type.Body.Size).
			TextColor(t.Color.Text).Label(label)
		if monoFont {
			in.Font(t.Font.Mono).FontFeatures(monoFeatures(t)...)
		}
		if placeholder != "" {
			in.Placeholder(placeholder)
		}
	})
	return in
}

// hint is a field's problem under it, in Danger; nothing for none.
func hint(c *ui.Context, t *theme.Tokens, problem string) {
	if problem != "" {
		para(c, problem, t.Type.Small, t.Color.Danger)
	}
}
