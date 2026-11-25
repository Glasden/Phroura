package view

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// Center is the window's center (ADR-0089): the tree of stacks, which every
// server's model of the window shares, and what the view keeps of building it.
//
// With one server the tree stays in that model's own fields, its members its
// sessions' names, as with no Shell at all. With several it moves here, its
// members keys (memberKey), and each model's Layout, Mounted and Shown are its
// own part of it, by name (project): an App reads and writes only its own
// sessions, through the model's methods, which take names.
type Center struct {
	// solo is the model whose fields hold the tree while it is the window's
	// only one; models are the window's, in the order they came.
	solo   *Model
	models []*Model
	// tree, tabs and front are the tree, the tab order and the focus stack's
	// active member while there are several models: Layout, Mounted and Shown
	// as the single model holds them, by key.
	tree  *panes.Layout
	tabs  []string
	front string
	// held are the members of a tree read back from the state whose servers
	// have not opened their tabs yet (ADR-0089 §5): their cells show the
	// server connecting, and no model has them.
	held map[string]bool
	// dropped are held members the user closed: their server's remembered
	// tabs do not bring them back. Keyed by MemberKey either way the tree is
	// kept, they outlast the window going back to one server.
	dropped map[string]bool
	// built is the model the window built last: the current server's.
	built *Model

	paneArea    panes.Rect
	paneMetrics panes.Metrics
	scale       float32
	paneFont    paneFontKey
	// paneOps is what the user did with the stacks while they were being
	// built, done once all of them are; tabDrag the tab on its way to another
	// place in them (§9.12), and tabWidths how wide tabs want to be, by title.
	paneOps []func()
	// soleStack is the id the window's one stack had in the tree it came out of.
	soleStack string
	tabDrag   *tabDrag
	tabWidths map[tabWidthKey]float32
	// seen is when each of the window's tabs was last shown in its stack, by key,
	// as seenAt counts (noteShown): the tree's Seen, and with no tree the window's
	// one stack's, for closing the tab shown to go back to the one before it
	// (DESIGN §2.3).
	seen   map[string]uint64
	seenAt uint64
	// weighRight asks the next frame whether the right island should give way
	// to what the user just did with the stacks. autoCollapsed says that it
	// hides because it did, and keptShape is the tree's Shape as the user showed
	// it again: until the tree changes form it stays (ADR-0015). None is saved.
	weighRight    bool
	autoCollapsed bool
	keptShape     string
	focus         focusState
	// moved says that the user's doing moved the focus, which takes the window's
	// current server along to the focus cell's (ADR-0089 §3): movedTo's, the
	// member the focus cell showed as the user left it.
	moved   bool
	movedTo string
	// kbEver says that the keyboard has been in the window.
	kbEver bool
	// ask is the question where a file the user opened goes (openAsk).
	ask openAskState
}

// userMoved is the user's doing having moved the focus: the window's current
// server goes to the focus cell's as the frame ends (followCurrent).
func (w *Center) userMoved() { w.moved, w.movedTo = true, w.shown() }

// drop keeps a held member the user closed from coming back.
func (w *Center) drop(k string) {
	if w.solo != nil {
		return
	}
	if w.dropped == nil {
		w.dropped = map[string]bool{}
	}
	w.dropped[k] = true
}

// quietly does to the tree what a server or the app does by itself, f: the
// keyboard stays where it is (§8), the focus stack it followed going along
// as the tree changes form, and no terminal built anew takes it.
func (m *Model) quietly(f func()) {
	w := m.win()
	was := m.FocusStackID()
	f()
	if !w.kbEver || w.moved {
		// As the window opens, the focus cell takes it; and where the user moved
		// it in this frame, the user's move takes it.
		return
	}
	m.KeepKeyboard = true
	if w.focus.stack == was {
		w.focus.stack = m.FocusStackID()
	}
}

