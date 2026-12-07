package divi

import (
	"html"
	"os"
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

func importSample(t *testing.T) (*ImportResult, Entry) {
	t.Helper()
	f, err := os.Open(sampleFile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	exp, err := ReadExport(f)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := exp.Entry("")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Import(exp, entry, ImportOptions{SourceFile: "sample.json", Now: fixedNow})
	if err != nil {
		t.Fatalf("import: %v\n%s", err, res.Report)
	}
	return res, entry
}

func importString(t *testing.T, content string, opts ImportOptions) (*ImportResult, error) {
	t.Helper()
	exp := &Export{Context: ContextBuilder, Entries: []Entry{{Key: "1", Content: content}}}
	opts.Now = fixedNow
	return Import(exp, exp.Entries[0], opts)
}

func mapResolver(m map[string]string) RefResolver {
	return func(p string) (string, bool) { v, ok := m[p]; return v, ok }
}

func TestImportSampleReport(t *testing.T) {
	res, _ := importSample(t)
	if testing.Verbose() {
		t.Log("\n" + res.Report.String())
	}
	if len(res.Report.Missing) > 0 {
		t.Errorf("missing: %v", res.Report.Missing)
	}
	for _, w := range res.Report.Warnings {
		if strings.Contains(w, "film data") {
			t.Errorf("film data left static: %s", w)
		}
	}
}

// TestImportSampleValues pins the values extracted for templates/2027.json.
func TestImportSampleValues(t *testing.T) {
	res, _ := importSample(t)
	want := map[string]string{
		"header.title_text_color":                   "#E8EAF1",
		"header.subhead_text_color":                 "#E8EAF1",
		"header.background_enable_color":            "off",
		"menu.menu_id":                              "185",
		"menu.active_link_color":                    "#F3A0D6",
		"menu.menu_text_color":                      "#F4E3F3",
		"menu.background_color":                     "RGBA(255,255,255,0)",
		"menu.background_image":                     "https://excentricofest.com/wp-content/uploads/2026/07/fondo-excentrico_27limpio.jpg",
		"contenido.background_color":                "#A05E97",
		"contenido.background_color_gradient_stops": "#69203b 0%|#a07998 78%|#f3a0d6 100%",
		"contenido.background_color_gradient_start": "#3333cc",
		"contenido.background_color_gradient_end":   "#6633cc",
		"texto.header_4_text_color":                 "#69203B",
		"texto.box_shadow_color":                    "#F3A0D6",
		"ndc.text.disabled_on":                      "off|off|off",
		"ndc.text.color":                            "#69203B",
		"ndc.text.background_color":                 "#F3A0D6",
		"ndc.text.box_shadow_color":                 "#F3A0D6",
		"footer.section.background_image":           "https://excentricofest.com/wp-content/uploads/2026/07/fondo-excentrico_27limpio.jpg",
		"footer.section.background_position":        "top_center",
		"footer.section.global_module":              "12678",
		"footer.button.box_shadow_color":            "#F3A0D6",
		"footer.button.button_icon_color":           "#F3A0D6",
		"footer.button.button_border_color":         "#69203B",
		"footer.button.button_text_color":           "#F3A0D6",
		"footer.button.button_bg_color":             "#69203B",
	}
	for k, v := range want {
		if res.Values[k] != v {
			t.Errorf("%s = %q, want %q", k, res.Values[k], v)
		}
	}
	if len(res.Values) != len(want) {
		t.Errorf("got %d values, want %d: %v", len(res.Values), len(want), res.Values)
	}
	if len(RefPaths()) != len(want) {
		t.Errorf("RefPaths has %d entries, want %d", len(RefPaths()), len(want))
	}
}

// TestImportSampleSelfRender is the single-sample equivalence check:
// rendering the sample film's own data through the generated layout gives
// the exported page back. The only intended difference is the director
// image's alt/title_text, which the layout binds to the director name.
func TestImportSampleSelfRender(t *testing.T) {
	res, entry := importSample(t)
	s := res.Samples
	data := FilmData{
		Title:           html.UnescapeString(s[SlotTitle]),
		Subhead:         s[SlotSubhead],
		BackgroundImage: s[SlotBackgroundImage],
		GalleryIDs:      s[SlotGalleryIDs],
		ButtonText:      s[SlotButtonText],
		Synopsis:        html.UnescapeString(s[SlotSynopsis]),
		ContentNotes:    html.UnescapeString(s[SlotContentNotes]),
		Directors: []Director{{
			Name:     html.UnescapeString(s[SlotDirectorName]),
			ImageURL: s[SlotDirectorImage],
			Bio:      html.UnescapeString(s[SlotDirectorBio]),
		}},
	}
	// Credits are generated HTML: take the sample's body verbatim.
	orig, _ := Parse(entry.Content)
	for _, n := range Find(orig, "et_pb_text") {
		if body := n.TextContent(); strings.Contains(body, "FICHA") {
			data.CreditsHTML = body[strings.Index(body, "</h4>")+len("</h4>\n"):]
		}
	}
	got, err := res.Layout.Render(data, mapResolver(res.Values))
	if err != nil {
		t.Fatal(err)
	}

	img := Find(orig, "et_pb_image")[0]
	for i, a := range img.Attrs {
		if a.Key == "alt" || a.Key == "title_text" {
			img.Attrs[i].Value = s[SlotDirectorName]
		}
	}
	gotNodes, _ := Parse(got)
	if d := Diff(gotNodes, orig); d != "" {
		t.Errorf("self-render differs from the export: %s", d)
	}
}

func TestImportLayoutEncodeDecode(t *testing.T) {
	res, _ := importSample(t)
	b, err := res.Layout.Encode()
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, p := range RefPaths() {
		known[p] = true
	}
	l, err := DecodeLayout(b, func(p string) bool { return known[p] })
	if err != nil {
		t.Fatal(err)
	}
	data := FilmData{Title: "A & B", Directors: []Director{{Name: "X"}, {Name: "Y"}}}
	a, err := res.Layout.Render(data, mapResolver(res.Values))
	if err != nil {
		t.Fatal(err)
	}
	b2, err := l.Render(data, mapResolver(res.Values))
	if err != nil {
		t.Fatal(err)
	}
	if a != b2 {
		t.Error("decoded layout renders differently")
	}
	if !strings.Contains(a, `title="A &amp; B"`) {
		t.Error("title not escaped once")
	}
	if strings.Count(a, "[et_pb_image ") != 2 {
		t.Error("director row not repeated per director")
	}
	if strings.Contains(a, "NdC") {
		t.Error("content notes rendered although empty")
	}
}

func TestDecodeLayoutStrict(t *testing.T) {
	cases := map[string]string{
		"unknown key":     `{"version":1,"source":{},"nodes":[{"tag":"et_pb_section"}],"extra":1}`,
		"bad version":     `{"version":2,"source":{},"nodes":[{"tag":"et_pb_section"}]}`,
		"no nodes":        `{"version":1,"source":{},"nodes":[]}`,
		"unknown slot":    `{"version":1,"source":{},"nodes":[{"tag":"et_pb_x","attrs":[["a","1"]],"slots":{"a":"nope"}}]}`,
		"missing attr":    `{"version":1,"source":{},"nodes":[{"tag":"et_pb_x","slots":{"a":"title"}}]}`,
		"director scope":  `{"version":1,"source":{},"nodes":[{"tag":"et_pb_x","attrs":[["a","1"]],"slots":{"a":"director.name"}}]}`,
		"bad placeholder": `{"version":1,"source":{},"nodes":[{"tag":"et_pb_text","children":[{"content":"{{nope}}"}]}]}`,
		"unknown ref":     `{"version":1,"source":{},"nodes":[{"tag":"et_pb_x","attrs":[["a","1"]],"refs":{"a":"no.such"}}]}`,
		"bad repeat":      `{"version":1,"source":{},"nodes":[{"tag":"et_pb_row","repeat":"films"}]}`,
		"bad attr":        `{"version":1,"source":{},"nodes":[{"tag":"et_pb_x","attrs":[["a","b","c"]]}]}`,
	}
	known := func(p string) bool { return p == "header.title_text_color" }
	for name, in := range cases {
		if _, err := DecodeLayout([]byte(in), known); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	ok := `{"version":1,"source":{},"nodes":[{"tag":"et_pb_row","repeat":"directors","children":[{"tag":"et_pb_text","children":[{"content":"<h4>{{director.name}}</h4>"}]}]}]}`
	if _, err := DecodeLayout([]byte(ok), known); err != nil {
		t.Errorf("valid layout rejected: %v", err)
	}
}

const minimalPage = `[et_pb_section fullwidth="on"][et_pb_fullwidth_header title="Film" subhead="X · 1 · 2" title_text_color="#111"][/et_pb_fullwidth_header][/et_pb_section]` +
	`[et_pb_section fullwidth="on"][et_pb_fullwidth_menu menu_id="9"][/et_pb_fullwidth_menu][/et_pb_section]` +
	`[et_pb_section background_color="#222"][et_pb_row][et_pb_column][et_pb_text header_4_text_color="#333"]<h4>FICHA TÉCNICA:</h4><p>c</p>[/et_pb_text][/et_pb_column][et_pb_column][et_pb_text]<h4>SINOPSIS:</h4><p>Synopsis here</p>[/et_pb_text][/et_pb_column][/et_pb_row]` +
	`[et_pb_row][et_pb_column][et_pb_image src="a.jpg" alt="Ann"][/et_pb_image][/et_pb_column][et_pb_column][et_pb_text]<h4>Ann</h4><p>Bio A</p>[/et_pb_text][/et_pb_column][/et_pb_row]` +
	`[et_pb_row][et_pb_column][et_pb_image src="b.jpg" alt="Bob"][/et_pb_image][/et_pb_column][et_pb_column][et_pb_text]<h4>Bob</h4><p>Bio B</p>[/et_pb_text][/et_pb_column][/et_pb_row][/et_pb_section]` +
	`[et_pb_section global_module="5"][et_pb_row][et_pb_column][et_pb_text]<p>static</p>[/et_pb_text][/et_pb_column][/et_pb_row][/et_pb_section]`

func TestImportRemovesExtraDirectorRows(t *testing.T) {
	res, err := importString(t, minimalPage, ImportOptions{})
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Report)
	}
	if got := len(Find(res.Layout.Nodes, "et_pb_image")); got != 1 {
		t.Errorf("want 1 director row template, got %d", got)
	}
	out, err := res.Layout.Render(FilmData{Directors: []Director{{Name: "Z"}}}, mapResolver(res.Values))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Bob") || strings.Contains(out, "Ann") {
		t.Errorf("sample director data leaked: %s", out)
	}
}

