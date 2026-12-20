package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	gdrive "google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"

	"excentrico-tools-go/internal/drive"
	"excentrico-tools-go/internal/sheet"
	"excentrico-tools-go/internal/utils"
)

const (
	folderMimeType = "application/vnd.google-apps.folder"
	// folderCheckWorkers bounds the concurrent Drive calls of -check.
	folderCheckWorkers = 8
)

// CheckOptions selects the films whose Drive folders -check verifies.
type CheckOptions struct {
	// Year keeps the rows of edition edition_prefix + Year.
	Year string
	// Film keeps the row whose TÍTULO ORIGINAL matches (case-insensitive).
	Film string
}

// CheckResult is one line of the -check report. Warn marks a problem that
// does not block processing (it is not counted as a failure).
type CheckResult struct {
	Name   string
	Detail string
	Err    error
	Warn   bool
}

// FolderReport is the -check outcome for one film's ENLACES Drive folder.
type FolderReport struct {
	// Row is the 1-based spreadsheet row (the header is row 1).
	Row   int
	Title string
	URL   string
	// FolderName is the Drive folder name, once it could be read.
	FolderName string
	// Images counts the usable images per allowed subfolder (as named in
	// Drive); Ignored counts images outside those subfolders.
	Images  map[string]int
	Ignored int
	// Err is a problem that prevents the film's images from being processed.
	Err error
	// Warnings are problems that do not stop processing.
	Warnings []string
}

// ImageCount is the number of usable images.
func (r FolderReport) ImageCount() int {
	n := 0
	for _, c := range r.Images {
		n += c
	}
	return n
}

// Detail describes the folder contents, e.g.
// `"Film (2027)": 9 images (Dir 1, Featured Image 1, Stills 7)`.
func (r FolderReport) Detail() string {
	if r.FolderName == "" {
		return ""
	}
	names := make([]string, 0, len(r.Images))
	for name := range r.Images {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s %d", name, r.Images[name]))
	}
	detail := fmt.Sprintf("%q: %d images", r.FolderName, r.ImageCount())
	if len(parts) > 0 {
		detail += " (" + strings.Join(parts, ", ") + ")"
	}
	return detail
}

// CheckReport is the full -check outcome.
type CheckReport struct {
	Results []CheckResult
	// Folders holds one entry per selected film, in sheet order.
	Folders []FolderReport
	// FoldersChecked is false when the folder verification did not run
	// (no -year/-film, or the sheet could not be read).
	FoldersChecked bool
	// FoldersSkipped says why the folders were not checked.
	FoldersSkipped string
	// Edition is the EDICIÓN value the films were selected by ("" = all).
	Edition string
}

// Failed counts the failed checks, folder errors included.
func (r *CheckReport) Failed() int {
	n := 0
	for _, res := range r.Results {
		if res.Err != nil && !res.Warn {
			n++
		}
	}
	for _, f := range r.Folders {
		if f.Err != nil {
			n++
		}
	}
	return n
}

// folderClient is the Drive surface the folder check needs
// (*services.GoogleDriveService in production).
type folderClient interface {
	GetFileMetadata(ctx context.Context, fileID string) (*gdrive.File, error)
	ListFiles(ctx context.Context, folderID string) ([]*gdrive.File, error)
}

// Check verifies, without writing anything:
//   - WordPress authentication and Turso connectivity;
//   - sheet readiness: the spreadsheet is reachable by the service account,
//     the configured tab exists, the required columns are in the header row
//     and there are rows for the selected edition/film;
//   - with -year or -film, every selected film's ENLACES Drive folder:
//     reachable, a folder, and holding images in the allowed subfolders.
//
// Every problem is recorded in the report; nothing stops the check early
// except an unreadable sheet (the folder list comes from it).
func (a *App) Check(ctx context.Context, opts CheckOptions) *CheckReport {
	report := &CheckReport{}
	add := func(r CheckResult) { report.Results = append(report.Results, r) }

	user, err := a.wordpressService.TestConnection(ctx)
	add(CheckResult{Name: "WordPress", Detail: "authenticated as " + user, Err: err})

	err = a.tursoService.Ping(ctx)
	add(CheckResult{Name: "Turso", Detail: "connected", Err: err})

	films, rows, ok := a.checkSheet(ctx, opts, report)
	if !ok {
		report.FoldersSkipped = "the sheet could not be read, fix the sheet checks first"
		return report
	}

	if opts.Year == "" && opts.Film == "" {
		report.FoldersSkipped = "pass -year or -film to verify the films' Drive folders"
		add(CheckResult{Name: "Movie folders", Warn: true, Err: errors.New("skipped: " + report.FoldersSkipped)})
		return report
	}
	report.FoldersChecked = true
	report.Folders = checkFolders(ctx, a.driveService, a.driveService.ClientEmail(), films, rows)
	return report
}