// joinTarget is the stack a tab its server opened by itself joins (ADR-0089
// §5): the focus stack if it shows its tabs, else the first that does, so that
// what shows stays; with none, the focus stack, which keeps showing its one
// member in its tabs.
func (w *Center) joinTarget(l *panes.Layout) string {
	if f := l.FocusStack(); f != nil && f.View == panes.ViewTabs {
		return f.ID
	}
	for _, s := range l.Stacks() {
		if s.View == panes.ViewTabs {
			return s.ID
		}
	}
	f := l.FocusStack()
	if len(f.Members) == 1 {
		l.SetView(f.ID, panes.ViewTabs)
	}
	return f.ID
}

// win is the window's center this model is part of: one of its own until a
// Shell gives it the window's. A copy of a model holding its original's
// fields makes one of its own too.
func (m *Model) win() *Center {
	if m.center == nil || m.center.solo != nil && m.center.solo != m {
		m.center = &Center{solo: m, models: []*Model{m}}
	}
	return m.center
}

// memberSep joins a server's key and a session's name into a member's key:
// neither has control characters.
const memberSep = "\x1f"

// MemberKey is a session's key in a tree the window's servers share.
func MemberKey(server, name string) string { return server + memberSep + name }

// layout, mounted and shown read the tree wherever it is; setLayout,
// setMounted and setShown write it.
func (w *Center) layout() *panes.Layout {
	l := w.tree
	if w.solo != nil {
		l = w.solo.Layout
	}
	if l != nil {
		// Whatever made the tree, it goes by the window's count.
		l.Seen = w.seen
	}
	return l
}

func (w *Center) setLayout(l *panes.Layout) {
	if l != nil {
		l.Seen = w.seen
	}
	if w.solo != nil {
		w.solo.Layout = l
	} else {
		w.tree = l
	}
}

// newTree is the window's one stack as a tree, for what takes one to do.
func (w *Center) newTree() *panes.Layout {
	l := panes.New(w.mounted(), w.shown())
	l.Seen = w.seen
	return l
}

// noteShown counts what each stack shows as shown now (seen), and forgets the
// tabs gone: one coming back is new, shown only as it shows again.
func (w *Center) noteShown() {
	if w.seen == nil {
		w.seen = map[string]uint64{}
	}
	l := w.layout()
	mounted, docs := w.mounted(), l.Docs()
	for k := range w.seen {
		if !slices.Contains(mounted, k) && !slices.Contains(docs, k) {
			delete(w.seen, k)
		}
	}
	note := func(k string) {
		if k != "" {
			w.seenAt++
			w.seen[k] = w.seenAt
		}
	}
	if l == nil {
		note(w.shown())
		return
	}
	for _, s := range l.Stacks() {
		note(s.Tab())
	}
}

// rekeySeen gives seen's entries the keys key makes of them, dropping those it
// makes "" of.
func (w *Center) rekeySeen(key func(string) string) {
	seen := make(map[string]uint64, len(w.seen))
	for k, t := range w.seen {
		if k = key(k); k != "" {
			seen[k] = t
		}
	}
	w.seen = seen
}

func (w *Center) mounted() []string {
	if w.solo != nil {
		return w.solo.Mounted
	}
	return w.tabs
}

func (w *Center) setMounted(v []string) {
	if w.solo != nil {
		w.solo.Mounted = v
	} else {
		w.tabs = v
	}
}

func (w *Center) shown() string {
	if w.solo != nil {
		return w.solo.Shown
	}
	return w.front
}

func (w *Center) setShown(v string) {
	if w.solo != nil {
		w.solo.Shown = v
	} else {
		w.front = v
	}
}

// key is m's session name's key in the tree.
func (w *Center) key(m *Model, name string) string {
	if w.solo != nil || name == "" {
		return name
	}
	return MemberKey(m.server, name)
}

// keys are m's session names' keys in the tree.
func (w *Center) keys(m *Model, names []string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = w.key(m, name)
	}
	return out
}

