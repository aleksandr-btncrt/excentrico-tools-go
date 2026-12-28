package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"excentrico-tools-go/internal/app"
	"excentrico-tools-go/internal/config"
	"excentrico-tools-go/internal/debug"
	"excentrico-tools-go/internal/divi"
	"excentrico-tools-go/internal/logger"
	"excentrico-tools-go/internal/models"
	"excentrico-tools-go/internal/services"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// stdin is shared by all prompts so buffered input is not lost between them.
var stdin = bufio.NewScanner(os.Stdin)

// version is set at release time with -ldflags "-X main.version=<tag>"
// (see .goreleaser.yaml); it is printed by -version and stamped on every
// log event.
var version = "dev"

type RuntimeOptions struct {
	Menu         string
	Year         string
	TemplatePath string
	// MenuSlug is the WordPress navigation menu slug (-menu-slug / -nav-menu).
	MenuSlug       string
	Film           string
	NonInteractive bool
	DryRun         bool
	Check          bool
	EmbedImages    bool
	// LayoutPath is an explicit -layout file; empty auto-discovers
	// templates/<year>.layout.json next to the template file.
	LayoutPath string
	Import     DiviImportOptions
}

// Menu actions.
const (
	actionConfiguration = "configuration"
	actionProcess       = "process"
	actionImportDivi    = "import-divi"
)

// resolveAction maps a -menu value or menu answer to an action.
func resolveAction(menu string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(menu)) {
	case "configuration", "config", "1":
		return actionConfiguration, nil
	case "process", "process-movies", "2":
		return actionProcess, nil
	case "import-divi", "import", "3":
		return actionImportDivi, nil
	}
	return "", fmt.Errorf("unknown -menu %q (valid: configuration, process, import-divi)", menu)
}

