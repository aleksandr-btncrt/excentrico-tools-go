package services

import (
	"fmt"
	"sort"
	"strings"
)

// Template paths: every TemplateData field addressed by its JSON path, e.g.
// "header.title_text_color". Layout files (templates/<year>.layout.json)
// reference template values by these paths, and the Divi importer builds
// templates/<year>.json from them.

// fields returns a pointer to every TemplateData field, keyed by path.
func (t *TemplateData) fields() map[string]*string {
	return map[string]*string{
		"header.title_text_color":                   &t.Header.TitleTextColor,
		"header.subhead_text_color":                 &t.Header.SubHeadTextColor,
		"header.background_enable_color":            &t.Header.BackgroundEnableColor,
		"menu.menu_id":                              &t.Menu.MenuId,
		"menu.active_link_color":                    &t.Menu.ActiveLinkColor,
		"menu.menu_text_color":                      &t.Menu.MenuTextColor,
		"menu.background_color":                     &t.Menu.BackgroundColor,
		"menu.background_image":                     &t.Menu.BackgroundImage,
		"contenido.background_color":                &t.Contenido.Background,
		"contenido.background_color_gradient_stops": &t.Contenido.BackgroundColorGradientStops,
		"contenido.background_color_gradient_start": &t.Contenido.BackgroundColorGradientStart,
		"contenido.background_color_gradient_end":   &t.Contenido.BackgroundColorGradientEnd,
		"texto.header_4_text_color":                 &t.Texto.Header4TextColor,
		"texto.box_shadow_color":                    &t.Texto.BoxShadowColor,
		"ndc.text.disabled_on":                      &t.Ndc.Text.DisabledOn,
		"ndc.text.color":                            &t.Ndc.Text.Color,
		"ndc.text.background_color":                 &t.Ndc.Text.BackgroundColor,
		"ndc.text.box_shadow_color":                 &t.Ndc.Text.BoxShadowColor,
		"footer.section.background_image":           &t.Footer.Section.BackgroundImage,
		"footer.section.background_position":        &t.Footer.Section.BackgroundPosition,
		"footer.section.global_module":              &t.Footer.Section.GlobalModule,
		"footer.button.box_shadow_color":            &t.Footer.Button.BoxShadowColor,
		"footer.button.button_icon_color":           &t.Footer.Button.ButtonIconColor,
		"footer.button.button_border_color":         &t.Footer.Button.ButtonBorderColor,
		"footer.button.button_text_color":           &t.Footer.Button.ButtonTextColor,
		"footer.button.button_bg_color":             &t.Footer.Button.ButtonBgColor,
	}
}

// TemplatePaths returns every TemplateData path, sorted.
func TemplatePaths() []string {
	var t TemplateData
	paths := make([]string, 0, 32)
	for p := range t.fields() {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

// IsTemplatePath reports whether path names a TemplateData field.
func IsTemplatePath(path string) bool {
	var t TemplateData
	_, ok := t.fields()[path]
	return ok
}

// Lookup returns the value of a TemplateData field by path.
func (t TemplateData) Lookup(path string) (string, bool) {
	p, ok := t.fields()[path]
	if !ok {
		return "", false
	}
	return *p, true
}

// TemplateDataFromValues builds a TemplateData from path → value pairs (as
// extracted by the Divi importer) and validates it. Unknown paths are an
// error.
func TemplateDataFromValues(values map[string]string) (TemplateData, error) {
	var t TemplateData
	fields := t.fields()
	var unknown []string
	for path, v := range values {
		p, ok := fields[path]
		if !ok {
			unknown = append(unknown, path)
			continue
		}
		*p = v
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return TemplateData{}, fmt.Errorf("unknown template fields: %s", strings.Join(unknown, ", "))
	}
	if err := t.Validate(); err != nil {
		return TemplateData{}, err
	}
	return t, nil
}
