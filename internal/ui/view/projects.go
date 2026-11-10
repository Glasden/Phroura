package view

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// addFrom is a button that opens the add-project popover (ADR-0032).
type addFrom int

const (
	addFromSidebar addFrom = iota // the left column's +
	addFromEmpty                  // the empty left column's button
	addFroms
)

// projectForms are what the user opens about projects (ADR-0032): the
// add-project popover, by the button it opened from, and the dialog
// taking a project's name. They are the view's own state.
type projectForms struct {
	addOpen, addWas [addFroms]bool
	renameOpen      bool
	renaming        string // the project's Dir
	rename          string // the name being typed
	// reveal is a project just added, which the list scrolls to as it
	// comes.
	reveal string
}

// projectDrag is a project dragged in the left column (ADR-0032).
type projectDrag struct{ Dir string }

// The items of a project's menu (ADR-0032), in this order.
const (
	projectMenuPin = iota
	projectMenuUp
	projectMenuDown
	projectMenuRename
	projectMenuBrowse
	projectMenuCopyPath
	_ // the separator
	projectMenuRemove
)

// toggleAdd opens the add-project popover from from, or closes it.
func toggleAdd(m *Model, from addFrom) {
	p := &m.forms.project
	open := !p.addOpen[from]
	p.addOpen = [addFroms]bool{}
	p.addOpen[from] = open
}

// groupName is what a group's header says: Other's name, or the user's
// name for the project, else its folder's.
func groupName(tx locales.Messages, g Group) string {
	if g.Other {
		return tx.SidebarOther()
	}
	return cmp.Or(g.Label, g.Project)
}

// placeOf is the name of where the session named name is, as the title bar
// and the palette say it: its project's (the user's name for it, else its
// folder's), or for a session in Other its own folder's.
func (m *Model) placeOf(name string) string {
	g, ok := m.groupOf(name)
	if !ok {
		return ""
	}
	if g.Other {
		return g.Folders[name]
	}
	return cmp.Or(g.Label, g.Project)
}

// projects are the groups of the left column that are projects, not Other.
func (m *Model) projects() []Group {
	out := make([]Group, 0, len(m.Groups))
	for _, g := range m.Groups {
		if !g.Other {
			out = append(out, g)
		}
	}
	return out
}

// pinned are the pinned projects' folders, in their order.
func (m *Model) pinned() []string {
	var out []string
	for _, g := range m.Groups {
		if g.Pinned && !g.Other {
			out = append(out, g.Dir)
		}
	}
	return out
}

// addButton builds the left column's +, which opens the add-project
// popover below it.
func addButton(c *ui.Context, m *Model) ui.Element {
	tx := locales.In(c.Locale())
	// Before the first connection there is no server to choose folders on.
	b := widget.IconButton(c, icons.Plus, tx.SidebarAddProject(), widget.Disabled(m.Start))
	addProjectPopover(c, theme.Of(c), m, b, addFromSidebar)
	return b
}

// addProjectPopover builds the add-project popover (ADR-0032) below anchor
// while it shows from from: the folders of the sessions in Other, those of
// recent agent conversations, and Choose folder…, a click on any of which
// adds it. The user opened it (§8 rule 6): its first row takes the focus.
func addProjectPopover(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element, from addFrom) {
	p := &m.forms.project
	open := &p.addOpen[from]
	opening := *open && !p.addWas[from]
	var first ui.Element
	widget.Popover(c, anchor, open, func(panel ui.Element) {
		// As wide as the new-session popover: the same paths fit.
		panel.Width(t.Layout.NewSession).Padding(theme.Space(4)).Children(func() {
			first = addProjectForm(c, t, m, from)
		})
	})
	if opening && *open && first.Valid() {
		first.Focus()
	}
	p.addWas[from] = *open
}

