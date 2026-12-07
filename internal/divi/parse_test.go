package divi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleFile = "testdata/samples/film_sample_2027.json"

func readSample(t *testing.T) Entry {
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
	e, err := exp.Entry("")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func readGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "services", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseBasics(t *testing.T) {
	nodes, warnings := Parse(`[et_pb_section a="1" b='x]y'][et_pb_row][et_pb_text]<p>Hi [b]</p>[/et_pb_text][/et_pb_row][/et_pb_section]`)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if len(nodes) != 1 || nodes[0].Tag != "et_pb_section" {
		t.Fatalf("got %+v", nodes)
	}
	if got := nodes[0].AttrValue("b"); got != "x]y" {
		t.Errorf("quoted ] in attribute: got %q", got)
	}
	text := Find(nodes, "et_pb_text")[0]
	if got := text.TextContent(); got != "<p>Hi [b]</p>" {
		t.Errorf("text content = %q", got)
	}
}

func TestParseDynamicContentToken(t *testing.T) {
	src := `[et_pb_button button_url="@ET-DC@eyJkeW5hbWljIjp0cnVlfQ==@" _dynamic_attributes="button_url"][/et_pb_button]`
	nodes, _ := Parse(src)
	if got := nodes[0].AttrValue("button_url"); got != "@ET-DC@eyJkeW5hbWljIjp0cnVlfQ==@" {
		t.Errorf("button_url = %q", got)
	}
	if Serialize(nodes) != src {
		t.Errorf("round trip changed the markup:\n%s", Serialize(nodes))
	}
}

func TestParseBareAndSelfClosing(t *testing.T) {
	nodes, _ := Parse(`[et_pb_divider flag /][et_pb_x k=v]`)
	if !nodes[0].SelfClosing || !nodes[0].Attrs[0].Bare {
		t.Errorf("bare/self-closing not parsed: %+v", nodes[0])
	}
	if !nodes[1].SelfClosing || nodes[1].AttrValue("k") != "v" {
		t.Errorf("unclosed tag not self-closing: %+v", nodes[1])
	}
}

func TestParseUnclosedTagLiftsChildren(t *testing.T) {
	nodes, warnings := Parse(`[et_pb_row][et_pb_column][et_pb_image src="a"][et_pb_text]x[/et_pb_text][/et_pb_column][/et_pb_row]`)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "et_pb_image") {
		t.Fatalf("warnings = %v", warnings)
	}
	col := nodes[0].Children[0]
	if len(col.Children) != 2 || !col.Children[0].SelfClosing || col.Children[1].Tag != "et_pb_text" {
		t.Errorf("column children = %+v", col.Children)
	}
}

func TestParseStrayTextAndOrphanClose(t *testing.T) {
	nodes, warnings := Parse("[et_pb_row]\\\n[et_pb_column][/et_pb_column][/et_pb_row][/et_pb_text]")
	if len(warnings) != 2 {
		t.Fatalf("want 2 warnings, got %v", warnings)
	}
	if got := Serialize(nodes); got != "[et_pb_row]\\\n[et_pb_column][/et_pb_column][/et_pb_row][/et_pb_text]" {
		t.Errorf("stray text not preserved: %q", got)
	}
}

func TestParseIgnoresOtherShortcodes(t *testing.T) {
	nodes, _ := Parse(`[et_pb_text][contact-form-7 id="1"][/et_pb_text]`)
	if got := nodes[0].TextContent(); got != `[contact-form-7 id="1"]` {
		t.Errorf("non-Divi shortcode should stay text, got %q", got)
	}
}

// TestRoundTrip checks parse(serialize(parse(x))) == parse(x) on the real
// sample and the golden outputs, and that serialising the sample is exact.
func TestRoundTrip(t *testing.T) {
	sample := readSample(t).Content
	cases := map[string]string{
		"sample":             sample,
		"golden":             readGolden(t, "golden_2026.txt"),
		"golden_other_creds": readGolden(t, "golden_2026_other_credits.txt"),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			first, _ := Parse(src)
			out := Serialize(first)
			// The real export must survive byte for byte; the golden files
			// have irregular spacing between attributes, which is normalised.
			if name == "sample" && out != src {
				t.Errorf("serialize(parse(x)) != x")
			}
			second, _ := Parse(out)
			if d := Diff(first, second); d != "" {
				t.Errorf("round trip differs: %s", d)
			}
		})
	}
}

func TestSampleStructure(t *testing.T) {
	nodes, warnings := Parse(readSample(t).Content)
	if len(warnings) != 0 {
		t.Errorf("sample should parse cleanly, got %v", warnings)
	}
	if len(nodes) != 4 {
		t.Fatalf("want 4 sections, got %d", len(nodes))
	}
	for tag, want := range map[string]int{
		"et_pb_section": 4, "et_pb_text": 5, "et_pb_button": 2, "et_pb_gallery": 1,
		"et_pb_social_media_follow_network": 3, "et_pb_fullwidth_menu": 1,
	} {
		if got := len(Find(nodes, tag)); got != want {
			t.Errorf("%s: got %d, want %d", tag, got, want)
		}
	}
}

func TestDiffReportsFirstDifference(t *testing.T) {
	a, _ := Parse(`[et_pb_section k="1"]  [et_pb_text] hi [/et_pb_text][/et_pb_section]`)
	b, _ := Parse("[et_pb_section k=\"1\"]\n[et_pb_text]hi[/et_pb_text]\n[/et_pb_section]")
	if d := Diff(a, b); d != "" {
		t.Errorf("whitespace should not matter: %s", d)
	}
	c, _ := Parse(`[et_pb_section k="2"][et_pb_text]hi[/et_pb_text][/et_pb_section]`)
	if d := Diff(a, c); !strings.Contains(d, `k="1"`) {
		t.Errorf("diff = %q", d)
	}
}
