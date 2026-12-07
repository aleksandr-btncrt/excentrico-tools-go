package divi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// LayoutVersion is the current templates/<year>.layout.json schema version.
const LayoutVersion = 1

// Layout is the page tree of templates/<year>.layout.json: the reference
// film page with film data replaced by slots and the per-edition style values
// replaced by refs to templates/<year>.json.
type Layout struct {
	Version      int             `json:"version"`
	Source       Source          `json:"source"`
	Presets      json.RawMessage `json:"presets,omitempty"`
	GlobalColors json.RawMessage `json:"global_colors,omitempty"`
	Nodes        []*Node         `json:"nodes"`
}

// Source records where a layout was imported from.
type Source struct {
	File       string `json:"file"`
	Context    string `json:"context"`
	Entry      string `json:"entry"`
	Title      string `json:"title,omitempty"`
	ImportedAt string `json:"imported_at"`
}

// Slot scopes.
const (
	scopeFilm     = "film"
	scopeDirector = "director"
)

// RepeatDirectors is the only supported repeat: one copy per director.
const RepeatDirectors = "directors"

// Slot names. Attribute slots and content placeholders share the names.
const (
	SlotTitle           = "title"
	SlotSubhead         = "subhead"
	SlotBackgroundImage = "background_image"
	SlotGalleryIDs      = "gallery_ids"
	SlotButtonText      = "button_text"
	SlotCredits         = "credits"
	SlotSynopsis        = "synopsis"
	SlotContentNotes    = "content_notes"
	SlotDirectorName    = "director.name"
	SlotDirectorImage   = "director.image_url"
	SlotDirectorBio     = "director.bio"
)

// slotDef describes how a slot is filled. Escape mirrors the escaping of the
// legacy renderer (internal/services/templates/*.tmpl): sheet text is HTML-
// escaped, URLs, IDs and pre-rendered HTML are not.
type slotDef struct {
	scope  string
	escape bool
}

var slotDefs = map[string]slotDef{
	SlotTitle:           {scopeFilm, true},
	SlotSubhead:         {scopeFilm, false},
	SlotBackgroundImage: {scopeFilm, false},
	SlotGalleryIDs:      {scopeFilm, false},
	SlotButtonText:      {scopeFilm, false},
	SlotCredits:         {scopeFilm, false},
	SlotSynopsis:        {scopeFilm, true},
	SlotContentNotes:    {scopeFilm, true},
	SlotDirectorName:    {scopeDirector, true},
	SlotDirectorImage:   {scopeDirector, false},
	SlotDirectorBio:     {scopeDirector, true},
}

// placeholderRE matches {{slot}} placeholders in node content.
var placeholderRE = regexp.MustCompile(`\{\{\s*([a-z_.]+)\s*\}\}`)

// Placeholder returns the content placeholder for a slot.
func Placeholder(slot string) string { return "{{" + slot + "}}" }

// ReadLayout reads and validates a layout file. knownRef reports whether a
// TemplateData path exists (nil skips that check).
func ReadLayout(path string, knownRef func(string) bool) (*Layout, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("layout file not found: %s", path)
		}
		return nil, fmt.Errorf("read layout %s: %w", path, err)
	}
	l, err := DecodeLayout(b, knownRef)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

// DecodeLayout strictly decodes (unknown keys are an error) and validates a
// layout.
func DecodeLayout(b []byte, knownRef func(string) bool) (*Layout, error) {
	var l Layout
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("invalid layout JSON: %w", err)
	}
	if err := l.Validate(knownRef); err != nil {
		return nil, err
	}
	return &l, nil
}

// Encode returns the layout as indented JSON.
func (l *Layout) Encode() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Validate checks the schema version, that every slot, placeholder, repeat
// and when names a known slot in the right scope, that every slot/ref binds
// an attribute that exists, and (with knownRef) that every ref path exists.
// All problems are reported together.
func (l *Layout) Validate(knownRef func(string) bool) error {
	var problems []string
	if l.Version != LayoutVersion {
		problems = append(problems, fmt.Sprintf("unsupported layout version %d (want %d)", l.Version, LayoutVersion))
	}
	if len(l.Nodes) == 0 {
		problems = append(problems, "layout has no nodes")
	}
	var walk func(nodes []*Node, path string, inDirector bool)
	walk = func(nodes []*Node, path string, inDirector bool) {
		for i, n := range nodes {
			p := fmt.Sprintf("%s/%s[%d]", path, nodeLabel(n), i)
			bad := func(format string, args ...any) {
				problems = append(problems, p+": "+fmt.Sprintf(format, args...))
			}
			checkSlot := func(slot string, scopeDirectorOK bool) {
				def, ok := slotDefs[slot]
				switch {
				case !ok:
					bad("unknown slot %q", slot)
				case def.scope == scopeDirector && !scopeDirectorOK:
					bad("slot %q is only allowed inside a %q repeat", slot, RepeatDirectors)
				}
			}
			if n.IsText() {
				if n.Text != "" && n.Content != "" {
					bad("a text node has either text or content, not both")
				}
				for _, m := range placeholderRE.FindAllStringSubmatch(n.Content, -1) {
					checkSlot(m[1], inDirector)
				}
				if len(n.Attrs)+len(n.Slots)+len(n.Refs)+len(n.Children) > 0 || n.Repeat != "" || n.When != "" {
					bad("a text node cannot have attributes, bindings or children")
				}
				continue
			}
			if n.Text != "" || n.Content != "" {
				bad("an element cannot have text; use a text child node")
			}
			dir := inDirector
			if n.Repeat != "" {
				if n.Repeat != RepeatDirectors {
					bad("unknown repeat %q (only %q)", n.Repeat, RepeatDirectors)
				} else if inDirector {
					bad("nested %q repeat", RepeatDirectors)
				}
				dir = true
			}
			if n.When != "" {
				checkSlot(n.When, dir)
			}
			for _, key := range sortedKeys(n.Slots) {
				if _, ok := n.Attr(key); !ok {
					bad("slot binds missing attribute %q", key)
				}
				checkSlot(n.Slots[key], dir)
			}
			for _, key := range sortedKeys(n.Refs) {
				if _, ok := n.Attr(key); !ok {
					bad("ref binds missing attribute %q", key)
				}
				if _, both := n.Slots[key]; both {
					bad("attribute %q is both a slot and a ref", key)
				}
				if knownRef != nil && !knownRef(n.Refs[key]) {
					bad("ref %q is not a template field", n.Refs[key])
				}
			}
			walk(n.Children, p, dir)
		}
	}
	walk(l.Nodes, "", false)
	if len(problems) > 0 {
		return errors.New("invalid layout:\n  " + strings.Join(problems, "\n  "))
	}
	return nil
}

// Refs returns every TemplateData path the layout references, sorted.
func (l *Layout) Refs() []string {
	seen := map[string]bool{}
	Walk(l.Nodes, func(n *Node) bool {
		for _, p := range n.Refs {
			seen[p] = true
		}
		return true
	})
	return sortedKeys(seen)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
