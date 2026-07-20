// Command scanbench measures scan throughput into a throwaway database.
//
//	go run ./tools/scanbench <root>
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"rollus/internal/db"
	"rollus/internal/scanner"
)

func main() {
	root := os.Args[1]
	dbPath := filepath.Join(os.TempDir(), "rollus-scanbench.db")
	_ = os.Remove(dbPath)
	defer os.Remove(dbPath)
	d, err := db.Open(dbPath)
	if err != nil {
		panic(err)
	}
	defer d.Close()

	var batches int
	start := time.Now()
	err = scanner.Scan(context.Background(), scanner.Options{
		Roots: []string{root},
		OnBatch: func(b []db.FileData) {
			if err := d.AddFiles(b); err != nil {
				fmt.Println("batch error:", err)
			}
			batches++
		},
	})
	elapsed := time.Since(start)
	if err != nil {
		panic(err)
	}
	n, _ := d.Count(db.Query{})
	fmt.Printf("scan:    files=%d batches=%d elapsed=%s rate=%.0f files/s\n",
		n, batches, elapsed.Round(time.Millisecond), float64(n)/elapsed.Seconds())

	rstart := time.Now()
	var hashed int64
	if err := scanner.ResolveDuplicates(context.Background(), d, func(done, total int64) { hashed = total }); err != nil {
		panic(err)
	}
	relapsed := time.Since(rstart)
	fmt.Printf("resolve: hashed=%d elapsed=%s\n", hashed, relapsed.Round(time.Millisecond))
	fmt.Printf("total:   %s (%.0f files/s)\n",
		(elapsed + relapsed).Round(time.Millisecond), float64(n)/(elapsed+relapsed).Seconds())
}