// checkSheet runs the sheet readiness checks and returns the selected films
// with their spreadsheet row numbers. ok is false when the sheet could not
// be read.
func (a *App) checkSheet(ctx context.Context, opts CheckOptions, report *CheckReport) (films []*sheet.Film, rows map[*sheet.Film]int, ok bool) {
	add := func(r CheckResult) { report.Results = append(report.Results, r) }
	sheetOpts := a.sheetOptions()
	email := a.driveService.ClientEmail()
	id := a.config.GoogleSheetID

	// 1. The spreadsheet file is reachable (Drive tells "not shared" apart
	// from "wrong tab" much more clearly than the Sheets API).
	meta, err := a.driveService.GetFileMetadata(ctx, id)
	if err != nil {
		add(CheckResult{Name: "Google Sheet", Err: googleHint(err, "spreadsheet "+id, email)})
	} else {
		kind := "Google Sheets"
		if meta.MimeType == xlsxMime {
			kind = "Excel .xlsx"
		}
		add(CheckResult{Name: "Google Sheet", Detail: fmt.Sprintf("%q (%s)", meta.Name, kind)})
	}

	// 2. The configured tab exists.
	tabs, err := a.sheetsService.SheetTabs(ctx, id)
	if err != nil {
		add(CheckResult{Name: "Sheet tab", Err: googleHint(err, "spreadsheet "+id, email)})
		return nil, nil, false
	}
	if tabErr := checkTab(sheetOpts.Tab, tabs); tabErr != nil {
		add(CheckResult{Name: "Sheet tab", Err: tabErr})
		return nil, nil, false
	}
	add(CheckResult{Name: "Sheet tab", Detail: fmt.Sprintf("%q (%d tabs)", sheetOpts.Tab, len(tabs))})

	// 3. Header row has the required columns.
	data, err := a.sheetsService.ReadRange(ctx, id, sheetOpts.DataRange())
	if err != nil {
		add(CheckResult{Name: "Sheet header", Err: googleHint(err, "spreadsheet "+id, email)})
		return nil, nil, false
	}
	if len(data) == 0 {
		add(CheckResult{Name: "Sheet header", Err: fmt.Errorf("tab %q is empty", sheetOpts.Tab)})
		return nil, nil, false
	}
	headers := sheet.Headers(data[0])
	if missing := sheet.MissingColumns(headers); len(missing) > 0 {
		add(CheckResult{Name: "Sheet header", Err: fmt.Errorf("missing required column(s) %s in row 1 of %q", quoteAll(missing), sheetOpts.Tab)})
		return nil, nil, false
	}
	add(CheckResult{Name: "Sheet header", Detail: fmt.Sprintf("%d columns, required columns present", len(headers))})

	// 4. Rows for the selected edition/film.
	all := sheet.Films(data)
	rows = make(map[*sheet.Film]int, len(all))
	for i, f := range all {
		rows[f] = i + 2
	}
	films = sheetOpts.Select(all, opts.Year, opts.Film)
	if opts.Year != "" {
		report.Edition = sheetOpts.Edition(opts.Year)
	}
	add(rowsResult(all, films, opts, report.Edition))
	return films, rows, true
}

// xlsxMime mirrors services.xlsxMimeType.
const xlsxMime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// checkTab reports an error naming the available tabs when tab is missing.
func checkTab(tab string, tabs []string) error {
	for _, t := range tabs {
		if t == tab {
			return nil
		}
	}
	for _, t := range tabs {
		if strings.EqualFold(strings.TrimSpace(t), strings.TrimSpace(tab)) {
			return fmt.Errorf("tab %q not found; did you mean %q? Set \"sheet_tab\" in configuration.json", tab, t)
		}
	}
	return fmt.Errorf("tab %q not found (available: %s); set \"sheet_tab\" in configuration.json", tab, quoteAll(tabs))
}

