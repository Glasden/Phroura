package view

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// docPrefix starts the name a doc of the center goes by in the tree (ADR-0108
// §1), its right tab's ID after it: tmux takes no colon in a session's name, so
// that no session's name starts so.
const docPrefix = "doc:"

// docName is the name the doc id goes by in the tree.
func docName(id string) string { return docPrefix + id }

// docIDOf is the ID of the doc a name of the tree is, false for a session's.
func docIDOf(name string) (string, bool) { return strings.CutPrefix(name, docPrefix) }

// isDoc says that a key of the tree is a doc's.
func isDoc(key string) bool {
	_, name, ok := strings.Cut(key, memberSep)
	if !ok {
		name = key
	}
	return strings.HasPrefix(name, docPrefix)
}

// doc is the model a doc's key belongs to and the doc, nil for none: its server
// went, or the app closed or moved it.
func (w *Center) doc(key string) (*Model, *RightTab) {
	om, name := w.member(key)
	id, ok := docIDOf(name)
	if om == nil || !ok {
		return nil, nil
	}
	if i := om.Docs.index(id); i >= 0 {
		return om, &om.Docs.Tabs[i]
	}
	return om, nil
}

// OpenDoc shows the doc id, which the app just put in Docs or found there: where
// it is in the center, else in the focus stack, the focus and the keyboard going
// to it (ADR-0108 §1). It is for the user's doing, never an agent's.
func (m *Model) OpenDoc(id string) {
	w := m.win()
	k := w.key(m, docName(id))
	l := w.layout()
	if l == nil {
		// One stack with no tree: the tree holds the docs.
		l = w.newTree()
		w.setLayout(l)
	}
	if s := l.StackOfDoc(k); s != nil {
		l.ShowDoc(s.ID, k)
	} else if !l.OpenDoc(k, "") {
		w.syncTabs()
		return
	}
	w.syncTabs()
	w.userMoved()
	w.focus.back = true
}

// PeekDoc shows the doc id, which the app just put in Docs or found there, the
// keyboard and the focus stack staying where they are (ADR-0120 §3): the user goes
// on choosing in the Git tab's list. One in a stack shows in it, the focus not
// following: a stack of another session's would take the right island along
// (§2.3); a new one goes in the focus stack. For the user's doing only.
func (m *Model) PeekDoc(id string) {
	w := m.win()
	k := w.key(m, docName(id))
	l := w.layout()
	if l == nil {
		l = w.newTree()
		w.setLayout(l)
	}
	if !l.RevealDoc(k) && !l.OpenDoc(k, "") {
		w.syncTabs()
		return
	}
	w.syncTabs()
}

// DocOpen says that the doc id is in the center.
func (m *Model) DocOpen(id string) bool {
	w := m.win()
	return w.layout().StackOfDoc(w.key(m, docName(id))) != nil
}

// CloseDoc takes the doc id out of the center, as the app closes or moves it;
// the view does so too as it finds it gone from Docs.
func (m *Model) CloseDoc(id string) {
	w := m.win()
	if l := w.layout(); l != nil && l.CloseDoc(w.key(m, docName(id))) {
		w.syncTabs()
	}
}

// pruneDocs keeps the tree's docs to those their servers hold, as the app closes
// or moves them or a server leaves the window; and puts those a server holds that
// the tree lost, as one read back from the state replaced it, in the focus stack,
// behind what it shows.
func (w *Center) pruneDocs() {
	l := w.layout()
	changed := false
	for _, k := range l.Docs() {
		if _, tb := w.doc(k); tb == nil {
			l.CloseDoc(k)
			changed = true
		}
	}
	for _, om := range w.models {
		for _, tb := range om.Docs.Tabs {
			k := w.key(om, docName(tb.ID))
			if l != nil && l.StackOfDoc(k) != nil {
				continue
			}
			if l == nil {
				l = w.newTree()
				w.setLayout(l)
			}
			f := l.FocusStack()
			was := f.Doc
			l.OpenDoc(k, f.ID)
			if len(f.Members) > 0 {
				f.Doc = was
			}
			changed = true
		}
	}
	if changed {
		w.syncTabs()
	}
}

// paneOf is the pane the tab id is in: the center's docs, else the right island.
func (m *Model) paneOf(id string) *RightPane {
	if m.Docs.index(id) >= 0 {
		return &m.Docs
	}
	return &m.Right
}

