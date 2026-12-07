package divi

import (
	"strings"
	"testing"
)

func TestReadExportBuilder(t *testing.T) {
	e := readSample(t)
	if e.Key != "1000" || !strings.HasPrefix(e.Content, "[et_pb_section") {
		t.Errorf("entry = %q %q", e.Key, e.Content[:20])
	}
}

func TestReadExportLayouts(t *testing.T) {
	exp, err := ReadExport(strings.NewReader(`{"context":"et_builder_layouts","data":{"7":{"post_title":"Film","post_content":"[et_pb_section][/et_pb_section]"},"3":{"post_title":"Other","post_content":""}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exp.Entry(""); err == nil || !strings.Contains(err.Error(), "3 (Other), 7 (Film)") {
		t.Errorf("ambiguous entry error = %v", err)
	}
	e, err := exp.Entry("7")
	if err != nil || e.Title != "Film" || e.Content != "[et_pb_section][/et_pb_section]" {
		t.Errorf("entry 7 = %+v, %v", e, err)
	}
	if _, err := exp.Entry("9"); err == nil {
		t.Error("unknown key should fail")
	}
}

func TestReadExportRejects(t *testing.T) {
	for name, in := range map[string]string{
		"theme builder": `{"context":"et_theme_builder","templates":[]}`,
		"no context":    `{"data":{}}`,
		"unknown":       `{"context":"something","data":{"1":""}}`,
		"empty":         `{"context":"et_builder","data":{}}`,
		"bad json":      `{`,
	} {
		if _, err := ReadExport(strings.NewReader(in)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
