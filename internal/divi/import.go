package divi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Section roles.
const (
	RoleHeader    = "header"
	RoleMenu      = "menu"
	RoleContenido = "contenido"
	RoleFooter    = "footer"
)

// Module/row roles inside the sections.
const (
	RoleCredits      = "credits"
	RoleSynopsis     = "synopsis"
	RoleContentNotes = "content_notes"
	RoleDirector     = "director"
	RoleGallery      = "gallery"
	RoleButton       = "button"
	RoleStatic       = "static" // xc:static forces a node to stay static
)

// Detection methods shown in the report.
const (
	MethodLabel   = "label"
	MethodPattern = "pattern"
)

// labelPrefix marks an explicit role in a Divi admin label, e.g. "xc:header".
const labelPrefix = "xc:"

// refBinding binds a module attribute to a TemplateData path.
type refBinding struct{ attr, path string }

// The ref tables: which attributes of each role become references to
// templates/<year>.json. The same table extracts the values file, so the
// two files always agree.
var (
	headerRefs = []refBinding{
		{"title_text_color", "header.title_text_color"},
		{"subhead_text_color", "header.subhead_text_color"},
		{"background_enable_color", "header.background_enable_color"},
	}
	menuRefs = []refBinding{
		{"menu_id", "menu.menu_id"},
		{"active_link_color", "menu.active_link_color"},
		{"menu_text_color", "menu.menu_text_color"},
		{"background_color", "menu.background_color"},
		{"background_image", "menu.background_image"},
	}
	contenidoRefs = []refBinding{
		{"background_color", "contenido.background_color"},
		{"background_color_gradient_stops", "contenido.background_color_gradient_stops"},
		{"background_color_gradient_start", "contenido.background_color_gradient_start"},
		{"background_color_gradient_end", "contenido.background_color_gradient_end"},
	}
	textoRefs = []refBinding{
		{"header_4_text_color", "texto.header_4_text_color"},
		{"box_shadow_color", "texto.box_shadow_color"},
	}
	ndcRefs = []refBinding{
		{"disabled_on", "ndc.text.disabled_on"},
		{"text_text_color", "ndc.text.color"},
		{"background_color", "ndc.text.background_color"},
		{"box_shadow_color", "ndc.text.box_shadow_color"},
	}
	footerSectionRefs = []refBinding{
		{"background_image", "footer.section.background_image"},
		{"background_position", "footer.section.background_position"},
		{"global_module", "footer.section.global_module"},
	}
	footerButtonRefs = []refBinding{
		{"box_shadow_color", "footer.button.box_shadow_color"},
		{"button_icon_color", "footer.button.button_icon_color"},
		{"button_border_color", "footer.button.button_border_color"},
		{"button_text_color", "footer.button.button_text_color"},
		{"button_bg_color", "footer.button.button_bg_color"},
	}
)

// RefPaths returns every TemplateData path the importer can bind, sorted.
// The services package must resolve each of them.
func RefPaths() []string {
	seen := map[string]bool{}
	for _, table := range [][]refBinding{headerRefs, menuRefs, contenidoRefs, textoRefs, ndcRefs, footerSectionRefs, footerButtonRefs} {
		for _, b := range table {
			seen[b.path] = true
		}
	}
	return sortedKeys(seen)
}

// ImportOptions controls Import.
type ImportOptions struct {
	// SourceFile is recorded in the layout's source block.
	SourceFile string
	// AllowPartial writes a layout even when required roles or slots are
	// missing (they are still listed in the report).
	AllowPartial bool
	// Now is the import time (time.Now when zero).
	Now time.Time
}

// ImportResult is the outcome of Import.
type ImportResult struct {
	Layout *Layout
	// Values maps TemplateData paths to the values found in the export.
	Values map[string]string
	// Samples maps each bound slot to the sample page's (raw) value.
	Samples map[string]string
	Report  *Report
}

// Report describes what Import detected and how.
type Report struct {
	Entry    string
	Findings []Finding
	// Notes are informational (WordPress IDs found, normalisations).
	Notes []string
	// Warnings need a review (conflicts, possible film data left static,
	// parser irregularities).
	Warnings []string
	// Missing lists required roles/slots that were not found.
	Missing []string
}