// member is the model a member's key belongs to and the session's name, nil
// for no server of the window.
func (w *Center) member(key string) (*Model, string) {
	if w.solo != nil {
		return w.solo, key
	}
	server, name, ok := strings.Cut(key, memberSep)
	if !ok {
		return nil, key
	}
	for _, m := range w.models {
		if m.server == server {
			return m, name
		}
	}
	return nil, name
}

// owner is the model a member's key belongs to, m for none.
func (w *Center) owner(m *Model, key string) *Model {
	if om, _ := w.member(key); om != nil {
		return om
	}
	return m
}

// own is the name of m's session a key is, false for another server's or one
// still held.
func (w *Center) own(m *Model, key string) (string, bool) {
	if w.solo != nil {
		return key, key != "" && w.solo == m
	}
	if w.held[key] {
		return "", false
	}
	server, name, ok := strings.Cut(key, memberSep)
	if !ok || server != m.server {
		return "", false
	}
	return name, true
}

// project gives each model of several its own part of the tree (ADR-0089 §1):
// its members by name in the tab order, the focus stack's active member if it
// is its, else the one it showed while it is still there, and the tree with
// the others' members taken out. With one model its fields are the tree.
func (w *Center) project() {
	if w.solo != nil {
		return
	}
	for _, m := range w.models {
		var mounted []string
		for _, k := range w.tabs {
			if name, ok := w.own(m, k); ok {
				mounted = append(mounted, name)
			}
		}
		m.Mounted = mounted
		if name, ok := w.own(m, w.front); ok {
			m.Shown = name
		} else if !slices.Contains(mounted, m.Shown) {
			m.Shown = ""
		}
		m.Layout = w.part(m)
	}
}

// part is m's part of the tree: its own members, by name, in the stacks and
// splits the others leave; nil for one stack of tabs.
func (w *Center) part(m *Model) *panes.Layout {
	l := w.tree.Clean(func(k string) bool {
		_, ok := w.own(m, k)
		return ok
	})
	if l == nil || l.Root == nil || l.Plain() {
		return nil
	}
	for _, s := range l.Stacks() {
		for i, k := range s.Members {
			s.Members[i], _ = w.own(m, k)
		}
		s.Active, _ = w.own(m, s.Active)
		// Its own docs too (ADR-0108): Clean kept only them.
		for i, k := range s.Docs {
			s.Docs[i], _ = w.own(m, k)
		}
		s.Doc, _ = w.own(m, s.Doc)
	}
	return l
}

// shownOf is the session of m the focus stack shows, "" for another server's.
func (w *Center) shownOf(m *Model) string {
	if name, ok := w.own(m, w.shown()); ok {
		return name
	}
	return ""
}

// current is the model the window builds, m before it built one.
func (w *Center) current(m *Model) *Model {
	if w.built != nil && slices.Contains(w.models, w.built) {
		return w.built
	}
	return m
}

// keepKeyboard reads and clears what the models were told of the changes
// before this frame: one not the user's doing moves the keyboard for none.
func (w *Center) keepKeyboard() bool {
	keep := false
	for _, m := range w.models {
		keep = keep || m.KeepKeyboard
		m.KeepKeyboard = false
	}
	return keep
}

// noTerminal reports whether a member shows what stands for its terminal.
func (w *Center) noTerminal(key string) bool {
	m, name := w.member(key)
	return m == nil || w.held[key] || m.noTerminal(name)
}

// chatOn reports whether a member shows its Chat.
func (w *Center) ChatOn(key string) bool {
	m, name := w.member(key)
	return m != nil && !w.held[key] && m.ChatOn(name)
}

// plainShell reports whether a member's server has no tmux, where nothing
// splits (ADR-0015, ADR-0089 §7).
func (w *Center) plainShell(key string) bool {
	m, _ := w.member(key)
	return m != nil && m.NoTmux
}

