package ui

// viewerScreen is the full-window photo viewer opened from a gallery tile.
// It shows the already-loaded gallery thumbnail instantly, decodes the full
// frame at screen resolution in the background (with ±1 prefetch and a small
// LRU), and navigates with ←/→, the mouse wheel or side clicks. Esc, the ✕
// button or a double click close it.

import (
	"fmt"
	"image"
	"image/color"

	"github.com/nanorele/gio/f32"

	"rollus/internal/db"
	"rollus/internal/theme"
	"rollus/internal/thumb"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/io/key"
	"github.com/nanorele/gio/io/pointer"

	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

const viewerCacheCap = 5 // full frames kept in memory (a few MB each)

type viewReq struct {
	idx, gen, px int
	path         string
	hi           bool // high-resolution refinement for zooming
}

type viewRes struct {
	idx, gen, px int
	img          image.Image
	meta         thumb.ViewMeta
	ok           bool
	hi           bool
}

type viewerScreen struct {
	ui      *AppUI
	visible bool
	files   []db.FileData
	idx     int
	gen     int // generation; results from an older session are dropped

	cache   map[int]paint.ImageOp
	meta    map[int]thumb.ViewMeta
	order   []int // LRU, most recent last
	loading map[int]bool

	reqs    chan viewReq
	results chan viewRes

	// zoom/pan state for the current frame (reset on navigation).
	zoom    float32 // 1 = fit to window
	pan     f32.Point
	lastPtr f32.Point
	panning bool

	// hi is the zoomed-in refinement of the current frame: decoded at
	// zoom-times-screen resolution once the user zooms past the base decode.
	hi struct {
		idx, px int
		op      paint.ImageOp
		loading bool
	}

	showInfo bool
	closeBtn widget.Clickable
	infoBtn  widget.Clickable
	// deadZones are last-frame rects of overlay UI (panel, buttons, minimap);
	// presses inside them must not trigger the page-turn click zones.
	deadZones []image.Rectangle

	// context menu (opens at the cursor, clamped to the viewer bounds)
	ctxArea     component.ContextArea
	menu        component.AnchoredMenu
	menuOpenExp widget.Clickable
	menuCopy    widget.Clickable
	menuProps   widget.Clickable
	menuDelete  widget.Clickable
}

func newViewerScreen(ui *AppUI) *viewerScreen {
	v := &viewerScreen{
		ui:       ui,
		cache:    map[int]paint.ImageOp{},
		meta:     map[int]thumb.ViewMeta{},
		loading:  map[int]bool{},
		reqs:     make(chan viewReq, 8),
		results:  make(chan viewRes, 8),
		zoom:     1,
		showInfo: true,
	}
	v.menu = component.AnchoredMenu{Theme: ui.Theme, Colors: theme.MenuColors(), MinWidthDp: 190}
	for range 2 {
		go v.worker()
	}
	return v
}

func (v *viewerScreen) worker() {
	for req := range v.reqs {
		img, meta, err := thumb.DecodeView(req.path, req.px)
		v.results <- viewRes{idx: req.idx, gen: req.gen, px: req.px, img: img, meta: meta, ok: err == nil, hi: req.hi}
		v.ui.Window.Invalidate()
	}
}

// openAt shows the viewer over the given file list at index idx.
func (v *viewerScreen) openAt(files []db.FileData, idx int) {
	if len(files) == 0 || idx < 0 || idx >= len(files) {
		return
	}
	v.visible = true
	v.files = files
	v.idx = idx
	v.gen++
	clear(v.cache)
	clear(v.meta)
	clear(v.loading)
	v.order = v.order[:0]
	v.resetView()
	v.ui.Window.Invalidate()
}

func (v *viewerScreen) close() {
	v.visible = false
	v.files = nil
	clear(v.cache)
	clear(v.meta)
	clear(v.loading)
	v.order = v.order[:0]
	v.ui.Window.Invalidate()
}

func (v *viewerScreen) resetView() {
	v.zoom = 1
	v.pan = f32.Point{}
	v.panning = false
	v.hi.idx = -1
	v.hi.op = paint.ImageOp{}
	v.hi.loading = false
}

func (v *viewerScreen) step(d int) {
	n := len(v.files)
	if n == 0 {
		return
	}
	v.idx = (v.idx + d + n) % n
	v.resetView()
	v.ui.Window.Invalidate()
}

func (v *viewerScreen) drainResults() {
	for {
		select {
		case r := <-v.results:
			if r.gen != v.gen {
				continue
			}
			if r.hi {
				v.hi.loading = false
				if r.ok && r.img != nil && r.idx == v.idx {
					v.hi.idx = r.idx
					v.hi.px = r.px
					v.hi.op = paint.NewImageOp(r.img)
				}
				continue
			}
			v.loading[r.idx] = false
			if r.ok && r.img != nil {
				v.put(r.idx, paint.NewImageOp(r.img))
				v.meta[r.idx] = r.meta
			}
		default:
			return
		}
	}
}

// put stores a decoded frame, evicting the least recently shown beyond cap.
func (v *viewerScreen) put(idx int, op paint.ImageOp) {
	if _, ok := v.cache[idx]; !ok {
		v.order = append(v.order, idx)
	}
	v.cache[idx] = op
	if len(v.order) > viewerCacheCap {
		drop := v.order[0]
		v.order = v.order[1:]
		delete(v.cache, drop)
		delete(v.meta, drop)
	}
}

// request queues a decode for idx unless cached or in flight.
func (v *viewerScreen) request(idx, px int) {
	if idx < 0 || idx >= len(v.files) {
		return
	}
	if _, ok := v.cache[idx]; ok || v.loading[idx] {
		return
	}
	select {
	case v.reqs <- viewReq{idx: idx, gen: v.gen, px: px, path: v.files[idx].Path()}:
		v.loading[idx] = true
	default: // queue full; retried next frame
	}
}

func (v *viewerScreen) layout(gtx layout.Context) {
	if !v.visible {
		return
	}
	v.drainResults()

	sz := gtx.Constraints.Max
	// The viewer owns the whole window: an opaque input area below our
	// widgets swallows clicks/scrolls so the gallery cannot react.
	defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, v)
	gtx.Execute(key.FocusCmd{Tag: v})
	v.handleInput(gtx)
	if !v.visible { // closed by this frame's input
		return
	}

	paint.FillShape(gtx.Ops, color.NRGBA{R: 0x0A, G: 0x0A, B: 0x0C, A: 0xFF}, clip.Rect{Max: sz}.Op())

	f := v.files[v.idx]
	// Decode the current frame at screen resolution and prefetch neighbours.
	px := max(sz.X, sz.Y)
	v.request(v.idx, px)
	v.request(v.idx+1, px)
	v.request(v.idx-1, px)

	// Full frame when ready, else the gallery thumbnail as an instant stand-in.
	srcOp, full := v.cache[v.idx]
	if !full {
		srcOp = v.ui.gallery.loaded[f.ID] // zero value renders nothing
	}
	// Zooming past the base screen-resolution decode requests a refinement at
	// zoom×screen resolution (capped); use it once it arrives.
	if full && v.zoom >= 2 {
		need := min(int(float32(px)*v.zoom), 12000)
		if v.hi.idx != v.idx || (v.hi.px < need && v.hi.op.Size().X > 0) {
			v.requestHi(need)
		}
	}
	if v.hi.idx == v.idx && v.hi.op.Size().X > 0 {
		srcOp = v.hi.op
	}
	v.drawImage(gtx, srcOp, sz)

	v.deadZones = v.deadZones[:0]
	if v.showInfo {
		v.layoutInfoPanel(gtx, f, full)
	}
	v.layoutButtons(gtx)
	if !v.visible { // the ✕ button may have closed the viewer this frame
		return
	}
	v.drawMinimap(gtx, srcOp, sz)
	v.layoutContextMenu(gtx, sz)
}

