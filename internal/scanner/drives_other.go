//go:build !windows

package scanner

// Drives returns the filesystem root on non-Windows platforms.
func Drives() []string {
	return []string{"/"}
}
