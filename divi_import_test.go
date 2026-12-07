package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"excentrico-tools-go/internal/logger"
)

const sampleExport = "internal/divi/testdata/samples/film_sample_2027.json"

func TestResolveAction(t *testing.T) {
	for in, want := range map[string]string{
		"1": actionConfiguration, "config": actionConfiguration,
		"2": actionProcess, " Process ": actionProcess, "process-movies": actionProcess,
		"3": actionImportDivi, "import": actionImportDivi, "IMPORT-DIVI": actionImportDivi,
	} {
		got, err := resolveAction(in)
		if err != nil || got != want {
			t.Errorf("resolveAction(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := resolveAction("4"); err == nil {
		t.Error("resolveAction(\"4\") should fail")
	}
}

func TestLayoutPath(t *testing.T) {
	dir := t.TempDir()
	tpl := filepath.Join(dir, "2027.json")
	if got, err := layoutPath("", tpl); err != nil || got != "" {
		t.Errorf("no layout file: got %q, %v; want \"\"", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2027.layout.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := layoutPath("", tpl); got != filepath.Join(dir, "2027.layout.json") {
		t.Errorf("auto-discovery: got %q", got)
	}
	if got, _ := layoutPath("x.layout.json", tpl); got != "x.layout.json" {
		t.Errorf("explicit -layout: got %q", got)
	}
}

func testLogger() *logger.Logger {
	return logger.NewWithWriters("test", &bytes.Buffer{}, &bytes.Buffer{})
}

// import-divi writes both files, writes nothing with -dry-run and never
// overwrites without -force.
func TestRunImportDivi(t *testing.T) {
	dir := t.TempDir()
	tpl := filepath.Join(dir, "2027.json")
	layout := filepath.Join(dir, "2027.layout.json")
	rt := func(dryRun, force bool) *RuntimeOptions {
		return &RuntimeOptions{
			TemplatePath:   tpl,
			NonInteractive: true,
			DryRun:         dryRun,
			Import:         DiviImportOptions{File: sampleExport, Force: force},
		}
	}

	if err := runImportDivi(rt(true, false), testLogger()); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if _, err := os.Stat(tpl); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote %s", tpl)
	}

	if err := runImportDivi(rt(false, false), testLogger()); err != nil {
		t.Fatalf("import: %v", err)
	}
	for _, p := range []string{tpl, layout} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s not written: %v", p, err)
		}
	}
	want, err := os.ReadFile(filepath.Join("templates", "2027.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(tpl); !bytes.Equal(got, want) {
		t.Errorf("imported template differs from templates/2027.json")
	}

	err = runImportDivi(rt(false, false), testLogger())
	if err == nil || !strings.Contains(err.Error(), "-force") {
		t.Errorf("second import without -force: err = %v, want a refusal", err)
	}
	if err := runImportDivi(rt(false, true), testLogger()); err != nil {
		t.Errorf("import with -force: %v", err)
	}

	checks := checkTemplateFiles(&RuntimeOptions{TemplatePath: tpl})
	for _, c := range checks {
		if c.Err != nil {
			t.Errorf("check %s: %v", c.Name, c.Err)
		}
	}
	if len(checks) != 2 {
		t.Errorf("checks = %+v, want template and layout", checks)
	}
}

func TestRunImportDivi_NeedsFile(t *testing.T) {
	err := runImportDivi(&RuntimeOptions{Year: "2027", NonInteractive: true}, testLogger())
	if err == nil || !strings.Contains(err.Error(), "-divi-film") {
		t.Errorf("err = %v, want a hint about -divi-film", err)
	}
}