// Finding is one detected role, slot or ref.
type Finding struct {
	Where  string // node path
	Kind   string // role | slot | ref | repeat | when
	Name   string // role/slot/path name
	Method string // label | pattern
	Sample string // the value in the export (abbreviated)
}

// Import turns one page of a Divi export into a layout plus the values for
// templates/<year>.json. It fails when required roles or slots are missing,
// unless opts.AllowPartial is set; the report is returned in both cases.
func Import(exp *Export, entry Entry, opts ImportOptions) (*ImportResult, error) {
	if strings.TrimSpace(entry.Content) == "" {
		return nil, ErrNothingToImport
	}
	nodes, parseWarnings := Parse(entry.Content)
	nodes = dropLayoutWhitespace(nodes, "")

	im := &importer{
		values:  map[string]string{},
		report:  &Report{Entry: entry.Key},
		samples: map[string]string{},
	}
	im.report.Warnings = append(im.report.Warnings, prefixAll("parser: ", parseWarnings)...)
	im.detectSections(nodes)
	im.checkRequired()
	im.checkLeaks(nodes)
	im.noteWordPressIDs(nodes)

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	layout := &Layout{
		Version: LayoutVersion,
		Source: Source{
			File:       opts.SourceFile,
			Context:    exp.Context,
			Entry:      entry.Key,
			Title:      entry.Title,
			ImportedAt: now.UTC().Format(time.RFC3339),
		},
		Presets:      compactJSON(exp.Presets),
		GlobalColors: compactJSON(exp.GlobalColors),
		Nodes:        nodes,
	}
	res := &ImportResult{Layout: layout, Values: im.values, Samples: im.samples, Report: im.report}
	if err := layout.Validate(nil); err != nil {
		return res, fmt.Errorf("generated layout is invalid (importer bug): %w", err)
	}
	if len(im.report.Missing) > 0 && !opts.AllowPartial {
		return res, fmt.Errorf("required parts not found: %s (label them in Divi with xc:<role>, or pass -allow-partial)", strings.Join(im.report.Missing, ", "))
	}
	return res, nil
}

type importer struct {
	values  map[string]string
	report  *Report
	found   map[string]bool
	samples map[string]string // slot → sample value, for the leak check
}

func (im *importer) add(f Finding) {
	f.Sample = abbreviate(f.Sample)
	im.report.Findings = append(im.report.Findings, f)
	if im.found == nil {
		im.found = map[string]bool{}
	}
	im.found[f.Kind+":"+f.Name] = true
}

func (im *importer) warnf(format string, args ...any) {
	im.report.Warnings = append(im.report.Warnings, fmt.Sprintf(format, args...))
}

func (im *importer) notef(format string, args ...any) {
	im.report.Notes = append(im.report.Notes, fmt.Sprintf(format, args...))
}

// label returns the xc: role of a node's admin label, or "".
func label(n *Node) string {
	l := strings.TrimSpace(n.AttrValue("admin_label"))
	if len(l) > len(labelPrefix) && strings.EqualFold(l[:len(labelPrefix)], labelPrefix) {
		return strings.ToLower(strings.TrimSpace(l[len(labelPrefix):]))
	}
	return ""
}

func method(n *Node) string {
	if label(n) != "" {
		return MethodLabel
	}
	return MethodPattern
}

// detectSections assigns a role to each top-level section and binds its
// content. Labels win over patterns; a role is used once, later matches are
// kept static with a warning.
func (im *importer) detectSections(nodes []*Node) {
	used := map[string]bool{}
	for i, n := range nodes {
		if n.IsText() {
			continue
		}
		where := fmt.Sprintf("section[%d]", i)
		role := label(n)
		if role == RoleStatic {
			continue
		}
		if role == "" && n.Tag == "et_pb_section" {
			role = sectionPattern(n)
		}
		switch role {
		case RoleHeader, RoleMenu, RoleContenido, RoleFooter:
		case "":
			im.notef("%s: no role detected; kept as static content", where)
			continue
		default:
			im.warnf("%s: unknown section label %q; kept as static content", where, labelPrefix+role)
			continue
		}
		if used[role] {
			im.warnf("%s: a second %s section; kept as static content", where, role)
			continue
		}
		used[role] = true
		n.Role = role
		im.add(Finding{Where: where, Kind: "role", Name: role, Method: method(n)})
		where += " " + role
		switch role {
		case RoleHeader:
			im.bindHeader(n, where)
		case RoleMenu:
			im.bindMenu(n, where)
		case RoleContenido:
			im.bindRefs(n, where, contenidoRefs)
			im.bindContenido(n, where)
		case RoleFooter:
			im.bindRefs(n, where, footerSectionRefs)
			im.bindFooter(n, where)
		}
	}
}