func main() {
	if dir, ok := launchDir(); ok {
		if err := os.Chdir(dir); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: could not change to program directory %s: %v\n", dir, err)
		}
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// launchDir returns the directory the program should work in when it differs
// from the current one. On macOS, "Open With > Terminal" (or a double-click in
// Finder) starts the binary with the working directory set to $HOME, so
// configuration.json, credentials.json, templates/, metadata/ and logs/ would
// all be looked up in the home folder instead of next to the program.
//
// The working directory is kept when it already holds configuration.json
// (the user deliberately ran the tool from a project folder) or when the
// binary is a temporary `go run` build.
func launchDir() (string, bool) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	execPath, err := os.Executable()
	if err != nil {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	return chooseLaunchDir(cwd, filepath.Dir(execPath))
}

// chooseLaunchDir holds the decision logic of launchDir, split out for tests.
func chooseLaunchDir(cwd, execDir string) (string, bool) {
	if filepath.Clean(cwd) == filepath.Clean(execDir) {
		return "", false
	}
	if strings.Contains(execDir, "go-build") {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(cwd, "configuration.json")); err == nil {
		return "", false
	}
	return execDir, true
}

// run is the whole program; every failure is returned here so main has a
// single exit path (deferred cleanup always runs).
func run() error {
	createConfig := flag.Bool("create-config", false, "Create a default configuration file")
	yearFlag := flag.String("year", "", "Edition year; selects templates/<year>.json and metadata/<year>.json")
	debugFlag := flag.Bool("debug", false, "Write debug events to the log file")
	menuFlag := flag.String("menu", "", "Action to run: configuration | process | import-divi")
	menuSlugFlag := flag.String("menu-slug", "", "WordPress navigation menu slug; its ID overrides menu.menu_id from the template")
	flag.StringVar(menuSlugFlag, "nav-menu", "", "Deprecated alias for -menu-slug")
	templateFlag := flag.String("template", "", "Path to a template JSON file (required when -year is not given)")
	filmFlag := flag.String("film", "", "Process only the film with this TÍTULO ORIGINAL (case-insensitive)")
	nonInteractiveFlag := flag.Bool("non-interactive", false, "Never prompt; use flags and defaults")
	dryRunFlag := flag.Bool("dry-run", false, "Read the sheet and report what would be processed; no downloads, uploads or writes")
	checkFlag := flag.Bool("check", false, "Check WordPress auth, Turso, sheet readiness (access, tab, columns, rows) and, with -year/-film, each film's ENLACES Drive folder, then exit")
	// Default stays on (the current, Divi-import-validated behaviour) until an
	// import without embedded images has been checked; see
	// docs/plan/03-performance.md.
	embedImagesFlag := flag.Bool("embed-images", true, "Embed images as base64 in divi_template.json (use -embed-images=false for URL-only, much smaller files)")
	versionFlag := flag.Bool("version", false, "Print the version and exit")
	layoutFlag := flag.String("layout", "", "Path to a Divi layout file (default: templates/<year>.layout.json when it exists)")
	diviFileFlag := flag.String("divi-film", "", "import-divi: Divi export (Portability JSON) of one film page")
	diviEntryFlag := flag.String("divi-entry", "", "import-divi: page key to import when the export holds several pages")
	allowPartialFlag := flag.Bool("allow-partial", false, "import-divi: write the files even when required parts were not detected")
	forceFlag := flag.Bool("force", false, "import-divi: overwrite existing templates/<year>.json and .layout.json")
	flag.Parse()

	if *versionFlag {
		fmt.Println("excentrico-tools-go", version)
		return nil
	}

	logger.Init("excentrico-tools-go")
	l := logger.Get()
	l.SetVersion(version)
	defer func() {
		if err := logger.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "Error closing log file: %v\n", err)
		}
	}()
	if logPath := l.GetLogFilePath(); logPath != "" {
		fmt.Fprintf(os.Stderr, "Logging to: %s\n", logPath)
	}
	debug.SetEnabled(*debugFlag)

	if *createConfig {
		op := l.StartOperation("create_config")
		if err := config.CreateDefaultConfig(); err != nil {
			op.Fail("Failed to create configuration", err)
			return fmt.Errorf("create configuration: %w", err)
		}
		op.Complete("Configuration file created successfully")
		return nil
	}

	op := l.StartOperation("load_config")
	cfg, cfgErr := config.Load()
	if cfgErr != nil {
		// Not fatal yet: the configuration menu works without a config.
		op.Fail("Configuration error", cfgErr)
	} else {
		op.WithContext("google_sheet_id", cfg.GoogleSheetID)
		op.Complete("Configuration loaded successfully")
	}

	runtime := &RuntimeOptions{
		Menu:           strings.TrimSpace(*menuFlag),
		Year:           strings.TrimSpace(*yearFlag),
		MenuSlug:       strings.TrimSpace(*menuSlugFlag),
		TemplatePath:   strings.TrimSpace(*templateFlag),
		Film:           strings.TrimSpace(*filmFlag),
		NonInteractive: *nonInteractiveFlag,
		DryRun:         *dryRunFlag,
		Check:          *checkFlag,
		EmbedImages:    *embedImagesFlag,
		LayoutPath:     strings.TrimSpace(*layoutFlag),
		Import: DiviImportOptions{
			File:         strings.TrimSpace(*diviFileFlag),
			Entry:        strings.TrimSpace(*diviEntryFlag),
			AllowPartial: *allowPartialFlag,
			Force:        *forceFlag,
		},
	}

	if runtime.Menu == "" {
		if runtime.NonInteractive || runtime.Check {
			runtime.Menu = actionProcess
		} else {
			runtime.Menu = promptMenuSelection()
		}
	}

	action, err := resolveAction(runtime.Menu)
	if err != nil {
		return err
	}
	switch action {
	case actionConfiguration:
		if runtime.NonInteractive {
			return errors.New("the configuration menu is interactive; use -create-config with -non-interactive")
		}
		return runConfigurationMenu()
	case actionImportDivi:
		// Works offline: no configuration or WordPress access needed.
		return runImportDivi(runtime, l)
	}

	if cfg == nil {
		return fmt.Errorf("%w\nTo create a default configuration file, run:\n  ./excentrico-tools-go -create-config\nthen edit configuration.json with your settings", cfgErr)
	}

	// Ctrl-C / SIGTERM cancel in-flight HTTP requests and stop before the
	// next film instead of killing the process mid-upload.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if runtime.Check {
		return runCheck(ctx, cfg, runtime, l)
	}

	if runtime.Year == "" && !runtime.NonInteractive {
		runtime.Year = promptString("Year filter (enter to skip)")
	}

	// A missing or invalid template is fatal before any network work:
	// processing without one used to panic halfway through a run.
	templateConfig, layout, err := loadTemplate(runtime, l)
	if err != nil {
		return err
	}
	metadata := loadMetadata(runtime.Year, l)

	op = l.StartOperation("initialize_application")
	application, err := app.New(cfg)
	if err != nil {
		op.Fail("Failed to initialize application", err)
		return fmt.Errorf("initialize application: %w", err)
	}
	op.Complete("Application initialized successfully")
	defer application.Close()
	application.SetEmbedImages(runtime.EmbedImages)
	application.SetLayout(layout)

	// Pick the WordPress navigation menu (from -menu-slug or interactively).
	// The chosen menu's ID overrides menu.menu_id from the template; with no
	// choice the template's menu_id is used as-is.
	menu, err := chooseWordPressMenu(ctx, application, runtime, l)
	if err != nil {
		return err
	}
	if menu != nil {
		runtime.MenuSlug = menu.Slug
		if menu.ID > 0 {
			templateConfig.Menu.MenuId = strconv.Itoa(menu.ID)
		} else {
			l.Progress("WordPress did not report an ID for menu %q; using menu_id %s from the template", menu.Slug, templateConfig.Menu.MenuId)
		}
	}

	mode := ""
	if runtime.DryRun {
		mode = " (dry run)"
	}
	l.Progress("Processing year %q with menu_id %s%s", runtime.Year, templateConfig.Menu.MenuId, mode)

	return application.ProcessFilms(ctx, app.ProcessOptions{
		Year:     runtime.Year,
		Film:     runtime.Film,
		DryRun:   runtime.DryRun,
		Template: templateConfig,
		Metadata: metadata,
	})
}

