package drive

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Rect is a rectangle in DIPs, relative to the window's content.
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Node is an element in the window's accessibility tree.
type Node struct {
	ID          string          `json:"id"`
	Parent      string          `json:"parent,omitempty"`
	Role        string          `json:"role"`
	Key         json.RawMessage `json:"key,omitempty"`
	Label       string          `json:"label,omitempty"`
	Value       string          `json:"value,omitempty"`
	Description string          `json:"description,omitempty"`
	Placeholder string          `json:"placeholder,omitempty"`
	Bounds      *Rect           `json:"bounds,omitempty"`
	States      []string        `json:"states,omitempty"`
	Actions     []string        `json:"actions,omitempty"`
}

// KeyText returns string keys as text and other keys as their JSON encoding.
func (n Node) KeyText() string {
	if len(n.Key) == 0 || string(n.Key) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(n.Key, &s) == nil {
		return s
	}
	return string(n.Key)
}

// Has reports whether the node has state.
func (n Node) Has(state string) bool { return slices.Contains(n.States, state) }

// Can reports whether the node advertises action.
func (n Node) Can(action string) bool { return slices.Contains(n.Actions, action) }

// Center returns the center of nonempty bounds, if the node has them.
func (n Node) Center() (x, y float64, ok bool) {
	if n.Bounds == nil || n.Bounds.Width <= 0 || n.Bounds.Height <= 0 {
		return 0, 0, false
	}
	return n.Bounds.X + n.Bounds.Width/2, n.Bounds.Y + n.Bounds.Height/2, true
}

// Tree is the accessibility snapshot of one window.
type Tree struct {
	Window int    `json:"window"`
	Focus  string `json:"focus,omitempty"`
	Nodes  []Node `json:"nodes"`
}

// Focused returns the node with keyboard focus. Mygo reports focus only while
// the window has system keyboard focus (rt.windowFocus() && rt.focused != 0).
// An absent focus therefore does not imply that no element was focused before
// the window lost system focus.
func (t *Tree) Focused() (Node, bool) {
	if t.Focus != "" {
		for _, n := range t.Nodes {
			if n.ID == t.Focus {
				return n, true
			}
		}
	}
	return Node{}, false
}

// Selector matches a key or label, optionally narrowed to a role.
// Its zero value matches every node.
type Selector struct {
	kind, text, role string
	key              []byte
	err              error
}

// ByKey compares JSON encodings, keeping integer and string keys distinct.
func ByKey(key any) Selector {
	b, err := json.Marshal(key)
	if err == nil {
		b, err = canonicalKey(b)
	}
	return Selector{kind: "key", key: b, err: err}
}

// Canonicalize string escapes without rounding 64-bit integer keys. Mygo's
// response encoder disables HTML escaping, while json.Marshal enables it.
func canonicalKey(raw []byte) ([]byte, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// ByLabel matches the complete label.
func ByLabel(label string) Selector { return Selector{kind: "label", text: label} }

// ByLabelPrefix matches labels beginning with prefix.
func ByLabelPrefix(prefix string) Selector { return Selector{kind: "labelPrefix", text: prefix} }

// Role narrows the selector to nodes of role.
func (s Selector) Role(role string) Selector { s.role = role; return s }

func (s Selector) String() string {
	text := "all nodes"
	if s.kind == "key" {
		text = "key=" + string(s.key)
	} else if s.kind != "" {
		text = fmt.Sprintf("%s=%q", s.kind, s.text)
	}
	if s.role != "" {
		text += fmt.Sprintf(" role=%q", s.role)
	}
	if s.err != nil {
		text += fmt.Sprintf(" (invalid key: %v)", s.err)
	}
	return text
}

// Find returns all matching nodes in tree order.
func (t *Tree) Find(s Selector) []Node {
	var found []Node
	if s.err != nil {
		return nil
	}
	for _, n := range t.Nodes {
		if s.role != "" && n.Role != s.role {
			continue
		}
		switch s.kind {
		case "key":
			key, err := canonicalKey(n.Key)
			if err != nil || !bytes.Equal(key, s.key) {
				continue
			}
		case "label":
			if n.Label != s.text {
				continue
			}
		case "labelPrefix":
			if !strings.HasPrefix(n.Label, s.text) {
				continue
			}
		}
		found = append(found, n)
	}
	return found
}

// One requires exactly one match. Failures list matching candidates, or all
// nodes when none match, so a scenario failure explains what the app showed.
func (t *Tree) One(s Selector) (Node, error) {
	found := t.Find(s)
	if len(found) == 1 {
		return found[0], nil
	}
	candidates := found
	if len(found) == 0 {
		candidates = t.Nodes
	}
	var descriptions []string
	for _, n := range candidates {
		descriptions = append(descriptions, fmt.Sprintf("(role=%q key=%s label=%q)", n.Role, keyDescription(n), n.Label))
	}
	return Node{}, fmt.Errorf("%s: found %d elements; candidates: [%s]", s, len(found), strings.Join(descriptions, ", "))
}

func keyDescription(n Node) string {
	if len(n.Key) == 0 {
		return "<none>"
	}
	return string(n.Key)
}