// rowsResult summarises the data rows and the selection.
func rowsResult(all, selected []*sheet.Film, opts CheckOptions, edition string) CheckResult {
	r := CheckResult{Name: "Sheet rows"}
	if len(all) == 0 {
		r.Err = errors.New("no data rows below the header")
		return r
	}
	if opts.Year == "" && opts.Film == "" {
		r.Detail = fmt.Sprintf("%d data rows", len(all))
		return r
	}
	if len(selected) == 0 {
		r.Err = fmt.Errorf("no rows match edition %q film %q (EDICIÓN values in the sheet: %s)", edition, opts.Film, quoteAll(editions(all)))
		return r
	}
	untitled := 0
	for _, f := range selected {
		if !f.HasTitle() {
			untitled++
		}
	}
	r.Detail = fmt.Sprintf("%d data rows, %d selected", len(all), len(selected))
	if edition != "" {
		r.Detail += fmt.Sprintf(" for %q", edition)
	}
	if untitled > 0 {
		r.Warn = true
		r.Err = fmt.Errorf("%s; %d selected row(s) have no %s", r.Detail, untitled, sheet.ColTituloOriginal)
	}
	return r
}

// editions returns the distinct non-empty EDICIÓN values, sorted.
func editions(films []*sheet.Film) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range films {
		e := strings.TrimSpace(f.Edicion)
		if e != "" && !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	sort.Strings(out)
	return out
}

// checkFolders verifies the films' Drive folders concurrently, keeping the
// sheet order. Each error is kept on its film's report; none stops the rest.
func checkFolders(ctx context.Context, c folderClient, email string, films []*sheet.Film, rows map[*sheet.Film]int) []FolderReport {
	reports := make([]FolderReport, len(films))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < folderCheckWorkers && w < len(films); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				reports[i] = checkFolder(ctx, c, email, films[i], rows[films[i]])
			}
		}()
	}
	for i := range films {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return reports
}

// checkFolder verifies one film's ENLACES folder.
func checkFolder(ctx context.Context, c folderClient, email string, f *sheet.Film, row int) FolderReport {
	r := FolderReport{Row: row, Title: f.Title(), URL: strings.TrimSpace(f.Enlaces), Images: map[string]int{}}
	if r.URL == "" {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%s is empty: the page will be created without images", sheet.ColEnlaces))
		return r
	}
	id := utils.ExtractFileIDFromURL(r.URL)
	if id == "" {
		r.Err = fmt.Errorf("%s is not a Google Drive folder link: %q", sheet.ColEnlaces, r.URL)
		return r
	}
	meta, err := c.GetFileMetadata(ctx, id)
	if err != nil {
		r.Err = googleHint(err, "Drive folder", email)
		return r
	}
	if meta.MimeType != folderMimeType {
		r.Err = fmt.Errorf("%s points to a file (%q, %s), not a folder", sheet.ColEnlaces, meta.Name, meta.MimeType)
		return r
	}
	r.FolderName = meta.Name

	if err := walkFolder(ctx, c, id, "", &r); err != nil {
		r.Err = googleHint(err, "Drive folder", email)
		return r
	}
	if r.ImageCount() == 0 {
		msg := "no images in the Background / Featured Image / Stills / Dir subfolders"
		if r.Ignored > 0 {
			msg += fmt.Sprintf(" (%d image(s) elsewhere are ignored)", r.Ignored)
		}
		r.Warnings = append(r.Warnings, msg)
	}
	return r
}

// walkFolder counts the images under folderID by immediate parent folder,
// as drive.ProcessGoogleDriveFiles selects them. Unlike the processing
// walk it fails on an unreadable subfolder instead of skipping it.
func walkFolder(ctx context.Context, c folderClient, folderID, parentName string, r *FolderReport) error {
	items, err := c.ListFiles(ctx, folderID)
	if err != nil {
		if parentName != "" {
			return fmt.Errorf("subfolder %q: %w", parentName, err)
		}
		return err
	}
	for _, item := range items {
		switch {
		case item.MimeType == folderMimeType:
			if err := walkFolder(ctx, c, item.Id, item.Name, r); err != nil {
				return err
			}
		case utils.IsImageFile(item.MimeType):
			if drive.IsAllowedFolder(parentName) {
				r.Images[strings.TrimSpace(parentName)]++
			} else {
				r.Ignored++
			}
		}
	}
	return nil
}

