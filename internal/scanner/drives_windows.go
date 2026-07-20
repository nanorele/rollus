//go:build windows

package scanner

import "golang.org/x/sys/windows"

// Drives returns the root path of every mounted logical drive, e.g. "C:\\".
func Drives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return []string{`C:\`}
	}
	var roots []string
	for i := range 26 {
		if mask&(1<<uint(i)) != 0 {
			roots = append(roots, string(rune('A'+i))+`:\`)
		}
	}
	return roots
}
