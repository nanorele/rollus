//go:build !windows

package scanner

import (
	"os"
	"time"
)

// creationTime falls back to modification time on platforms without a portable
// birth-time accessor.
func creationTime(info os.FileInfo) time.Time {
	return info.ModTime()
}
