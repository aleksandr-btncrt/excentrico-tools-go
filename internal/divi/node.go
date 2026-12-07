// Package divi reads Divi (Portability) exports, parses their shortcode
// markup into a tree, detects which parts of a reference film page are film
// data, and stores the result as a reusable page layout
// (templates/<year>.layout.json) that can be rendered for any film.
//
// The package is pure: it has no network access and does not depend on the
// services package. Film data and template values reach the renderer through
// the FilmData and RefResolver types.
package divi

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Attr is one shortcode attribute. Order is kept exactly as in the source so
// the output is deterministic and easy to diff. A Bare attribute has no
// value (`[et_pb_x flag]`).
type Attr struct {
	Key   string
	Value string
	Bare  bool
}

// MarshalJSON writes an attribute as ["key","value"], or ["key"] when bare.
func (a Attr) MarshalJSON() ([]byte, error) {
	if a.Bare {
		return json.Marshal([]string{a.Key})
	}
	return json.Marshal([]string{a.Key, a.Value})
}

// UnmarshalJSON reads ["key","value"] or ["key"].
func (a *Attr) UnmarshalJSON(b []byte) error {
	var parts []string
	if err := json.Unmarshal(b, &parts); err != nil {
		return fmt.Errorf("attribute must be [key, value]: %w", err)
	}
	switch len(parts) {
	case 1:
		*a = Attr{Key: parts[0], Bare: true}
	case 2:
		*a = Attr{Key: parts[0], Value: parts[1]}
	default:
		return fmt.Errorf("attribute must be [key, value], got %d elements", len(parts))
	}
	if a.Key == "" {
		return fmt.Errorf("attribute key is empty")
	}
	return nil
}

// Node is a shortcode element (Tag set) or a text node (Tag empty).
//
// In a parsed page only Tag, Attrs, Children, Text and SelfClosing are set.
// In a layout the binding fields mark film data and template values:
//
//   - Slots: attribute key → film slot (e.g. "title"), filled per film.
//   - Refs: attribute key → TemplateData path (e.g. "header.title_text_color"),
//     filled from templates/<year>.json.
//   - Repeat: the node is rendered once per item (only "directors").
//   - When: the node is rendered only when the slot is not empty.
//   - Content: text with {{slot}} placeholders (instead of literal Text).
//   - Role: informational section/module role found by the importer.
type Node struct {
	Tag         string            `json:"tag,omitempty"`
	Role        string            `json:"role,omitempty"`
	Attrs       []Attr            `json:"attrs,omitempty"`
	Slots       map[string]string `json:"slots,omitempty"`
	Refs        map[string]string `json:"refs,omitempty"`
	Repeat      string            `json:"repeat,omitempty"`
	When        string            `json:"when,omitempty"`
	Text        string            `json:"text,omitempty"`
	Content     string            `json:"content,omitempty"`
	SelfClosing bool              `json:"self_closing,omitempty"`
	Children    []*Node           `json:"children,omitempty"`
}

// IsText reports whether n is a text node.
func (n *Node) IsText() bool { return n.Tag == "" }

// Attr returns the value of the attribute key and whether it is present.
func (n *Node) Attr(key string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Key == key {
			return a.Value, true
		}
	}
	return "", false
}

// AttrValue returns the value of the attribute key, or "" when absent.
func (n *Node) AttrValue(key string) string {
	v, _ := n.Attr(key)
	return v
}

// SetAttr replaces the value of an existing attribute key.
func (n *Node) SetAttr(key, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Key == key {
			n.Attrs[i].Value = value
			return
		}
	}
}

// TextContent returns the concatenated literal text of n's direct text
// children (the HTML body of an et_pb_text module).
func (n *Node) TextContent() string {
	var b strings.Builder
	for _, c := range n.Children {
		if c.IsText() {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// Walk calls fn for every node in depth-first pre-order. Returning false
// from fn skips that node's children.
func Walk(nodes []*Node, fn func(n *Node) bool) {
	for _, n := range nodes {
		if fn(n) {
			Walk(n.Children, fn)
		}
	}
}

// Find returns every node with the given tag under nodes (including nodes).
func Find(nodes []*Node, tag string) []*Node {
	var out []*Node
	Walk(nodes, func(n *Node) bool {
		if n.Tag == tag {
			out = append(out, n)
		}
		return true
	})
	return out
}

// Contains reports whether a node with the given tag exists under nodes.
func Contains(nodes []*Node, tag string) bool {
	return len(Find(nodes, tag)) > 0
}
