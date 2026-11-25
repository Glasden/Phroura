package panes

import "slices"

// Docs returns the documents in stack order, then in tab order within each stack.
func (l *Layout) Docs() []string {
	var out []string
	for _, s := range l.Stacks() {
		out = append(out, s.Docs...)
	}
	return out
}

// StackOfDoc returns the stack holding doc, if any.
func (l *Layout) StackOfDoc(doc string) *Stack {
	for _, s := range l.Stacks() {
		if slices.Contains(s.Docs, doc) {
			return s
		}
	}
	return nil
}

// OpenDoc shows a document where it already is or appends it to the given stack.
// An empty stack ID uses the focused stack, falling back to the first stack.
// A tree with no stacks gets a new document-only stack.
func (l *Layout) OpenDoc(doc, stackID string) bool {
	if l == nil || doc == "" || l.StackOf(doc) != nil {
		return false
	}
	if s := l.StackOfDoc(doc); s != nil {
		s.Doc, l.Focus = doc, s.ID
		return true
	}
	s := l.Stack(stackID)
	if stackID == "" {
		s = l.FocusStack()
	}
	if s == nil {
		stacks := l.Stacks()
		switch {
		case len(stacks) == 0:
			s = &Stack{ID: l.nextID().next()}
			l.Root = &Node{Stack: s}
		case stackID == "":
			s = stacks[0]
		default:
			return false
		}
	}
	s.Docs = append(s.Docs, doc)
	s.Doc, l.Focus = doc, s.ID
	return true
}

// ShowDoc shows doc and focuses its stack if that stack holds it.
func (l *Layout) ShowDoc(stackID, doc string) bool {
	s := l.Stack(stackID)
	if s == nil || !slices.Contains(s.Docs, doc) {
		return false
	}
	s.Doc, l.Focus = doc, s.ID
	return true
}

// RevealDoc shows doc in the stack that holds it without moving the focus.
func (l *Layout) RevealDoc(doc string) bool {
	s := l.StackOfDoc(doc)
	if s == nil {
		return false
	}
	s.Doc = doc
	return true
}

// HideDoc returns a stack with sessions to its session view without moving focus.
func (l *Layout) HideDoc(stackID string) bool {
	s := l.Stack(stackID)
	if s == nil || len(s.Members) == 0 {
		return false
	}
	s.Doc = ""
	return true
}

// CloseDoc removes doc. A stack that showed it shows the tab it showed last of
// those left, a session too (DESIGN §2.3); with none of them shown, the nearest
// document, else its sessions.
func (l *Layout) CloseDoc(doc string) bool {
	s := l.StackOfDoc(doc)
	if s == nil {
		return false
	}
	i := slices.Index(s.Docs, doc)
	s.Docs = slices.Delete(s.Docs, i, i+1)
	if s.Doc == doc {
		s.Doc = ""
		switch last := LastShown(l.Seen, s.Members, s.Docs); {
		case slices.Contains(s.Docs, last):
			s.Doc = last
		case last != "":
			s.Active = last
		case len(s.Docs) > 0:
			s.Doc = s.Docs[min(i, len(s.Docs)-1)]
		}
	}
	l.removeEmptyStack(s)
	return true
}

// MoveDoc places doc at an insertion slot in the target stack's document tabs.
func (l *Layout) MoveDoc(doc, stackID string, at int) bool {
	source, target := l.StackOfDoc(doc), l.Stack(stackID)
	if source == nil || target == nil {
		return false
	}
	at = max(0, min(at, len(target.Docs)))
	if source == target {
		l.ReorderDocs(stackID, slices.Index(source.Docs, doc), at)
	} else {
		l.CloseDoc(doc)
		target.Docs = slices.Insert(target.Docs, at, doc)
	}
	target.Doc, l.Focus = doc, stackID
	return true
}

// SplitDoc moves doc into a new stack on the given side of the target stack.
func (l *Layout) SplitDoc(doc, stackID string, side Side) (string, bool) {
	source, target := l.StackOfDoc(doc), l.Stack(stackID)
	if source == nil || target == nil || side < Left || side > Bottom || source == target && len(source.Members)+len(source.Docs) == 1 {
		return "", false
	}
	id := l.nextID().next()
	l.CloseDoc(doc)
	l.beside(target, &Stack{ID: id, Docs: []string{doc}, Doc: doc}, side)
	l.Focus = id
	return id, true
}

// ReorderDocs moves a document tab using the same insertion slots as Reorder.
func (l *Layout) ReorderDocs(stackID string, from, to int) {
	if s := l.Stack(stackID); s != nil {
		s.Docs = reorder(s.Docs, from, to)
	}
}
