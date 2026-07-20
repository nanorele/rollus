package ui

import (
	"fmt"
	"image"
	"image/color"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rollus/internal/db"
	"rollus/internal/theme"
	"rollus/internal/thumb"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// thumbBucket rounds a cell pixel size up to a coarse step, so thumbnails are
// generated at (at least) the cell's native resolution while 1px window
// resizes keep hitting the same disk-cache entries.
func thumbBucket(px int) int { return (px + 63) / 64 * 64 }

// dateGroup is a set of image files created on the same day.
type dateGroup struct {
	key      string
	label    string
	files    []db.FileData
	expander widget.Clickable
	lastSeen uint64 // last layout frame the header row was visible
}

// galleryRow is one virtualized row of the gallery: either a group header or a
// strip of up to `cols` tiles. Row-level virtualization is the key gallery
// optimisation — only rows inside the viewport are laid out, so thumbnail work
// stays proportional to the viewport (plus a small prefetch margin), regardless
// of group size.
type galleryRow struct {
	header bool
	group  int
	files  []db.FileData
}

// visRow records the on-screen height and content of one laid-out row, so
// pointer positions can be mapped back to files (drag-selection).
type visRow struct {
	idx    int // index into g.rows
	h      int
	header bool
	files  []db.FileData
}

// thumbReq / thumbResult carry work between the UI and loader goroutines. px is
// the requested thumbnail resolution; results from a stale resolution (after a
// resize crossed a bucket boundary) are dropped. cacheOnly requests only warm
// the disk cache: no result is sent and no UI state is touched.
type thumbReq struct {
	id        int64
	path      string
	px        int
	cacheOnly bool
}

type thumbResult struct {
	id  int64
	img image.Image
	ok  bool
	px  int
}

// thumbQueue is a three-priority LIFO request stack. Visible tiles decode
// newest-first (the ones on screen right now), prefetch requests for
// near-viewport tiles run while no visible work is waiting, and cache-only
// background pregeneration runs only when the workers are otherwise idle. With
// a FIFO channel a fast scroll through a cold gallery left the viewport gray
// for many seconds while workers chewed through hundreds of scrolled-past
// requests.
type thumbQueue struct {
	mu   sync.Mutex
	cond *sync.Cond
	vis  []thumbReq // on-screen tiles; newest wins
	pre  []thumbReq // near-viewport tiles; drained when vis is empty
	bg   []thumbReq // cache-only pregeneration; drained when idle
}

func newThumbQueue() *thumbQueue {
	q := &thumbQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *thumbQueue) pushVis(r thumbReq) {
	q.mu.Lock()
	q.vis = append(q.vis, r)
	q.mu.Unlock()
	q.cond.Signal()
}

func (q *thumbQueue) pushPre(r thumbReq) {
	q.mu.Lock()
	q.pre = append(q.pre, r)
	q.mu.Unlock()
	q.cond.Signal()
}

// pushBG queues a batch of cache-only requests at the lowest priority.
func (q *thumbQueue) pushBG(rs []thumbReq) {
	q.mu.Lock()
	q.bg = append(q.bg, rs...)
	q.mu.Unlock()
	q.cond.Broadcast()
}

// promote moves a waiting prefetch request to the visible stack. No-op when the
// id is not in the prefetch stack (already decoding, or never queued).
func (q *thumbQueue) promote(id int64) {
	q.mu.Lock()
	for i, r := range q.pre {
		if r.id == id {
			q.pre = slices.Delete(q.pre, i, i+1)
			q.vis = append(q.vis, r)
			break
		}
	}
	q.mu.Unlock()
}

// clear drops all waiting requests (used when the thumbnail resolution
// changes and every queued request is stale).
func (q *thumbQueue) clear() {
	q.mu.Lock()
	q.vis = q.vis[:0]
	q.pre = q.pre[:0]
	q.bg = q.bg[:0]
	q.mu.Unlock()
}

// pop blocks until a request is available: newest visible first, else newest
// prefetch, else background pregeneration.
func (q *thumbQueue) pop() thumbReq {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.vis) == 0 && len(q.pre) == 0 && len(q.bg) == 0 {
		q.cond.Wait()
	}
	if n := len(q.vis); n > 0 {
		r := q.vis[n-1]
		q.vis = q.vis[:n-1]
		return r
	}
	if n := len(q.pre); n > 0 {
		r := q.pre[n-1]
		q.pre = q.pre[:n-1]
		return r
	}
	n := len(q.bg)
	r := q.bg[n-1]
	q.bg = q.bg[:n-1]
	return r
}

