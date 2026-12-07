package divi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Portability export contexts.
const (
	ContextBuilder      = "et_builder"         // one page from the Visual Builder
	ContextLayouts      = "et_builder_layouts" // Divi Library export
	ContextThemeBuilder = "et_theme_builder"   // Theme Builder export (not supported)
)

// Export is a decoded Divi Portability file.
type Export struct {
	Context string
	Entries []Entry
	// Presets and GlobalColors are copied as-is into the layout so that
	// divi_template.json carries the designer's presets and global colours.
	Presets      json.RawMessage
	GlobalColors json.RawMessage
}

// Entry is one page/layout of an export.
type Entry struct {
	Key     string // post ID (et_builder) or layout ID (et_builder_layouts)
	Title   string // layout title, when the export has one
	Content string // shortcode markup
}

type rawExport struct {
	Context      string                     `json:"context"`
	Data         map[string]json.RawMessage `json:"data"`
	Presets      json.RawMessage            `json:"presets"`
	GlobalColors json.RawMessage            `json:"global_colors"`
}

type rawLayout struct {
	PostTitle   string `json:"post_title"`
	PostContent string `json:"post_content"`
}

// ReadExport decodes a Divi Portability export. It supports single pages
// (et_builder) and Divi Library exports (et_builder_layouts); Theme Builder
// exports are rejected with an explanation. Embedded images are ignored.
func ReadExport(r io.Reader) (*Export, error) {
	var raw rawExport
	if err := json.NewDecoder(r).Decode(&raw); err != nil {
		return nil, fmt.Errorf("not a Divi export (invalid JSON): %w", err)
	}
	exp := &Export{Context: raw.Context, Presets: raw.Presets, GlobalColors: raw.GlobalColors}

	switch raw.Context {
	case ContextBuilder:
		for key, v := range raw.Data {
			var content string
			if err := json.Unmarshal(v, &content); err != nil {
				return nil, fmt.Errorf("et_builder entry %q: content must be a string: %w", key, err)
			}
			exp.Entries = append(exp.Entries, Entry{Key: key, Content: content})
		}
	case ContextLayouts:
		for key, v := range raw.Data {
			var l rawLayout
			if err := json.Unmarshal(v, &l); err != nil {
				return nil, fmt.Errorf("et_builder_layouts entry %q: %w", key, err)
			}
			exp.Entries = append(exp.Entries, Entry{Key: key, Title: l.PostTitle, Content: l.PostContent})
		}
	case ContextThemeBuilder:
		return nil, errors.New("exports from the Theme Builder (et_theme_builder) are not supported: export the film page itself from the Visual Builder (Portability → Export)")
	case "":
		return nil, errors.New(`not a Divi export: missing "context"`)
	default:
		return nil, fmt.Errorf("unsupported Divi export context %q (supported: %s, %s)", raw.Context, ContextBuilder, ContextLayouts)
	}
	if len(exp.Entries) == 0 {
		return nil, errors.New(`the Divi export has no pages in "data"`)
	}
	sort.Slice(exp.Entries, func(i, j int) bool { return exp.Entries[i].Key < exp.Entries[j].Key })
	return exp, nil
}

// Entry selects an entry by key. With an empty key the export must hold
// exactly one entry.
func (e *Export) Entry(key string) (Entry, error) {
	keys := make([]string, 0, len(e.Entries))
	for _, en := range e.Entries {
		if key != "" && en.Key == key {
			return en, nil
		}
		label := en.Key
		if en.Title != "" {
			label += " (" + en.Title + ")"
		}
		keys = append(keys, label)
	}
	if key == "" && len(e.Entries) == 1 {
		return e.Entries[0], nil
	}
	if key == "" {
		return Entry{}, fmt.Errorf("the export holds %d pages; choose one with -divi-entry: %s", len(e.Entries), strings.Join(keys, ", "))
	}
	return Entry{}, fmt.Errorf("entry %q not found in the export; available: %s", key, strings.Join(keys, ", "))
}
