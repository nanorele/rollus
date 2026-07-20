package main

import (
	"os"
	"runtime/debug"

	"rollus/internal/ui"

	"github.com/nanorele/gio/app"
)

const appTitle = "Rollus"

func main() {
	// Soft heap ceiling: image decoding is bursty, and with the default GOGC
	// the heap can transiently double past the live set and run Windows out of
	// commit space ("VirtualAlloc failed", errno=1455). Under the limit the GC
	// just runs more eagerly; it does not abort allocations.
	debug.SetMemoryLimit(1 << 30) // 1 GiB
	go func() {
		u := ui.NewAppUI()
		u.Title = appTitle
		// Optional: a folder path argument starts a scan immediately.
		if len(os.Args) > 1 {
			u.ScanOnStart(os.Args[1])
		}
		if err := u.Run(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}