// sectionPattern is the heuristic section role.
func sectionPattern(n *Node) string {
	fullwidth := n.AttrValue("fullwidth") == "on"
	switch {
	case fullwidth && Contains(n.Children, "et_pb_fullwidth_header"):
		return RoleHeader
	case fullwidth && Contains(n.Children, "et_pb_fullwidth_menu"):
		return RoleMenu
	}
	for _, t := range Find(n.Children, "et_pb_text") {
		if r := textPattern(t); r == RoleCredits || r == RoleSynopsis {
			return RoleContenido
		}
	}
	if _, ok := n.Attr("global_module"); ok ||
		Contains(n.Children, "et_pb_social_media_follow") || Contains(n.Children, "et_pb_search") {
		return RoleFooter
	}
	return ""
}

// textPattern is the heuristic role of an et_pb_text module.
func textPattern(n *Node) string {
	text := strings.ToUpper(stripTags(n.TextContent()))
	h4 := strings.ToUpper(stripTags(firstH4(n.TextContent())))
	switch {
	case strings.Contains(h4, "FICHA"):
		return RoleCredits
	case strings.Contains(h4, "SINOPSIS"):
		return RoleSynopsis
	case strings.HasPrefix(strings.TrimSpace(text), "NDC"):
		return RoleContentNotes
	}
	return ""
}

func (im *importer) bindRefs(n *Node, where string, table []refBinding) {
	for _, b := range table {
		v, ok := n.Attr(b.attr)
		if !ok {
			continue
		}
		if n.Refs == nil {
			n.Refs = map[string]string{}
		}
		n.Refs[b.attr] = b.path
		if prev, seen := im.values[b.path]; !seen {
			im.values[b.path] = v
		} else if !strings.EqualFold(prev, v) {
			im.warnf("%s: %s=%q differs from %q used for %s elsewhere; the template value applies to both", where, b.attr, v, prev, b.path)
		}
		im.add(Finding{Where: where, Kind: "ref", Name: b.path, Method: MethodPattern, Sample: v})
	}
}

func (im *importer) bindSlot(n *Node, where, attr, slot, how string) {
	v, ok := n.Attr(attr)
	if !ok {
		return
	}
	if n.Slots == nil {
		n.Slots = map[string]string{}
	}
	n.Slots[attr] = slot
	if _, seen := im.samples[slot]; !seen {
		im.samples[slot] = v
	}
	// The layout never keeps the sample film's data: the value is filled
	// per film at render time, so only a placeholder is stored.
	n.SetAttr(attr, Placeholder(slot))
	im.add(Finding{Where: where + " " + attr, Kind: "slot", Name: slot, Method: how, Sample: v})
}

func (im *importer) bindHeader(section *Node, where string) {
	hs := Find(section.Children, "et_pb_fullwidth_header")
	if len(hs) == 0 {
		im.warnf("%s: labelled header has no et_pb_fullwidth_header module", where)
		return
	}
	h := hs[0]
	w := where + " > et_pb_fullwidth_header"
	how := method(section)
	im.bindSlot(h, w, "title", SlotTitle, how)
	im.bindSlot(h, w, "subhead", SlotSubhead, how)
	im.bindSlot(h, w, "background_image", SlotBackgroundImage, how)
	im.bindRefs(h, w, headerRefs)
}

func (im *importer) bindMenu(section *Node, where string) {
	ms := Find(section.Children, "et_pb_fullwidth_menu")
	if len(ms) == 0 {
		im.warnf("%s: labelled menu has no et_pb_fullwidth_menu module", where)
		return
	}
	im.bindRefs(ms[0], where+" > et_pb_fullwidth_menu", menuRefs)
}