// inDeadZone reports whether a point falls on overlay UI drawn last frame.
func (v *viewerScreen) inDeadZone(p f32.Point) bool {
	pt := image.Pt(int(p.X), int(p.Y))
	for _, r := range v.deadZones {
		if pt.In(r) {
			return true
		}
	}
	return false
}

// drawMinimap shows the whole frame with the current viewport outlined while
// zoomed in, in the bottom-right corner.
func (v *viewerScreen) drawMinimap(gtx layout.Context, srcOp paint.ImageOp, sz image.Point) {
	isz := srcOp.Size()
	if v.zoom <= 1 || isz.X <= 0 || isz.Y <= 0 {
		return
	}
	maxSide := gtx.Dp(unit.Dp(140))
	ms := v.fitScale(image.Pt(maxSide, maxSide), isz)
	mw, mh := int(float32(isz.X)*ms), int(float32(isz.Y)*ms)
	m := gtx.Dp(unit.Dp(10))
	origin := image.Pt(sz.X-mw-m, sz.Y-mh-m)

	off := op.Offset(origin).Push(gtx.Ops)
	// Frame content.
	tr := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(ms, ms))).Push(gtx.Ops)
	cl := clip.Rect{Max: isz}.Push(gtx.Ops)
	srcOp.Filter = paint.FilterLinear
	srcOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	cl.Pop()
	tr.Pop()
	// Dim + border.
	paint.FillShape(gtx.Ops, color.NRGBA{A: 0x50}, clip.Rect{Max: image.Pt(mw, mh)}.Op())
	paint.FillShape(gtx.Ops, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0x90}, clip.Stroke{
		Path: clip.Rect{Max: image.Pt(mw, mh)}.Path(), Width: 1,
	}.Op())

	// Viewport rectangle: the on-screen window mapped back into the frame.
	s := v.fitScale(sz, isz) * v.zoom
	w, h := float32(isz.X)*s, float32(isz.Y)*s
	imgOrig := f32.Pt((float32(sz.X)-w)/2+v.pan.X, (float32(sz.Y)-h)/2+v.pan.Y)
	vx0 := (0 - imgOrig.X) / s * ms
	vy0 := (0 - imgOrig.Y) / s * ms
	vx1 := (float32(sz.X) - imgOrig.X) / s * ms
	vy1 := (float32(sz.Y) - imgOrig.Y) / s * ms
	vr := image.Rect(
		max(int(vx0), 0), max(int(vy0), 0),
		min(int(vx1), mw), min(int(vy1), mh))
	if vr.Dx() > 0 && vr.Dy() > 0 {
		paint.FillShape(gtx.Ops, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xE0}, clip.Stroke{
			Path: clip.Rect(vr).Path(), Width: float32(gtx.Dp(unit.Dp(1))),
		}.Op())
	}
	off.Pop()

	v.deadZones = append(v.deadZones, image.Rectangle{Min: origin, Max: origin.Add(image.Pt(mw, mh))})
}

