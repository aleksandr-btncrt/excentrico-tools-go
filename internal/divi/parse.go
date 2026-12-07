package divi

import (
	"fmt"
	"strings"
)

// tagPrefix limits the parser to Divi builder shortcodes. Any other "[...]"
// (other plugins' shortcodes, brackets in prose) stays text.
const tagPrefix = "et_pb_"

// Parse turns Divi shortcode markup into a forest of nodes. It is tolerant:
//
//   - quoted attribute values may contain "]" and "@ET-DC@…@" tokens;
//   - raw HTML inside modules (et_pb_text) becomes text nodes;
//   - a tag that is never closed is kept as a self-closing node and its
//     would-be children become its following siblings (WordPress semantics);
//   - a closing tag with no matching open tag, and any stray characters
//     between tags, are kept as text.
//
// Each tolerated irregularity is reported in the returned warnings.
func Parse(src string) ([]*Node, []string) {
	p := &parser{src: src}
	p.run()
	return p.root.Children, p.warnings
}

type parser struct {
	src      string
	pos      int
	root     Node
	stack    []*Node
	text     strings.Builder
	warnings []string
}

func (p *parser) top() *Node {
	if len(p.stack) == 0 {
		return &p.root
	}
	return p.stack[len(p.stack)-1]
}

func (p *parser) warnf(format string, args ...any) {
	p.warnings = append(p.warnings, fmt.Sprintf(format, args...))
}

// flushText appends pending text to the current node.
func (p *parser) flushText() {
	if p.text.Len() == 0 {
		return
	}
	t := p.text.String()
	p.text.Reset()
	parent := p.top()
	if parent != &p.root && !isContentTag(parent.Tag) && strings.TrimSpace(t) != "" {
		p.warnf("stray text %q inside [%s]", abbreviate(t), parent.Tag)
	}
	parent.Children = append(parent.Children, &Node{Text: t})
}

func (p *parser) run() {
	for p.pos < len(p.src) {
		i := strings.IndexByte(p.src[p.pos:], '[')
		if i < 0 {
			p.text.WriteString(p.src[p.pos:])
			p.pos = len(p.src)
			break
		}
		p.text.WriteString(p.src[p.pos : p.pos+i])
		p.pos += i
		if !p.tryClose() && !p.tryOpen() {
			p.text.WriteByte('[')
			p.pos++
		}
	}
	p.flushText()
	for len(p.stack) > 0 {
		n := p.stack[len(p.stack)-1]
		p.warnf("[%s] is never closed", n.Tag)
		p.closeUnclosed()
	}
}

// tryClose handles "[/et_pb_x]" at p.pos.
func (p *parser) tryClose() bool {
	rest := p.src[p.pos:]
	if !strings.HasPrefix(rest, "[/"+tagPrefix) {
		return false
	}
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		return false
	}
	name := rest[2:end]
	if !isTagName(name) {
		return false
	}
	p.flushText()
	p.pos += end + 1

	depth := -1
	for i := len(p.stack) - 1; i >= 0; i-- {
		if p.stack[i].Tag == name {
			depth = i
			break
		}
	}
	if depth < 0 {
		p.warnf("closing [/%s] without an open tag; kept as text", name)
		p.top().Children = append(p.top().Children, &Node{Text: rest[:end+1]})
		return true
	}
	for len(p.stack)-1 > depth {
		p.warnf("[%s] is never closed", p.stack[len(p.stack)-1].Tag)
		p.closeUnclosed()
	}
	p.stack = p.stack[:depth]
	return true
}

// closeUnclosed pops the top node as self-closing and moves its children up
// to follow it in its parent.
func (p *parser) closeUnclosed() {
	n := p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	n.SelfClosing = true
	parent := p.top()
	parent.Children = append(parent.Children, n.Children...)
	n.Children = nil
}

// tryOpen handles "[et_pb_x attrs]" or "[et_pb_x attrs /]" at p.pos.
func (p *parser) tryOpen() bool {
	rest := p.src[p.pos:]
	if !strings.HasPrefix(rest, "["+tagPrefix) {
		return false
	}
	i := 1
	for i < len(rest) && isNameByte(rest[i]) {
		i++
	}
	name := rest[1:i]
	if i >= len(rest) || (rest[i] != ']' && rest[i] != '/' && !isSpace(rest[i])) {
		return false
	}
	attrs, n, selfClosing, ok := parseAttrs(rest[i:])
	if !ok {
		return false
	}
	p.flushText()
	p.pos += i + n
	node := &Node{Tag: name, Attrs: attrs, SelfClosing: selfClosing}
	parent := p.top()
	parent.Children = append(parent.Children, node)
	if !selfClosing {
		p.stack = append(p.stack, node)
	}
	return true
}

// parseAttrs reads attributes up to and including the closing "]". It
// returns the attributes, the number of bytes consumed, whether the tag
// ended with "/]", and false when the tag is not terminated.
func parseAttrs(s string) ([]Attr, int, bool, bool) {
	var attrs []Attr
	i := 0
	for {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return nil, 0, false, false
		}
		if s[i] == ']' {
			return attrs, i + 1, false, true
		}
		if s[i] == '/' && i+1 < len(s) && s[i+1] == ']' {
			return attrs, i + 2, true, true
		}
		start := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != ']' {
			i++
		}
		key := s[start:i]
		if key == "" || key == "/" {
			return nil, 0, false, false
		}
		if i >= len(s) || s[i] != '=' {
			attrs = append(attrs, Attr{Key: key, Bare: true})
			continue
		}
		i++ // '='
		if i >= len(s) {
			return nil, 0, false, false
		}
		var value string
		if q := s[i]; q == '"' || q == '\'' {
			end := strings.IndexByte(s[i+1:], q)
			if end < 0 {
				return nil, 0, false, false
			}
			value = s[i+1 : i+1+end]
			i += end + 2
		} else {
			vstart := i
			for i < len(s) && !isSpace(s[i]) && s[i] != ']' {
				i++
			}
			value = s[vstart:i]
		}
		attrs = append(attrs, Attr{Key: key, Value: value})
	}
}