// galleryScreen renders image thumbnails grouped by date with async loading.
type galleryScreen struct {
	ui       *AppUI
	list     widget.List
	groups   []dateGroup
	expanded map[string]bool
	zoomDp   unit.Dp // tile size; changed by zoom controls, persisted

	rows      []galleryRow
	cols      int
	cellW     int // base tile side in px; row width is filled exactly
	cellRem   int // the first cellRem tiles in a row are 1px wider
	gapPx     int // grid gap in px (1dp)
	thumbPx   int // thumbnail generation resolution (≥ cell, bucketed)
	rowsDirty bool

	loaded   map[int64]paint.ImageOp
	loading  map[int64]bool
	failed   map[int64]bool
	clicks   map[int64]*widget.Clickable
	rcTags   map[int64]*int64 // per-tile tags for right-click detection
	rawPair  map[int64]bool   // JPEG tile id -> a RAW twin of the shot is hidden
	frame    uint64           // layout counter for LRU eviction
	lastUsed map[int64]uint64 // thumb id -> frame it was last drawn

	// selection state: clicks toggle, Shift extends, press-and-drag selects a
	// run of tiles in display order — like selecting text, the anchor tile, the
	// rest of its row, every row in between and the last row up to the cursor.
	// Selections accumulate; Esc or the toolbar chip clears them.
	selected  map[int64]bool
	dragLayer map[int64]bool // live drag selection, applied on release
	lastSel   int64
	visRows   []visRow // visible rows, rebuilt every frame for hit-testing
	pressed   bool
	dragSel   bool
	dragSub   bool // drag started on a selected tile: it deselects instead
	dragStart int  // display-order index of the anchor tile
	pressPos  f32.Point
	dragPos   f32.Point
	// undoClick reverts the selection change of the most recent single click,
	// so the first half of a double click leaves no selection behind.
	undoClick func()

	requests *thumbQueue
	results  chan thumbResult
	cacheDir string

	// pregenPending arms a one-shot background pass that warms the disk cache
	// for the whole library. Set after a scan completes (or the thumbnail
	// resolution changes) and consumed on the next gallery layout, when the
	// actual tile resolution is known.
	pregenPending bool

	// One context area spans the whole gallery, so the menu opens exactly at
	// the cursor and edge-clamps against the real gallery bounds (a per-tile
	// area clamped against the tiny tile instead, jumping the menu around).
	ctxAll       component.ContextArea
	menuArmed    bool // a tile saw the right-click and set menuTarget
	menu         component.AnchoredMenu
	menuTarget   db.FileData
	menuOpenExp  widget.Clickable
	menuCopy     widget.Clickable
	menuProps    widget.Clickable
	menuDupGroup widget.Clickable
	menuDelete   widget.Clickable
	clearSelBtn  widget.Clickable
}

func newGalleryScreen(ui *AppUI, zoomDp int) *galleryScreen {
	g := &galleryScreen{
		ui:       ui,
		zoomDp:   unit.Dp(zoomDp),
		expanded: make(map[string]bool),
		loaded:   make(map[int64]paint.ImageOp),
		loading:  make(map[int64]bool),
		failed:   make(map[int64]bool),
		clicks:   make(map[int64]*widget.Clickable),
		rcTags:   make(map[int64]*int64),
		selected:  make(map[int64]bool),
		dragLayer: make(map[int64]bool),
		lastUsed: make(map[int64]uint64),
		requests: newThumbQueue(),
		results:  make(chan thumbResult, 512),
		cacheDir: thumb.CacheDir(),
	}
	g.list.Axis = layout.Vertical
	g.menu = component.AnchoredMenu{Theme: ui.Theme, Colors: theme.MenuColors(), MinWidthDp: 190}
	// Thumbnail decoding is CPU-bound. With the native scaled decoder the
	// per-worker footprint is small (source bytes + a sub-MP frame), and batch
	// benchmarks on an 8C/16T CPU peak at ~12 workers (119 cold 12MP photos/s;
	// 15 workers regress). The soft heap limit in main guards the pure-Go
	// fallback path, which decodes full frames.
	workers := min(max(runtime.NumCPU()-1, 2), 12)
	for range workers {
		go g.worker()
	}
	return g
}

// worker loads and resizes thumbnails off the UI thread, newest request first.
// Cache-only requests just warm the disk cache and produce no UI traffic.
func (g *galleryScreen) worker() {
	for {
		req := g.requests.pop()
		img, err := thumb.Load(req.path, req.px, g.cacheDir)
		if req.cacheOnly {
			continue
		}
		g.results <- thumbResult{id: req.id, img: img, ok: err == nil, px: req.px}
		g.ui.Window.Invalidate()
	}
}

// reload rebuilds the date groups from the database.
func (g *galleryScreen) reload() {
	if g.ui.DB == nil {
		return
	}
	files, err := g.ui.DB.AllImageFiles()
	if err != nil {
		return
	}
	files, g.rawPair = collapseRawPairs(files)
	byDay := map[string][]db.FileData{}
	var order []string
	for _, f := range files {
		day := f.CreationTime
		key := day.Format("2006-01-02")
		if day.IsZero() {
			key = "unknown"
		}
		if _, ok := byDay[key]; !ok {
			order = append(order, key)
		}
		byDay[key] = append(byDay[key], f)
	}
	sort.Slice(order, func(i, j int) bool { return order[i] > order[j] })

	g.groups = g.groups[:0]
	for _, key := range order {
		fs := byDay[key]
		label := key
		if key != "unknown" {
			if t, e := time.Parse("2006-01-02", key); e == nil {
				label = t.Format("Monday, 2 January 2006")
			}
		} else {
			label = "Unknown date"
		}
		g.groups = append(g.groups, dateGroup{key: key, label: label + "  (" + strconv.Itoa(len(fs)) + ")", files: fs})
		if _, set := g.expanded[key]; !set {
			g.expanded[key] = g.ui.alwaysExpand.Value || len(fs) <= g.ui.collapseAfter
		}
	}
	g.rowsDirty = true
}

