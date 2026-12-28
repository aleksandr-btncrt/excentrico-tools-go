package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// On macOS, launching the binary from Finder sets the cwd to $HOME, so a
// relative credentials path must resolve next to the configuration file,
// not in the working directory.
func TestResolveCredentialsPath_UsesConfigDirNotCwd(t *testing.T) {
	configDir := t.TempDir()
	t.Chdir(t.TempDir()) // simulate cwd = $HOME
	want := filepath.Join(configDir, "credentials.json")
	if err := os.WriteFile(want, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := resolveCredentialsPath("credentials.json", configDir)
	if err != nil {
		t.Fatalf("resolveCredentialsPath() error = %v", err)
	}
	if got != want {
		t.Fatalf("resolveCredentialsPath() = %q, want %q", got, want)
	}
}

func TestResolveCredentialsPath_NotFoundListsSearchedPaths(t *testing.T) {
	configDir := t.TempDir()
	t.Chdir(t.TempDir())
	_, err := resolveCredentialsPath("credentials.json", configDir)
	if err == nil || !strings.Contains(err.Error(), configDir) {
		t.Fatalf("resolveCredentialsPath() error = %v, want it to mention %s", err, configDir)
	}
}

func TestLoad_RequiresGoogleSheetID(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg := `{
  "wordpress_config": {"base_url": "https://example.org", "username": "u", "application_password": "p"},
  "turso_config": {"database_url": "libsql://db", "auth_token": "t"}
}`
	if err := os.WriteFile("configuration.json", []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "google_sheet_id") {
		t.Fatalf("Load() error = %v, want google_sheet_id required", err)
	}
}
