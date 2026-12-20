package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	gdrive "google.golang.org/api/drive/v3"
	"google.golang.org/api/googleapi"

	"excentrico-tools-go/internal/sheet"
)

// fakeDrive is an in-memory Drive: files by ID and folder children by ID.
type fakeDrive struct {
	files    map[string]*gdrive.File
	children map[string][]*gdrive.File
	listErr  map[string]error
}

func (d *fakeDrive) GetFileMetadata(_ context.Context, id string) (*gdrive.File, error) {
	if f, ok := d.files[id]; ok {
		return f, nil
	}
	return nil, fmt.Errorf("failed to get file metadata: %w", &googleapi.Error{Code: http.StatusNotFound, Message: "File not found: " + id})
}

func (d *fakeDrive) ListFiles(_ context.Context, id string) ([]*gdrive.File, error) {
	if err := d.listErr[id]; err != nil {
		return nil, err
	}
	return d.children[id], nil
}

func folder(id, name string) *gdrive.File {
	return &gdrive.File{Id: id, Name: name, MimeType: folderMimeType}
}

func img(name string) *gdrive.File {
	return &gdrive.File{Id: name, Name: name, MimeType: "image/jpeg"}
}

func newFakeDrive() *fakeDrive {
	return &fakeDrive{
		files: map[string]*gdrive.File{
			"good":   folder("good", "Good Film"),
			"empty":  folder("empty", "Empty Film"),
			"file":   {Id: "file", Name: "trailer.mp4", MimeType: "video/mp4"},
			"broken": folder("broken", "Broken Film"),
		},
		children: map[string][]*gdrive.File{
			"good":   {folder("g-st", "Stills"), folder("g-fi", "Featured Image"), folder("g-x", "Press"), img("poster.jpg")},
			"g-st":   {img("a.jpg"), img("b.jpg"), {Id: "doc", MimeType: "application/pdf"}},
			"g-fi":   {img("f.jpg")},
			"g-x":    {img("press.jpg")},
			"empty":  {img("loose.jpg")},
			"broken": {folder("b-st", "Stills")},
		},
		listErr: map[string]error{
			"b-st": fmt.Errorf("failed to list files: %w", &googleapi.Error{Code: http.StatusForbidden, Message: "The caller does not have permission"}),
		},
	}
}

func TestCheckFolder(t *testing.T) {
	d := newFakeDrive()
	ctx := context.Background()
	link := func(id string) string { return "https://drive.google.com/drive/folders/" + id + "?usp=sharing" }

	t.Run("ok", func(t *testing.T) {
		r := checkFolder(ctx, d, "sa@x.iam", &sheet.Film{TituloOriginal: "Good", Enlaces: link("good")}, 5)
		if r.Err != nil || len(r.Warnings) > 0 {
			t.Fatalf("err=%v warnings=%v", r.Err, r.Warnings)
		}
		if r.ImageCount() != 3 || r.Images["Stills"] != 2 || r.Images["Featured Image"] != 1 || r.Ignored != 2 {
			t.Errorf("images=%v ignored=%d", r.Images, r.Ignored)
		}
		if got := r.Detail(); got != `"Good Film": 3 images (Featured Image 1, Stills 2)` {
			t.Errorf("detail = %q", got)
		}
		if !strings.HasPrefix(r.FolderLine(), "ok   folder") {
			t.Errorf("line = %q", r.FolderLine())
		}
	})

	t.Run("no ENLACES is a warning", func(t *testing.T) {
		r := checkFolder(ctx, d, "", &sheet.Film{TituloOriginal: "X"}, 6)
		if r.Err != nil || len(r.Warnings) != 1 {
			t.Fatalf("err=%v warnings=%v", r.Err, r.Warnings)
		}
	})

	t.Run("no usable images is a warning", func(t *testing.T) {
		r := checkFolder(ctx, d, "", &sheet.Film{TituloOriginal: "X", Enlaces: link("empty")}, 7)
		if r.Err != nil || len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "1 image(s) elsewhere") {
			t.Fatalf("err=%v warnings=%v", r.Err, r.Warnings)
		}
	})

	errorCases := []struct {
		name, enlaces, want string
	}{
		{"not a drive link", "https://vimeo.com/123", "not a Google Drive folder link"},
		{"not shared", link("missing"), "share it with sa@x.iam"},
		{"a file, not a folder", "https://drive.google.com/file/d/file/view", "points to a file"},
		{"unreadable subfolder", link("broken"), `subfolder "Stills"`},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			r := checkFolder(ctx, d, "sa@x.iam", &sheet.Film{TituloOriginal: "X", Enlaces: tc.enlaces}, 8)
			if r.Err == nil || !strings.Contains(r.Err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", r.Err, tc.want)
			}
			if !strings.HasPrefix(r.FolderLine(), "FAIL folder") || strings.Contains(r.FolderLine(), "\n") {
				t.Errorf("line = %q", r.FolderLine())
			}
		})
	}
}

