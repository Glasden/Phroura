package view

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// sessionForms are what the user opens about sessions (§9.13): the
// dialogs confirming a close and taking a new name, and the popover
// choosing what a new session runs. They are the view's own state.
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
	form            newForm
}

// newFrom is a button that opens the new-session popover.
type newFrom int

const (
	newFromSidebar newFrom = iota // the left column's +
	newFromTabBar                 // the terminal tab bar's +
	newFromEmpty                  // the empty island's button
	newFroms
)

// newForm is what the new-session popover holds while it shows.
type newForm struct {
	dir   string // a directory offered, or otherDir
	typed string // the directory typed for otherDir
	// agent is an index into Settings.Agents: len(Agents) runs the login
	// shell alone.
	agent int
	name  string
	// edited is set once the user typed the name: choosing another
	// directory then keeps it. nameFor is the project name made it.
	edited  bool
	nameFor string
	// was is dir in the last frame: choosing otherDir opens the picker.
	was string
	// picking shows the folder picker in the form's place (§9.13), in
	// the folder Model.Picker is in.
	picking bool
	crumbs  crumbFold
	// focus is what takes the focus in the next frame, as the picker
	// opens or closes.
	focus formFocus
}

// formFocus is an element of the new-session popover to give the focus.
type formFocus int

const (
	focusNone  formFocus = iota
	focusName            // the session's name
	focusTyped           // the directory typed
	focusBack            // the picker's Back
)

// otherDir is the new-session popover's choice of another directory:
// chosen in the folder picker, or typed.
const otherDir = "\x00other"

// pickRows is how many subfolders the folder picker shows at once, and
// maxRecent how many recent projects' folders.
const (
	pickRows  = 6
	maxRecent = 3
)

func askClose(m *Model, name string) {
	m.forms.closing, m.forms.closeOpen = name, true
}

func askRename(m *Model, name string) {
	m.forms.renaming, m.forms.rename, m.forms.renameOpen = name, name, true
}

// toggleNew opens the new-session popover from from, or closes it: in the
// shown session's project, running the first agent shown on the projects'
// rows.
func toggleNew(m *Model, from newFrom) {
	if m.forms.newOpen[from] {
		m.forms.newOpen[from] = false
		m.forms.form.picking, m.Picker = false, nil
		return
	}
	m.Picker = nil
	f := newForm{dir: "~", agent: len(m.Settings.Agents)}
	if g, ok := m.groupOf(m.Shown); ok && g.Dir != "" {
		f.dir = g.Dir
	} else if len(m.Groups) > 0 && m.Groups[0].Dir != "" {
		f.dir = m.Groups[0].Dir
	}
	f.was = f.dir
	for _, kind := range m.Settings.Quick {
		if kind == QuickShell {
			break
		}
		i := slices.IndexFunc(m.Settings.Agents, func(a Agent) bool { return a.Kind == kind })
		if i >= 0 {
			f.agent = i
			break
		}
	}
	m.forms.form = f
	m.forms.newOpen = [newFroms]bool{}
	m.forms.newOpen[from] = true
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
		case !proto.ValidSessionName(f.rename):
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
}

// newSessionPopover builds the new-session popover (§9.13) below anchor
// while it shows from from: the project's directory, what to run, and the
// name, made up until the user types one. Choose folder… puts the folder
// picker in the form's place.
func newSessionPopover(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element, from newFrom) {
	f := &m.forms.form
	open := &m.forms.newOpen[from]
	opening := *open && !m.forms.newWas[from]
	var nameIn, typedIn, back ui.Element
	widget.Popover(c, anchor, open, func(panel ui.Element) {
		panel.Width(t.Layout.NewSession)
		if f.picking {
			panel.Padding(theme.Space(2)).Children(func() {
				back = dirPicker(c, t, m, f)
			})
			return
		}
		panel.Padding(theme.Space(4)).Children(func() {
			ui.Column(c.Key("form")).Gap(theme.Space(3)).Children(func() {
				nameIn, typedIn = newSessionForm(c, t, m, f, open)
			})
		})
	})
	switch {
	case !*open:
		if f.picking && m.forms.newWas[from] {
			// Closed while picking: the picker goes with it.
			f.picking, m.Picker = false, nil
		}
	case opening || f.focus == focusName:
		// The user opened it (§8 rule 6): Enter makes the session as it
		// stands.
		focusOn(f, nameIn)
	case f.focus == focusTyped:
		focusOn(f, typedIn)
	case f.focus == focusBack:
		focusOn(f, back)
	}
	m.forms.newWas[from] = *open
}