// collapseRawPairs hides RAW files that have a JPEG sibling of the same shot —
// same directory and base name (IMG_1622.JPG + IMG_1622.CR3). The pair is one
// photograph, so the gallery draws a single tile: the JPEG one (the developed
// image; its thumbnail is also cheaper). The returned map records the IDs of
// JPEG tiles whose RAW twin is hidden, for a future pair badge.
func collapseRawPairs(files []db.FileData) ([]db.FileData, map[int64]bool) {
	type shot struct{ dir, stem string }
	key := func(f db.FileData) shot {
		name := f.Name
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[:i]
		}
		return shot{strings.ToLower(f.Directory), strings.ToLower(name)}
	}

	jpegID := map[shot]int64{}
	for _, f := range files {
		if f.Extension == "jpg" || f.Extension == "jpeg" {
			jpegID[key(f)] = f.ID
		}
	}
	if len(jpegID) == 0 {
		return files, nil
	}

	pairs := map[int64]bool{}
	out := files[:0]
	for _, f := range files {
		if thumb.IsRawExt(f.Extension) {
			if id, ok := jpegID[key(f)]; ok {
				pairs[id] = true
				continue // the JPEG tile represents this shot
			}
		}
		out = append(out, f)
	}
	return out, pairs
}

// rebuildRows flattens groups into virtualized rows for the current column
// count, preserving the viewport anchor: the file (or group header) at the top
// of the viewport stays at the top after the rebuild, so window resizes, zoom
// changes and group toggles do not jump the visible page.
func (g *galleryScreen) rebuildRows() {
	anchorGroup := -1
	var anchorFile int64 = -1
	if i := g.list.Position.First; i >= 0 && i < len(g.rows) {
		r := g.rows[i]
		anchorGroup = r.group
		if !r.header && len(r.files) > 0 {
			anchorFile = r.files[0].ID
		}
	}

	g.rows = g.rows[:0]
	for gi := range g.groups {
		g.rows = append(g.rows, galleryRow{header: true, group: gi})
		if !g.expanded[g.groups[gi].key] {
			continue
		}
		files := g.groups[gi].files
		for i := 0; i < len(files); i += g.cols {
			end := min(i+g.cols, len(files))
			g.rows = append(g.rows, galleryRow{group: gi, files: files[i:end]})
		}
	}
	g.rowsDirty = false

	if anchorGroup < 0 {
		return
	}
	// Find the row holding the anchor file; if its rows are gone (the group
	// was collapsed), fall back to the group's header row.
	idx := -1
scan:
	for i, r := range g.rows {
		if anchorFile >= 0 && !r.header {
			for _, f := range r.files {
				if f.ID == anchorFile {
					idx = i
					break scan
				}
			}
		}
	}
	if idx < 0 {
		for i, r := range g.rows {
			if r.header && r.group == anchorGroup {
				idx = i
				break
			}
		}
	}
	if idx >= 0 {
		g.list.Position.First = idx
		g.list.Position.Offset = 0
		g.list.Position.BeforeEnd = true
	}
}

// loadedCap bounds the decoded-thumbnail cache by an approximate byte budget:
// an unbounded map costs gigabytes on a big gallery, and tile cost grows
// quadratically with the thumbnail resolution. The floor keeps the cap well
// above the number of tiles visible at once even on a 4K display.
func (g *galleryScreen) loadedCap() int {
	const budget = 256 << 20 // ~256 MB of RGBA tiles
	px := max(g.thumbPx, 1)
	return max(budget/(px*px*4), 512)
}

// drainResults stores freshly loaded thumbnails as image ops. The work is
// budgeted per frame so a burst of finished decodes cannot stall a scroll
// frame; leftovers are picked up on the following frames.
func (g *galleryScreen) drainResults() {
	const perFrame = 12
	for range perFrame {
		select {
		case r := <-g.results:
			if r.px != g.thumbPx {
				continue // stale resolution from before a resize; drop
			}
			g.loading[r.id] = false
			if r.ok && r.img != nil {
				g.loaded[r.id] = paint.NewImageOp(r.img)
			} else {
				// Remember failures so broken files are not retried every frame.
				g.failed[r.id] = true
			}
		default:
			g.evictStale()
			return
		}
	}
	g.evictStale()
	// The budget was exhausted; keep frames coming until the queue drains.
	g.ui.Window.Invalidate()
}

// evictStale drops the least recently drawn thumbnails once the cache is over
// budget. Evicted tiles reload from the disk cache, which is cheap.
func (g *galleryScreen) evictStale() {
	cap := g.loadedCap()
	if len(g.loaded) <= cap {
		return
	}
	type ent struct {
		id   int64
		used uint64
	}
	ents := make([]ent, 0, len(g.loaded))
	for id := range g.loaded {
		ents = append(ents, ent{id, g.lastUsed[id]})
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].used < ents[j].used })
	// Evict down to 3/4 of the cap so eviction runs in batches, not every frame.
	for _, e := range ents[:len(ents)-cap*3/4] {
		delete(g.loaded, e.id)
		delete(g.lastUsed, e.id)
	}
}