func TestCheckFolders_KeepsOrderAndCollectsErrors(t *testing.T) {
	d := newFakeDrive()
	var films []*sheet.Film
	rows := map[*sheet.Film]int{}
	for i, id := range []string{"good", "missing", "empty", "broken", "good", "good", "good", "good", "good", "missing"} {
		f := &sheet.Film{TituloOriginal: fmt.Sprintf("F%d", i), Enlaces: "https://drive.google.com/drive/folders/" + id}
		films = append(films, f)
		rows[f] = i + 2
	}
	reports := checkFolders(context.Background(), d, "sa@x.iam", films, rows)
	if len(reports) != len(films) {
		t.Fatalf("got %d reports", len(reports))
	}
	errs := 0
	for i, r := range reports {
		if r.Title != films[i].TituloOriginal || r.Row != i+2 {
			t.Errorf("report %d = %s row %d: order not kept", i, r.Title, r.Row)
		}
		if r.Err != nil {
			errs++
		}
	}
	if errs != 3 {
		t.Errorf("errors = %d, want 3 (2 missing + 1 broken)", errs)
	}
}

func TestGoogleHint(t *testing.T) {
	forbidden := fmt.Errorf("failed to read range: %w", &googleapi.Error{Code: 403, Message: "The caller does not have permission"})
	if got := googleHint(forbidden, "spreadsheet S", "sa@x.iam").Error(); !strings.Contains(got, "add sa@x.iam as Viewer") {
		t.Errorf("403 hint = %q", got)
	}
	disabled := &googleapi.Error{Code: 403, Message: "Google Sheets API has not been used in project 1 before or it is disabled"}
	if got := googleHint(disabled, "spreadsheet S", "sa@x.iam").Error(); !strings.Contains(got, "enable the Google Sheets API") {
		t.Errorf("disabled hint = %q", got)
	}
	plain := errors.New("boom")
	if googleHint(plain, "x", "y") != plain {
		t.Error("non-Google errors must be returned unchanged")
	}
}

func TestCheckTab(t *testing.T) {
	tabs := []string{"TODO", "Check List Programacion", "Otra"}
	if err := checkTab("TODO", tabs); err != nil {
		t.Errorf("exact match: %v", err)
	}
	if err := checkTab("CHECK LIST PROGRAMACION", tabs); err == nil || !strings.Contains(err.Error(), `did you mean "Check List Programacion"`) {
		t.Errorf("case mismatch: %v", err)
	}
	if err := checkTab("Nope", tabs); err == nil || !strings.Contains(err.Error(), `"Otra"`) {
		t.Errorf("missing: %v", err)
	}
}

func TestRowsResult(t *testing.T) {
	all := sheet.Films(sheetData())
	o := sheet.DefaultOptions()

	r := rowsResult(all, o.Select(all, "2027", ""), CheckOptions{Year: "2027"}, o.Edition("2027"))
	if r.Err == nil || r.Warn || !strings.Contains(r.Err.Error(), `"Excéntrico 2025"`) {
		t.Errorf("no match: %+v", r)
	}
	r = rowsResult(all, o.Select(all, "2026", ""), CheckOptions{Year: "2026"}, o.Edition("2026"))
	if r.Err != nil || r.Detail != `3 data rows, 2 selected for "Excéntrico 2026"` {
		t.Errorf("match: %+v", r)
	}
}

func TestSummaryLines(t *testing.T) {
	report := &CheckReport{
		Results: []CheckResult{
			{Name: "WordPress", Detail: "ok"},
			{Name: "Turso", Err: errors.New("down")},
		},
		FoldersChecked: true,
		Edition:        "Excéntrico 2027",
		Folders: []FolderReport{
			{Row: 2, Title: "Fine", FolderName: "Fine", Images: map[string]int{"Stills": 1}},
			{Row: 3, Title: "Locked", URL: "https://drive.google.com/drive/folders/x", Err: errors.New("Drive folder is not shared\n      → share it")},
			{Row: 4, Title: "Bare", Warnings: []string{"ENLACES is empty"}},
		},
	}
	if report.Failed() != 2 {
		t.Errorf("Failed = %d, want 2 (Turso + Locked)", report.Failed())
	}
	out := strings.Join(report.SummaryLines(), "\n")
	for _, want := range []string{
		`Movie folders: 3 film(s) for edition "Excéntrico 2027": 1 ok, 1 warning(s), 1 error(s)`,
		"- Turso: down",
		"Movie folders with errors (1)",
		`- row 3 "Locked": Drive folder is not shared`,
		"→ share it",
		"ENLACES: https://drive.google.com/drive/folders/x",
		`- row 4 "Bare": ENLACES is empty`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Ready to process") {
		t.Error("summary must not say ready when something failed")
	}
}