// newSessionForm builds the new-session popover's form, and returns the
// name's input and the typed directory's, if it shows.
func newSessionForm(c *ui.Context, t *theme.Tokens, m *Model, f *newForm, open *bool) (nameIn, typedIn ui.Element) {
	tx := locales.In(c.Locale())
	text(c, tx.SidebarNewSession(), t.Type.Body, t.Color.Text).FontWeight(theme.Semibold)
	dirOK := true
	formField(c, t, tx.NewSessionDir(), func() {
		widget.Select(c, &f.dir, m.dirOptions(tx)).Label(tx.NewSessionDir())
		if f.dir == otherDir && f.was != otherDir {
			startPick(m, f, false)
			c.Invalidate()
		}
		f.was = f.dir
		if f.dir != otherDir {
			return
		}
		// The folder chosen, or typed where the picker cannot list one,
		// as on a server without SFTP.
		ui.Row(c).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				typedIn = textField(c, t, &f.typed, tx.NewSessionDir(), "~/project", true)
			})
			if widget.IconButton(c, icons.FolderOpen, tx.PickerTitle()).Shrink(0).Clicked() {
				startPick(m, f, true)
				c.Invalidate()
			}
		})
		dirOK = validDir(f.typed)
		if f.typed != "" && !dirOK {
			hint(c, t, tx.NewSessionDirInvalid())
		}
	})
	formField(c, t, tx.NewSessionRun(), func() {
		labels := make([]string, 0, len(m.Settings.Agents)+1)
		for _, a := range m.Settings.Agents {
			labels = append(labels, a.Name)
		}
		widget.Segmented(c, &f.agent, append(labels, tx.NewSessionShell())).Label(tx.NewSessionRun())
	})
	project := f.project(m)
	if !f.edited && f.nameFor != project {
		f.name, f.nameFor = SessionName(project, m.taken), project
	}
	problem := ""
	switch {
	case !proto.ValidSessionName(f.name):
		problem = tx.SessionNameInvalid(proto.MaxSessionNameLen)
	case m.taken(f.name):
		problem = tx.SessionNameTaken()
	}
	formField(c, t, tx.SessionNameLabel(), func() {
		nameIn = textField(c, t, &f.name, tx.SessionNameLabel(), "", true)
		if nameIn.Changed() {
			f.edited = true
		}
		hint(c, t, problem)
	})
	ready := problem == "" && dirOK && (f.dir != otherDir || f.typed != "")
	var cancel, create ui.Element
	widget.DialogActions(c, func() {
		cancel = widget.Button(c, widget.Secondary, tx.DialogCancel())
		create = widget.Button(c, widget.Primary, tx.NewSessionCreate(), widget.Disabled(!ready))
	})
	if cancel.Clicked() {
		*open = false
	}
	if ready && (create.Clicked() || nameIn.Submitted()) {
		*open = false
		dir := f.dir
		if dir == otherDir {
			dir = strings.TrimSpace(f.typed)
		}
		agent := ""
		if f.agent < len(m.Settings.Agents) {
			agent = m.Settings.Agents[f.agent].Kind
		}
		m.do(Action{Kind: DoNewSession, Project: project, Dir: dir, Agent: agent, Name: f.name})
	}
	return nameIn, typedIn
}

// focusOn gives e the focus the form asked for, once it is built: the
// frame that asks may still show the other side of the popover.
func focusOn(f *newForm, e ui.Element) {
	if e.Valid() {
		e.Focus()
		f.focus = focusNone
	}
}

// startPick puts the folder picker in the form's place, in the home
// directory; at, the typed directory, when it is an absolute path.
func startPick(m *Model, f *newForm, at bool) {
	f.picking, f.focus, f.crumbs = true, focusBack, crumbFold{}
	m.Picker = nil
	dir := ""
	if typed := strings.TrimSpace(f.typed); at && path.IsAbs(typed) && proto.ValidInputLine(typed) {
		dir = path.Clean(typed)
	}
	m.do(Action{Kind: DoPickerGo, Path: dir})
}

// stopPick puts the form back in the picker's place, giving focus the
// focus.
func stopPick(m *Model, f *newForm, focus formFocus) {
	f.picking, f.focus = false, focus
	m.Picker = nil
}