// bindContenido binds the credits, synopsis, content-notes, director and
// gallery parts of the main section.
func (im *importer) bindContenido(section *Node, where string) {
	for _, t := range Find(section.Children, "et_pb_text") {
		role := label(t)
		how := MethodLabel
		if role == "" {
			role, how = textPattern(t), MethodPattern
		}
		w := where + " > et_pb_text " + role
		switch role {
		case RoleCredits:
			if im.found["slot:"+SlotCredits] {
				continue
			}
			if im.bindContent(t, w, how, contentCredits) {
				im.bindRefs(t, w, textoRefs)
			}
		case RoleSynopsis:
			if im.found["slot:"+SlotSynopsis] {
				continue
			}
			if im.bindContent(t, w, how, contentLongest(SlotSynopsis)) {
				im.bindRefs(t, w, textoRefs)
			}
		case RoleContentNotes:
			if im.found["slot:"+SlotContentNotes] {
				continue
			}
			if im.bindContent(t, w, how, contentLongest(SlotContentNotes)) {
				t.When = SlotContentNotes
				im.add(Finding{Where: w, Kind: "when", Name: SlotContentNotes, Method: how})
				im.bindRefs(t, w, ndcRefs)
			}
		}
	}
	im.bindDirectors(section, where)
	for _, g := range Find(section.Children, "et_pb_gallery") {
		im.bindSlot(g, where+" > et_pb_gallery", "gallery_ids", SlotGalleryIDs, method(g))
		break
	}
}

// bindDirectors turns the first director row into a per-director repeat and
// removes the following rows with the same shape (the sample's other
// directors).
func (im *importer) bindDirectors(section *Node, where string) {
	var walk func(parent *Node) bool
	walk = func(parent *Node) bool {
		for i := 0; i < len(parent.Children); i++ {
			row := parent.Children[i]
			if row.Tag != "et_pb_row" {
				if walk(row) {
					return true
				}
				continue
			}
			role := label(row)
			if role == RoleStatic || (role != RoleDirector && (role != "" || !isDirectorRow(row))) {
				continue
			}
			how := method(row)
			w := fmt.Sprintf("%s > et_pb_row[%d] director", where, i)
			row.Repeat = RepeatDirectors
			row.Role = RoleDirector
			im.add(Finding{Where: w, Kind: "repeat", Name: RepeatDirectors, Method: how})
			// The text first: its heading is the reliable director name.
			if texts := Find(row.Children, "et_pb_text"); len(texts) > 0 {
				tw := w + " > et_pb_text"
				if im.bindContent(texts[0], tw, how, contentDirector) {
					im.bindRefs(texts[0], tw, textoRefs)
				}
			}
			if imgs := Find(row.Children, "et_pb_image"); len(imgs) > 0 {
				img, iw := imgs[0], w+" > et_pb_image"
				name := stripTags(im.samples[SlotDirectorName])
				for _, attr := range []string{"alt", "title_text"} {
					if v := img.AttrValue(attr); v != "" && !strings.EqualFold(v, name) {
						im.notef("%s: image %s %q is replaced by the director name", iw, attr, abbreviate(v))
					}
				}
				im.bindSlot(img, iw, "src", SlotDirectorImage, how)
				im.bindSlot(img, iw, "alt", SlotDirectorName, how)
				im.bindSlot(img, iw, "title_text", SlotDirectorName, how)
			}
			// Drop the sample's other directors (same shape, right after).
			j := i + 1
			for j < len(parent.Children) && parent.Children[j].Tag == "et_pb_row" && sameShape(row, parent.Children[j]) {
				j++
			}
			if extra := j - i - 1; extra > 0 {
				im.notef("%s: %d more director row(s) with the same layout removed (one row is repeated per director)", w, extra)
				parent.Children = append(parent.Children[:i+1], parent.Children[j:]...)
			}
			return true
		}
		return false
	}
	walk(section)
}

// isDirectorRow: a row with an image column and a text column that is not
// the credits/synopsis row.
func isDirectorRow(row *Node) bool {
	if !Contains(row.Children, "et_pb_image") {
		return false
	}
	texts := Find(row.Children, "et_pb_text")
	if len(texts) == 0 {
		return false
	}
	for _, t := range texts {
		if r := textPattern(t); r == RoleCredits || r == RoleSynopsis || r == RoleContentNotes {
			return false
		}
	}
	return true
}