// anyPlain reports whether any of keys is a session of a server with no tmux;
// the single model's own setting with none.
func (w *Center) anyPlain(m *Model, keys []string) bool {
	if w.solo != nil {
		return w.solo.NoTmux
	}
	if len(keys) == 0 {
		return m.NoTmux
	}
	return slices.ContainsFunc(keys, w.plainShell)
}

// dialogOpen says that a dialog of any of the window's models is up.
func (w *Center) dialogOpen() bool {
	return slices.ContainsFunc(w.models, (*Model).dialogOpen)
}

// searching says that a search bar is open over a terminal of the window.
func (w *Center) searching() bool {
	return slices.ContainsFunc(w.models, func(m *Model) bool { return m.Search.Open })
}

// onlyOwn says that every member of the window's is m's own, none held.
func (w *Center) onlyOwn(m *Model) bool {
	for _, k := range w.mounted() {
		if _, ok := w.own(m, k); !ok {
			return false
		}
	}
	return true
}

// serverOf is the key of the server a member's key names.
func serverOf(key string) string {
	server, _, _ := strings.Cut(key, memberSep)
	return server
}

// keyed is a copy of a tree of m's, its members by key; the tree itself with
// one model, which Clean copies.
func (w *Center) keyed(m *Model, l *panes.Layout) *panes.Layout {
	if l == nil || w.solo != nil {
		return l
	}
	out := l.Clone()
	for _, s := range out.Stacks() {
		for i, name := range s.Members {
			s.Members[i] = w.key(m, name)
		}
		s.Active = w.key(m, s.Active)
		for i, name := range s.Docs {
			s.Docs[i] = w.key(m, name)
		}
		s.Doc = w.key(m, s.Doc)
	}
	return out
}

// rejoin is RestoreTabs where other servers have tabs, or tabs held for them
// (ADR-0089 §5): m's tabs that went leave the tree, those held come back as
// they were, and those not in it join the focus stack, which goes on showing
// what it does: restoring is not the user's doing at that moment.
func (w *Center) rejoin(m *Model, keys []string) {
	var gone []string
	for _, k := range w.mounted() {
		if serverOf(k) == m.server && !slices.Contains(keys, k) {
			gone = append(gone, k)
		}
	}
	for _, k := range gone {
		w.closeTab(k)
	}
	for _, k := range keys {
		delete(w.held, k)
		if k == "" || slices.Contains(w.mounted(), k) {
			continue
		}
		if l := w.layout(); l != nil {
			l.Join([]string{k}, w.joinTarget(l))
			w.syncTabs()
		} else {
			w.setMounted(append(w.mounted(), k))
		}
	}
	if w.layout() == nil && w.shown() == "" && len(w.mounted()) > 0 {
		w.setShown(w.mounted()[0])
	}
	w.syncTabs()
}

// session is a member as its server's left column has it; a shell of its name
// for one its server does not know yet.
func (w *Center) session(key string) widget.Session {
	m, name := w.member(key)
	if m != nil && !w.held[key] {
		if st, ok := m.session(name); ok {
			return st
		}
	}
	return widget.Session{Name: name, State: widget.SessionShell}
}

// serverLabel is the name of a member's server for its tab, cell and card
// while the window has several (ADR-0089 §8), "" with one.
func (w *Center) serverLabel(key string) string {
	if !w.Shared() {
		return ""
	}
	if om, _ := w.member(key); om != nil {
		return textsafe.Line(om.Host.Alias, 24)
	}
	return ""
}

// tabTitle is a member's tab's title.
func (w *Center) tabTitle(tx locales.Messages, key string) string {
	m, name := w.member(key)
	if m == nil || w.held[key] {
		return textsafe.Line(name, 24)
	}
	return m.tabTitle(tx, name)
}