func (g *galleryScreen) layout(gtx layout.Context) layout.Dimensions {
	g.frame++
	g.drainResults()
	g.handleMenu(gtx)

	if len(g.groups) == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(g.ui.Theme, "No images. Scan a folder with pictures.")
			l.Color = theme.FgDim
			return l.Layout(gtx)
		})
	}

	// Column count follows the viewport width (full width — the scrollbar
	// overlays the tiles). Tiles then stretch to fill the row exactly, minus
	// the 1dp grid gaps between them: the base cell is inner/cols and the
	// leftover pixels go to the first cellRem tiles, so there is never free
	// space to the right of the last tile in a row.
	tile := gtx.Dp(g.zoomDp)
	gap := gtx.Dp(unit.Dp(1))
	avail := gtx.Constraints.Max.X
	cols := max(avail/tile, 1)
	inner := max(avail-(cols-1)*gap, cols)
	g.gapPx = gap
	g.cellW = inner / cols
	g.cellRem = inner % cols
	if cols != g.cols {
		g.cols = cols
		g.rowsDirty = true
	}

	// Thumbnails are generated at the real device-pixel size of a cell (which
	// includes the display scale factor), rounded up to a coarse bucket so
	// ordinary window resizes do not invalidate the cache. When the bucket
	// changes, drop the loaded tiles and re-request at the new resolution —
	// upscaled thumbnails look visibly soft on the screen.
	if px := thumbBucket(g.cellW + 1); px != g.thumbPx {
		g.thumbPx = px
		g.requests.clear() // queued requests carry the old resolution
		clear(g.loaded)
		clear(g.loading)
		clear(g.failed)
		clear(g.lastUsed)
		g.pregenPending = true
	}
	if g.pregenPending {
		g.pregenPending = false
		g.pregenerate()
	}
	if g.rowsDirty {
		g.rebuildRows()
	}

	g.visRows = g.visRows[:0]
	dims := vScrollListOverlay(gtx, g.ui.Theme, &g.list, len(g.rows), func(gtx layout.Context, i int) layout.Dimensions {
		d := g.layoutRow(gtx, g.rows[i])
		r := g.rows[i]
		g.visRows = append(g.visRows, visRow{idx: i, h: d.Size.Y, header: r.header, files: r.files})
		return d
	})
	g.handleWheel(gtx, dims)
	g.layoutContextMenu(gtx, dims)
	g.prefetch()
	return dims
}

// layoutContextMenu runs the gallery-wide context area: tiles arm the target
// on right-click, and the menu opens at the cursor, clamped to the gallery
// bounds rather than to a single tile.
func (g *galleryScreen) layoutContextMenu(gtx layout.Context, dims layout.Dimensions) {
	if g.ctxAll.Activated() {
		if !g.menuArmed {
			g.ctxAll.Dismiss() // right-click on a header or empty space
		}
		g.menuArmed = false
	}
	cgtx := gtx
	cgtx.Constraints.Min = dims.Size
	g.ctxAll.Layout(cgtx, g.contextMenu)
}

// handleWheel intercepts pointer and key input over the gallery: Ctrl+wheel
// zooms the tiles, a plain wheel scrolls the list (forwarded manually, since
// this handler sits above the list and claims the scroll axis), press-and-drag
// selects the run of tiles between the anchor and the cursor, and Esc/Del/
// Ctrl+A operate on the selection.
func (g *galleryScreen) handleWheel(gtx layout.Context, dims layout.Dimensions) {
	// PassOp keeps this scroll-claiming area transparent for other pointer
	// kinds — without it the area sits on top of the list and swallows every
	// click (group headers, tile context menus).
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, g)
	if !g.ui.viewer.visible {
		gtx.Execute(key.FocusCmd{Tag: g})
	}
	dragSlop := float32(gtx.Dp(unit.Dp(6)))
	scrollbarZone := float32(dims.Size.X - gtx.Dp(unit.Dp(14)))
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: g},
			key.Filter{Focus: g, Name: key.NameEscape},
			key.Filter{Focus: g, Name: key.NameDeleteForward},
			key.Filter{Focus: g, Name: "A", Required: key.ModCtrl},
			key.Filter{Focus: g, Name: "+", Required: key.ModCtrl},
			key.Filter{Focus: g, Name: "=", Required: key.ModCtrl},
			key.Filter{Focus: g, Name: "-", Required: key.ModCtrl},
			pointer.Filter{
				Target:  g,
				Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
				ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
			},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameEscape:
				g.clearSelection()
			case key.NameDeleteForward:
				if len(g.selected) > 0 {
					g.deleteFiles(g.selectedInOrder())
				}
			case "A":
				for _, f := range g.flatFiles() {
					g.selected[f.ID] = true
				}
				g.ui.Window.Invalidate()
			case "+", "=":
				g.ui.stepGalleryZoom(1)
			case "-":
				g.ui.stepGalleryZoom(-1)
			}
		case pointer.Event:
			switch e.Kind {
			case pointer.Scroll:
				if e.Modifiers.Contain(key.ModCtrl) {
					if e.Scroll.Y > 0 {
						g.ui.stepGalleryZoom(-1)
					} else if e.Scroll.Y < 0 {
						g.ui.stepGalleryZoom(1)
					}
					continue
				}
				g.list.Position.Offset += int(e.Scroll.Y)
				g.list.Position.BeforeEnd = true
				g.ui.Window.Invalidate()
			case pointer.Press:
				if e.Buttons.Contain(pointer.ButtonPrimary) && e.Position.X < scrollbarZone {
					g.pressed = true
					g.pressPos = e.Position
					g.dragSel = false
				}
			case pointer.Drag:
				if !g.pressed {
					continue
				}
				if !g.dragSel {
					d := e.Position.Sub(g.pressPos)
					if d.X*d.X+d.Y*d.Y < dragSlop*dragSlop {
						continue
					}
					// Starting on a selected tile deselects the run, otherwise
					// it adds to the selection (existing selections are kept
					// either way).
					g.dragSel = true
					f, ok := g.fileAt(g.pressPos)
					g.dragSub = ok && g.selected[f.ID]
					_, g.dragStart = g.flowBounds(g.pressPos)
				}
				g.dragPos = e.Position
				g.updateDragLayer()
				g.ui.Window.Invalidate()
			case pointer.Release:
				if g.dragSel {
					for id := range g.dragLayer {
						if g.dragSub {
							delete(g.selected, id)
						} else {
							g.selected[id] = true
						}
					}
					clear(g.dragLayer)
					g.ui.Window.Invalidate()
				}
				g.pressed = false
				g.dragSel = false
				g.dragSub = false
			case pointer.Cancel:
				clear(g.dragLayer)
				g.pressed = false
				g.dragSel = false
				g.dragSub = false
				g.ui.Window.Invalidate()
			}
		}
	}
}

