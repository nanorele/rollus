package scanner

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"rollus/internal/db"
)

// buildTree creates a temp directory tree and returns its root.
func buildTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.jpg"), "same-content")
	writeFile(t, filepath.Join(root, "sub", "b.jpg"), "same-content") // duplicate of a
	writeFile(t, filepath.Join(root, "sub", "c.txt"), "different")
	writeFile(t, filepath.Join(root, "empty.dat"), "")
	// A directory that must be skipped.
	writeFile(t, filepath.Join(root, ".hidden", "secret.txt"), "nope")
	return root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func collectScan(t *testing.T, opt Options) []db.FileData {
	t.Helper()
	var mu sync.Mutex
	var all []db.FileData
	opt.OnBatch = func(b []db.FileData) {
		mu.Lock()
		all = append(all, b...)
		mu.Unlock()
	}
	if err := Scan(context.Background(), opt); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return all
}

func TestScanFindsFilesAndSkipsHidden(t *testing.T) {
	root := buildTree(t)
	files := collectScan(t, Options{Roots: []string{root}})

	if len(files) != 4 { // a.jpg, b.jpg, c.txt, empty.dat — .hidden skipped
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = f.Name
		}
		t.Fatalf("scanned %d files %v; want 4", len(files), names)
	}
	for _, f := range files {
		if f.Name == "secret.txt" {
			t.Fatal("hidden directory was not skipped")
		}
	}
}

func TestScanHashesAndClassifies(t *testing.T) {
	root := buildTree(t)
	files := collectScan(t, Options{Roots: []string{root}})

	byName := map[string]db.FileData{}
	for _, f := range files {
		byName[f.Name] = f
	}

	// a.jpg and b.jpg share content => identical hash.
	if byName["a.jpg"].Hash == "" || byName["a.jpg"].Hash != byName["b.jpg"].Hash {
		t.Errorf("duplicate files should share a hash: %q vs %q", byName["a.jpg"].Hash, byName["b.jpg"].Hash)
	}
	if byName["c.txt"].Hash == byName["a.jpg"].Hash {
		t.Error("different content should hash differently")
	}
	if byName["empty.dat"].Hash != "empty" {
		t.Errorf("empty file hash = %q; want \"empty\"", byName["empty.dat"].Hash)
	}
	if byName["a.jpg"].FileType != "image" {
		t.Errorf("a.jpg type = %q; want image", byName["a.jpg"].FileType)
	}
	if byName["c.txt"].FileType != "document" {
		t.Errorf("c.txt type = %q; want document", byName["c.txt"].FileType)
	}
}

func TestScanSkipsExistingPaths(t *testing.T) {
	root := buildTree(t)
	skip := map[string]struct{}{
		filepath.ToSlash(filepath.Join(root, "a.jpg")): {},
	}
	files := collectScan(t, Options{Roots: []string{root}, ExistingPaths: skip})
	for _, f := range files {
		if f.Name == "a.jpg" && f.Directory == filepath.ToSlash(root) {
			t.Fatal("existing path a.jpg should have been skipped")
		}
	}
	if len(files) != 3 {
		t.Fatalf("scanned %d; want 3 after skipping one", len(files))
	}
}

func TestScanCancellation(t *testing.T) {
	root := buildTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before starting
	err := Scan(ctx, Options{Roots: []string{root}, OnBatch: func([]db.FileData) {}})
	if err == nil {
		t.Fatal("expected cancellation error")
	}
}

// TestResolveDuplicates verifies the two-phase duplicate pipeline: the scan
// assigns size pseudo-hashes without reading contents; resolution then
// content-hashes only size-colliding files.
func TestResolveDuplicates(t *testing.T) {
	root := t.TempDir()
	same := make([]byte, 4096)
	diff := make([]byte, 4096) // same size, different content
	for i := range diff {
		diff[i] = byte(i)
	}
	for name, data := range map[string][]byte{
		"dup_a.bin": same,
		"dup_b.bin": same,
		"odd.bin":   diff,
		"uniq.bin":  make([]byte, 1000),
	} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := Scan(context.Background(), Options{
		Roots:   []string{root},
		OnBatch: func(b []db.FileData) { _ = d.AddFiles(b) },
	}); err != nil {
		t.Fatal(err)
	}
	if err := ResolveDuplicates(context.Background(), d, nil); err != nil {
		t.Fatal(err)
	}

	files, err := d.Files(db.Query{})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]db.FileData{}
	for _, f := range files {
		byName[f.Name] = f
	}

	a, b, odd, uniq := byName["dup_a.bin"], byName["dup_b.bin"], byName["odd.bin"], byName["uniq.bin"]
	if IsSizeHash(a.Hash) || a.Hash != b.Hash {
		t.Errorf("true duplicates must share a content hash: %q vs %q", a.Hash, b.Hash)
	}
	if odd.Hash == a.Hash || IsSizeHash(odd.Hash) {
		t.Errorf("same-size different-content must diverge after resolution: %q", odd.Hash)
	}
	if !IsSizeHash(uniq.Hash) {
		t.Errorf("unique-size file must keep its pseudo-hash (no content read): %q", uniq.Hash)
	}
	if a.DuplicatesCount != 2 || odd.DuplicatesCount != 1 || uniq.DuplicatesCount != 1 {
		t.Errorf("dup counts = %d/%d/%d; want 2/1/1", a.DuplicatesCount, odd.DuplicatesCount, uniq.DuplicatesCount)
	}
}