// dirPicker builds the folder picker (§9.13): Back and the folder's path
// from "~", the recent projects' folders, the folder's subfolders, and
// Create here, which puts the folder in the form. A click on a folder
// goes into it. It returns Back.
func dirPicker(c *ui.Context, t *theme.Tokens, m *Model, f *newForm) ui.Element {
	tx := locales.In(c.Locale())
	p := m.Picker
	goTo := func(dir string) { m.do(Action{Kind: DoPickerGo, Path: dir}) }
	var back, here ui.Element
	ui.Column(c.Key("picker")).Gap(theme.Space(1.5)).Children(func() {
		ui.Row(c).Gap(theme.Space(.5)).Padding(0, theme.Space(.5)).AlignItems(ui.Center).Children(func() {
			back = widget.IconButton(c, icons.ArrowLeft, tx.PickerBack(), widget.Compact()).Shrink(0)
			if p != nil && p.Dir != "" {
				crumbBar(c, t, pathCrumbs(p.Home, p.Dir), &f.crumbs, goTo)
			} else {
				ui.Box(c).Height(t.Height.Compact + 2*t.Focus.Room()).Grow(1)
			}
		})
		if p != nil && len(p.Recent) > 0 {
			text(c, tx.PickerRecent(), t.Type.Caption, t.Color.TextMuted).Padding(theme.Space(1), theme.Space(2), 0)
			ui.Column(c).Gap(theme.Space(.25)).Children(func() {
				for _, r := range p.Recent[:min(len(p.Recent), maxRecent)] {
					if pickRow(c.Key("r-"+r.Dir), t, icons.History, textsafe.MiddlePath(tilde(p.Home, r.Dir), 48), true,
						r.Sessions, false).Clicked() {
						goTo(r.Dir)
					}
				}
			})
			ui.Box(c).Height(1).Shrink(0).Margin(theme.Space(1), theme.Space(1.5)).Background(t.Color.Hairline)
		}
		key := ""
		if p != nil {
			key = p.Dir
		}
		// A scroll of its own for each folder, which starts at the top.
		ui.Scroll(c.Key("dirs-" + key)).Height(pickRows * pickRowHeight).Shrink(0).Children(func() {
			ui.Column(c).Gap(theme.Space(.25)).Children(func() {
				pickDirs(c, t, p, goTo)
			})
		})
		ui.Row(c).Margin(theme.Space(.5), 0, 0, 0).Padding(theme.Space(2), theme.Space(1), 0, theme.Space(1)).
			Gap(theme.Space(2)).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline).Children(func() {
			where := ""
			if p != nil {
				where = textsafe.MiddlePath(tilde(p.Home, p.Dir), 48)
			}
			mono(c, t, where, t.Type.Caption, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
			ok := p != nil && p.State == BrowseLoaded && validDir(p.Dir)
			here = widget.Button(c, widget.Primary, tx.PickerHere(), widget.Disabled(!ok)).Shrink(0)
			if ok && here.Clicked() {
				f.dir, f.was, f.typed = otherDir, otherDir, p.Dir
				stopPick(m, f, focusName)
				c.Invalidate()
			}
		})
	})
	if back.Clicked() {
		stopPick(m, f, focusTyped)
		c.Invalidate()
	}
	return back
}

// pickRowHeight is a row's height in the folder picker.
var pickRowHeight = theme.Space(7.5)

// pickDirs builds the picker's subfolders, or why it lists none: nothing
// while they load, for the first 300 ms, then a skeleton.
func pickDirs(c *ui.Context, t *theme.Tokens, p *DirPicker, goTo func(string)) {
	tx := locales.In(c.Locale())
	if p == nil {
		// The app makes the picker as it starts.
		return
	}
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
		for _, name := range p.Dirs {
			if pickRow(c.Key("d-"+name), t, icons.Folder, textsafe.Line(name, 120), false, 0, true).Clicked() {
				goTo(path.Join(p.Dir, name))
			}
		}
	case BrowseNoPermission:
		pickNote(c, t, icons.Lock, tx.BrowseNoPermission(), "", nil)
	case BrowseNotFound:
		pickNote(c, t, icons.FolderSearch, tx.BrowseNotFound(), "", nil)
	case BrowseNoSFTP:
		pickNote(c, t, icons.Info, tx.FileNoSFTP(), "", nil)
	default:
		pickNote(c, t, icons.TriangleAlert, tx.BrowseFailed(), tx.FileRetry(), func() { goTo(p.Dir) })
	}
}