// fileAt maps a pointer position (gallery-local) to the tile under it.
func (g *galleryScreen) fileAt(p f32.Point) (db.FileData, bool) {
	y := int(p.Y)
	cur := -g.list.Position.Offset
	for _, vr := range g.visRows {
		rowTop, rowBot := cur, cur+vr.h
		cur = rowBot
		if y < rowTop || y >= rowBot {
			continue
		}
		if vr.header {
			return db.FileData{}, false
		}
		x := int(p.X)
		cx := 0
		for ci, f := range vr.files {
			w := g.cellW
			if ci < g.cellRem {
				w++
			}
			if ci > 0 {
				cx += g.gapPx
			}
			if x >= cx && x < cx+w {
				return f, true
			}
			cx += w
		}
		return db.FileData{}, false
	}
	return db.FileData{}, false
}

// colAt maps a gallery-local x to a column of a row holding n tiles. Positions
// left of the first tile snap to it, positions in a gap snap to the tile on the
// right of the gap, and positions past the last tile (the free space after a
// partially filled row) snap to that last tile.
func (g *galleryScreen) colAt(x float32, n int) int {
	cx := 0
	for ci := 0; ci < n; ci++ {
		w := g.cellW
		if ci < g.cellRem {
			w++
		}
		if ci > 0 {
			cx += g.gapPx
		}
		if int(x) < cx+w {
			return ci
		}
		cx += w
	}
	return n - 1
}

// flowBounds maps a pointer position to a place in the display order, using the
// row geometry recorded during the last layout. It returns the indices of the
// tiles on either side of that place: they are equal when the cursor is over a
// tile, and straddle the boundary when it is over a group header or the space
// above the first row, letting the caller snap in the direction it is dragging.
func (g *galleryScreen) flowBounds(p f32.Point) (int, int) {
	if len(g.visRows) == 0 {
		return 0, 0
	}
	// Display-order index of the first tile of the first visible row.
	idx := 0
	for i := 0; i < g.visRows[0].idx && i < len(g.rows); i++ {
		idx += len(g.rows[i].files)
	}
	y := int(p.Y)
	cur := -g.list.Position.Offset // screen Y of the first visible row's top
	for _, vr := range g.visRows {
		rowTop, rowBot := cur, cur+vr.h
		cur = rowBot
		if y >= rowBot {
			idx += len(vr.files)
			continue
		}
		if vr.header || len(vr.files) == 0 || y < rowTop {
			return max(idx-1, 0), idx
		}
		i := idx + g.colAt(p.X, len(vr.files))
		return i, i
	}
	last := max(idx-1, 0) // below the last visible row
	return last, last
}

// updateDragLayer recomputes the live drag selection. The run follows the
// display order rather than a rectangle: from the anchor tile to the end of its
// row, every row in between whole, and the final row up to the cursor tile —
// the way a text selection covers the tails and heads of its edge lines.
func (g *galleryScreen) updateDragLayer() {
	clear(g.dragLayer)
	before, after := g.flowBounds(g.dragPos)
	end := after
	if before >= g.dragStart {
		end = before // dragging downwards: do not reach past a header yet
	}
	lo, hi := g.dragStart, end
	if lo > hi {
		lo, hi = hi, lo
	}
	idx := 0
	for _, r := range g.rows {
		if r.header {
			continue
		}
		for _, f := range r.files {
			if idx >= lo && idx <= hi {
				g.dragLayer[f.ID] = true
			}
			idx++
		}
		if idx > hi {
			return
		}
	}
}

// selectedInOrder returns the selected files in display order.
func (g *galleryScreen) selectedInOrder() []db.FileData {
	var out []db.FileData
	for _, f := range g.flatFiles() {
		if g.selected[f.ID] {
			out = append(out, f)
		}
	}
	return out
}

// deleteFiles confirms and removes the given files from the database.
func (g *galleryScreen) deleteFiles(files []db.FileData) {
	if len(files) == 0 {
		return
	}
	msg := "Remove \"" + files[0].Name + "\" from the database?"
	if len(files) > 1 {
		msg = fmt.Sprintf("Remove %d selected files from the database?", len(files))
	}
	g.ui.confirm("Delete files", msg, func() {
		if g.ui.DB == nil {
			return
		}
		for _, f := range files {
			_ = g.ui.DB.DeleteFile(f.ID)
		}
		g.clearSelection()
		// Refresh duplicate counters in the background; deletions may have
		// dissolved groups.
		go func() {
			_ = g.ui.DB.RecomputeDuplicates()
			g.ui.dbDirty.Store(true)
			g.ui.Window.Invalidate()
		}()
		g.reload()
	})
}