// runCheck prints one line per check and per film folder, then a summary
// of every problem, and fails if any check or folder failed. With -year or
// -template it also validates the template file and its layout (when one
// exists); with -year or -film it verifies each selected film's ENLACES
// Drive folder.
func runCheck(ctx context.Context, cfg *config.Config, runtime *RuntimeOptions, l *logger.Logger) error {
	application, err := app.New(cfg)
	if err != nil {
		return fmt.Errorf("initialize application: %w", err)
	}
	defer application.Close()

	op := l.StartOperation("check").Important()
	op.WithContext("year", runtime.Year)
	op.WithContext("film_filter", runtime.Film)
	report := application.Check(ctx, app.CheckOptions{Year: runtime.Year, Film: runtime.Film})
	if runtime.Year != "" || runtime.TemplatePath != "" {
		report.Results = append(report.Results, checkTemplateFiles(runtime)...)
	}
	for _, r := range report.Results {
		switch {
		case r.Err != nil && r.Warn:
			op.WithContext(r.Name, r.Err.Error())
			l.Progress("warn %-13s %v", r.Name, r.Err)
		case r.Err != nil:
			op.WithContext(r.Name, r.Err.Error())
			l.Progress("FAIL %-13s %v", r.Name, r.Err)
		default:
			op.WithContext(r.Name, r.Detail)
			l.Progress("ok   %-13s %s", r.Name, r.Detail)
		}
	}

	var folderErrors, folderWarnings []string
	for _, f := range report.Folders {
		l.Progress("%s", f.FolderLine())
		switch {
		case f.Err != nil:
			folderErrors = append(folderErrors, fmt.Sprintf("row %d %s: %v", f.Row, f.Title, f.Err))
		case len(f.Warnings) > 0:
			folderWarnings = append(folderWarnings, fmt.Sprintf("row %d %s: %s", f.Row, f.Title, strings.Join(f.Warnings, "; ")))
		}
	}
	if report.FoldersChecked {
		op.WithContext("folders_checked", len(report.Folders))
		op.WithContext("folder_error_count", len(folderErrors))
		op.WithContext("folder_warning_count", len(folderWarnings))
		if len(folderErrors) > 0 {
			op.WithContext("folder_errors", folderErrors)
		}
		if len(folderWarnings) > 0 {
			op.WithContext("folder_warnings", folderWarnings)
		}
	}

	for _, line := range report.SummaryLines() {
		l.Progress("%s", line)
	}

	if failed := report.Failed(); failed > 0 {
		err := fmt.Errorf("%d check(s) failed", failed)
		op.Fail("Checks failed", err)
		return err
	}
	op.Complete("All checks passed")
	return nil
}

func promptMenuSelection() string {
	fmt.Println("Select a menu:")
	fmt.Println("  1) Configuration")
	fmt.Println("  2) Process movies")
	fmt.Println("  3) Import a Divi template")
	fmt.Print("Enter choice [1-3] or name: ")
	input := strings.ToLower(readLine(stdin))
	if input == "" {
		return "process"
	}
	return input
}

// promptString prints label and returns the trimmed next line of stdin; an
// empty line, EOF (piped/closed stdin) or a read error all yield "".
func promptString(label string) string {
	fmt.Printf("%s: ", label)
	return readLine(stdin)
}

