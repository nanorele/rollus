//go:build windows

package ui

import (
	"os/exec"
	"path/filepath"
)

// revealInExplorer opens Windows Explorer with the given file selected.
func revealInExplorer(path string) {
	native := filepath.FromSlash(path)
	// explorer.exe /select, "C:\path\file" — non-zero exit is normal, ignore err.
	_ = exec.Command("explorer.exe", "/select,", native).Start()
}