// sameShape compares the tag structure of two nodes.
func sameShape(a, b *Node) bool {
	if a.Tag != b.Tag {
		return false
	}
	var ac, bc []*Node
	for _, c := range a.Children {
		if !c.IsText() {
			ac = append(ac, c)
		}
	}
	for _, c := range b.Children {
		if !c.IsText() {
			bc = append(bc, c)
		}
	}
	if len(ac) != len(bc) {
		return false
	}
	for i := range ac {
		if !sameShape(ac[i], bc[i]) {
			return false
		}
	}
	return true
}

func (im *importer) bindFooter(section *Node, where string) {
	for _, b := range Find(section.Children, "et_pb_button") {
		role := label(b)
		if role == RoleStatic {
			continue
		}
		if role != RoleButton && !convocatoriaRE.MatchString(b.AttrValue("button_text")) {
			continue
		}
		w := where + " > et_pb_button"
		im.bindSlot(b, w, "button_text", SlotButtonText, method(b))
		im.bindRefs(b, w, footerButtonRefs)
		return
	}
}

var convocatoriaRE = regexp.MustCompile(`(?i)^\s*convocatoria\b`)

// --- content binding -------------------------------------------------------

// contentBinder rewrites a module's HTML into a content template. It
// returns the template and the slot → sample value pairs it bound, or ok
// false when the HTML has no place for film data.
type contentBinder func(html string) (tmpl string, bound [][2]string, ok bool)

// bindContent replaces a text module's body with a content template.
func (im *importer) bindContent(n *Node, where, how string, bind contentBinder) bool {
	for _, c := range n.Children {
		if !c.IsText() {
			im.warnf("%s: module has nested modules; kept as static content", where)
			return false
		}
	}
	tmpl, bound, ok := bind(n.TextContent())
	if !ok {
		im.warnf("%s: no film text found in the module; kept as static content", where)
		return false
	}
	n.Children = []*Node{{Content: tmpl}}
	for _, sb := range bound {
		if _, seen := im.samples[sb[0]]; !seen {
			im.samples[sb[0]] = sb[1]
		}
		im.add(Finding{Where: where, Kind: "slot", Name: sb[0], Method: how, Sample: sb[1]})
	}
	return true
}

// contentCredits keeps the <h4> heading and replaces everything after it
// with {{credits}} (credits are generated from the sheet as HTML).
func contentCredits(s string) (string, [][2]string, bool) {
	idx := strings.Index(strings.ToLower(s), "</h4>")
	start := 0
	if idx >= 0 {
		start = idx + len("</h4>")
	}
	rest := s[start:]
	body := strings.TrimSpace(rest)
	lead := rest[:len(rest)-len(strings.TrimLeft(rest, " \t\r\n"))]
	trail := rest[len(strings.TrimRight(rest, " \t\r\n")):]
	return s[:start] + lead + Placeholder(SlotCredits) + trail, [][2]string{{SlotCredits, stripTags(body)}}, true
}

// contentLongest replaces the longest text run outside headings and labels
// (text ending in ":") with the slot.
func contentLongest(slot string) contentBinder {
	return func(s string) (string, [][2]string, bool) {
		runs := textRuns(s)
		best := -1
		for i, r := range runs {
			if r.inH4 || strings.HasSuffix(r.text(s), ":") {
				continue
			}
			if best < 0 || r.end-r.start > runs[best].end-runs[best].start {
				best = i
			}
		}
		if best < 0 {
			return "", nil, false
		}
		r := runs[best]
		return s[:r.start] + Placeholder(slot) + s[r.end:], [][2]string{{slot, r.text(s)}}, true
	}
}

