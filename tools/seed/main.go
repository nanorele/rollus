// Command seed populates files.db by scanning a folder, for manual UI testing.
package main

import (
	"context"
	"fmt"
	"os"

	"rollus/internal/db"
	"rollus/internal/scanner"
)

func main() {
	root := `e:\workspace\projects\go-rollus`
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	d, err := db.Open("files.db")
	if err != nil {
		panic(err)
	}
	defer d.Close()
	if err := scanner.Scan(context.Background(), scanner.Options{
		Roots:   []string{root},
		OnBatch: func(b []db.FileData) { _ = d.AddFiles(b) },
	}); err != nil {
		panic(err)
	}
	n, _ := d.Count(db.Query{})
	fmt.Println("rows:", n)
}