// allOffline says that the servers of all of keys are down, the single model's
// with one: the offline veil lies over a whole body then.
func (w *Center) allOffline(m *Model, keys []string) bool {
	if w.solo != nil {
		return w.solo.isOffline()
	}
	for _, k := range keys {
		if om, _ := w.member(k); om == nil || !om.isOffline() {
			return false
		}
	}
	return len(keys) > 0
}

// heldCell stands for a member whose server has not opened its tabs yet
// (ADR-0089 §5): what that server's section of the left column says.
func heldCell(c *ui.Context, t *theme.Tokens, om *Model) ui.Element {
	tx := locales.In(c.Locale())
	title, desc := "", tx.ServerConnectingLine()
	if om != nil {
		title = textsafe.Line(om.Host.Alias, 64)
		switch {
		case om.Host.Passphrase != nil:
			desc = tx.ConnNeedPassphrase()
		case om.Start && om.Host.State == ConnDisconnected:
			desc = problemText(tx, om.Host.Problem, title)
		}
	}
	return empty(c, t, icons.Server, title, desc, "", nil)
}

// NewCenter is a window's center, for its Shell to give each of its servers'
// models (ADR-0089).
func NewCenter() *Center { return &Center{} }

// Add makes m, a new App's model, part of the window's center, its server
// going by server. A second server moves the tree out of the first's fields
// into the center, by key.
func (w *Center) Add(m *Model, server string) {
	m.server, m.center = server, w
	if slices.Contains(w.models, m) {
		return
	}
	switch len(w.models) {
	case 0:
		w.solo, w.models = m, []*Model{m}
		return
	case 1:
		w.share()
	}
	w.models = append(w.models, m)
	w.project()
}

// share moves the tree from the window's one model into the center: its
// fields become its part of it.
func (w *Center) share() {
	o := w.solo
	if o == nil {
		return
	}
	w.solo = nil
	w.tree = w.keyed(o, o.Layout)
	w.tabs = w.keys(o, o.Mounted)
	w.front = w.key(o, o.Shown)
	w.rekeySeen(func(name string) string { return w.key(o, name) })
	w.focus.session = w.key(o, w.focus.session)
	w.focus.held = w.key(o, w.focus.held)
	w.focus.quiet = w.key(o, w.focus.quiet)
	w.tabDrag = nil
}

// unshare puts the tree back into the fields of the one model left, as its
// part of it says.
func (w *Center) unshare() {
	if w.solo != nil || len(w.models) != 1 {
		return
	}
	s := w.models[0]
	w.project()
	session, _ := w.own(s, w.focus.session)
	held, _ := w.own(s, w.focus.held)
	quiet, _ := w.own(s, w.focus.quiet)
	w.focus.session, w.focus.held, w.focus.quiet = session, held, quiet
	w.rekeySeen(func(k string) string {
		name, _ := w.own(s, k)
		return name
	})
	// dropped stays: the server left may open its tabs yet (ADR-0089 §5).
	w.solo, w.tree, w.tabs, w.front, w.held = s, nil, nil, "", nil
	w.tabDrag = nil
}

// Remove takes m's server out of the window (ADR-0089 §5): its members leave
// the tree, the stacks they leave empty with them. With one server left, its
// fields hold the tree again.
func (w *Center) Remove(m *Model) {
	i := slices.Index(w.models, m)
	if i < 0 {
		return
	}
	m.center = nil
	if w.built == m {
		w.built = nil
	}
	if w.solo == m {
		w.solo, w.models = nil, nil
		w.focus.session, w.focus.held, w.focus.quiet, w.tabDrag = "", "", "", nil
		return
	}
	for _, k := range slices.Clone(w.mounted()) {
		if serverOf(k) == m.server {
			w.closeTab(k)
		}
	}
	for k := range w.held {
		if serverOf(k) == m.server {
			delete(w.held, k)
		}
	}
	for k := range w.dropped {
		if serverOf(k) == m.server {
			delete(w.dropped, k)
		}
	}
	for _, f := range []*string{&w.focus.session, &w.focus.held, &w.focus.quiet} {
		if serverOf(*f) == m.server {
			*f = ""
		}
	}
	if w.tabDrag != nil && serverOf(w.tabDrag.Session) == m.server {
		w.tabDrag = nil
	}
	w.models = slices.Delete(w.models, i, i+1)
	if len(w.models) == 1 {
		w.unshare()
		return
	}
	w.project()
}