// requestHi queues a high-resolution refinement decode of the current frame.
func (v *viewerScreen) requestHi(px int) {
	if v.hi.loading {
		return
	}
	select {
	case v.reqs <- viewReq{idx: v.idx, gen: v.gen, px: px, path: v.files[v.idx].Path(), hi: true}:
		v.hi.loading = true
	default:
	}
}

// layoutContextMenu opens the file menu at the cursor, clamped to the viewer.
func (v *viewerScreen) layoutContextMenu(gtx layout.Context, sz image.Point) {
	if len(v.files) == 0 || v.idx >= len(v.files) {
		return
	}
	f := v.files[v.idx]
	if v.menuOpenExp.Clicked(gtx) {
		go revealInExplorer(f.Path())
	}
	if v.menuCopy.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: readCloser(f.Path())})
	}
	if v.menuProps.Clicked(gtx) {
		m := v.meta[v.idx]
		msg := "Name: " + f.Name +
			"\nDirectory: " + f.Directory +
			fmt.Sprintf("\nSize: %.2f MB", f.SizeMB) +
			fmt.Sprintf("\nDimensions: %d × %d", m.Width, m.Height) +
			"\nHash: " + f.Hash
		v.ui.showInfo("File properties", msg)
	}
	if v.menuDelete.Clicked(gtx) {
		v.ui.confirm("Delete file", "Remove \""+f.Name+"\" from the database?", func() {
			v.deleteCurrent()
		})
	}

	cgtx := gtx
	cgtx.Constraints.Min = sz
	v.ctxArea.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		entries := []component.MenuEntry{
			{Label: "Open in Explorer", Click: &v.menuOpenExp},
			{Label: "Copy path", Click: &v.menuCopy},
			{Label: "Properties", Click: &v.menuProps},
			{Separator: true},
			{Label: "Delete", Click: &v.menuDelete, Danger: true},
		}
		return v.menu.List(gtx, v, entries)
	})
}