// prefetch queues thumbnails for rows just outside the viewport (two screens
// ahead, one behind) so scrolling lands on already-decoded tiles. Prefetch is
// low priority — workers only take it when no visible tile is waiting — and
// rows are pushed farthest-first so the LIFO stack decodes the nearest rows
// first, with rows below the viewport beating rows above it.
func (g *galleryScreen) prefetch() {
	pos := g.list.Position
	if pos.Count == 0 || len(g.rows) == 0 {
		return
	}
	lo := max(pos.First-pos.Count, 0)
	hi := min(pos.First+3*pos.Count, len(g.rows))
	for i := lo; i < pos.First; i++ { // above: farthest → nearest
		g.prefetchRow(i)
	}
	for i := hi - 1; i >= pos.First+pos.Count; i-- { // below: farthest → nearest
		g.prefetchRow(i)
	}
}

// pregenerate queues a cache-only pass over every displayed tile (hidden RAW
// twins are excluded), so the disk cache is built in the background right after
// a scan while the workers are otherwise idle. It runs at the lowest queue
// priority, sends no results and touches no UI state; files already cached cost
// a stat and a cheap decode. Reversed push order makes the LIFO stack process
// tiles in display order.
func (g *galleryScreen) pregenerate() {
	if g.thumbPx == 0 || len(g.groups) == 0 {
		return
	}
	var reqs []thumbReq
	for gi := len(g.groups) - 1; gi >= 0; gi-- {
		files := g.groups[gi].files
		for i := len(files) - 1; i >= 0; i-- {
			f := files[i]
			reqs = append(reqs, thumbReq{id: f.ID, path: f.Path(), px: g.thumbPx, cacheOnly: true})
		}
	}
	g.requests.pushBG(reqs)
}

func (g *galleryScreen) prefetchRow(i int) {
	r := g.rows[i]
	if r.header {
		return
	}
	for _, f := range r.files {
		if _, ok := g.loaded[f.ID]; ok {
			continue
		}
		if g.loading[f.ID] || g.failed[f.ID] {
			continue
		}
		g.loading[f.ID] = true
		g.requests.pushPre(thumbReq{id: f.ID, path: f.Path(), px: g.thumbPx})
	}
}

func (g *galleryScreen) layoutRow(gtx layout.Context, r galleryRow) layout.Dimensions {
	if r.header {
		return g.layoutGroupHeader(gtx, &g.groups[r.group])
	}
	children := make([]layout.FlexChild, 0, len(r.files)*2-1)
	for i := range r.files {
		f := r.files[i]
		w := g.cellW
		if i < g.cellRem {
			w++ // distribute the leftover pixels; the row fills exactly
		}
		if i > 0 {
			// 1dp grid gap; the window background shows through as the border.
			children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(1)}.Layout))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.layoutThumb(gtx, f, w)
		}))
	}
	return layout.Inset{Bottom: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
	})
}

func (g *galleryScreen) layoutGroupHeader(gtx layout.Context, grp *dateGroup) layout.Dimensions {
	// Virtualized rows drop off the input tree when scrolled out of the
	// viewport, and gio discards their handler without delivering a Leave —
	// the Clickable would come back with a stale hovered flag and highlight a
	// header the cursor is nowhere near. Reset the widget state whenever the
	// header returns after an absence.
	if g.frame > grp.lastSeen+1 {
		grp.expander = widget.Clickable{}
	}
	grp.lastSeen = g.frame

	if grp.expander.Clicked(gtx) {
		g.expanded[grp.key] = !g.expanded[grp.key]
		g.rowsDirty = true
		g.ui.Window.Invalidate()
	}
	expanded := g.expanded[grp.key]

	return grp.expander.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		marker := "▾ "
		if !expanded {
			marker = "▸ "
		}
		h := gtx.Dp(unit.Dp(31))
		bg := theme.Transparent
		if grp.expander.Hovered() {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

		lbl := material.Label(g.ui.Theme, unit.Sp(13), marker+grp.label)
		lbl.Font.Weight = 700
		lbl.Color = theme.Fg
		lbl.MaxLines = 1
		off := op.Offset(image.Pt(gtx.Dp(unit.Dp(8)), vCenterTop(gtx, 13, h))).Push(gtx.Ops)
		lgtx := gtx
		lgtx.Constraints.Min = image.Point{}
		lbl.Layout(lgtx)
		off.Pop()
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
	})
}

func (g *galleryScreen) layoutThumb(gtx layout.Context, f db.FileData, w int) layout.Dimensions {
	clk := g.clicks[f.ID]
	if clk == nil {
		clk = &widget.Clickable{}
		g.clicks[f.ID] = clk
	}

	// Single click selects (Ctrl toggles, Shift extends), double click opens
	// the viewer. A double click arrives as two events, so the opening click
	// has already run its selection — undo it, opening a photo is not selecting
	// it.
	for {
		click, ok := clk.Update(gtx)
		if !ok {
			break
		}
		if click.NumClicks >= 2 {
			if g.undoClick != nil {
				g.undoClick()
				g.undoClick = nil
			}
			g.openViewerAt(f.ID)
			continue
		}
		g.selectClick(f.ID, click.Modifiers)
	}

	// Right-click arms the context menu for this file; the gallery-wide
	// context area (which knows the real bounds) opens it at the cursor.
	rc := g.rcTags[f.ID]
	if rc == nil {
		id := f.ID
		rc = &id
		g.rcTags[f.ID] = rc
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: rc, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press && e.Buttons.Contain(pointer.ButtonSecondary) {
			g.menuTarget = f
			g.menuArmed = true
		}
	}

	// Tile is the stretched thumbnail cell: no label, no padding, no gaps.
	// Height is the base cell so all tiles in a row line up; a tile carrying a
	// leftover pixel is 1px wider than square, which Cover absorbs invisibly.
	gtx.Constraints = layout.Exact(image.Pt(w, g.cellW))
	dims := clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return g.layoutThumbImage(gtx, f)
	})
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, rc)
	return dims
}