// Replace puts m, the new App of old's server, in old's place: old's members
// wait for m to open its tabs, as at the start (ADR-0089 §5). With one server
// they come back from the state, as ever.
func (w *Center) Replace(old, m *Model, server string) {
	i := slices.Index(w.models, old)
	if i < 0 {
		w.Add(m, server)
		return
	}
	m.server, m.center = server, w
	w.models[i] = m
	old.center = nil
	if w.built == old {
		w.built = nil
	}
	w.tabDrag = nil
	if w.solo == old {
		w.solo = m
		w.focus.session, w.focus.held, w.focus.quiet = "", "", ""
		return
	}
	for _, k := range w.mounted() {
		if serverOf(k) == server {
			w.hold(k)
		}
	}
	w.project()
}

func (w *Center) hold(k string) {
	if w.held == nil {
		w.held = map[string]bool{}
	}
	w.held[k] = true
}

// Hold puts back the window's tree as it was saved, while no server has tabs
// yet (ADR-0089 §5): every member waits for its server to open its tabs, and
// those of servers not in the window go.
func (w *Center) Hold(l *panes.Layout) {
	if w.solo != nil || len(w.tabs) > 0 {
		return
	}
	servers := map[string]bool{}
	for _, m := range w.models {
		servers[m.server] = true
	}
	tree := l.Clean(func(k string) bool {
		server, name, ok := strings.Cut(k, memberSep)
		return ok && name != "" && servers[server]
	})
	if tree == nil {
		return
	}
	for _, k := range tree.Members() {
		w.hold(k)
	}
	w.tree = tree
	w.syncTabs()
}

// Snapshot is the window's tree to keep for the next start, members by key;
// nil with one server, whose own tabs say it all.
func (w *Center) Snapshot() *panes.Layout {
	switch {
	case w.solo != nil:
		return nil
	case w.tree != nil:
		// The docs are this run's only (ADR-0108 §1).
		return w.tree.StripDocs()
	case len(w.tabs) == 0:
		return nil
	}
	return panes.New(slices.Clone(w.tabs), w.front)
}

// Shared says that several servers share the tree.
func (w *Center) Shared() bool { return w.solo == nil && len(w.models) > 1 }

// gather puts m's tabs in one stack, the one with the tab m shows, for a server
// with no tmux, where nothing splits (ADR-0089 §7).
func (w *Center) gather(m *Model) {
	l := w.layout()
	if l == nil {
		return
	}
	to := ""
	if s := l.StackOf(w.key(m, m.Shown)); m.Shown != "" && s != nil {
		to = s.ID
	}
	// Move takes the focus along: it is the server's doing, which moves
	// neither the focus nor what a stack shows (§8).
	focus, focused := l.Focus, l.FocusStack().Active
	active := ""
	for _, k := range l.Members() {
		if serverOf(k) != m.server {
			continue
		}
		s := l.StackOf(k)
		switch {
		case to == "":
			to, active = s.ID, s.Active
		case s.ID != to:
			if active == "" {
				active = l.Stack(to).Active
			}
			l.Move(k, to, len(l.Stack(to).Members))
		}
	}
	if active != "" {
		l.Activate(to, active)
	}
	// Its shells show one at a time: without tmux nothing splits (§2.3).
	l.SetView(to, panes.ViewTabs)
	if !l.SetFocus(focus) {
		// The focus stack held only these: the tab it showed shows on.
		l.SetFocus(to)
		l.Activate(to, focused)
	}
	w.syncTabs()
}