// tabByID is the tab id, of the right island or the center's docs, nil for none.
func (m *Model) tabByID(id string) *RightTab {
	if id == "" {
		return nil
	}
	if i := m.Right.index(id); i >= 0 {
		return &m.Right.Tabs[i]
	}
	if i := m.Docs.index(id); i >= 0 {
		return &m.Docs.Tabs[i]
	}
	return nil
}

// docView builds the doc a stack shows over its members (ADR-0108 §1): a file, an
// image or a change doc (ADR-0120) of its server's, on Raised as in the right island. It holds
// the stack's keyboard handle (standIn), for the focus coming to the stack to land
// in it: over a terminal, Ctrl+C here is a copy.
func docView(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	om, tb := m.win().doc(s.doc)
	body := ui.Column(c.Key("doc-" + s.doc)).Grow(1).Shrink(1).MinHeight(0).Background(t.Color.Raised).Focusable().FocusRing(false)
	m.standIn(s, true, body)
	body.Children(func() {
		switch {
		case tb == nil:
		case tb.Kind == TabChange && tb.Change != nil:
			changeView(c, t, om, tb.ID, tb.Change)
		case tb.Kind == TabFile && tb.File != nil:
			fileView(c, t, om, tb.ID, tb.File)
		case tb.Kind == TabImage && tb.Image != nil:
			imageView(c, t, om, tb.ID, tb.Image)
		}
	})
}

// docTab is the tab of the doc key on a stack's bar (ADR-0108 §1): its icon and
// title as the right island has them, its server's name with several, the dot of
// unsaved changes; no state dot, no agent's mark.
func (m *Model) docTab(tx locales.Messages, s stackPane, key string) widget.Tab {
	w := m.win()
	tab := widget.Tab{Icon: icons.File, Server: w.serverLabel(key), Closable: true, Movable: true, ID: key, Menu: m.docTabMenu(tx, s, key)}
	if _, tb := w.doc(key); tb != nil {
		tab.Icon, tab.Title, tab.Unsaved = tabIcon(*tb), tabTitle(tx, *tb), tb.File.Dirty()
	}
	return tab
}

// docMenuItem is what an item of a doc tab's menu does (docTabMenu).
type docMenuItem int

const (
	docMenuSep docMenuItem = iota
	docMenuSplitRight
	docMenuSplitDown
	docMenuToRight
	docMenuClose
)

// docMenuItems are the items of the menu of the doc key's tab, in order (ADR-0108
// §4): parting it from its stack as a session's tab does, as far as that fits,
// moving it to the right island of its server's shown session, and closing it,
// last. A change doc has no way to the right island (ADR-0120 §2).
func (m *Model) docMenuItems(s stackPane, key string) []docMenuItem {
	var items []docMenuItem
	if !m.win().anyPlain(m, []string{key}) && len(s.members)+len(s.docs) >= 2 {
		items = append(items, docMenuSplitRight, docMenuSplitDown, docMenuSep)
	}
	if _, tb := m.win().doc(key); tb == nil || tb.Kind != TabChange {
		items = append(items, docMenuToRight, docMenuSep)
	}
	return append(items, docMenuClose)
}

// docTabMenu is the context menu of a doc's tab, of docMenuItems.
func (m *Model) docTabMenu(tx locales.Messages, s stackPane, key string) []widget.MenuItem {
	om, _ := m.win().doc(key)
	var out []widget.MenuItem
	for _, it := range m.docMenuItems(s, key) {
		switch it {
		case docMenuSep:
			out = append(out, widget.MenuItem{Separator: true})
		case docMenuSplitRight:
			out = append(out, widget.MenuItem{Icon: icons.Columns2, Label: tx.PaneMenuSplitRight(), Disabled: !m.CanSplitTab(key, s.id, panes.Right)})
		case docMenuSplitDown:
			out = append(out, widget.MenuItem{Icon: icons.Rows2, Label: tx.PaneMenuSplitDown(), Disabled: !m.CanSplitTab(key, s.id, panes.Bottom)})
		case docMenuToRight:
			out = append(out, widget.MenuItem{Icon: icons.PanelRight, Label: tx.DocToRight(), Disabled: om == nil || om.Shown == ""})
		case docMenuClose:
			out = append(out, widget.MenuItem{Icon: icons.X, Label: tx.PaneMenuClose()})
		}
	}
	return out
}

