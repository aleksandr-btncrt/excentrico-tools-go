package divi

import (
	"fmt"
	"html"
	"strings"
)

// FilmData is the film data a layout is rendered with. Values are raw
// (unescaped); the renderer escapes each slot the way the legacy templates
// did. CreditsHTML is already-rendered, escaped HTML.
type FilmData struct {
	Title           string
	Subhead         string
	BackgroundImage string
	GalleryIDs      string
	ButtonText      string
	CreditsHTML     string
	Synopsis        string
	ContentNotes    string
	Directors       []Director
}

// Director is one director of a film.
type Director struct {
	Name     string
	ImageURL string
	Bio      string
}

// RefResolver returns the value of a TemplateData path (see Layout.Refs).
type RefResolver func(path string) (string, bool)

// Render renders the layout as Divi shortcode markup for one film.
func (l *Layout) Render(data FilmData, refs RefResolver) (string, error) {
	r := &renderer{data: data, refs: refs}
	var b strings.Builder
	if err := r.nodes(&b, l.Nodes, nil); err != nil {
		return "", err
	}
	return b.String(), nil
}

type renderer struct {
	data FilmData
	refs RefResolver
}

func (r *renderer) slot(name string, dir *Director) (string, error) {
	def, ok := slotDefs[name]
	if !ok {
		return "", fmt.Errorf("unknown slot %q", name)
	}
	var v string
	switch name {
	case SlotTitle:
		v = r.data.Title
	case SlotSubhead:
		v = r.data.Subhead
	case SlotBackgroundImage:
		v = r.data.BackgroundImage
	case SlotGalleryIDs:
		v = r.data.GalleryIDs
	case SlotButtonText:
		v = r.data.ButtonText
	case SlotCredits:
		v = r.data.CreditsHTML
	case SlotSynopsis:
		v = r.data.Synopsis
	case SlotContentNotes:
		v = r.data.ContentNotes
	default: // director scope
		if dir == nil {
			return "", fmt.Errorf("slot %q used outside a %q repeat", name, RepeatDirectors)
		}
		switch name {
		case SlotDirectorName:
			v = dir.Name
		case SlotDirectorImage:
			v = dir.ImageURL
		case SlotDirectorBio:
			v = dir.Bio
		}
	}
	if def.escape {
		v = html.EscapeString(v)
	}
	return v, nil
}

func (r *renderer) nodes(b *strings.Builder, nodes []*Node, dir *Director) error {
	for _, n := range nodes {
		if n.Repeat == RepeatDirectors && dir == nil {
			for i := range r.data.Directors {
				if err := r.node(b, n, &r.data.Directors[i]); err != nil {
					return err
				}
			}
			continue
		}
		if err := r.node(b, n, dir); err != nil {
			return err
		}
	}
	return nil
}

func (r *renderer) node(b *strings.Builder, n *Node, dir *Director) error {
	if n.IsText() {
		if n.Content == "" {
			b.WriteString(n.Text)
			return nil
		}
		var err error
		out := placeholderRE.ReplaceAllStringFunc(n.Content, func(m string) string {
			v, e := r.slot(placeholderRE.FindStringSubmatch(m)[1], dir)
			if e != nil && err == nil {
				err = e
			}
			return v
		})
		if err != nil {
			return err
		}
		b.WriteString(out)
		return nil
	}

	if n.When != "" {
		v, err := r.slot(n.When, dir)
		if err != nil {
			return err
		}
		if strings.TrimSpace(v) == "" {
			return nil
		}
	}

	attrs := make([]Attr, len(n.Attrs))
	copy(attrs, n.Attrs)
	for i, a := range attrs {
		if slot, ok := n.Slots[a.Key]; ok {
			v, err := r.slot(slot, dir)
			if err != nil {
				return err
			}
			attrs[i] = Attr{Key: a.Key, Value: v}
			continue
		}
		if path, ok := n.Refs[a.Key]; ok {
			v, found := r.refs(path)
			if !found {
				return fmt.Errorf("[%s] %s: template field %q not found", n.Tag, a.Key, path)
			}
			attrs[i] = Attr{Key: a.Key, Value: v}
		}
	}
	writeOpen(b, n.Tag, attrs)
	if n.SelfClosing {
		return nil
	}
	if err := r.nodes(b, n.Children, dir); err != nil {
		return err
	}
	b.WriteString("[/")
	b.WriteString(n.Tag)
	b.WriteByte(']')
	return nil
}
