package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"excentrico-tools-go/internal/divi"
)

const sample2027 = "../divi/testdata/samples/film_sample_2027.json"

// TestRefPathsAreTemplatePaths keeps the importer's ref tables and the
// TemplateData path table in sync: every bound ref exists and every
// template field is bound somewhere.
func TestRefPathsAreTemplatePaths(t *testing.T) {
	refs := divi.RefPaths()
	if !reflect.DeepEqual(refs, TemplatePaths()) {
		t.Errorf("importer refs and template paths differ:\nrefs:  %v\npaths: %v", refs, TemplatePaths())
	}
}

// TestLayoutFiles_LoadAndRender guarantees every shipped
// templates/<year>.layout.json loads strictly together with its template and
// renders a film without leftover placeholders.
func TestLayoutFiles_LoadAndRender(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "templates", "*.layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			layout, err := LoadLayout(f)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadTemplateData(strings.TrimSuffix(f, ".layout.json") + ".json")
			if err != nil {
				t.Fatal(err)
			}
			s := &DiviTemplateService{Layout: layout}
			out, err := s.GenerateDiviShortcodes(goldenFilm(), "2027", cfg)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out, "{{") {
				t.Errorf("rendered page has leftover placeholders")
			}
			nodes, warnings := divi.Parse(out)
			if len(warnings) > 0 {
				t.Errorf("rendered page does not parse cleanly: %v", warnings)
			}
			if got := len(divi.Find(nodes, "et_pb_image")); got < len(goldenFilm().Directors) {
				t.Errorf("want one director image per director, got %d images", got)
			}
			for _, want := range []string{`Las &#34;Chicas&#34; &amp; el Mar`, "María José Ríos", "Alex Ray", "101,102,103", "convocatoria 2027"} {
				if !strings.Contains(out, want) {
					t.Errorf("rendered page lacks %q", want)
				}
			}
		})
	}
}

// TestImportDivi_Sample2027 checks that importing the 2027 sample gives the
// shipped templates/2027.json.
func TestImportDivi_Sample2027(t *testing.T) {
	f, err := os.Open(sample2027)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	res, err := ImportDivi(f, DiviImportOptions{SourceFile: "sample.json"})
	if err != nil {
		t.Fatal(err)
	}
	want := loadTemplateFixture(t, "2027")
	if res.Template != want {
		t.Errorf("imported template differs from templates/2027.json:\ngot  %+v\nwant %+v", res.Template, want)
	}
	if len(res.Report.Missing) > 0 {
		t.Errorf("missing parts: %v", res.Report.Missing)
	}

	// The layout must not carry the sample film's data (names, texts,
	// image URLs): film values are only stored as {{slot}} placeholders.
	encoded, err := res.Layout.Encode()
	if err != nil {
		t.Fatal(err)
	}
	for slot, v := range res.Samples {
		v = strings.TrimSpace(v)
		if v != "" && strings.Contains(string(encoded), v) {
			t.Errorf("layout contains the sample value of slot %q: %q", slot, v)
		}
	}
	for _, v := range []string{"Película de Ejemplo", "Directora Ejemplo", "directora ejemplo", "example.com"} {
		if strings.Contains(string(encoded), v) {
			t.Errorf("layout contains sample film data %q", v)
		}
	}
}

// envelope wraps shortcodes in an et_builder export, like Divi's
// Portability export of one page.
func envelope(t *testing.T, shortcodes string) *strings.Reader {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"context": "et_builder",
		"data":    map[string]string{"1": shortcodes},
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.NewReader(string(b))
}

// TestImportDivi_GoldenBackwardCompat imports the built-in renderer's own
// output and checks that rendering through the imported layout reproduces
// it (AST-equal), for both golden films, and that the extracted values equal
// templates/2026.json.
func TestImportDivi_GoldenBackwardCompat(t *testing.T) {
	cfg := loadTemplateFixture(t, "2026")
	golden, err := os.ReadFile(filepath.Join("testdata", "golden_2026.txt"))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ImportDivi(envelope(t, string(golden)), DiviImportOptions{})
	if err != nil {
		if res != nil {
			t.Log(res.Report.String())
		}
		t.Fatal(err)
	}
	if res.Template != cfg {
		t.Errorf("imported template differs from templates/2026.json:\ngot  %+v\nwant %+v", res.Template, cfg)
	}

	s := &DiviTemplateService{Layout: res.Layout}
	for _, tc := range []struct {
		golden string
		film   *DiviFilmTemplate
	}{
		{"golden_2026.txt", goldenFilm()},
		{"golden_2026_other_credits.txt", goldenFilmOtherCredits()},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", tc.golden))
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.GenerateDiviShortcodes(tc.film, "2026", cfg)
			if err != nil {
				t.Fatal(err)
			}
			a, _ := divi.Parse(got)
			b, _ := divi.Parse(string(want))
			if d := divi.Diff(divi.Normalize(a), divi.Normalize(b)); d != "" {
				t.Errorf("layout render differs from %s:\n%s", tc.golden, d)
			}
		})
	}
}

// TestSaveDiviTemplate_LayoutPresets checks that divi_template.json carries
// the imported layout's presets and global colours.
func TestSaveDiviTemplate_LayoutPresets(t *testing.T) {
	layout := &divi.Layout{
		Presets:      json.RawMessage(`{"et_pb_row":{"default":"x"}}`),
		GlobalColors: json.RawMessage(`[["gcid-primary-color",{"color":"#69203b","active":"yes"}]]`),
	}
	s := &DiviTemplateService{Layout: layout}
	dir := t.TempDir()
	if err := s.SaveDiviTemplateToFile(t.Context(), "[et_pb_section][/et_pb_section]", NewMediaCache(nil), nil, dir, 7); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "divi_template.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"default": "x"`, `"#69203b"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("divi_template.json lacks %s", want)
		}
	}
}