func isNameByte(c byte) bool {
	return c == '_' || c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func isTagName(s string) bool {
	if !strings.HasPrefix(s, tagPrefix) || len(s) == len(tagPrefix) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isNameByte(s[i]) {
			return false
		}
	}
	return true
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// isContentTag reports whether a module holds free text/HTML content
// (anything else holding non-whitespace text is a stray character).
func isContentTag(tag string) bool {
	switch tag {
	case "et_pb_text", "et_pb_code", "et_pb_fullwidth_code", "et_pb_social_media_follow_network",
		"et_pb_tab", "et_pb_toggle", "et_pb_accordion_item", "et_pb_blurb", "et_pb_cta",
		"et_pb_testimonial", "et_pb_pricing_table", "et_pb_slide", "et_pb_fullwidth_header",
		"et_pb_team_member", "et_pb_audio", "et_pb_signup", "et_pb_contact_form", "et_pb_contact_field":
		return true
	}
	return false
}

func abbreviate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// Serialize writes nodes back as shortcode markup. Attribute order and raw
// values are kept; text is written verbatim.
func Serialize(nodes []*Node) string {
	var b strings.Builder
	writeNodes(&b, nodes)
	return b.String()
}

func writeNodes(b *strings.Builder, nodes []*Node) {
	for _, n := range nodes {
		if n.IsText() {
			b.WriteString(n.Text)
			continue
		}
		writeOpen(b, n.Tag, n.Attrs)
		if n.SelfClosing {
			continue
		}
		writeNodes(b, n.Children)
		b.WriteString("[/")
		b.WriteString(n.Tag)
		b.WriteByte(']')
	}
}

func writeOpen(b *strings.Builder, tag string, attrs []Attr) {
	b.WriteByte('[')
	b.WriteString(tag)
	for _, a := range attrs {
		b.WriteByte(' ')
		b.WriteString(a.Key)
		if !a.Bare {
			b.WriteString(`="`)
			b.WriteString(a.Value)
			b.WriteByte('"')
		}
	}
	b.WriteByte(']')
}

// Normalize returns a copy of nodes for structural comparison: whitespace-
// only text nodes are dropped, remaining text is trimmed, and adjacent text
// nodes are merged. Divi ignores whitespace between shortcodes.
func Normalize(nodes []*Node) []*Node {
	var out []*Node
	for _, n := range nodes {
		if n.IsText() {
			t := strings.TrimSpace(n.Text)
			if t == "" {
				continue
			}
			if len(out) > 0 && out[len(out)-1].IsText() {
				out[len(out)-1].Text = strings.TrimSpace(out[len(out)-1].Text + n.Text)
				continue
			}
			out = append(out, &Node{Text: t})
			continue
		}
		out = append(out, &Node{
			Tag:         n.Tag,
			Attrs:       append([]Attr(nil), n.Attrs...),
			SelfClosing: n.SelfClosing,
			Children:    Normalize(n.Children),
		})
	}
	return out
}

// Diff compares two forests structurally (after Normalize) and describes
// the first difference, or returns "" when they are equal.
func Diff(a, b []*Node) string {
	return diffNodes("", Normalize(a), Normalize(b))
}

func diffNodes(path string, a, b []*Node) string {
	for i := 0; i < len(a) || i < len(b); i++ {
		if i >= len(a) {
			return fmt.Sprintf("%s[%d]: missing on the left, right has %s", path, i, describe(b[i]))
		}
		if i >= len(b) {
			return fmt.Sprintf("%s[%d]: missing on the right, left has %s", path, i, describe(a[i]))
		}
		x, y := a[i], b[i]
		p := fmt.Sprintf("%s/%s[%d]", path, nodeLabel(x), i)
		if x.Tag != y.Tag {
			return fmt.Sprintf("%s: tag %s vs %s", p, describe(x), describe(y))
		}
		if x.IsText() {
			if x.Text != y.Text {
				return fmt.Sprintf("%s: text\n  left:  %q\n  right: %q", p, x.Text, y.Text)
			}
			continue
		}
		if x.SelfClosing != y.SelfClosing {
			return fmt.Sprintf("%s: self_closing %v vs %v", p, x.SelfClosing, y.SelfClosing)
		}
		if d := diffAttrs(x.Attrs, y.Attrs); d != "" {
			return p + ": " + d
		}
		if d := diffNodes(p, x.Children, y.Children); d != "" {
			return d
		}
	}
	return ""
}

func diffAttrs(a, b []Attr) string {
	for i := 0; i < len(a) || i < len(b); i++ {
		switch {
		case i >= len(a):
			return fmt.Sprintf("attribute %q only on the right", b[i].Key)
		case i >= len(b):
			return fmt.Sprintf("attribute %q only on the left", a[i].Key)
		case a[i] != b[i]:
			return fmt.Sprintf("attribute #%d %s=%q vs %s=%q", i, a[i].Key, a[i].Value, b[i].Key, b[i].Value)
		}
	}
	return ""
}

func nodeLabel(n *Node) string {
	if n.IsText() {
		return "#text"
	}
	return n.Tag
}

func describe(n *Node) string {
	if n.IsText() {
		return fmt.Sprintf("text %q", abbreviate(n.Text))
	}
	return "[" + n.Tag + "]"
}
