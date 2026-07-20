// Command coldbench measures cold thumbnail throughput over the real library:
// it loads every image file from files.db and generates thumbnails with the
// gallery's worker count into a throwaway cache directory. Usage:
//
//	go run ./tools/coldbench [size] [workers] [ext-filter]
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rollus/internal/db"
	"rollus/internal/thumb"
)

func main() {
	debug.SetMemoryLimit(1 << 30) // same soft limit as the app
	size := 256
	workers := min(max(runtime.NumCPU()-1, 2), 12)
	if len(os.Args) > 1 {
		size, _ = strconv.Atoi(os.Args[1])
	}
	if len(os.Args) > 2 {
		workers, _ = strconv.Atoi(os.Args[2])
	}
	extFilter := ""
	if len(os.Args) > 3 {
		extFilter = "." + strings.TrimPrefix(strings.ToLower(os.Args[3]), ".")
	}

	d, err := db.Open("files.db")
	if err != nil {
		panic(err)
	}
	defer d.Close()
	files, err := d.AllImageFiles()
	if err != nil {
		panic(err)
	}

	cache := filepath.Join(os.TempDir(), "rollus-coldbench")
	_ = os.RemoveAll(cache)
	_ = os.MkdirAll(cache, 0o755)
	defer os.RemoveAll(cache)

	type sample struct {
		path string
		dur  time.Duration
	}
	var okN, failN atomic.Int64
	var mu sync.Mutex
	extDur := map[string]time.Duration{}
	extN := map[string]int{}
	var slow []sample

	jobs := make(chan string, len(files))
	total := 0
	for _, f := range files {
		if extFilter != "" && strings.ToLower(filepath.Ext(f.Path())) != extFilter {
			continue
		}
		jobs <- f.Path()
		total++
	}
	close(jobs)

	start := time.Now()
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				t0 := time.Now()
				_, err := thumb.Load(p, size, cache)
				d := time.Since(t0)
				if err != nil {
					failN.Add(1)
					continue
				}
				okN.Add(1)
				ext := strings.ToLower(filepath.Ext(p))
				mu.Lock()
				extDur[ext] += d
				extN[ext]++
				slow = append(slow, sample{p, d})
				if len(slow) > 4096 { // keep the slowest few thousand only
					sort.Slice(slow, func(i, j int) bool { return slow[i].dur > slow[j].dur })
					slow = slow[:64]
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Printf("photos=%d ok=%d failed=%d size=%dpx workers=%d\n",
		total, okN.Load(), failN.Load(), size, workers)
	fmt.Printf("elapsed=%s throughput=%.1f photos/s heapSys=%dMB\n",
		elapsed.Round(time.Millisecond), float64(okN.Load())/elapsed.Seconds(), ms.Sys>>20)
	fmt.Println("per extension (avg worker-ms):")
	for ext, n := range extN {
		fmt.Printf("  %-6s n=%-6d avg=%6.1fms total=%s\n",
			ext, n, float64(extDur[ext].Milliseconds())/float64(n), extDur[ext].Round(time.Millisecond))
	}
	sort.Slice(slow, func(i, j int) bool { return slow[i].dur > slow[j].dur })
	fmt.Println("slowest files:")
	for i, s := range slow {
		if i >= 10 {
			break
		}
		fmt.Printf("  %8s  %s\n", s.dur.Round(time.Millisecond), s.path)
	}
}
