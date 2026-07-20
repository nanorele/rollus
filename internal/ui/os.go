package ui

import (
	"io"
	"strings"
)

// readCloser adapts a string to the io.ReadCloser expected by clipboard.WriteCmd.
func readCloser(s string) io.ReadCloser {
	return io.NopCloser(strings.NewReader(s))
}