// selectClick applies a single click to the selection model. Selections
// accumulate: a plain click toggles the tile (like Ctrl); Shift extends from
// the last selection. Esc or the toolbar chip clears everything at once.
func (g *galleryScreen) selectClick(id int64, mods key.Modifiers) {
	prevSel := g.lastSel
	switch {
	case mods.Contain(key.ModShift) && g.lastSel != 0:
		flat := g.flatFiles()
		a, b := -1, -1
		for i, f := range flat {
			if f.ID == g.lastSel {
				a = i
			}
			if f.ID == id {
				b = i
			}
		}
		var added []int64
		if a >= 0 && b >= 0 {
			if a > b {
				a, b = b, a
			}
			for _, f := range flat[a : b+1] {
				if !g.selected[f.ID] {
					added = append(added, f.ID)
					g.selected[f.ID] = true
				}
			}
		}
		g.lastSel = id
		g.undoClick = func() {
			for _, aid := range added {
				delete(g.selected, aid)
			}
			g.lastSel = prevSel
		}
	default:
		if g.selected[id] {
			delete(g.selected, id)
			g.undoClick = func() { g.selected[id] = true; g.lastSel = prevSel }
		} else {
			g.selected[id] = true
			g.undoClick = func() { delete(g.selected, id); g.lastSel = prevSel }
		}
		g.lastSel = id
	}
	g.ui.Window.Invalidate()
}

// selectionCount includes the live drag layer (adding or subtracting).
func (g *galleryScreen) selectionCount() int {
	n := len(g.selected)
	for id := range g.dragLayer {
		switch {
		case g.dragSub && g.selected[id]:
			n--
		case !g.dragSub && !g.selected[id]:
			n++
		}
	}
	return n
}

// flatFiles returns every displayed file in display order.
func (g *galleryScreen) flatFiles() []db.FileData {
	var files []db.FileData
	for gi := range g.groups {
		files = append(files, g.groups[gi].files...)
	}
	return files
}

// clearSelection drops the selection.
func (g *galleryScreen) clearSelection() {
	clear(g.selected)
	g.lastSel = 0
	g.undoClick = nil
	g.ui.Window.Invalidate()
}

func (g *galleryScreen) layoutThumbImage(gtx layout.Context, f db.FileData) layout.Dimensions {
	// The cell size was fixed by the caller via layout.Exact.
	sz := gtx.Constraints.Max

	if op, ok := g.loaded[f.ID]; ok {
		g.lastUsed[f.ID] = g.frame
		// Thumbnails are pre-cropped squares; Cover fills the tile exactly.
		img := widget.Image{Src: op, Fit: widget.Cover}
		dims := img.Layout(gtx)
		g.drawTypeBadge(gtx, f, dims.Size)
		g.drawSelection(gtx, f.ID, dims.Size)
		return dims
	}

	// Request once; failed files draw the placeholder without retrying.
	if !g.loading[f.ID] && !g.failed[f.ID] {
		g.loading[f.ID] = true
		g.requests.pushVis(thumbReq{id: f.ID, path: f.Path(), px: g.thumbPx})
	} else if g.loading[f.ID] {
		// The tile may still be waiting in the prefetch stack; make it urgent.
		g.requests.promote(f.ID)
	}
	paint.FillShape(gtx.Ops, theme.BgField, clip.Rect{Max: sz}.Op())
	g.drawTypeBadge(gtx, f, sz)
	g.drawSelection(gtx, f.ID, sz)
	return layout.Dimensions{Size: sz}
}

// drawSelection outlines a selected tile (contour only, content untouched).
// During a deselecting drag the covered tiles preview as unselected.
// The stroke is drawn fully inside the tile so its configured width is what
// the user actually sees (a stroke centred on the edge gets half-clipped).
func (g *galleryScreen) drawSelection(gtx layout.Context, id int64, sz image.Point) {
	sel := g.selected[id] || (!g.dragSub && g.dragLayer[id])
	if g.dragSub && g.dragLayer[id] {
		sel = false
	}
	if !sel {
		return
	}
	bw := max(g.ui.selBorder, 1)
	half := bw / 2
	r := image.Rect(half, half, sz.X-half-bw%2, sz.Y-half-bw%2)
	paint.FillShape(gtx.Ops, theme.Accent, clip.Stroke{
		Path:  clip.Rect(r).Path(),
		Width: float32(bw),
	}.Op())
}

