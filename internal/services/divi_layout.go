package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"excentrico-tools-go/internal/divi"
)

// LayoutPath returns the layout file that belongs to a template file:
// templates/2027.json → templates/2027.layout.json.
func LayoutPath(templatePath string) string {
	return strings.TrimSuffix(templatePath, ".json") + ".layout.json"
}

// LoadLayout reads and validates a layout file; every ref must name a
// TemplateData field.
func LoadLayout(path string) (*divi.Layout, error) {
	return divi.ReadLayout(path, IsTemplatePath)
}

// EncodeTemplateData returns t as indented JSON in the templates/<year>.json
// format.
func EncodeTemplateData(t TemplateData) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(t); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DiviImport is the outcome of ImportDivi: the values file and the layout
// for one edition, plus the detection report.
type DiviImport struct {
	Template TemplateData
	Layout   *divi.Layout
	Report   *divi.Report
	// Samples maps each bound slot to the value on the exported page.
	Samples map[string]string
}

// DiviImportOptions selects the page and controls strictness.
type DiviImportOptions struct {
	SourceFile   string
	Entry        string // page key; empty when the export holds one page
	AllowPartial bool
}

// ImportDivi reads a Divi Portability export and builds templates/<year>.json
// values and the templates/<year>.layout.json tree from one of its pages.
// On a detection failure the report is still returned with the error.
func ImportDivi(r io.Reader, opts DiviImportOptions) (*DiviImport, error) {
	exp, err := divi.ReadExport(r)
	if err != nil {
		return nil, err
	}
	entry, err := exp.Entry(opts.Entry)
	if err != nil {
		return nil, err
	}
	res, err := divi.Import(exp, entry, divi.ImportOptions{SourceFile: opts.SourceFile, AllowPartial: opts.AllowPartial})
	if res == nil {
		return nil, err
	}
	out := &DiviImport{Layout: res.Layout, Report: res.Report, Samples: res.Samples}
	if err != nil {
		return out, err
	}
	if err := res.Layout.Validate(IsTemplatePath); err != nil {
		return out, fmt.Errorf("generated layout references unknown template fields (importer bug): %w", err)
	}
	t, err := TemplateDataFromValues(res.Values)
	if err != nil {
		return out, fmt.Errorf("template values from the export: %w", err)
	}
	out.Template = t
	return out, nil
}
