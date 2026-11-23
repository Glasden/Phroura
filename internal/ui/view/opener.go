package view

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// openMode is what the "+" menu's field takes.
type openMode int

const (
	openPath    openMode = iota // a path, completed one layer at a time
	openPreview                 // an address on the server, to preview
)

// openState is the "+" menu's state: whether it shows and showed the frame
// before, what its field takes and holds, the completion the arrows chose
// (-1 for none), the layer of the path last asked of the app, whether the
// field takes the focus and the caret goes to the end of a completed path
// next frame, and whether the address typed can't be previewed.
type openState struct {
	open, was bool
	mode      openMode
	path      string
	hi        int
	asked     string
	askedAny  bool
	focus     bool
	toEnd     bool
	bad       bool
}

// openSuggest is how many completions the "+" menu lists at most.
const openSuggest = 8

// opener builds the "+" at the right of the right island's tab bar and
// its menu (§9.11.1): a path to type, from the shown session's project,
// completed a layer at a time; browsing the project's files; its changes;
// and a web preview of an address on the server.
func opener(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	st := &m.open
	b := widget.IconButton(c, icons.Plus, tx.TabOpenMenu(), widget.Compact()).Margin(0, theme.Space(1.5), 0, theme.Space(.5))
	if b.Clicked() {
		st.open = !st.open
	}
	if st.open && !st.was {
		// The user opened it (§8 rule 6): typing goes to the path.
		*st = openState{open: true, hi: -1, focus: true}
	}
	var in ui.Element
	built := st.mode
	widget.Popover(c, b, &st.open, func(panel ui.Element) {
		panel.Width(t.Layout.MenuMin + theme.Space(30)).Padding(theme.Space(1)).Children(func() {
			if built == openPreview {
				in = openPreviewField(c, t, m, st)
				return
			}
			in = openPathField(c, t, m, st)
		})
	})
	// The focus goes to the field of the mode the menu is in: a click on
	// "Web preview…" built the path's before it.
	if st.open && st.focus && in.Valid() && built == st.mode {
		in.Focus()
		st.focus = false
	}
	if !st.open && st.was {
		m.Complete = nil
	}
	st.was = st.open
}

// openField is the "+" menu's field: an icon and the input.
func openField(c *ui.Context, t *theme.Tokens, key string, n icons.Name, value *string, label, placeholder string) ui.Element {
	var in ui.Element
	ui.Row(c.Key(key)).Height(t.Height.Field).Margin(theme.Space(1), theme.Space(1), theme.Space(1.5), theme.Space(1)).
		Radius(t.Radius.Md).Background(t.Color.Raised).Border(1, t.Color.Border).Padding(0, theme.Space(2.5)).
		Gap(theme.Space(2)).AlignItems(ui.Center).Children(func() {
		icon(c, n, t.Icon.Small, t.Color.TextMuted)
		in = ui.TextInputBase(c, value).Grow(1).Shrink(1).MinWidth(0).FontSize(t.Type.Small.Size).
			Font(t.Font.Mono).FontFeatures(monoFeatures(t)...).TextColor(t.Color.Text).
			Label(label).Placeholder(placeholder)
	})
	return in
}