// deleteCurrent removes the shown file from the DB and advances.
func (v *viewerScreen) deleteCurrent() {
	if v.ui.DB == nil || len(v.files) == 0 {
		return
	}
	_ = v.ui.DB.DeleteFile(v.files[v.idx].ID)
	v.files = append(v.files[:v.idx], v.files[v.idx+1:]...)
	clear(v.cache)
	clear(v.meta)
	clear(v.loading)
	v.order = v.order[:0]
	v.resetView()
	v.ui.gallery.reload()
	if len(v.files) == 0 {
		v.close()
		return
	}
	if v.idx >= len(v.files) {
		v.idx = len(v.files) - 1
	}
	v.ui.Window.Invalidate()
}

// drawImage renders the frame fitted to the viewport, then scaled by the
// current zoom around the pan offset. Panning is clamped so the frame can
// never be dragged out of view.
func (v *viewerScreen) drawImage(gtx layout.Context, srcOp paint.ImageOp, sz image.Point) {
	isz := srcOp.Size()
	if isz.X <= 0 || isz.Y <= 0 {
		return
	}
	s := v.fitScale(sz, isz) * v.zoom
	w := float32(isz.X) * s
	h := float32(isz.Y) * s
	maxPanX := max((w-float32(sz.X))/2, 0)
	maxPanY := max((h-float32(sz.Y))/2, 0)
	v.pan.X = min(max(v.pan.X, -maxPanX), maxPanX)
	v.pan.Y = min(max(v.pan.Y, -maxPanY), maxPanY)
	off := f32.Pt((float32(sz.X)-w)/2+v.pan.X, (float32(sz.Y)-h)/2+v.pan.Y)

	defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(s, s)).Offset(off)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: isz}.Push(gtx.Ops).Pop()
	srcOp.Filter = paint.FilterLinear
	srcOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// fitScale returns the contain-fit scale of an isz image inside sz.
func (v *viewerScreen) fitScale(sz, isz image.Point) float32 {
	if isz.X <= 0 || isz.Y <= 0 {
		return 1
	}
	return min(float32(sz.X)/float32(isz.X), float32(sz.Y)/float32(isz.Y))
}

// handleInput processes keys, wheel (navigate / Ctrl-zoom), drag-pan and
// click zones.
func (v *viewerScreen) handleInput(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: v}, // makes the tag focusable at all
			key.Filter{Focus: v, Name: key.NameLeftArrow},
			key.Filter{Focus: v, Name: key.NameRightArrow},
			key.Filter{Focus: v, Name: key.NameEscape},
			key.Filter{Focus: v, Name: key.NameHome},
			key.Filter{Focus: v, Name: key.NameEnd},
			key.Filter{Focus: v, Name: key.NameSpace},
			key.Filter{Focus: v, Name: "I"},
			key.Filter{Focus: v, Name: "0"},
			key.Filter{Focus: v, Name: "+", Required: key.ModCtrl},
			key.Filter{Focus: v, Name: "=", Required: key.ModCtrl},
			key.Filter{Focus: v, Name: "-", Required: key.ModCtrl},
			pointer.Filter{
				Target:  v,
				Kinds:   pointer.Press | pointer.Release | pointer.Drag | pointer.Scroll,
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
			case key.NameLeftArrow:
				v.step(-1)
			case key.NameRightArrow, key.NameSpace:
				v.step(1)
			case key.NameHome:
				v.idx = 0
				v.resetView()
				v.ui.Window.Invalidate()
			case key.NameEnd:
				v.idx = len(v.files) - 1
				v.resetView()
				v.ui.Window.Invalidate()
			case "I":
				v.showInfo = !v.showInfo
				v.ui.Window.Invalidate()
			case "0":
				v.resetView()
				v.ui.Window.Invalidate()
			case "+", "=":
				sz := gtx.Constraints.Max
				v.zoomAt(gtx, f32.Pt(float32(sz.X)/2, float32(sz.Y)/2), 1.2)
			case "-":
				sz := gtx.Constraints.Max
				v.zoomAt(gtx, f32.Pt(float32(sz.X)/2, float32(sz.Y)/2), 1/1.2)
			case key.NameEscape:
				if v.ctxArea.Active() {
					v.ctxArea.Dismiss()
					v.ui.Window.Invalidate()
					continue
				}
				v.close()
				return
			}
		case pointer.Event:
			switch e.Kind {
			case pointer.Scroll:
				if e.Modifiers.Contain(key.ModCtrl) {
					factor := float32(1.2)
					if e.Scroll.Y > 0 {
						factor = 1 / factor
					}
					v.zoomAt(gtx, e.Position, factor)
				} else if e.Scroll.Y > 0 {
					v.step(1)
				} else if e.Scroll.Y < 0 {
					v.step(-1)
				}
			case pointer.Press:
				if !e.Buttons.Contain(pointer.ButtonPrimary) || v.inDeadZone(e.Position) {
					continue
				}
				v.lastPtr = e.Position
				if v.zoom > 1 {
					v.panning = true
					continue
				}
				w := gtx.Constraints.Max.X
				switch {
				case int(e.Position.X) < w/4:
					v.step(-1)
				case int(e.Position.X) > w*3/4:
					v.step(1)
				}
			case pointer.Drag:
				if v.panning {
					v.pan = v.pan.Add(e.Position.Sub(v.lastPtr))
					v.lastPtr = e.Position
					v.ui.Window.Invalidate()
				}
			case pointer.Release, pointer.Cancel:
				v.panning = false
			}
		}
	}
}

