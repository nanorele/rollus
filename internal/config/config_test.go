package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	// Redirect the config dir to a temp location.
	dir := t.TempDir()
	t.Setenv("AppData", dir)         // Windows UserConfigDir
	t.Setenv("XDG_CONFIG_HOME", dir) // Linux UserConfigDir
	t.Setenv("HOME", dir)            // macOS fallback

	if err := Save(Settings{Theme: "nord"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got := Load()
	if got.Theme != "nord" {
		t.Fatalf("loaded theme = %q; want nord", got.Theme)
	}
}

func TestLoadDefaultsWhenMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	// Ensure no file exists.
	_ = os.Remove(filepath.Join(dir, "rollus", "settings.json"))

	if got := Load(); got.Theme != "dark" {
		t.Fatalf("default theme = %q; want dark", got.Theme)
	}
}