// openPathField is the menu with its path field: the rows to browse, to
// see the changes and to preview while nothing is typed, the completions
// of the layer being typed after. Only that layer is listed, never the
// whole project (§9.11.1).
func openPathField(c *ui.Context, t *theme.Tokens, m *Model, st *openState) ui.Element {
	tx := locales.In(c.Locale())
	g := m.shownGroup()
	project := m.placeOf(m.Shown)
	in := openField(c, t, "path", icons.Search, &st.path, tx.TabOpenMenu(), tx.OpenPathPlaceholder(project))
	if st.toEnd {
		// The input has the completed path from this build on, the build
		// after the completion's: the caret goes after it.
		n := utf8.RuneCountInString(st.path)
		in.SetTextSelection(n, n)
		st.toEnd = false
	}
	if in.Changed() {
		st.hi = -1
	}
	cut := strings.LastIndexByte(st.path, '/') + 1
	layer, typed := st.path[:cut], st.path[cut:]
	if g != nil && (!st.askedAny || st.asked != layer) {
		st.asked, st.askedAny = layer, true
		m.do(Action{Kind: DoOpenComplete, Path: layer})
	}
	var matches []Entry
	if pc := m.Complete; st.path != "" && pc != nil && pc.Dir == layer && pc.State == BrowseLoaded {
		matches = completions(pc.Entries, typed)
	}
	st.hi = min(st.hi, len(matches)-1)
	take := func(e Entry, open bool) {
		st.path, st.hi, st.toEnd = layer+e.Name, -1, true
		if e.Dir {
			st.path += "/"
			return
		}
		if open {
			st.open = false
			m.do(Action{Kind: DoOpenPath, Path: st.path})
		}
	}
	if len(matches) > 0 {
		switch {
		case in.Shortcut(0, ui.KeyDown):
			st.hi = min(st.hi+1, len(matches)-1)
		case in.Shortcut(0, ui.KeyUp):
			st.hi = max(st.hi-1, -1)
		case in.Shortcut(0, ui.KeyTab):
			switch {
			case st.hi >= 0:
				take(matches[st.hi], false)
			case len(matches) == 1:
				take(matches[0], false)
			default:
				if p := commonPrefix(matches); len(p) > len(typed) {
					st.path, st.toEnd = layer+p, true
				}
			}
		}
	}
	if in.Submitted() {
		switch p := strings.TrimSpace(st.path); {
		case st.hi >= 0 && st.hi < len(matches):
			take(matches[st.hi], true)
		case p != "":
			st.open = false
			m.do(Action{Kind: DoOpenPath, Path: p})
		}
	}
	if st.path != "" {
		tab := st.hi
		if tab < 0 && len(matches) == 1 {
			tab = 0
		}
		for i, e := range matches {
			if completionRow(c, t, e, i == st.hi, i == tab) {
				st.hi, st.focus = i, true
				take(e, true)
			}
		}
		return in
	}
	if g != nil && openRow(c, t, icons.FolderSearch, tx.OpenBrowseProject(textsafe.Line(project, 32))) {
		st.open = false
		m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: g.Dir})
	}
	if openRow(c, t, icons.GitCompare, tx.OpenChanges()) {
		st.open = false
		m.do(Action{Kind: DoOpenChanges})
	}
	if openRow(c, t, icons.Globe, tx.OpenPreview()) {
		st.mode, st.path, st.focus = openPreview, "", true
	}
	if name := m.Shown; m.statsEntry(name) && openRow(c, t, icons.Activity, tx.OpenStats()) {
		st.open = false
		m.do(Action{Kind: DoStatsShow, Session: name})
	}
	return in
}

// completions are the entries of a layer whose names begin with typed,
// ignoring case, openSuggest at most: dotfiles only once typed begins with
// a dot, as a shell completes them.
func completions(entries []Entry, typed string) []Entry {
	var out []Entry
	low := strings.ToLower(typed)
	for _, e := range entries {
		if e.Name == "." || e.Name == ".." || strings.HasPrefix(e.Name, ".") && !strings.HasPrefix(typed, ".") {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(e.Name), low) {
			continue
		}
		out = append(out, e)
		if len(out) == openSuggest {
			break
		}
	}
	return out
}

// commonPrefix is the longest beginning the entries' names share.
func commonPrefix(entries []Entry) string {
	if len(entries) == 0 {
		return ""
	}
	p := entries[0].Name
	for _, e := range entries[1:] {
		n := 0
		for n < len(p) && n < len(e.Name) && p[n] == e.Name[n] {
			n++
		}
		p = p[:n]
	}
	// Never half a character.
	for len(p) > 0 && !utf8.ValidString(p) {
		p = p[:len(p)-1]
	}
	return p
}

