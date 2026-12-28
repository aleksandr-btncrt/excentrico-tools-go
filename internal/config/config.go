package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Config struct {
	GoogleCredentialsPath string          `json:"google_credentials_path"`
	GoogleSheetID         string          `json:"google_sheet_id"`
	WordPressConfig       WordPressConfig `json:"wordpress_config"`
	ImageConfig           ImageConfig     `json:"image_config"`
	TursoConfig           TursoConfig     `json:"turso_config"`
	// SheetTab is the spreadsheet tab holding the film rows (default "TODO").
	SheetTab string `json:"sheet_tab,omitempty"`
	// EditionPrefix is prepended to -year to match the EDICIÓN column
	// (default "Excéntrico ", so -year 2026 matches "Excéntrico 2026").
	EditionPrefix string `json:"edition_prefix,omitempty"`
}

// Defaults for the sheet layout.
const (
	DefaultSheetTab      = "TODO"
	DefaultEditionPrefix = "Excéntrico "
)

type WordPressConfig struct {
	BaseURL             string `json:"base_url"`
	Username            string `json:"username"`
	Password            string `json:"password"`
	ApplicationPassword string `json:"application_password"`
}

type ImageConfig struct {
	MaxWidth  int `json:"max_width"`
	MaxHeight int `json:"max_height"`
	Quality   int `json:"quality"`
}

type TursoConfig struct {
	DatabaseURL string `json:"database_url"`
	AuthToken   string `json:"auth_token"`
}

// executableDir returns the directory containing the running binary, with
// symlinks resolved. On macOS a program launched from Finder starts with the
// working directory set to $HOME, so files shipped next to the binary must be
// located relative to it rather than to the cwd.
func executableDir() (string, error) {
	execPath, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(execPath); err == nil {
		execPath = resolved
	}
	return filepath.Dir(execPath), nil
}

// resolveCredentialsPath turns a (possibly relative) credentials path into an
// absolute one. Relative paths are tried, in order, against the directory of
// the configuration file, the working directory and the executable directory;
// the first existing file wins.
func resolveCredentialsPath(path, configDir string) (string, error) {
	if filepath.IsAbs(path) {
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("google credentials file not found at %s", path)
		}
		return path, nil
	}

	var bases []string
	bases = append(bases, configDir)
	if cwd, err := os.Getwd(); err == nil {
		bases = append(bases, cwd)
	}
	if execDir, err := executableDir(); err == nil {
		bases = append(bases, execDir)
	}

	var tried []string
	seen := map[string]bool{}
	for _, base := range bases {
		candidate := filepath.Join(base, path)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		tried = append(tried, candidate)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("google credentials file %q not found (searched: %s)", path, strings.Join(tried, ", "))
}

func Load() (*Config, error) {
	var configPath string

	if _, err := os.Stat("configuration.json"); err == nil {
		configPath = "configuration.json"
	} else {
		execDir, err := executableDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get executable path: %v", err)
		}

		configPath = filepath.Join(execDir, "configuration.json")

		if _, err := os.Stat(configPath); os.IsNotExist(err) {
			configPath = "configuration.json"
		}
	}

	absConfigPath, err := filepath.Abs(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path for configuration: %v", err)
	}
	configDir := filepath.Dir(absConfigPath)

	configData, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read configuration file %s: %v", configPath, err)
	}

	var cfg Config
	if err := json.Unmarshal(configData, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse configuration file: %v", err)
	}

	if cfg.ImageConfig.MaxWidth == 0 {
		cfg.ImageConfig.MaxWidth = 1920
	}
	if cfg.ImageConfig.MaxHeight == 0 {
		cfg.ImageConfig.MaxHeight = 1080
	}
	if cfg.ImageConfig.Quality == 0 {
		cfg.ImageConfig.Quality = 85
	}
	if cfg.GoogleCredentialsPath == "" {
		cfg.GoogleCredentialsPath = "credentials.json"
	}
	if cfg.SheetTab == "" {
		cfg.SheetTab = DefaultSheetTab
	}
	if cfg.EditionPrefix == "" {
		cfg.EditionPrefix = DefaultEditionPrefix
	}

	if cfg.GoogleSheetID == "" {
		return nil, fmt.Errorf("google_sheet_id is required in configuration")
	}
	if cfg.WordPressConfig.BaseURL == "" {
		return nil, fmt.Errorf("wordpress base_url is required in configuration")
	}
	if cfg.WordPressConfig.Username == "" {
		return nil, fmt.Errorf("wordpress username is required in configuration")
	}
	if cfg.WordPressConfig.Password == "" && cfg.WordPressConfig.ApplicationPassword == "" {
		return nil, fmt.Errorf("either wordpress password or application_password is required in configuration")
	}

	if cfg.TursoConfig.DatabaseURL == "" {
		return nil, fmt.Errorf("turso database_url is required in configuration")
	}
	if cfg.TursoConfig.AuthToken == "" {
		return nil, fmt.Errorf("turso auth_token is required in configuration")
	}

	credentialsPath, err := resolveCredentialsPath(cfg.GoogleCredentialsPath, configDir)
	if err != nil {
		return nil, err
	}

	cfg.GoogleCredentialsPath = credentialsPath

	return &cfg, nil
}

func CreateDefaultConfig() error {
	defaultConfig := Config{
		GoogleCredentialsPath: "credentials.json",
		GoogleSheetID:         "",
		WordPressConfig: WordPressConfig{
			BaseURL:             "https://your-wordpress-site.com",
			Username:            "your-username",
			Password:            "",
			ApplicationPassword: "your-application-password",
		},
		ImageConfig: ImageConfig{
			MaxWidth:  1920,
			MaxHeight: 1080,
			Quality:   85,
		},
		TursoConfig: TursoConfig{
			DatabaseURL: "libsql://your-database-url.turso.io",
			AuthToken:   "your-turso-auth-token",
		},
		SheetTab:      DefaultSheetTab,
		EditionPrefix: DefaultEditionPrefix,
	}

	configData, err := json.MarshalIndent(defaultConfig, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal default config: %v", err)
	}

	// 0600: the file holds the WordPress password and the Turso auth token.
	err = os.WriteFile("configuration.json", configData, 0600)
	if err != nil {
		return fmt.Errorf("failed to write configuration file: %v", err)
	}

	fmt.Println("Created default configuration.json file")
	fmt.Println("Please edit the file with your actual configuration values")

	return nil
}
