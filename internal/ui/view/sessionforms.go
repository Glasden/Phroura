package view

import (
	"path"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/proto"
	"glaterm/internal/textsafe"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/widget"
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
}

// otherDir is the new-session popover's choice of typing a directory.
const otherDir = "\x00other"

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
		return
	}
	f := newForm{dir: "~", agent: len(m.Settings.Agents)}
	if g, ok := m.groupOf(m.Shown); ok && g.Dir != "" {
		f.dir = g.Dir
	} else if len(m.Groups) > 0 && m.Groups[0].Dir != "" {
		f.dir = m.Groups[0].Dir
	}
	for i, a := range m.Settings.Agents {
		if a.Shown {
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
// name, made up until the user types one.
func newSessionPopover(c *ui.Context, t *theme.Tokens, m *Model, anchor ui.Element, from newFrom) {
	tx := locales.In(c.Locale())
	f := &m.forms.form
	open := &m.forms.newOpen[from]
	opening := *open && !m.forms.newWas[from]
	var nameIn ui.Element
	widget.Popover(c, anchor, open, func(panel ui.Element) {
		panel.Width(t.Layout.NewSession).Padding(theme.Space(4)).Gap(theme.Space(3)).Children(func() {
			text(c, tx.SidebarNewSession(), t.Type.Body, t.Color.Text).FontWeight(theme.Semibold)
			dirOK := true
			formField(c, t, tx.NewSessionDir(), func() {
				widget.Select(c, &f.dir, m.dirOptions(tx)).Label(tx.NewSessionDir())
				if f.dir == otherDir {
					textField(c, t, &f.typed, tx.NewSessionDir(), "~/project", true)
					dirOK = validDir(f.typed)
					if f.typed != "" && !dirOK {
						hint(c, t, tx.NewSessionDirInvalid())
					}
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
		})
	})
	if opening && *open && nameIn.Valid() {
		// The user opened it (§8 rule 6): Enter makes the session as it
		// stands.
		nameIn.Focus()
	}
	m.forms.newWas[from] = *open
}

// dirOptions are the directories a new session can start in: the
// projects', then the home directory, then one to type.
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

// SessionName returns gt-<project>-<n> (ADR-0002, protocol §6.5) for a
// session in project, n the smallest from 1 that taken does not report.
// The project's characters that may not stand in a session's name become
// "_", and it is cut so that the name fits.
func SessionName(project string, taken func(name string) bool) string {
	var b strings.Builder
	for _, r := range project {
		if r == '.' || r == ':' || r == '~' || r == '/' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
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