// contentDirector binds the heading text to the director name and the
// longest other run to the bio.
func contentDirector(s string) (string, [][2]string, bool) {
	runs := textRuns(s)
	name, bio := -1, -1
	for i, r := range runs {
		switch {
		case r.inH4 && name < 0:
			name = i
		case !r.inH4 && !strings.HasSuffix(r.text(s), ":"):
			if bio < 0 || r.end-r.start > runs[bio].end-runs[bio].start {
				bio = i
			}
		}
	}
	if name < 0 && bio < 0 {
		return "", nil, false
	}
	var bound [][2]string
	type rep struct {
		r    textRun
		slot string
	}
	var reps []rep
	if name >= 0 {
		reps = append(reps, rep{runs[name], SlotDirectorName})
		bound = append(bound, [2]string{SlotDirectorName, runs[name].text(s)})
	}
	if bio >= 0 {
		reps = append(reps, rep{runs[bio], SlotDirectorBio})
		bound = append(bound, [2]string{SlotDirectorBio, runs[bio].text(s)})
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].r.start > reps[j].r.start })
	out := s
	for _, x := range reps {
		out = out[:x.r.start] + Placeholder(x.slot) + out[x.r.end:]
	}
	return out, bound, true
}

// textRun is a trimmed, non-empty run of text between HTML tags.
type textRun struct {
	start, end int
	inH4       bool
}

func (r textRun) text(s string) string { return s[r.start:r.end] }

func textRuns(s string) []textRun {
	var runs []textRun
	h4 := 0
	i := 0
	for i < len(s) {
		if s[i] == '<' {
			end := strings.IndexByte(s[i:], '>')
			if end < 0 {
				break
			}
			tag := strings.ToLower(s[i+1 : i+end])
			switch {
			case strings.HasPrefix(tag, "h4"):
				h4++
			case strings.HasPrefix(tag, "/h4") && h4 > 0:
				h4--
			}
			i += end + 1
			continue
		}
		end := strings.IndexByte(s[i:], '<')
		if end < 0 {
			end = len(s) - i
		}
		seg := s[i : i+end]
		trimmed := strings.TrimSpace(seg)
		if trimmed != "" {
			start := i + strings.Index(seg, trimmed)
			runs = append(runs, textRun{start: start, end: start + len(trimmed), inH4: h4 > 0})
		}
		i += end
	}
	return runs
}

var tagRE = regexp.MustCompile(`<[^>]*>`)

func stripTags(s string) string {
	return strings.Join(strings.Fields(tagRE.ReplaceAllString(s, " ")), " ")
}

func firstH4(s string) string {
	lower := strings.ToLower(s)
	start := strings.Index(lower, "<h4")
	if start < 0 {
		return ""
	}
	end := strings.Index(lower[start:], "</h4>")
	if end < 0 {
		return s[start:]
	}
	return s[start : start+end]
}

// --- checks -----------------------------------------------------------------

// checkRequired lists the parts a film page cannot be rendered without, and
// warns about optional parts that were not found.
func (im *importer) checkRequired() {
	for _, role := range []string{RoleHeader, RoleMenu, RoleContenido, RoleFooter} {
		if !im.found["role:"+role] {
			im.report.Missing = append(im.report.Missing, "section "+role)
		}
	}
	for _, slot := range []string{SlotTitle, SlotCredits, SlotSynopsis} {
		if !im.found["slot:"+slot] {
			im.report.Missing = append(im.report.Missing, "slot "+slot)
		}
	}
	if !im.found["repeat:"+RepeatDirectors] {
		im.report.Missing = append(im.report.Missing, "director row")
	}
	for _, slot := range []string{SlotSubhead, SlotBackgroundImage, SlotGalleryIDs, SlotContentNotes, SlotButtonText} {
		if !im.found["slot:"+slot] {
			im.warnf("optional slot %q not found; that part of the page will be the same for every film", slot)
		}
	}
}

// checkLeaks warns about static literals that still contain the sample
// film's title or director names: with one sample these cannot be told
// apart from design text automatically.
func (im *importer) checkLeaks(nodes []*Node) {
	var needles []string
	for _, slot := range []string{SlotTitle, SlotDirectorName} {
		if v := strings.TrimSpace(stripTags(im.samples[slot])); len([]rune(v)) >= 4 {
			needles = append(needles, v)
		}
	}
	if len(needles) == 0 {
		return
	}
	contains := func(s string) string {
		ls := strings.ToLower(s)
		for _, n := range needles {
			if strings.Contains(ls, strings.ToLower(n)) {
				return n
			}
		}
		return ""
	}
	var walk func(nodes []*Node, path string)
	walk = func(nodes []*Node, path string) {
		for i, n := range nodes {
			p := fmt.Sprintf("%s/%s[%d]", path, nodeLabel(n), i)
			if n.IsText() {
				if hit := contains(n.Text + placeholderRE.ReplaceAllString(n.Content, "")); hit != "" {
					im.warnf("%s: static text contains the sample's film data %q", p, hit)
				}
				continue
			}
			for _, a := range n.Attrs {
				if _, bound := n.Slots[a.Key]; bound {
					continue
				}
				if hit := contains(a.Value); hit != "" {
					im.warnf("%s: static %s contains the sample's film data %q", p, a.Key, hit)
				}
			}
			walk(n.Children, p)
		}
	}
	walk(nodes, "")
}