// Type badge colours: orange for RAW, green for JPEG; a pair shows both halves.
var (
	badgeRaw     = color.NRGBA{R: 0xFF, G: 0x8C, B: 0x00, A: 0xFF}
	badgeJPEG    = color.NRGBA{R: 0x3C, G: 0xB4, B: 0x4B, A: 0xFF}
	badgeOutline = color.NRGBA{A: 0xA0}
)

// drawTypeBadge draws a small circle in the tile's bottom-right corner:
// orange = RAW file, green = anything developed (JPEG/PNG/HEIC/…), half green
// / half orange = a JPEG that represents a hidden JPEG+RAW pair.
func (g *galleryScreen) drawTypeBadge(gtx layout.Context, f db.FileData, sz image.Point) {
	isRaw := thumb.IsRawExt(f.Extension)
	d := gtx.Dp(unit.Dp(9))
	m := gtx.Dp(unit.Dp(5))
	pos := image.Pt(sz.X-m-d, sz.Y-m-d)
	rect := image.Rectangle{Min: pos, Max: pos.Add(image.Pt(d, d))}

	// Dark halo for contrast on bright thumbnails.
	o := gtx.Dp(unit.Dp(1))
	halo := image.Rectangle{Min: rect.Min.Sub(image.Pt(o, o)), Max: rect.Max.Add(image.Pt(o, o))}
	paint.FillShape(gtx.Ops, badgeOutline, clip.Ellipse(halo).Op(gtx.Ops))

	switch {
	case g.rawPair[f.ID]:
		// Left half JPEG-green, right half RAW-orange.
		paint.FillShape(gtx.Ops, badgeRaw, clip.Ellipse(rect).Op(gtx.Ops))
		left := rect
		left.Max.X = rect.Min.X + d/2
		cl := clip.Rect(left).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, badgeJPEG, clip.Ellipse(rect).Op(gtx.Ops))
		cl.Pop()
	case isRaw:
		paint.FillShape(gtx.Ops, badgeRaw, clip.Ellipse(rect).Op(gtx.Ops))
	default:
		paint.FillShape(gtx.Ops, badgeJPEG, clip.Ellipse(rect).Op(gtx.Ops))
	}
}

// openViewerAt opens the photo viewer on the flat display-order file list,
// positioned at the file with the given id.
func (g *galleryScreen) openViewerAt(id int64) {
	files := g.flatFiles()
	idx := 0
	for i, f := range files {
		if f.ID == id {
			idx = i
			break
		}
	}
	g.ui.viewer.openAt(files, idx)
}

func (g *galleryScreen) contextMenu(gtx layout.Context) layout.Dimensions {
	// When the target is part of a multi-selection, the menu operates on the
	// whole selection.
	if n := len(g.selected); n > 1 && g.selected[g.menuTarget.ID] {
		entries := []component.MenuEntry{
			{Label: fmt.Sprintf("Copy %d paths", n), Click: &g.menuCopy},
			{Separator: true},
			{Label: fmt.Sprintf("Delete %d files", n), Click: &g.menuDelete, Danger: true},
		}
		return g.menu.List(gtx, &g.menuTarget, entries)
	}
	entries := []component.MenuEntry{
		{Label: "Open in Explorer", Click: &g.menuOpenExp},
		{Label: "Copy path", Click: &g.menuCopy},
		{Label: "Properties", Click: &g.menuProps},
		{Label: "Show duplicate group", Click: &g.menuDupGroup},
		{Separator: true},
		{Label: "Delete", Click: &g.menuDelete, Danger: true},
	}
	return g.menu.List(gtx, &g.menuTarget, entries)
}

// selectionFiles returns the selected files in display order, or just the
// menu target when the selection does not apply.
func (g *galleryScreen) selectionFiles() []db.FileData {
	if len(g.selected) > 1 && g.selected[g.menuTarget.ID] {
		var out []db.FileData
		for _, f := range g.flatFiles() {
			if g.selected[f.ID] {
				out = append(out, f)
			}
		}
		return out
	}
	return []db.FileData{g.menuTarget}
}

func (g *galleryScreen) handleMenu(gtx layout.Context) {
	if g.menuOpenExp.Clicked(gtx) {
		go revealInExplorer(g.menuTarget.Path())
	}
	if g.menuCopy.Clicked(gtx) {
		files := g.selectionFiles()
		paths := make([]string, len(files))
		for i, f := range files {
			paths[i] = f.Path()
		}
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: readCloser(strings.Join(paths, "\n"))})
	}
	if g.menuProps.Clicked(gtx) {
		f := g.menuTarget
		msg := "Name: " + f.Name +
			"\nDirectory: " + f.Directory +
			"\nType: " + f.FileType +
			"\nSize: " + fmt.Sprintf("%.2f MB", f.SizeMB) +
			"\nCreated: " + formatTime(f.CreationTime) +
			"\nDuplicates: " + fmt.Sprintf("%d", f.DuplicatesCount) +
			"\nHash: " + f.Hash
		g.ui.showInfo("File properties", msg)
	}
	if g.menuDupGroup.Clicked(gtx) {
		f := g.menuTarget
		if f.DuplicatesCount > 1 {
			// Jump to the table filtered to this file's duplicate group.
			g.ui.table.showDuplicateGroup(f)
			g.ui.settingsOpen = false
			g.ui.SetSection(sectionTable)
		} else {
			g.ui.showInfo("Duplicates", "\""+f.Name+"\" has no duplicates.")
		}
	}
	if g.menuDelete.Clicked(gtx) {
		g.deleteFiles(g.selectionFiles())
	}
}
