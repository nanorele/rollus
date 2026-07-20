//go:build !windows

package ui

import (
	"os/exec"
	"path/filepath"
)

// revealInExplorer opens the containing directory in the default file manager.
func revealInExplorer(path string) {
	_ = exec.Command("xdg-open", filepath.Dir(filepath.FromSlash(path))).Start()
}