func TestImportMissingRoleFails(t *testing.T) {
	page := strings.SplitN(minimalPage, `[et_pb_section fullwidth="on"][et_pb_fullwidth_menu`, 2)[0]
	res, err := importString(t, page, ImportOptions{})
	if err == nil || !strings.Contains(err.Error(), "section menu") {
		t.Fatalf("want missing-menu error, got %v", err)
	}
	if res == nil || len(res.Report.Missing) == 0 {
		t.Error("report should list what is missing")
	}
	if _, err := importString(t, page, ImportOptions{AllowPartial: true}); err != nil {
		t.Errorf("-allow-partial should accept it: %v", err)
	}
}

func TestImportLabelsWinOverPatterns(t *testing.T) {
	// xc:static keeps a row that looks like a director row as static
	// content; the next matching row becomes the director template.
	page := strings.Replace(minimalPage,
		`[et_pb_row][et_pb_column][et_pb_image src="a.jpg" alt="Ann"][/et_pb_image][/et_pb_column][et_pb_column][et_pb_text]<h4>Ann</h4><p>Bio A</p>[/et_pb_text][/et_pb_column][/et_pb_row]`,
		`[et_pb_row admin_label="xc:static"][et_pb_column][et_pb_image src="a.jpg" alt="Logo"][/et_pb_image][/et_pb_column][et_pb_column][et_pb_text]<h4>Partners</h4><p>Static text</p>[/et_pb_text][/et_pb_column][/et_pb_row]`, 1)
	res, err := importString(t, page, ImportOptions{})
	if err != nil {
		t.Fatalf("%v\n%s", err, res.Report)
	}
	out, err := res.Layout.Render(FilmData{Directors: []Director{{Name: "Z", Bio: "zz"}}}, mapResolver(res.Values))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Partners") || !strings.Contains(out, "<h4>Z</h4>") || strings.Contains(out, "Bob") {
		t.Errorf("xc:static row should stay, Bob's row should be the director template:\n%s", out)
	}

	labelled := strings.Replace(minimalPage, `[et_pb_section global_module="5"]`, `[et_pb_section admin_label="xc:footer"]`, 1)
	res, err = importString(t, labelled, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Report.Findings {
		if f.Kind == "role" && f.Name == RoleFooter && f.Method != MethodLabel {
			t.Errorf("footer method = %s, want label", f.Method)
		}
	}
}

func TestImportWarnsAboutLeakedFilmData(t *testing.T) {
	page := strings.Replace(minimalPage, `<p>static</p>`, `<p>Thanks to Film crew</p>`, 1)
	res, err := importString(t, page, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Report.Warnings {
		found = found || strings.Contains(w, `film data "Film"`)
	}
	if !found {
		t.Errorf("no leak warning: %v", res.Report.Warnings)
	}
}

func TestDynamicPostID(t *testing.T) {
	if got := dynamicPostID("@ET-DC@eyJkeW5hbWljIjp0cnVlLCJjb250ZW50IjoicG9zdF9saW5rX3VybF9wYWdlIiwic2V0dGluZ3MiOnsicG9zdF9pZCI6IjEyOTYzIn19@"); got != "12963" {
		t.Errorf("post id = %q", got)
	}
	if dynamicPostID("https://example.com") != "" {
		t.Error("plain URL is not dynamic content")
	}
}