// docTabMenuChosen does item of the menu of the doc key's tab, of n items: none
// when the menu changed meanwhile.
func (m *Model) docTabMenuChosen(s stackPane, key string, item, n int) {
	items := m.docMenuItems(s, key)
	if len(items) != n || item < 0 || item >= n {
		return
	}
	switch items[item] {
	case docMenuClose:
		m.later(func() { m.closeDoc(key) })
	case docMenuToRight:
		if om, tb := m.win().doc(key); tb != nil {
			om.do(Action{Kind: DoTabToRight, Tab: tb.ID})
		}
	case docMenuSplitRight:
		m.afterStacks(func() { m.userSplit(key, s.id, panes.Right) })
	case docMenuSplitDown:
		m.afterStacks(func() { m.userSplit(key, s.id, panes.Bottom) })
	}
}

// showDoc shows the doc key in its stack, at the user's doing, which takes the
// focus there; the keyboard follows (afterStacks).
func (m *Model) showDoc(stackID, key string) {
	w := m.win()
	if l := w.layout(); l != nil && l.ShowDoc(stackID, key) {
		w.syncTabs()
		w.userMoved()
	}
}

// closeDoc closes the doc key at the user's doing: a file with unsaved changes
// asks first (ADR-0059), its tab staying meanwhile.
func (m *Model) closeDoc(key string) {
	w := m.win()
	om, tb := w.doc(key)
	if tb == nil {
		return
	}
	id := tb.ID
	if tb.File.Dirty() {
		om.Docs.askLeave(id, leaveClose)
		return
	}
	om.Docs.Close(om.Docs.index(id))
	if l := w.layout(); l != nil {
		l.CloseDoc(key)
	}
	w.syncTabs()
	om.do(Action{Kind: DoCloseTab, Tab: id})
}

// openAskState is the view's state of the question where a file opens (ADR-0108
// §3): which it is, where it shows, and whether the choice is to be kept.
type openAskState struct {
	id       int
	open     bool
	x, y     float32
	remember bool
}

type openAskKey struct{ id int }

// openAsk asks where what the user opened goes (ADR-0108 §3), while a model of
// the window's has an OpenAsk: a small menu at the pointer, or in the window's
// middle when the pointer is not over it, its first item the right island's,
// which Enter takes, as ever; "Remember" makes the choice the setting. Escape or
// a press outside goes without choosing: nothing opens.
func openAsk(c *ui.Context, t *theme.Tokens, m *Model, root ui.Element) {
	w := m.win()
	var om *Model
	for _, x := range w.models {
		if x.OpenAsk != nil {
			om = x
			break
		}
	}
	st := &w.ask
	if om == nil {
		st.open = false
		return
	}
	ask := *om.OpenAsk
	if st.id != ask.ID || !st.open {
		st.id, st.open, st.remember = ask.ID, true, false
		// Read once, as it opens: PointerPosition every frame would draw the
		// window at every move of the pointer.
		x, y, over := root.PointerPosition()
		if !over {
			ww, wh := c.Size()
			x, y = max(ww/2-t.Layout.MenuMin/2, 0), wh/3
		}
		st.x, st.y = x, y
	}
	tx := locales.In(c.Locale())
	var anchor ui.Element
	ui.Overlay(c, func() {
		anchor = ui.Box(c.Key(openAskKey{ask.ID})).Size(0, 0).AttachTo(root, ui.AnchorTopLeft, ui.AnchorTopLeft).Margin(st.y, 0, 0, st.x)
	})
	items := []widget.MenuItem{
		{Icon: icons.PanelRight, Label: tx.OpenInRight(), Shortcut: "Enter"},
		{Icon: icons.PanelTop, Label: tx.OpenInCenter()},
	}
	chosen := widget.MenuWith(c, anchor, &st.open, items, widget.MenuOptions{
		Label: tx.OpenAskTitle(ask.Title),
		Head:  ask.Title,
		Foot:  func() { widget.Checkbox(c, &st.remember, tx.OpenAskRemember()) },
		First: true,
	})
	where := ""
	switch chosen {
	case 0:
		where = OpenInRight
	case 1:
		where = OpenInCenter
	default:
		if st.open {
			return
		}
	}
	if where != "" && st.remember {
		for _, x := range w.models {
			x.Settings.OpenIn = where
		}
	}
	om.OpenAsk = nil
	st.open = false
	om.do(Action{Kind: DoOpenWhere, Item: ask.ID, Name: where})
}