// noteWordPressIDs lists WordPress IDs fixed in the layout (menus, global
// modules, dynamic-content post links): they must exist on the target site.
func (im *importer) noteWordPressIDs(nodes []*Node) {
	Walk(nodes, func(n *Node) bool {
		if v := n.AttrValue("menu_id"); v != "" {
			im.notef("[%s] menu_id=%s (overridden by -menu-slug)", n.Tag, v)
		}
		if v := n.AttrValue("global_module"); v != "" {
			im.notef("[%s] global_module=%s (Divi Library item)", n.Tag, v)
		}
		for _, a := range n.Attrs {
			if id := dynamicPostID(a.Value); id != "" {
				label := n.AttrValue("button_text")
				if label == "" {
					label = n.Tag
				}
				im.notef("[%s] %s links to WordPress post %s (%q)", n.Tag, a.Key, id, abbreviate(label))
			}
		}
		return true
	})
}

var dynamicRE = regexp.MustCompile(`^@ET-DC@([A-Za-z0-9+/=]+)@$`)

// dynamicPostID decodes a Divi dynamic-content token and returns its
// settings.post_id, or "".
func dynamicPostID(v string) string {
	m := dynamicRE.FindStringSubmatch(v)
	if m == nil {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		return ""
	}
	var dc struct {
		Settings struct {
			PostID json.RawMessage `json:"post_id"`
		} `json:"settings"`
	}
	if json.Unmarshal(raw, &dc) != nil {
		return ""
	}
	return strings.Trim(string(dc.Settings.PostID), `"`)
}

// dropLayoutWhitespace removes whitespace-only text between shortcodes
// (meaningless to Divi), keeping text inside content modules untouched.
func dropLayoutWhitespace(nodes []*Node, parentTag string) []*Node {
	out := nodes[:0]
	for _, n := range nodes {
		if n.IsText() {
			if !isContentTag(parentTag) && strings.TrimSpace(n.Text) == "" {
				continue
			}
			out = append(out, n)
			continue
		}
		n.Children = dropLayoutWhitespace(n.Children, n.Tag)
		out = append(out, n)
	}
	return out
}

func compactJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return raw
	}
	return json.RawMessage(b.Bytes())
}

func prefixAll(prefix string, in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = prefix + s
	}
	return out
}

// String formats the report for the terminal.
func (r *Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Divi import report (page %s)\n", r.Entry)
	fmt.Fprintf(&b, "Detection: one sample page, so film data is found by pattern rules and xc: labels only. Review every line.\n")
	section := func(title string, kinds ...string) {
		var lines []string
		for _, f := range r.Findings {
			for _, k := range kinds {
				if f.Kind == k {
					line := fmt.Sprintf("  %-8s %-40s %s  @ %s", f.Kind, f.Name, "["+f.Method+"]", f.Where)
					if f.Sample != "" {
						line += fmt.Sprintf("  sample=%q", f.Sample)
					}
					lines = append(lines, line)
				}
			}
		}
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n%s:\n%s\n", title, strings.Join(lines, "\n"))
		}
	}
	section("Sections", "role")
	section("Film data (slots)", "slot", "repeat", "when")
	section("Template values (refs to templates/<year>.json)", "ref")
	list := func(title string, items []string) {
		if len(items) > 0 {
			fmt.Fprintf(&b, "\n%s:\n  %s\n", title, strings.Join(items, "\n  "))
		}
	}
	list("Notes", r.Notes)
	list("Warnings", r.Warnings)
	list("MISSING", r.Missing)
	return b.String()
}

// ErrNothingToImport is returned when an export page is empty.
var ErrNothingToImport = errors.New("the export page has no Divi content")
