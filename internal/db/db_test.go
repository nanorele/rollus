package db

import (
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func sampleFiles() []FileData {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return []FileData{
		{Name: "a.jpg", Directory: "C:/pics", Extension: "jpg", SizeMB: 1.5, Hash: "h1", CreationTime: base},
		{Name: "b.jpg", Directory: "D:/backup", Extension: "jpg", SizeMB: 1.5, Hash: "h1", CreationTime: base.Add(time.Hour)}, // dup of a
		{Name: "song.mp3", Directory: "C:/music", Extension: "mp3", SizeMB: 4.0, Hash: "h2", CreationTime: base},
		{Name: "doc.pdf", Directory: "C:/docs", Extension: "pdf", SizeMB: 0.2, Hash: "h3", CreationTime: base},
	}
}

func TestAddFilesAndDuplicates(t *testing.T) {
	d := openTemp(t)
	if err := d.AddFiles(sampleFiles()); err != nil {
		t.Fatalf("AddFiles: %v", err)
	}

	total, err := d.Count(Query{})
	if err != nil || total != 4 {
		t.Fatalf("Count all = %d, %v; want 4", total, err)
	}

	// h1 has two files -> both should report duplicates_count = 2.
	dupFiles, err := d.Files(Query{OnlyDuplicates: true, Sort: SortName})
	if err != nil {
		t.Fatalf("Files dup: %v", err)
	}
	if len(dupFiles) != 2 {
		t.Fatalf("duplicate files = %d; want 2", len(dupFiles))
	}
	for _, f := range dupFiles {
		if f.DuplicatesCount != 2 {
			t.Errorf("%s duplicates_count = %d; want 2", f.Name, f.DuplicatesCount)
		}
	}

	groups, err := d.DuplicateGroups()
	if err != nil {
		t.Fatalf("DuplicateGroups: %v", err)
	}
	if len(groups) != 1 || len(groups["h1"]) != 2 {
		t.Fatalf("groups = %#v; want one h1 group of 2", groups)
	}
}

func TestFileTypeClassificationAndFilter(t *testing.T) {
	d := openTemp(t)
	if err := d.AddFiles(sampleFiles()); err != nil {
		t.Fatalf("AddFiles: %v", err)
	}
	imgs, err := d.Files(Query{Types: []string{"image"}, Sort: SortName})
	if err != nil {
		t.Fatalf("Files image: %v", err)
	}
	if len(imgs) != 2 {
		t.Fatalf("image files = %d; want 2", len(imgs))
	}
	n, err := d.ImageFilesCount()
	if err != nil || n != 2 {
		t.Fatalf("ImageFilesCount = %d, %v; want 2", n, err)
	}
}

func TestSortAndPaginate(t *testing.T) {
	d := openTemp(t)
	if err := d.AddFiles(sampleFiles()); err != nil {
		t.Fatalf("AddFiles: %v", err)
	}
	// Sort by size descending; first row must be the 4.0 MB mp3.
	page, err := d.Files(Query{Sort: SortSize, Desc: true, Limit: 1, Offset: 0})
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	if len(page) != 1 || page[0].Name != "song.mp3" {
		t.Fatalf("top-by-size = %#v; want song.mp3", page)
	}
	// Second page (offset 1) should not repeat the first row.
	page2, err := d.Files(Query{Sort: SortSize, Desc: true, Limit: 1, Offset: 1})
	if err != nil {
		t.Fatalf("Files page2: %v", err)
	}
	if len(page2) != 1 || page2[0].Name == "song.mp3" {
		t.Fatalf("second page = %#v; unexpected", page2)
	}
}

func TestDeleteAndHashes(t *testing.T) {
	d := openTemp(t)
	if err := d.AddFiles(sampleFiles()); err != nil {
		t.Fatalf("AddFiles: %v", err)
	}
	hashes, err := d.ExistingHashes()
	if err != nil {
		t.Fatalf("ExistingHashes: %v", err)
	}
	if len(hashes) != 3 {
		t.Fatalf("distinct hashes = %d; want 3", len(hashes))
	}

	all, _ := d.Files(Query{Sort: SortName})
	if err := d.DeleteFile(all[0].ID); err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	total, _ := d.Count(Query{})
	if total != 3 {
		t.Fatalf("after delete Count = %d; want 3", total)
	}

	paths, err := d.ExistingFilePaths()
	if err != nil {
		t.Fatalf("ExistingFilePaths: %v", err)
	}
	if _, ok := paths["C:/music/song.mp3"]; !ok {
		t.Errorf("expected path C:/music/song.mp3 present, got %#v", paths)
	}
}

func TestClear(t *testing.T) {
	d := openTemp(t)
	if err := d.AddFiles(sampleFiles()); err != nil {
		t.Fatalf("AddFiles: %v", err)
	}
	if err := d.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	total, _ := d.Count(Query{})
	if total != 0 {
		t.Fatalf("after clear Count = %d; want 0", total)
	}
}
