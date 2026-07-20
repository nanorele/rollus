//go:build windows

package scanner

import (
	"os"
	"syscall"
	"time"
)

// creationTime returns the file's birth time, falling back to modification time.
// If the recorded creation time is later than the modification time (common on
// copied files), the modification time is used, matching the original app.
func creationTime(info os.FileInfo) time.Time {
	mod := info.ModTime()
	if attr, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		ct := time.Unix(0, attr.CreationTime.Nanoseconds())
		if !ct.IsZero() && ct.Before(mod) {
			return ct
		}
	}
	return mod
}