// readLine returns the next trimmed line from sc, or "" at EOF or on error.
// Unlike fmt.Scanln it keeps spaces inside the line and never leaves the rest
// of a line in the buffer for the next prompt.
func readLine(sc *bufio.Scanner) string {
	if !sc.Scan() {
		if err := sc.Err(); err != nil && err != io.EOF {
			log.Printf("Input error: %v", err)
		}
		return ""
	}
	return strings.TrimSpace(sc.Text())
}

// chooseWordPressMenu resolves the navigation menu to render in the Divi
// template. With -menu-slug it must match an existing WordPress menu (error
// otherwise). Without it the user picks from the list; an empty answer, a
// failure to fetch menus or -non-interactive returns nil so the template's
// menu_id is kept.
func chooseWordPressMenu(ctx context.Context, application *app.App, runtime *RuntimeOptions, l *logger.Logger) (*services.WordPressMenu, error) {
	if runtime.MenuSlug == "" && runtime.NonInteractive {
		return nil, nil
	}
	op := l.StartOperation("list_wordpress_menus")
	op.WithContext("year_filter", runtime.Year)
	menus, err := application.ListWordPressMenus(ctx)
	if err != nil {
		op.Fail("Failed to fetch WordPress menus", err)
		if runtime.MenuSlug != "" {
			return nil, fmt.Errorf("cannot resolve -menu-slug %q: %w", runtime.MenuSlug, err)
		}
		return nil, nil
	}
	op.WithContext("menu_count", len(menus))
	op.Complete(fmt.Sprintf("Fetched %d WordPress menus", len(menus)))

	if runtime.MenuSlug != "" {
		for _, m := range menus {
			if strings.EqualFold(m.Slug, runtime.MenuSlug) {
				return m, nil
			}
		}
		return nil, fmt.Errorf("WordPress menu %q not found (-menu-slug)", runtime.MenuSlug)
	}
	if len(menus) == 0 {
		return nil, nil
	}

	display, matched := filterMenusByYear(menus, runtime.Year)
	switch {
	case runtime.Year == "":
		fmt.Println("Available WordPress menus:")
	case matched:
		fmt.Printf("Available WordPress menus matching year '%s':\n", runtime.Year)
	default:
		fmt.Printf("No menus matched year '%s'. Showing all menus:\n", runtime.Year)
	}
	for idx, m := range display {
		fmt.Printf("  %d) %s (%s) [id %d]\n", idx+1, m.Name, m.Slug, m.ID)
	}
	choice := promptString("Enter choice number or slug (enter to keep the template's menu_id)")
	return findMenu(display, choice), nil
}

// filterMenusByYear returns the menus whose slug or name contains year, and
// whether any matched. With no year, or no match, all menus are returned.
func filterMenusByYear(menus []*services.WordPressMenu, year string) ([]*services.WordPressMenu, bool) {
	year = strings.ToLower(strings.TrimSpace(year))
	if year == "" {
		return menus, false
	}
	var filtered []*services.WordPressMenu
	for _, m := range menus {
		if strings.Contains(strings.ToLower(m.Slug), year) || strings.Contains(strings.ToLower(m.Name), year) {
			filtered = append(filtered, m)
		}
	}
	if len(filtered) == 0 {
		return menus, false
	}
	return filtered, true
}

// findMenu resolves a user choice against menus: a 1-based list number, or a
// slug/name (case-insensitive). Returns nil when nothing matches.
func findMenu(menus []*services.WordPressMenu, choice string) *services.WordPressMenu {
	choice = strings.TrimSpace(choice)
	if choice == "" {
		return nil
	}
	if num, err := strconv.Atoi(choice); err == nil {
		if num >= 1 && num <= len(menus) {
			return menus[num-1]
		}
		return nil
	}
	for _, m := range menus {
		if strings.EqualFold(m.Slug, choice) || strings.EqualFold(m.Name, choice) {
			return m
		}
	}
	return nil
}

func runConfigurationMenu() error {
	fmt.Println("Configuration menu")
	// If configuration.json does not exist, offer to create it
	if _, err := os.Stat("configuration.json"); os.IsNotExist(err) {
		fmt.Println("No configuration.json found. Create a default one now? [y/N]")
		if confirmed(promptString("Confirm")) {
			if err := config.CreateDefaultConfig(); err != nil {
				return fmt.Errorf("create configuration: %w", err)
			}
			return nil
		}
		fmt.Println("Skipping creation. Exiting configuration menu.")
		return nil
	}

	fmt.Println("configuration.json exists. Options:")
	fmt.Println("  1) Recreate default configuration.json")
	fmt.Println("  2) Exit")
	if promptString("Enter choice [1-2]") == "1" {
		fmt.Println("This will overwrite configuration.json. Proceed? [y/N]")
		if confirmed(promptString("Confirm")) {
			if err := config.CreateDefaultConfig(); err != nil {
				return fmt.Errorf("recreate configuration: %w", err)
			}
			return nil
		}
		fmt.Println("Cancelled. Exiting configuration menu.")
		return nil
	}
	fmt.Println("Exiting configuration menu.")
	return nil
}

