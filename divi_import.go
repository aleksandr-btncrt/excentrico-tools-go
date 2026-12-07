package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"excentrico-tools-go/internal/app"
	"excentrico-tools-go/internal/divi"
	"excentrico-tools-go/internal/logger"
	"excentrico-tools-go/internal/services"
)

// DiviImportOptions are the import-divi flags.
type DiviImportOptions struct {
	File         string // -divi-film
	Entry        string // -divi-entry
	AllowPartial bool   // -allow-partial
	Force        bool   // -force
}

// runImportDivi imports a Divi export of one film page into
// templates/<year>.json and templates/<year>.layout.json (or -template /
// -layout). It prints the detection report, never overwrites without -force
// and writes nothing with -dry-run.
func runImportDivi(runtime *RuntimeOptions, l *logger.Logger) error {
	opts := runtime.Import
	if opts.File == "" && !runtime.NonInteractive {
		opts.File = promptString("Divi export file (Portability JSON of a film page)")
	}
	if opts.File == "" {
		return errors.New("import-divi needs the Divi export: pass -divi-film <path>")
	}
	if runtime.Year == "" && runtime.TemplatePath == "" && !runtime.NonInteractive {
		runtime.Year = promptString("Edition year (writes templates/<year>.json)")
	}
	templateFile, err := templatePath(runtime.TemplatePath, runtime.Year)
	if err != nil {
		return err
	}
	layoutFile := runtime.LayoutPath
	if layoutFile == "" {
		layoutFile = services.LayoutPath(templateFile)
	}

	op := l.StartOperation("import_divi").Important()
	op.WithContext("divi_file", opts.File)
	op.WithContext("template_path", templateFile)
	op.WithContext("layout_path", layoutFile)
	op.WithContext("dry_run", runtime.DryRun)

	f, err := os.Open(opts.File)
	if err != nil {
		op.Fail("Failed to open the Divi export", err)
		return fmt.Errorf("open Divi export: %w", err)
	}
	defer func() { _ = f.Close() }()

	res, err := services.ImportDivi(f, services.DiviImportOptions{
		SourceFile:   filepath.Base(opts.File),
		Entry:        opts.Entry,
		AllowPartial: opts.AllowPartial,
	})
	if res != nil && res.Report != nil {
		fmt.Println(res.Report.String())
		op.WithContext("warnings", len(res.Report.Warnings))
		op.WithContext("missing", len(res.Report.Missing))
	}
	if err != nil {
		op.Fail("Divi import failed", err)
		return fmt.Errorf("import %s: %w", opts.File, err)
	}

	templateJSON, err := services.EncodeTemplateData(res.Template)
	if err != nil {
		return fmt.Errorf("encode template: %w", err)
	}
	layoutJSON, err := res.Layout.Encode()
	if err != nil {
		return fmt.Errorf("encode layout: %w", err)
	}

	if !opts.Force {
		var existing []string
		for _, p := range []string{templateFile, layoutFile} {
			if _, err := os.Stat(p); err == nil {
				existing = append(existing, p)
			}
		}
		if len(existing) > 0 {
			err := fmt.Errorf("%s already exist(s); pass -force to overwrite", strings.Join(existing, ", "))
			op.Fail("Refusing to overwrite", err)
			return err
		}
	}

	if runtime.DryRun {
		l.Progress("Dry run: would write %s (%d bytes) and %s (%d bytes)", templateFile, len(templateJSON), layoutFile, len(layoutJSON))
		op.Complete("Dry run: nothing written")
		return nil
	}

	for _, out := range []struct {
		path string
		data []byte
	}{{templateFile, templateJSON}, {layoutFile, layoutJSON}} {
		if err := writeFileAtomic(out.path, out.data); err != nil {
			op.Fail("Failed to write output", err)
			return err
		}
		l.Progress("Wrote %s", out.path)
	}
	op.Complete(fmt.Sprintf("Imported %s into %s and %s", opts.File, templateFile, layoutFile))
	return nil
}

// writeFileAtomic writes data to a temporary file in the target directory
// and renames it into place, so a failed write never leaves half a file.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// checkTemplateFiles validates the template file and, when there is one,
// its layout: strict decoding, every ref names a template field, and a
// render with placeholder film data succeeds.
func checkTemplateFiles(runtime *RuntimeOptions) []app.CheckResult {
	templateFile, err := templatePath(runtime.TemplatePath, runtime.Year)
	if err != nil {
		return []app.CheckResult{{Name: "Template", Err: err}}
	}
	cfg, err := services.LoadTemplateData(templateFile)
	results := []app.CheckResult{{Name: "Template", Detail: templateFile, Err: err}}

	layoutFile, err := layoutPath(runtime.LayoutPath, templateFile)
	switch {
	case err != nil:
		return append(results, app.CheckResult{Name: "Layout", Err: err})
	case layoutFile == "":
		return append(results, app.CheckResult{Name: "Layout", Detail: "none (built-in page layout)"})
	}
	layout, err := services.LoadLayout(layoutFile)
	if err == nil && results[0].Err == nil {
		_, err = layout.Render(checkFilmData(), cfg.Lookup)
	}
	detail := layoutFile
	if layout != nil {
		detail = fmt.Sprintf("%s (%d refs, from %s)", layoutFile, len(layout.Refs()), layout.Source.File)
	}
	return append(results, app.CheckResult{Name: "Layout", Detail: detail, Err: err})
}

// checkParagraph is placeholder HTML for the -check render.
const checkParagraph = "<p>check</p>"

// checkFilmData is placeholder film data for the -check render, with two
// directors so the director repeat is exercised.
func checkFilmData() divi.FilmData {
	return divi.FilmData{
		Title:        "Check",
		Subhead:      "País · 2027 · 1´0",
		ButtonText:   "convocatoria",
		CreditsHTML:  checkParagraph,
		Synopsis:     "synopsis",
		ContentNotes: "notes",
		GalleryIDs:   "1,2",
		Directors:    []divi.Director{{Name: "A", Bio: "bio"}, {Name: "B", Bio: "bio"}},
	}
}
