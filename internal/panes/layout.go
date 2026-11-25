// Package panes models pane stacks and their split tree without UI dependencies.
package panes

import (
	"cmp"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

const (
	MinCols = 48
	MinRows = 16
)

type Dir string

const (
	Row Dir = "row"
	Col Dir = "col"
)

type Side int

const (
	Left Side = iota
	Right
	Top
	Bottom
)

// View is how a stack shows its members (ADR-0017).
type View string

const (
	// ViewTabs shows one member at a time, chosen with the tabs.
	ViewTabs View = ""
	// ViewOverview shows a card for each member, and no terminal.
	ViewOverview View = "overview"
	// ViewGrid shows every member's terminal, as many as fit.
	ViewGrid View = "grid"
)

type Stack struct {
	ID      string   `json:"id"`
	Members []string `json:"members"`
	Active  string   `json:"active"`
	// View is what the user chose for the stack. Shows says what that comes to.
	View View `json:"view,omitempty"`
	// Docs are the documents the stack holds after its sessions (ADR-0108), in
	// their tab order; Doc is the one it shows over its sessions, "" for its
	// sessions. Neither is saved.
	Docs []string `json:"-"`
	Doc  string   `json:"-"`
}

// Tab is the tab the stack shows: its doc, over its sessions, else its active
// session.
func (s *Stack) Tab() string { return cmp.Or(s.Doc, s.Active) }

// LastShown is the one of keys seen shown last, "" with none of them ever shown.
func LastShown(seen map[string]uint64, keys ...[]string) string {
	last, at := "", uint64(0)
	for _, ks := range keys {
		for _, k := range ks {
			if t := seen[k]; t > at {
				last, at = k, t
			}
		}
	}
	return last
}

// Shows is how the stack shows its members now: with fewer than two there is
// nothing to lay out, and the choice waits for a second member to come back.
func (s *Stack) Shows() View {
	if s == nil || len(s.Members) < 2 {
		return ViewTabs
	}
	return s.View
}

type Node struct {
	Dir   Dir     `json:"dir,omitempty"`
	Ratio float32 `json:"ratio,omitempty"`
	A     *Node   `json:"a,omitempty"`
	B     *Node   `json:"b,omitempty"`
	Stack *Stack  `json:"stack,omitempty"`
}

type Layout struct {
	Root  *Node  `json:"root"`
	Focus string `json:"focus"`
	// Seen is when each tab, a session's or a doc's, was last shown in its stack,
	// as the tree's owner counts: later is more, none for never. A stack losing the
	// tab it shows, closed or moved away, shows the one it showed last of those
	// left, and goes by place only with none of them shown (DESIGN §2.3). Neither
	// saved nor compared; copies share it, and only the owner writes it.
	Seen map[string]uint64 `json:"-"`
}

// FirstStack is the ID of the stack New makes.
const FirstStack = "s1"

func New(members []string, active string) *Layout {
	s := &Stack{ID: FirstStack, Members: slices.Clone(members), Active: active}
	if !slices.Contains(members, active) {
		s.Active = ""
		if len(members) > 0 {
			s.Active = members[0]
		}
	}
	return &Layout{Root: &Node{Stack: s}, Focus: s.ID}
}

func (l *Layout) Clone() *Layout {
	if l == nil {
		return nil
	}
	return &Layout{Root: cloneNode(l.Root), Focus: l.Focus, Seen: l.Seen}
}

func cloneNode(n *Node) *Node {
	if n == nil {
		return nil
	}
	out := *n
	out.A, out.B = cloneNode(n.A), cloneNode(n.B)
	if n.Stack != nil {
		s := *n.Stack
		s.Members = slices.Clone(s.Members)
		s.Docs = slices.Clone(s.Docs)
		out.Stack = &s
	}
	return &out
}

func Equal(a, b *Layout) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Focus == b.Focus && equalNodes(a.Root, b.Root)
}

func equalNodes(a, b *Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Dir != b.Dir || a.Ratio != b.Ratio {
		return false
	}
	if a.Stack == nil || b.Stack == nil {
		if a.Stack != b.Stack {
			return false
		}
	} else if a.Stack.ID != b.Stack.ID || a.Stack.Active != b.Stack.Active || a.Stack.View != b.Stack.View ||
		a.Stack.Doc != b.Stack.Doc || !slices.Equal(a.Stack.Members, b.Stack.Members) || !slices.Equal(a.Stack.Docs, b.Stack.Docs) {
		return false
	}
	return equalNodes(a.A, b.A) && equalNodes(a.B, b.B)
}

func (l *Layout) Stacks() []*Stack {
	if l == nil {
		return nil
	}
	var out []*Stack
	walk(l.Root, func(n *Node) { out = append(out, n.Stack) })
	return out
}

func walk(n *Node, f func(*Node)) {
	if n == nil {
		return
	}
	if n.Stack != nil {
		f(n)
		return
	}
	walk(n.A, f)
	walk(n.B, f)
}