// googleHint turns a Google API error into an actionable message: 403/404
// almost always mean the resource is not shared with the service account.
func googleHint(err error, what, email string) error {
	var gerr *googleapi.Error
	if !errors.As(err, &gerr) {
		return err
	}
	who := "the service account"
	if email != "" {
		who = email
	}
	msg := strings.ToLower(gerr.Message + " " + err.Error())
	switch {
	case strings.Contains(msg, "has not been used") || strings.Contains(msg, "service_disabled") || strings.Contains(msg, "is disabled"):
		return fmt.Errorf("%w\n      → the Google API is disabled for the credentials' project: enable the Google Sheets API and Google Drive API in the Google Cloud console", err)
	case gerr.Code == http.StatusNotFound:
		return fmt.Errorf("%s not found or not shared with %s (%w)\n      → check the link, then share it with %s (Viewer is enough)", what, who, err, who)
	case gerr.Code == http.StatusForbidden:
		return fmt.Errorf("%s is not shared with %s (%w)\n      → open it in Google Drive, click Share and add %s as Viewer", what, who, err, who)
	}
	return err
}

// quoteAll formats names as a comma-separated list of quoted strings.
func quoteAll(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(q, ", ")
}

// SummaryLines renders the end-of-check summary: totals, then every failed
// check and every film whose folder has an error or a warning, with the
// sheet row so it can be fixed.
func (r *CheckReport) SummaryLines() []string {
	var lines []string
	lines = append(lines, "", "Summary")

	var failedChecks, warnChecks []CheckResult
	for _, res := range r.Results {
		switch {
		case res.Err != nil && res.Warn:
			warnChecks = append(warnChecks, res)
		case res.Err != nil:
			failedChecks = append(failedChecks, res)
		}
	}

	var folderErrs, folderWarns []FolderReport
	okFolders := 0
	for _, f := range r.Folders {
		switch {
		case f.Err != nil:
			folderErrs = append(folderErrs, f)
		case len(f.Warnings) > 0:
			folderWarns = append(folderWarns, f)
		default:
			okFolders++
		}
	}

	lines = append(lines, fmt.Sprintf("  Checks:        %d ok, %d warning(s), %d failed", len(r.Results)-len(failedChecks)-len(warnChecks), len(warnChecks), len(failedChecks)))
	if r.FoldersChecked {
		scope := "all editions"
		if r.Edition != "" {
			scope = fmt.Sprintf("edition %q", r.Edition)
		}
		lines = append(lines, fmt.Sprintf("  Movie folders: %d film(s) for %s: %d ok, %d warning(s), %d error(s)", len(r.Folders), scope, okFolders, len(folderWarns), len(folderErrs)))
	} else {
		lines = append(lines, "  Movie folders: not checked ("+r.FoldersSkipped+")")
	}

	if len(failedChecks) > 0 {
		lines = append(lines, "", "  Failed checks:")
		for _, res := range failedChecks {
			lines = append(lines, fmt.Sprintf("    - %s: %v", res.Name, res.Err))
		}
	}
	if len(folderErrs) > 0 {
		lines = append(lines, "", fmt.Sprintf("  Movie folders with errors (%d) - their images cannot be processed:", len(folderErrs)))
		for _, f := range folderErrs {
			lines = append(lines, fmt.Sprintf("    - row %d %q: %v", f.Row, f.Title, f.Err))
			if f.URL != "" {
				lines = append(lines, fmt.Sprintf("      %s: %s", sheet.ColEnlaces, f.URL))
			}
		}
	}
	if len(warnChecks) > 0 || len(folderWarns) > 0 {
		lines = append(lines, "", "  Warnings:")
		for _, res := range warnChecks {
			lines = append(lines, fmt.Sprintf("    - %s: %v", res.Name, res.Err))
		}
		for _, f := range folderWarns {
			lines = append(lines, fmt.Sprintf("    - row %d %q: %s", f.Row, f.Title, strings.Join(f.Warnings, "; ")))
		}
	}
	if len(failedChecks) == 0 && len(folderErrs) == 0 {
		lines = append(lines, "", "  Ready to process.")
	}
	return lines
}

// folderLabel is the short per-film label of the folder lines, e.g.
// `row 7 "La Jetée"`.
func (f FolderReport) folderLabel() string {
	return fmt.Sprintf("row %d %q", f.Row, f.Title)
}

// FolderLine renders one film's folder line for the check output.
func (f FolderReport) FolderLine() string {
	switch {
	case f.Err != nil:
		return fmt.Sprintf("FAIL folder        %s: %s", f.folderLabel(), firstLine(f.Err.Error()))
	case len(f.Warnings) > 0:
		detail := f.Detail()
		if detail != "" {
			detail += "; "
		}
		return fmt.Sprintf("warn folder        %s: %s%s", f.folderLabel(), detail, strings.Join(f.Warnings, "; "))
	}
	return fmt.Sprintf("ok   folder        %s: %s", f.folderLabel(), f.Detail())
}

// firstLine returns s up to the first newline (hints follow on new lines
// and are printed in full in the summary).
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
