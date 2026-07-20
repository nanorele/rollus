// Command filebench splits cold thumbnail cost into read vs decode for a set
// of real files: it times os.ReadFile (cold I/O), then thumb.Generate (which
// re-reads the now page-cached file, isolating CPU cost).
//
//	go run ./tools/filebench <file...>
package main

import (
	"fmt"
	"os"
	"time"

	"rollus/internal/thumb"
)

func main() {
	var readTot, genTot time.Duration
	n := 0
	for _, p := range os.Args[1:] {
		t0 := time.Now()
		data, err := os.ReadFile(p)
		t1 := time.Now()
		if err != nil {
			fmt.Println("read failed:", p, err)
			continue
		}
		img, err := thumb.Generate(p, 256)
		t2 := time.Now()
		status := "ok"
		dims := ""
		if err != nil {
			status = "FAIL: " + err.Error()
		} else {
			b := img.Bounds()
			dims = fmt.Sprintf("%dx%d", b.Dx(), b.Dy())
		}
		fmt.Printf("%-40s %6.1fMB read=%6.1fms gen(warm)=%7.1fms %s %s\n",
			p, float64(len(data))/1e6,
			float64(t1.Sub(t0).Microseconds())/1000,
			float64(t2.Sub(t1).Microseconds())/1000, dims, status)
		readTot += t1.Sub(t0)
		genTot += t2.Sub(t1)
		n++
	}
	if n > 0 {
		fmt.Printf("avg over %d: read=%.1fms gen(warm)=%.1fms\n",
			n, float64(readTot.Milliseconds())/float64(n), float64(genTot.Milliseconds())/float64(n))
	}
}
