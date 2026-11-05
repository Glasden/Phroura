package panes

import (
	"encoding/json"
	"slices"
	"strings"
)

// Bound recursion and work on untrusted persisted trees, independently of tab limits.
const (
	maxDepth = 64
	maxNodes = 1023
)

// Clean validates the entire tree before filtering, so removed members cannot
// conceal a duplicate or another structural error. The returned tree is owned
// by the caller; the input is never changed.
func (l *Layout) Clean(keep func(string) bool) *Layout {
	if l == nil {
		return nil
	}
	ids, members := map[string]bool{}, map[string]bool{}
	seen := map[*Node]bool{}
	var valid func(*Node, int) bool
	valid = func(n *Node, depth int) bool {
		if n == nil || depth > maxDepth || seen[n] || len(seen) >= maxNodes {
			return false
		}
		seen[n] = true
		if s := n.Stack; s != nil {
			// A gap's key joins two IDs with "-" (geometry), and what this
			// program makes has none: two gaps with one key crash the view.
			if n.A != nil || n.B != nil || n.Dir != "" || s.ID == "" || strings.Contains(s.ID, "-") || ids[s.ID] {
				return false
			}
			ids[s.ID] = true
			for _, name := range s.Members {
				if members[name] {
					return false
				}
				members[name] = true
			}
			return true
		}
		return (n.Dir == Row || n.Dir == Col) && n.Ratio > 0 && n.Ratio < 1 && valid(n.A, depth+1) && valid(n.B, depth+1)
	}
	if !valid(l.Root, 1) {
		return nil
	}
	var clean func(*Node) *Node
	clean = func(n *Node) *Node {
		if s := n.Stack; s != nil {
			out := &Stack{ID: s.ID, Active: s.Active}
			// A value this build does not know shows the tabs, as an old file does.
			if s.View == ViewOverview || s.View == ViewGrid {
				out.View = s.View
			}
			for _, name := range s.Members {
				if keep == nil || keep(name) {
					out.Members = append(out.Members, name)
				}
			}
			if len(out.Members) == 0 {
				return nil
			}
			if !slices.Contains(out.Members, out.Active) {
				out.Active = out.Members[0]
			}
			return &Node{Stack: out}
		}
		a, b := clean(n.A), clean(n.B)
		if a == nil {
			return b
		}
		if b == nil {
			return a
		}
		return &Node{Dir: n.Dir, Ratio: n.Ratio, A: a, B: b}
	}
	out := &Layout{Root: clean(l.Root), Focus: l.Focus}
	if out.Root == nil {
		return nil
	}
	if out.FocusStack() == nil {
		out.Focus = edgeStack(out.Root, false)
	}
	return out
}

// Decode tolerates unknown fields; malformed or invalid layouts fall back to nil.
func Decode(raw []byte) *Layout {
	var l *Layout
	if json.Unmarshal(raw, &l) != nil {
		return nil
	}
	return l.Clean(nil)
}
