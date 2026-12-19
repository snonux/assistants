// Package outline turns a page's accessibility tree into the short
// numbered list a small model can act on. It holds no browser: the tree
// comes in as plain nodes, so the reduction rules are tested against
// recorded trees (testdata) without Chromium.
package outline

import "strings"

// Ref names one element: the session (frame process) that owns it and
// its backendDOMNodeId there, which is stable for the document's life.
type Ref struct {
	Session string `json:"s,omitempty"`
	Backend int64  `json:"b,omitempty"`
}

// Node is one accessibility node, frames stitched in.
type Node struct {
	Role     string            `json:"role,omitempty"`
	Name     string            `json:"name,omitempty"`
	Value    string            `json:"value,omitempty"`
	Props    map[string]string `json:"props,omitempty"`
	Ref      Ref               `json:"ref,omitempty"`
	Ignored  bool              `json:"ignored,omitempty"`
	Children []*Node           `json:"children,omitempty"`
}

// Find returns the node of an element, or nil.
func (n *Node) Find(r Ref) *Node {
	if n == nil {
		return nil
	}
	if n.Ref == r {
		return n
	}
	for _, c := range n.Children {
		if m := c.Find(r); m != nil {
			return m
		}
	}
	return nil
}

// path is the chain of nodes from the root down to the element.
func path(n *Node, r Ref, acc []*Node) []*Node {
	if n == nil {
		return nil
	}
	acc = append(acc, n)
	if n.Ref == r {
		return acc
	}
	for _, c := range n.Children {
		if p := path(c, r, acc); p != nil {
			return p
		}
	}
	return nil
}

func hasButton(n *Node) bool {
	if !n.Ignored && n.Role == "button" {
		return true
	}
	for _, c := range n.Children {
		if hasButton(c) {
			return true
		}
	}
	return false
}

// FormScope is the part of the tree to show after a fill when the
// fields sit in no <form> (script-driven pages): the smallest subtree
// that holds all the given elements, widened until it also holds a
// button, because the model's next step is to press one. It never
// widens past the main landmark; with nothing to go by it is the root.
func FormScope(root *Node, refs []Ref) *Node {
	var common []*Node
	for i, r := range refs {
		p := path(root, r, nil)
		if p == nil {
			continue
		}
		if i == 0 || common == nil {
			common = p
			continue
		}
		k := 0
		for k < len(common) && k < len(p) && common[k] == p[k] {
			k++
		}
		common = common[:k]
	}
	for i := len(common) - 1; i >= 0; i-- {
		if hasButton(common[i]) || common[i].Role == "main" {
			return common[i]
		}
	}
	return root
}

// TextOf joins the static text below a node, clipped to max
// characters. The labels of buttons and links are left out: they are
// listed as elements.
func TextOf(n *Node, max int) string {
	var sb strings.Builder
	var walk func(*Node)
	walk = func(c *Node) {
		if _, interactive := kinds[c.Role]; sb.Len() > max || (interactive && c != n) {
			return
		}
		if c.Role == "StaticText" && c.Name != "" {
			sb.WriteString(c.Name)
			sb.WriteString(" ")
		}
		for _, cc := range c.Children {
			walk(cc)
		}
	}
	walk(n)
	return Clip(strings.TrimSpace(sb.String()), max)
}

// Clip folds white space and cuts s to n characters.
func Clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