// addProjectForm builds the add-project popover's content, and returns
// the element to give the focus to.
func addProjectForm(c *ui.Context, t *theme.Tokens, m *Model, from addFrom) ui.Element {
	tx := locales.In(c.Locale())
	full := len(m.projects()) >= MaxProjects
	var sessions, recent []ProjectCandidate
	for _, pc := range m.ProjectCandidates {
		if pc.Sessions > 0 {
			sessions = append(sessions, pc)
		} else {
			recent = append(recent, pc)
		}
	}
	var first, choose ui.Element
	ui.Column(c).Gap(theme.Space(3)).Children(func() {
		text(c, tx.SidebarAddProject(), t.Type.Body, t.Color.Text).FontWeight(theme.Semibold)
		if full {
			para(c, tx.ProjectsFull(MaxProjects), t.Type.Small, t.Color.TextMuted)
		}
		if len(sessions)+len(recent) > 0 {
			// The rows are one stop of Tab, Up and Down going along them.
			ui.Column(c).Gap(theme.Space(3)).FocusGroup(ui.Vertical).Children(func() {
				section := func(title string, list []ProjectCandidate) {
					if len(list) == 0 {
						return
					}
					ui.Column(c).Gap(theme.Space(.5)).Children(func() {
						fieldName(c, t, title).Padding(0, theme.Space(2), theme.Space(.5), theme.Space(2))
						for _, pc := range list {
							r := candidateRow(c.Key("cand-"+pc.Dir), t, pc, full)
							if !first.Valid() {
								first = r
							}
							if r.Clicked() && !full {
								m.forms.project.addOpen[from] = false
								m.forms.project.reveal = pc.Dir
								m.do(Action{Kind: DoAddProject, Dir: pc.Dir})
							}
						}
					})
				}
				section(tx.ProjectsWithSessions(), sessions)
				section(tx.ProjectsRecent(), recent)
			})
		} else {
			para(c, tx.ProjectsNoCandidates(), t.Type.Small, t.Color.TextMuted)
		}
		ui.Row(c).Children(func() {
			choose = widget.Button(c, widget.Secondary, tx.ProjectsChooseFolder(), widget.Icon(icons.FolderOpen),
				widget.Disabled(full))
		})
	})
	if choose.Clicked() {
		startProjectPick(m, from)
		c.Invalidate()
	}
	if !first.Valid() {
		first = choose
	}
	return first
}

// candidateRow is one folder the add-project popover offers: its name, its
// path, and how many sessions started in it. The path is the server's.
func candidateRow(c *ui.Context, t *theme.Tokens, pc ProjectCandidate, full bool) ui.Element {
	tx := locales.In(c.Locale())
	name := textsafe.Line(pc.Project, 64)
	row := ui.ButtonBase(c).Disabled(full).Radius(t.Radius.Md).Padding(theme.Space(1.5), theme.Space(2)).
		Gap(theme.Space(2.5)).AlignItems(ui.Center).Label(tx.ProjectsAddFolder(name)).
		Tooltip(textsafe.Line(pc.Dir, 0)).Transition(t.Motion.Colors())
	if row.Hovered() {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		icon(c, icons.Folder, t.Icon.Medium, t.Color.TextMuted).Shrink(0)
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(.25)).Children(func() {
			text(c, name, t.Type.Small, t.Color.Text).SingleLine()
			mono(c, t, textsafe.MiddlePath(pc.Dir, 36), t.Type.Caption, t.Color.TextMuted).SingleLine()
		})
		if pc.Sessions > 0 {
			text(c, tx.ProjectsSessionCount(pc.Sessions), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		}
	})
	return row
}

// startProjectPick gives way to the folder picker (§9.13) for a project to
// add from the popover opened from from: it opens beside the shown
// session's project, else at home.
func startProjectPick(m *Model, from addFrom) {
	m.forms.project.addOpen[from] = false
	m.forms.pick = dirPick{open: true, project: true, addFrom: from}
	m.Picker = nil
	start := ""
	if g, ok := m.groupOf(m.Shown); ok && !g.Other && g.Dir != "" {
		start = pickStart(m, g.Dir)
	}
	m.do(Action{Kind: DoPickerGo, Path: start})
}

