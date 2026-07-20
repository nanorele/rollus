package ui

import (
	"sort"
	"testing"

	"github.com/nanorele/gio/f32"

	"rollus/internal/db"
)

// gridGallery builds a headerless gallery of rows×cols square tiles, tile
// (r,c) carrying ID r*cols+c+1, laid out at tileSide px with no gaps.
func gridGallery(rows, cols int) *galleryScreen {
	const side = 100
	g := &galleryScreen{
		cellW:     side,
		gapPx:     0,
		dragLayer: make(map[int64]bool),
		selected:  make(map[int64]bool),
	}
	for r := 0; r < rows; r++ {
		files := make([]db.FileData, cols)
		for c := range files {
			files[c] = db.FileData{ID: int64(r*cols + c + 1)}
		}
		g.rows = append(g.rows, galleryRow{files: files})
		g.visRows = append(g.visRows, visRow{idx: r, h: side, files: files})
	}
	return g
}

// at returns the centre of tile (r,c) in gallery-local coordinates.
func at(r, c int) f32.Point {
	return f32.Pt(float32(c*100+50), float32(r*100+50))
}

// dragIDs runs a drag from tile (r0,c0) to (r1,c1) and returns the resulting
// selection as sorted IDs.
func dragIDs(g *galleryScreen, r0, c0, r1, c1 int) []int64 {
	_, g.dragStart = g.flowBounds(at(r0, c0))
	g.dragPos = at(r1, c1)
	g.updateDragLayer()
	ids := make([]int64, 0, len(g.dragLayer))
	for id := range g.dragLayer {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// TestDragSelectFlow checks the display-order ("like selecting text") run: the
// anchor tile plus the tail of its row, whole rows in between, and the head of
// the last row up to the cursor.
func TestDragSelectFlow(t *testing.T) {
	// A drag across the full width of a 5×5 grid covers every tile.
	g := gridGallery(5, 5)
	if ids := dragIDs(g, 0, 0, 4, 4); len(ids) != 25 {
		t.Errorf("(0,0)->(4,4) on a 5-wide grid selected %d tiles; want 25", len(ids))
	}

	// 11-wide grid, (5,5)->(8,8): row 5 from column 5 to 10, rows 6 and 7
	// whole, row 8 up to column 8.
	g = gridGallery(10, 11)
	got := dragIDs(g, 5, 5, 8, 8)
	var want []int64
	add := func(r, from, to int) {
		for c := from; c <= to; c++ {
			want = append(want, int64(r*11+c+1))
		}
	}
	add(5, 5, 10)
	add(6, 0, 10)
	add(7, 0, 10)
	add(8, 0, 8)
	if len(got) != len(want) {
		t.Fatalf("(5,5)->(8,8) selected %d tiles; want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("selection[%d] = %d; want %d", i, got[i], want[i])
		}
	}

	// Dragging upwards covers the same run.
	up := dragIDs(g, 8, 8, 5, 5)
	if len(up) != len(want) {
		t.Errorf("upward drag selected %d tiles; want %d", len(up), len(want))
	}
}

// TestDragSelectSnapping checks that positions off the tiles still resolve:
// past the end of a row, left of the first tile, and below the last row.
func TestDragSelectSnapping(t *testing.T) {
	g := gridGallery(4, 5)

	// Anchor in the free space right of the last tile of row 0 -> tile (0,4).
	_, g.dragStart = g.flowBounds(f32.Pt(900, 50))
	if g.dragStart != 4 {
		t.Errorf("anchor right of the row = index %d; want 4", g.dragStart)
	}

	// Cursor below the last row selects through to the very last tile.
	g.dragPos = f32.Pt(250, 5000)
	g.updateDragLayer()
	if len(g.dragLayer) != 16 || !g.dragLayer[20] {
		t.Errorf("drag past the bottom selected %d tiles (last present: %v); want 16 through ID 20",
			len(g.dragLayer), g.dragLayer[20])
	}
}

func TestCollapseRawPairs(t *testing.T) {
	files := []db.FileData{
		{ID: 1, Name: "IMG_1622.JPG", Directory: "E:/photos/a", Extension: "jpg"},
		{ID: 2, Name: "IMG_1622.CR3", Directory: "E:/photos/a", Extension: "cr3"},   // twin of 1 -> hidden
		{ID: 3, Name: "IMG_1623.CR3", Directory: "E:/photos/a", Extension: "cr3"},   // lone RAW -> kept
		{ID: 4, Name: "IMG_1622.CR3", Directory: "E:/photos/b", Extension: "cr3"},   // same name, other dir -> kept
		{ID: 5, Name: "IMG_1624.jpeg", Directory: "E:/photos/a", Extension: "jpeg"}, // lone JPEG -> kept
		{ID: 6, Name: "img_1624.NEF", Directory: "E:/Photos/A", Extension: "nef"},   // case-insensitive twin of 5 -> hidden
	}

	out, pairs := collapseRawPairs(files)

	wantIDs := []int64{1, 3, 4, 5}
	if len(out) != len(wantIDs) {
		t.Fatalf("kept %d files; want %d", len(out), len(wantIDs))
	}
	for i, f := range out {
		if f.ID != wantIDs[i] {
			t.Errorf("out[%d].ID = %d; want %d", i, f.ID, wantIDs[i])
		}
	}
	if !pairs[1] || !pairs[5] {
		t.Errorf("pairs = %v; want IDs 1 and 5 marked as having a RAW twin", pairs)
	}
	if len(pairs) != 2 {
		t.Errorf("pairs has %d entries; want 2", len(pairs))
	}
}

func TestCollapseRawPairsNoJPEGs(t *testing.T) {
	files := []db.FileData{
		{ID: 1, Name: "a.cr2", Directory: "d", Extension: "cr2"},
		{ID: 2, Name: "b.cr3", Directory: "d", Extension: "cr3"},
	}
	out, pairs := collapseRawPairs(files)
	if len(out) != 2 || len(pairs) != 0 {
		t.Fatalf("RAW-only library must be untouched; got %d files, %d pairs", len(out), len(pairs))
	}
}