// zoomAt scales the view around the given pointer position, keeping the image
// point under the cursor fixed on screen.
func (v *viewerScreen) zoomAt(gtx layout.Context, pos f32.Point, factor float32) {
	nz := min(max(v.zoom*factor, 1), 8)
	if nz == v.zoom {
		return
	}
	sz := gtx.Constraints.Max
	isz := image.Point{}
	if op, ok := v.cache[v.idx]; ok {
		isz = op.Size()
	} else if op, ok := v.ui.gallery.loaded[v.files[v.idx].ID]; ok {
		isz = op.Size()
	}
	if isz.X > 0 {
		s0 := v.fitScale(sz, isz)
		oldS, newS := s0*v.zoom, s0*nz
		// screen = base(s) + pan + p·s, with base centred; keep `screen` fixed.
		base := func(s float32) f32.Point {
			return f32.Pt((float32(sz.X)-float32(isz.X)*s)/2, (float32(sz.Y)-float32(isz.Y)*s)/2)
		}
		p := pos.Sub(base(oldS)).Sub(v.pan).Div(oldS)
		v.pan = pos.Sub(base(newS)).Sub(p.Mul(newS))
	}
	v.zoom = nz
	if nz == 1 {
		v.pan = f32.Point{}
	}
	v.ui.Window.Invalidate()
}