// projectMenu is a project's menu (ADR-0032): Up and Down only for a
// pinned project, as the others go by name; at is its place among the
// pinned ones, of which there are pinned. Remove is no danger: it leaves
// the sessions and the files alone, and adding the folder again brings the
// project back.
func projectMenu(tx locales.Messages, g Group, at, pinned int) []widget.MenuItem {
	pin := widget.MenuItem{Icon: icons.Pin, Label: tx.ProjectPin()}
	if g.Pinned {
		pin = widget.MenuItem{Icon: icons.PinOff, Label: tx.ProjectUnpin()}
	}
	return []widget.MenuItem{
		pin,
		{Icon: icons.ChevronUp, Label: tx.ProjectMoveUp(), Disabled: !g.Pinned || at <= 0},
		{Icon: icons.ChevronDown, Label: tx.ProjectMoveDown(), Disabled: !g.Pinned || at >= pinned-1},
		{Icon: icons.Pencil, Label: tx.SessionMenuRename()},
		{Icon: icons.FolderOpen, Label: tx.ProjectBrowse()},
		{Icon: icons.Copy, Label: tx.ProjectCopyPath()},
		{Separator: true},
		{Icon: icons.X, Label: tx.ProjectRemove()},
	}
}

// projectChosen does item of g's menu; at is g's place among the pinned
// projects.
func projectChosen(c *ui.Context, m *Model, g Group, item, at int) {
	switch item {
	case projectMenuPin:
		m.do(Action{Kind: DoPlaceProject, Dir: g.Dir, On: !g.Pinned, Index: len(m.pinned())})
	case projectMenuUp:
		m.do(Action{Kind: DoPlaceProject, Dir: g.Dir, On: true, Index: at - 1})
	case projectMenuDown:
		m.do(Action{Kind: DoPlaceProject, Dir: g.Dir, On: true, Index: at + 1})
	case projectMenuRename:
		p := &m.forms.project
		p.renaming, p.rename, p.renameOpen = g.Dir, cmp.Or(g.Label, g.Project), true
	case projectMenuBrowse:
		m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: g.Dir})
	case projectMenuCopyPath:
		c.WriteClipboard(g.Dir)
	case projectMenuRemove:
		m.do(Action{Kind: DoRemoveProject, Dir: g.Dir})
	}
}

// projectDialogs builds the dialog taking a project's name while it shows:
// a name on this machine only, empty for the folder's.
func projectDialogs(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	p := &m.forms.project
	folder := ""
	for _, g := range m.Groups {
		if !g.Other && g.Dir == p.renaming {
			folder = g.Project
		}
	}
	widget.Dialog(c, &p.renameOpen, tx.ProjectRenameTitle(), func() ui.Element {
		var in, cancel, ok ui.Element
		ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
			in = textField(c, t, &p.rename, tx.SessionNameLabel(), textsafe.Line(folder, 64), false)
			para(c, tx.ProjectRenameNote(), t.Type.Small, t.Color.TextMuted)
		})
		widget.DialogActions(c, func() {
			cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
			ok = widget.Button(c, widget.Primary, tx.SessionRenameAction())
		})
		if cancel.Clicked() {
			p.renameOpen = false
		}
		if ok.Clicked() || in.Submitted() {
			p.renameOpen = false
			m.do(Action{Kind: DoRenameProject, Dir: p.renaming, Name: strings.TrimSpace(p.rename)})
		}
		return in
	})
}

// projectDrop is where a project dragged over group i goes as it is let go
// (ADR-0032): among the pinned ones at index, when pin; else out of them,
// to its place by name. before tells the half of the group the pointer is
// over.
func projectDrop(m *Model, dragged string, i int, before bool) (pin bool, index int) {
	g := m.Groups[i]
	pinned := m.pinned()
	// The project above, -1 for none: Other can come first, without tmux.
	prev := i - 1
	for prev >= 0 && m.Groups[prev].Other {
		prev--
	}
	var rest []string
	for _, d := range pinned {
		if d != dragged {
			rest = append(rest, d)
		}
	}
	switch {
	case g.Other:
		return false, 0
	case g.Pinned && g.Dir == dragged:
		// On itself: where it is.
		for j, d := range pinned {
			if d == dragged {
				return true, j
			}
		}
	case g.Pinned:
		at := 0
		for at < len(rest) && rest[at] != g.Dir {
			at++
		}
		if !before {
			at++
		}
		return true, at
	case before && (prev < 0 || m.Groups[prev].Pinned):
		// Between the last pinned project and the first of the others: the
		// end of the pinned ones.
		return true, len(rest)
	}
	return false, 0
}