func (l *Layout) Stack(id string) *Stack {
	for _, s := range l.Stacks() {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (l *Layout) StackOf(member string) *Stack {
	for _, s := range l.Stacks() {
		if slices.Contains(s.Members, member) {
			return s
		}
	}
	return nil
}

func (l *Layout) FocusStack() *Stack {
	if l == nil {
		return nil
	}
	return l.Stack(l.Focus)
}

func (l *Layout) Members() []string {
	var out []string
	for _, s := range l.Stacks() {
		out = append(out, s.Members...)
	}
	return out
}

func (l *Layout) Single() bool { return l != nil && l.Root != nil && l.Root.Stack != nil }

// Plain says whether the tree can be represented by the window's session tabs:
// one stack in tab mode with no documents (ADR-0017, ADR-0108).
func (l *Layout) Plain() bool {
	return l.Single() && l.Root.Stack.View == ViewTabs && len(l.Root.Stack.Docs) == 0
}

// SetView sets how a stack shows its members. It changes nothing else: not the
// tree, its ratios, nor the focus.
func (l *Layout) SetView(stackID string, v View) bool {
	s := l.Stack(stackID)
	if s == nil {
		return false
	}
	s.View = v
	return true
}

// Shape names the tree's form and nothing else: how many stacks it has and its
// split directions in preorder, as "3:row,col", "" for no tree, then the stacks not
// in their tabs, as ";1=grid". Tabs moving between stacks and ratios changing leave
// it as it is, so that it can tell whether the user changed the panes since they
// last had a say (ADR-0015, ADR-0017).
func (l *Layout) Shape() string {
	if l == nil || l.Root == nil {
		return ""
	}
	stacks := 0
	var dirs []string
	var views strings.Builder
	var visit func(*Node)
	visit = func(n *Node) {
		switch {
		case n == nil:
		case n.Stack != nil:
			if v := n.Stack.Shows(); v != ViewTabs {
				views.WriteString(";" + strconv.Itoa(stacks) + "=" + string(v))
			}
			stacks++
		default:
			dirs = append(dirs, string(n.Dir))
			visit(n.A)
			visit(n.B)
		}
	}
	visit(l.Root)
	return strconv.Itoa(stacks) + ":" + strings.Join(dirs, ",") + views.String()
}

func (l *Layout) Open(name string) {
	if l == nil {
		return
	}
	if s := l.StackOf(name); s != nil {
		l.Activate(s.ID, name)
		return
	}
	if l.StackOfDoc(name) != nil {
		return
	}
	s := l.FocusStack()
	if s == nil {
		stacks := l.Stacks()
		if len(stacks) == 0 {
			*l = *New([]string{name}, name)
			return
		}
		s = stacks[0]
	}
	s.Members = append(s.Members, name)
	s.Active, l.Focus = name, s.ID
}

func (l *Layout) Activate(stackID, name string) bool {
	s := l.Stack(stackID)
	if s == nil || !slices.Contains(s.Members, name) {
		return false
	}
	s.Active, l.Focus = name, s.ID
	return true
}

func (l *Layout) SetFocus(stackID string) bool {
	if l.Stack(stackID) == nil {
		return false
	}
	l.Focus = stackID
	return true
}

// Close takes name out of its stack. A stack that showed it shows the tab it
// showed last of those left, a doc too, else the session in its place, else its
// first doc; one that shows a doc over it as its active session keeps the doc, its
// active session going by Seen as well (DESIGN §2.3).
func (l *Layout) Close(name string) bool {
	s := l.StackOf(name)
	if s == nil {
		return false
	}
	shown := s.Tab() == name
	i := slices.Index(s.Members, name)
	s.Members = slices.Delete(s.Members, i, i+1)
	if len(s.Members) == 0 {
		s.Active = ""
	} else if s.Active == name {
		s.Active = cmp.Or(LastShown(l.Seen, s.Members), s.Members[min(i, len(s.Members)-1)])
	}
	// The active session is the last shown of the sessions already: only a doc
	// shown later still takes its place.
	if last := LastShown(l.Seen, s.Members, s.Docs); shown && slices.Contains(s.Docs, last) {
		s.Doc = last
	}
	if len(s.Members) == 0 && s.Doc == "" && len(s.Docs) > 0 {
		s.Doc = cmp.Or(LastShown(l.Seen, s.Docs), s.Docs[0])
	}
	l.removeEmptyStack(s)
	return true
}

func (l *Layout) removeEmptyStack(s *Stack) {
	if len(s.Members)+len(s.Docs) != 0 {
		return
	}
	var nearest string
	l.Root, nearest = removeLeaf(l.Root, s.ID)
	if l.Focus == s.ID {
		l.Focus = nearest
	}
}

// removeLeaf returns the surviving subtree and the nearest stack to the removed leaf.
func removeLeaf(n *Node, id string) (*Node, string) {
	if n == nil {
		return nil, ""
	}
	if n.Stack != nil {
		if n.Stack.ID == id {
			return nil, ""
		}
		return n, ""
	}
	a, nearest := removeLeaf(n.A, id)
	if a == nil {
		return n.B, edgeStack(n.B, false)
	}
	n.A = a
	b, other := removeLeaf(n.B, id)
	if b == nil {
		return n.A, edgeStack(n.A, true)
	}
	n.B = b
	if nearest == "" {
		nearest = other
	}
	return n, nearest
}

func edgeStack(n *Node, last bool) string {
	if n == nil {
		return ""
	}
	if n.Stack != nil {
		return n.Stack.ID
	}
	if last {
		return edgeStack(n.B, last)
	}
	return edgeStack(n.A, last)
}

func (l *Layout) Reorder(stackID string, from, to int) {
	if s := l.Stack(stackID); s != nil {
		s.Members = reorder(s.Members, from, to)
	}
}

func reorder(names []string, from, to int) []string {
	if from < 0 || from >= len(names) || to < 0 || to > len(names) || to == from || to == from+1 {
		return names
	}
	name := names[from]
	names = slices.Delete(names, from, from+1)
	if to > from {
		to--
	}
	return slices.Insert(names, to, name)
}

func (l *Layout) Move(name, stackID string, at int) bool {
	source, target := l.StackOf(name), l.Stack(stackID)
	if source == nil || target == nil {
		return false
	}
	at = max(0, min(at, len(target.Members)))
	if source == target {
		l.Reorder(stackID, slices.Index(source.Members, name), at)
	} else {
		l.Close(name)
		target.Members = slices.Insert(target.Members, at, name)
	}
	target.Active, target.Doc, l.Focus = name, "", stackID
	return true
}

func (l *Layout) Split(name, stackID string, side Side) (string, bool) {
	source, target := l.StackOf(name), l.Stack(stackID)
	if source == nil || target == nil || side < Left || side > Bottom || source == target && len(source.Members)+len(source.Docs) == 1 {
		return "", false
	}
	id := l.nextID().next()
	l.Close(name)
	l.beside(target, &Stack{ID: id, Members: []string{name}, Active: name}, side)
	l.Focus = id
	return id, true
}

// beside puts a new stack on a side of target.
func (l *Layout) beside(target, fresh *Stack, side Side) {
	walk(l.Root, func(n *Node) {
		if n.Stack != target {
			return
		}
		old := *n
		a, b := &old, &Node{Stack: fresh}
		if side == Left || side == Top {
			a, b = b, a
		}
		dir := Row
		if side == Top || side == Bottom {
			dir = Col
		}
		*n = Node{Dir: dir, Ratio: .5, A: a, B: b}
	})
}

// Insert puts sessions no stack holds in a new stack of the given view on a side of
// stackID, the first of them active. Unlike Split it leaves the focus and what every
// stack shows as they are: nothing the user did asked for it (ADR-0017).
func (l *Layout) Insert(names []string, stackID string, side Side, v View) (string, bool) {
	target := l.Stack(stackID)
	if target == nil || len(names) == 0 || side < Left || side > Bottom {
		return "", false
	}
	for _, name := range names {
		if name == "" || l.StackOf(name) != nil || l.StackOfDoc(name) != nil {
			return "", false
		}
	}
	id := l.nextID().next()
	l.beside(target, &Stack{ID: id, Members: slices.Clone(names), Active: names[0], View: v}, side)
	return id, true
}

// Join adds sessions no stack holds to the end of a stack, leaving the focus and what
// it shows as they are, as Insert does. Those a stack holds already stay where they
// are. A document-only stack gets its first active session behind the document.
func (l *Layout) Join(names []string, stackID string) bool {
	s := l.Stack(stackID)
	if s == nil {
		return false
	}
	for _, name := range names {
		if name != "" && l.StackOf(name) == nil && l.StackOfDoc(name) == nil {
			if len(s.Members) == 0 && len(s.Docs) > 0 {
				s.Active = name
			}
			s.Members = append(s.Members, name)
		}
	}
	return true
}

// Decimal IDs cannot wrap or reuse a live ID, even when restored from a file.
type idSequence struct{ value big.Int }

func (l *Layout) nextID() *idSequence {
	seq := &idSequence{}
	for _, s := range l.Stacks() {
		digits, ok := strings.CutPrefix(s.ID, "s")
		if !ok || digits == "" || strings.ContainsFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) {
			continue
		}
		var n big.Int
		if _, ok := n.SetString(digits, 10); ok && n.Cmp(&seq.value) > 0 {
			seq.value.Set(&n)
		}
	}
	return seq
}

func (s *idSequence) next() string {
	s.value.Add(&s.value, big.NewInt(1))
	return "s" + s.value.String()
}

func (l *Layout) Rename(old, name string) {
	if l.StackOfDoc(name) != nil {
		return
	}
	for _, s := range l.Stacks() {
		for i, member := range s.Members {
			if member == old {
				s.Members[i] = name
			}
		}
		if len(s.Members) > 0 && s.Active == old {
			s.Active = name
		}
	}
}

func (l *Layout) NextFocus(delta int) string {
	stacks := l.Stacks()
	if len(stacks) == 0 {
		return ""
	}
	i := slices.IndexFunc(stacks, func(s *Stack) bool { return s.ID == l.Focus })
	if i < 0 {
		i = 0
	}
	i = (i + delta%len(stacks) + len(stacks)) % len(stacks)
	l.Focus = stacks[i].ID
	return l.Focus
}
