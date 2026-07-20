// Package config persists user settings (currently the selected theme) as JSON
// in the per-user config directory, with atomic writes.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings is the persisted user configuration.
type Settings struct {
	Theme string `json:"theme"`
	// GalleryZoom is the gallery tile size in dp.
	GalleryZoom int `json:"gallery_zoom"`
	// Section is the main-area screen that was open last ("table"/"gallery").
	Section string `json:"section,omitempty"`
	// AlwaysExpandGroups keeps every gallery date group expanded.
	AlwaysExpandGroups bool `json:"always_expand_groups"`
	// CollapseAfter: gallery groups with more photos than this start collapsed.
	CollapseAfter int `json:"collapse_after"`
	// SelectionBorder is the selected-tile outline width in px.
	SelectionBorder int `json:"selection_border"`
	// ViewerTitleBar keeps the window title bar visible in the photo viewer.
	ViewerTitleBar bool `json:"viewer_titlebar"`
}

// Selection border bounds (px).
const (
	SelectionBorderMin     = 1
	SelectionBorderMax     = 8
	SelectionBorderDefault = 2
)

// Collapse threshold bounds.
const (
	CollapseAfterMin     = 5
	CollapseAfterMax     = 5000
	CollapseAfterDefault = 40
)

// Gallery zoom bounds (dp). The zoom moves along a ladder of 10% steps of the
// default size (30%–250%), so 100% is always reachable from either end.
const (
	GalleryZoomMin     = 48 // 30%
	GalleryZoomMax     = 400
	GalleryZoomDefault = 160
)

// Default returns the built-in defaults.
func Default() Settings {
	return Settings{
		Theme:           "dark",
		GalleryZoom:     GalleryZoomDefault,
		CollapseAfter:   CollapseAfterDefault,
		SelectionBorder: SelectionBorderDefault,
	}
}

func path() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "rollus", "settings.json"), nil
}

// Load reads the settings, returning defaults if the file is missing or invalid.
func Load() Settings {
	s := Default()
	p, err := path()
	if err != nil {
		return s
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(data, &s)
	if s.Theme == "" {
		s.Theme = "dark"
	}
	if s.GalleryZoom < GalleryZoomMin || s.GalleryZoom > GalleryZoomMax {
		s.GalleryZoom = GalleryZoomDefault
	}
	if s.CollapseAfter < CollapseAfterMin || s.CollapseAfter > CollapseAfterMax {
		s.CollapseAfter = CollapseAfterDefault
	}
	if s.SelectionBorder < SelectionBorderMin || s.SelectionBorder > SelectionBorderMax {
		s.SelectionBorder = SelectionBorderDefault
	}
	return s
}

// Save writes the settings atomically (tmp file + rename).
func Save(s Settings) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