// pickRow builds a row of the folder picker: an icon, the folder's name,
// or its path in the monospace font (monoLabel); a recent one's sessions,
// and an arrow while the pointer or the focus is on a subfolder's.
func pickRow(c *ui.Context, t *theme.Tokens, n icons.Name, label string, monoLabel bool, sessions int, arrow bool) ui.Element {
	tx := locales.In(c.Locale())
	row := ui.ButtonBase(c).Height(pickRowHeight).Shrink(0).Padding(0, theme.Space(2.5)).Gap(theme.Space(2.5)).
		Radius(t.Radius.Md).AlignItems(ui.Center).Label(label).Transition(t.Motion.Colors())
	on := row.Hovered() || row.FocusVisible()
	if on {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		icon(c, n, t.Icon.Small, t.Color.TextMuted)
		if monoLabel {
			mono(c, t, label, t.Type.Small, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
		} else {
			text(c, label, t.Type.Body, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
		}
		if sessions > 0 {
			text(c, tx.PickerSessions(sessions), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		}
		if arrow && on {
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

// dirOptions are the directories a new session can start in: the
// projects', then the home directory, then one chosen in the folder picker
// or typed.
func (m *Model) dirOptions(tx locales.Messages) []widget.Option[string] {
	names := map[string]int{}
	for _, g := range m.Groups {
		names[g.Project]++
	}
	var opts []widget.Option[string]
	home := false
	for _, g := range m.Groups {
		if g.Dir == "" {
			continue
		}
		label := textsafe.Line(g.Project, 64)
		if names[g.Project] > 1 {
			// Two projects of one name: their directories tell them apart.
			label = textsafe.Line(g.Dir, 80)
		}
		home = home || g.Project == "~"
		opts = append(opts, widget.Option[string]{Value: g.Dir, Label: label})
	}
	if !home {
		opts = append(opts, widget.Option[string]{Value: "~", Label: "~"})
	}
	return append(opts, widget.Option[string]{Value: otherDir, Label: tx.NewSessionOtherDir()})
}

// project is the name of the project the form's directory is.
func (f *newForm) project(m *Model) string {
	dir := f.dir
	if dir == otherDir {
		dir = strings.TrimRight(strings.TrimSpace(f.typed), "/")
	}
	for _, g := range m.Groups {
		if g.Dir == dir {
			return g.Project
		}
	}
	if dir == "" || dir == "~" {
		return "~"
	}
	return path.Base(dir)
}

// validDir reports whether dir may be where a new session starts, as
// tmux.newSession takes it (protocol §6.5).
func validDir(dir string) bool {
	dir = strings.TrimSpace(dir)
	return (dir == "~" || strings.HasPrefix(dir, "~/") || path.IsAbs(dir)) && proto.ValidInputLine(dir)
}

// SessionName returns ph-<project>-<n> (ADR-0002, protocol §6.5) for a
// session in project, n the smallest from 1 that taken does not report.
// The project's characters that may not stand in a session's name become
// "_", and it is cut so that the name fits: tmux stores a backslash twice and,
// before 3.5, a "$" as `\$`, and then nothing finds the name it was asked for.
func SessionName(project string, taken func(name string) bool) string {
	var b strings.Builder
	for _, r := range project {
		if r == '.' || r == ':' || r == '~' || r == '/' || r == '#' || r == '$' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			r = '_'
		}
		b.WriteRune(r)
	}
	p := strings.Trim(b.String(), "_")
	if p == "" {
		p = "home"
	}
	for n := 1; ; n++ {
		suffix := "-" + strconv.Itoa(n)
		room := proto.MaxSessionNameLen - len([]rune(proto.SessionPrefix)) - len(suffix)
		if r := []rune(p); len(r) > room {
			p = string(r[:room])
		}
		if name := proto.SessionPrefix + p + suffix; !taken(name) {
			return name
		}
	}
}

// formField lays out a popover's field: its name above it.
func formField(c *ui.Context, t *theme.Tokens, name string, control func()) {
	ui.Column(c).Gap(theme.Space(1.5)).Children(func() {
		text(c, name, t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium)
		control()
	})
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