// completionRow is a completion, as a menu's row (§9.16): the entry's icon
// and name, a directory's with its slash, and the Tab hint on the row Tab
// takes; hi is the row the arrows chose. It reports a click.
func completionRow(c *ui.Context, t *theme.Tokens, e Entry, hi, tab bool) bool {
	name := e.Name
	if e.Dir {
		name += "/"
	}
	row := ui.ButtonBase(c.Key("complete-"+e.Name)).Label(name).Height(t.Height.MenuRow).Shrink(0).Padding(0, theme.Space(2.5)).
		Gap(theme.Space(2.5)).Radius(t.Radius.Md).AlignItems(ui.Center).Justify(ui.Start)
	if row.Hovered() || hi {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		ic := t.Color.TextSecondary
		if e.Dir {
			ic = t.Color.TextMuted
		}
		icon(c, entryIcon(e), t.Icon.Medium, ic)
		mono(c, t, textsafe.Line(name, 96), t.Type.Small, t.Color.Text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
		if tab {
			kbd(c, t, "Tab")
		}
	})
	return row.Clicked()
}

// openPreviewField is the menu after "Web preview…": the address to
// preview, and the ports the status bar lists to choose from.
func openPreviewField(c *ui.Context, t *theme.Tokens, m *Model, st *openState) ui.Element {
	tx := locales.In(c.Locale())
	in := openField(c, t, "preview", icons.Globe, &st.path, tx.OpenPreviewField(), tx.OpenPreviewPlaceholder())
	if in.Changed() {
		st.bad = false
	}
	if in.Submitted() && strings.TrimSpace(st.path) != "" {
		if u, ok := PreviewURL(st.path); ok {
			st.open = false
			m.do(Action{Kind: DoOpenPreview, Path: u})
		} else {
			st.bad = true
		}
	}
	ui.Row(c).Padding(0, theme.Space(2.5), theme.Space(1.5), theme.Space(2.5)).Children(func() {
		if st.bad {
			hint(c, t, tx.OpenPreviewInvalid())
			return
		}
		para(c, tx.OpenPreviewNote(), t.Type.Caption, t.Color.TextMuted)
	})
	for _, p := range m.Ports {
		label := tx.PortPreviewNamed(portName(p))
		if what := textsafe.Line(p.Process, 32); what != "" {
			label += " · " + what
		}
		if openRow(c, t, icons.Globe, label) {
			st.open = false
			m.do(Action{Kind: DoPortPreview, Port: p.Remote})
		}
	}
	return in
}

// openRow is one of the "+" menu's rows, as a menu's (§9.16), and reports
// whether it was clicked.
func openRow(c *ui.Context, t *theme.Tokens, n icons.Name, label string) bool {
	row := ui.ButtonBase(c).Label(label).Height(t.Height.MenuRow).Shrink(0).Padding(0, theme.Space(2.5)).
		Gap(theme.Space(2.5)).Radius(t.Radius.Md).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(t.Color.StateHover)
	}
	row.Children(func() {
		icon(c, n, t.Icon.Medium, t.Color.TextSecondary)
		text(c, label, t.Type.Body, t.Color.Text).Grow(1).Shrink(1).MinWidth(0)
	})
	return row.Clicked()
}

// PreviewURL is the address typed after the "+" menu's "Web preview…" as
// the URL to preview, and whether it is one: a port alone, as 5173 or
// :5173, a host and port, or an http or https URL, whose host is the
// server's loopback, as protocol §5.3.1 has it for literal hosts.
func PreviewURL(text string) (string, bool) {
	s := strings.TrimSpace(text)
	if digits := strings.TrimPrefix(s, ":"); digits != "" && strings.Trim(digits, "0123456789") == "" {
		n, err := strconv.Atoi(digits)
		if err != nil || n < 1 || n > 65535 {
			return "", false
		}
		return "http://localhost:" + strconv.Itoa(n) + "/", true
	}
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", false
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Opaque != "" || !proto.IsLoopbackHost(u.Hostname()) {
		return "", false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", false
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), true
}