// layoutInfoPanel draws the extended EXIF panel in the top-left corner.
func (v *viewerScreen) layoutInfoPanel(gtx layout.Context, f db.FileData, full bool) {
	m := v.meta[v.idx]
	lines := []string{
		f.Name,
		fmt.Sprintf("%d / %d", v.idx+1, len(v.files)),
		fmt.Sprintf("%.2f MB", f.SizeMB),
	}
	if m.Width > 0 && m.Height > 0 {
		lines = append(lines, fmt.Sprintf("%d × %d", m.Width, m.Height))
	}
	if m.Taken != "" {
		lines = append(lines, m.Taken)
	} else if !f.CreationTime.IsZero() {
		lines = append(lines, formatTime(f.CreationTime))
	}
	if m.Camera != "" {
		lines = append(lines, m.Camera)
	}
	if m.Lens != "" {
		lines = append(lines, m.Lens)
	}
	shot := joinNonEmpty("   ", m.Exposure, m.Aperture, m.ISO, m.Focal)
	if shot != "" {
		lines = append(lines, shot)
	}
	if v.zoom > 1 {
		lines = append(lines, fmt.Sprintf("zoom %.0f%%", v.zoom*100))
	}
	if !full {
		lines = append(lines, "loading…")
	}

	pad := gtx.Dp(unit.Dp(10))
	lineGap := gtx.Dp(unit.Dp(3))

	// Fixed light-on-dark colours: the panel floats over arbitrary photo
	// content, so it must not follow the app theme (a light theme would put
	// dark text on the dark backdrop).
	fgTitle := color.NRGBA{R: 0xF2, G: 0xF2, B: 0xF2, A: 0xFF}
	fgBody := color.NRGBA{R: 0xCC, G: 0xCC, B: 0xCC, A: 0xFF}

	// Measure and draw the labels into a macro to size the backdrop.
	macro := op.Record(gtx.Ops)
	maxW, y := 0, 0
	for i, s := range lines {
		lgtx := gtx
		lgtx.Constraints.Min = image.Point{}
		lo := op.Offset(image.Pt(pad, pad+y)).Push(gtx.Ops)
		size := unit.Sp(12)
		col := fgBody
		if i == 0 {
			size = unit.Sp(13)
			col = fgTitle
		}
		l := material.Label(v.ui.Theme, size, s)
		l.Color = col
		l.MaxLines = 1
		d := l.Layout(lgtx)
		lo.Pop()
		maxW = max(maxW, d.Size.X)
		y += d.Size.Y + lineGap
	}
	call := macro.Stop()

	w := maxW + 2*pad
	h := y - lineGap + 2*pad
	rr := gtx.Dp(unit.Dp(6))
	mrg := gtx.Dp(unit.Dp(8))
	off := op.Offset(image.Pt(mrg, mrg)).Push(gtx.Ops)
	paint.FillShape(gtx.Ops, color.NRGBA{A: 0xC8},
		clip.UniformRRect(image.Rectangle{Max: image.Pt(w, h)}, rr).Op(gtx.Ops))
	call.Add(gtx.Ops)
	off.Pop()
	v.deadZones = append(v.deadZones, image.Rect(mrg, mrg, mrg+w, mrg+h))
}

func joinNonEmpty(sep string, parts ...string) string {
	out := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if out != "" {
			out += sep
		}
		out += p
	}
	return out
}

// layoutButtons draws the info toggle and close buttons in the top-right.
func (v *viewerScreen) layoutButtons(gtx layout.Context) {
	for v.infoBtn.Clicked(gtx) {
		v.showInfo = !v.showInfo
	}
	for v.closeBtn.Clicked(gtx) {
		v.close()
		return
	}
	s := gtx.Dp(unit.Dp(28))
	m := gtx.Dp(unit.Dp(8))
	p1 := image.Pt(gtx.Constraints.Max.X-s-m, m)
	p2 := image.Pt(gtx.Constraints.Max.X-2*(s+m), m)
	v.cornerButton(gtx, &v.closeBtn, "✕", p1, color.NRGBA{R: 0xC0, G: 0x30, B: 0x30, A: 0xC0})
	v.cornerButton(gtx, &v.infoBtn, "i", p2, color.NRGBA{R: 0x40, G: 0x60, B: 0x90, A: 0xC0})
	v.deadZones = append(v.deadZones,
		image.Rectangle{Min: p1, Max: p1.Add(image.Pt(s, s))},
		image.Rectangle{Min: p2, Max: p2.Add(image.Pt(s, s))})
}

func (v *viewerScreen) cornerButton(gtx layout.Context, btn *widget.Clickable, label string, pos image.Point, hover color.NRGBA) {
	s := gtx.Dp(unit.Dp(28))
	off := op.Offset(pos).Push(gtx.Ops)
	cgtx := gtx
	cgtx.Constraints = layout.Exact(image.Pt(s, s))
	btn.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
		bg := color.NRGBA{A: 0x90}
		if btn.Hovered() {
			bg = hover
		}
		paint.FillShape(gtx.Ops, bg, clip.Ellipse(image.Rectangle{Max: image.Pt(s, s)}).Op(gtx.Ops))
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(v.ui.Theme, unit.Sp(14), label)
			l.Color = color.NRGBA{R: 0xF2, G: 0xF2, B: 0xF2, A: 0xFF} // fixed: floats over photos
			return l.Layout(gtx)
		})
	})
	off.Pop()
}
