package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"excentrico-tools-go/internal/services"
)

func TestChooseLaunchDir(t *testing.T) {
	home := t.TempDir()    // macOS "Open With > Terminal" cwd
	program := t.TempDir() // folder holding the binary

	// Launched from $HOME: switch to the program folder.
	if dir, ok := chooseLaunchDir(home, program); !ok || dir != program {
		t.Errorf("from home: got (%q, %v), want (%q, true)", dir, ok, program)
	}
	// Already in the program folder: nothing to do.
	if _, ok := chooseLaunchDir(program, program); ok {
		t.Error("cwd == program dir: want no change")
	}
	// `go run` temporary binary: keep cwd.
	if _, ok := chooseLaunchDir(home, filepath.Join(os.TempDir(), "go-build123", "exe")); ok {
		t.Error("go run build: want no change")
	}
	// cwd holds its own configuration.json: respect it.
	if err := os.WriteFile(filepath.Join(home, "configuration.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := chooseLaunchDir(home, program); ok {
		t.Error("cwd with configuration.json: want no change")
	}
}

func TestReadLine(t *testing.T) {
	// Spaces inside a line are kept, blank lines and EOF (piped stdin with
	// no more input) yield "", and a final line without newline is read.
	sc := bufio.NewScanner(strings.NewReader("  menu 2026 \n\nlast"))
	for i, want := range []string{"menu 2026", "", "last", "", ""} {
		if got := readLine(sc); got != want {
			t.Errorf("readLine #%d = %q, want %q", i, got, want)
		}
	}
}

func testMenus() []*services.WordPressMenu {
	return []*services.WordPressMenu{
		{ID: 137, Name: "Menu 2025", Slug: "menu-2025"},
		{ID: 163, Name: "Menu 2026", Slug: "menu-2026"},
		{ID: 5, Name: "Principal", Slug: "principal"},
	}
}

func TestFindMenu(t *testing.T) {
	menus := testMenus()
	tests := []struct {
		choice string
		wantID int
	}{
		{"2", 163},
		{"menu-2025", 137},
		{"PRINCIPAL", 5},
		{" Menu 2026 ", 163},
		{"0", 0},
		{"4", 0},
		{"nope", 0},
		{"", 0},
	}
	for _, tt := range tests {
		got := findMenu(menus, tt.choice)
		gotID := 0
		if got != nil {
			gotID = got.ID
		}
		if gotID != tt.wantID {
			t.Errorf("findMenu(%q) = %d, want %d", tt.choice, gotID, tt.wantID)
		}
	}
}

func TestFilterMenusByYear(t *testing.T) {
	menus := testMenus()

	got, matched := filterMenusByYear(menus, "2026")
	if !matched || len(got) != 1 || got[0].ID != 163 {
		t.Errorf("filter 2026 = %v (matched=%v)", got, matched)
	}

	got, matched = filterMenusByYear(menus, "1999")
	if matched || len(got) != len(menus) {
		t.Errorf("no match should return all menus, got %d (matched=%v)", len(got), matched)
	}

	got, matched = filterMenusByYear(menus, "")
	if matched || len(got) != len(menus) {
		t.Errorf("empty year should return all menus, got %d (matched=%v)", len(got), matched)
	}
}