// confirmed reports whether answer is "y" or "yes" (case-insensitive).
func confirmed(answer string) bool {
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

// templatePath resolves the template file: an explicit path (-template)
// wins; otherwise templates/<year>.json.
func templatePath(explicitPath, year string) (string, error) {
	if explicitPath != "" {
		return explicitPath, nil
	}
	if year == "" {
		return "", fmt.Errorf("no template configuration: pass -year <year> (uses templates/<year>.json) or -template <path>")
	}
	return filepath.Join("templates", year+".json"), nil
}

// layoutPath resolves the layout file. An explicit -layout must exist;
// otherwise the layout next to the template file is used when present. An
// empty result means "no layout": pages use the built-in components.
func layoutPath(explicitPath, templateFile string) (string, error) {
	if explicitPath != "" {
		return explicitPath, nil
	}
	p := services.LayoutPath(templateFile)
	if _, err := os.Stat(p); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("layout file %s: %w", p, err)
	}
	return p, nil
}

// loadTemplate loads the template configuration and, when there is one, the
// Divi layout. Any problem with either file is an error.
func loadTemplate(runtime *RuntimeOptions, l *logger.Logger) (services.TemplateData, *divi.Layout, error) {
	templateConfig, err := loadTemplateConfig(runtime.TemplatePath, runtime.Year, l)
	if err != nil {
		return services.TemplateData{}, nil, err
	}
	templateFile, _ := templatePath(runtime.TemplatePath, runtime.Year)
	path, err := layoutPath(runtime.LayoutPath, templateFile)
	if err != nil {
		return services.TemplateData{}, nil, err
	}
	if path == "" {
		l.Progress("No layout file next to %s; using the built-in page layout", templateFile)
		return templateConfig, nil, nil
	}
	op := l.StartOperation("load_layout")
	op.WithContext("layout_path", path)
	layout, err := services.LoadLayout(path)
	if err != nil {
		op.Fail("Failed to load layout", err)
		return services.TemplateData{}, nil, err
	}
	op.Complete(fmt.Sprintf("Loaded Divi layout from %s", path))
	return templateConfig, layout, nil
}

// loadTemplateConfig loads the Divi template configuration (see
// templatePath). The file is decoded strictly and validated, and any problem
// is returned as an error.
func loadTemplateConfig(explicitPath, year string, l *logger.Logger) (services.TemplateData, error) {
	path, err := templatePath(explicitPath, year)
	if err != nil {
		return services.TemplateData{}, err
	}

	op := l.StartOperation("load_template_config")
	op.WithContext("year", year)
	op.WithContext("template_path", path)

	templateConfig, err := services.LoadTemplateData(path)
	if err != nil {
		op.Fail("Failed to load template configuration", err)
		return services.TemplateData{}, err
	}

	op.Complete(fmt.Sprintf("Loaded template configuration from %s", path))
	return templateConfig, nil
}

func loadMetadata(year string, l *logger.Logger) *models.Metadata {
	if year == "" {
		return nil
	}

	op := l.StartOperation("load_metadata")
	op.WithContext("year", year)

	metadataPath := filepath.Join("metadata", year+".json")
	op.WithContext("metadata_path", metadataPath)

	if _, err := os.Stat(metadataPath); os.IsNotExist(err) {
		op.Warn(&logger.WideEvent{
			Message: fmt.Sprintf("Metadata file not found: %s", metadataPath),
		})
		return nil
	}

	data, err := os.ReadFile(metadataPath)
	if err != nil {
		op.Fail(fmt.Sprintf("Failed to read metadata file %s", metadataPath), err)
		return nil
	}

	var metadataConfig *models.Metadata
	if err := json.Unmarshal(data, &metadataConfig); err != nil {
		op.Fail(fmt.Sprintf("Failed to parse metadata file %s", metadataPath), err)
		return nil
	}

	op.Complete(fmt.Sprintf("Successfully loaded metadata from %s", metadataPath))
	return metadataConfig
}
