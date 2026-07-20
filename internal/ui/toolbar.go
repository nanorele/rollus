package ui

import (
	"image"
	"image/color"
	"math"
	"strconv"

	"rollus/internal/config"
	"rollus/internal/theme"

	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// layoutToolbar draws the compact top strip: scan controls on the left, the
// gallery zoom controls on the right. The scan folder is chosen in a native
// folder dialog (or by dropping a folder onto the window) — there is no path
// field.
func (ui *AppUI) layoutToolbar(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(unit.Dp(34))
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	for ui.searchBtn.Clicked(gtx) {
		ui.scanViaPicker()
	}
	for ui.stopBtn.Clicked(gtx) {
		ui.stopScan()
	}
	for ui.dupBtn.Clicked(gtx) {
		ui.openDuplicates()
	}
	for ui.clearBtn.Clicked(gtx) {
		ui.confirm("Clear database", "Remove all catalogued files from the database?", func() {
			if ui.DB != nil {
				_ = ui.DB.Clear()
				ui.table.page = 0
				ui.table.reload()
			}
		})
	}
	for ui.zoomOutBtn.Clicked(gtx) {
		ui.stepGalleryZoom(-1)
	}
	for ui.zoomInBtn.Clicked(gtx) {
		ui.stepGalleryZoom(1)
	}

	scanning := ui.scanning.Load()
	sp := layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout)
	btn := func(b *widget.Clickable, label string, primary, enabled bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ui.toolButton(gtx, b, label, primary, enabled)
		})
	}

	children := []layout.FlexChild{
		btn(&ui.searchBtn, "Scan…", true, !scanning),
		sp,
		btn(&ui.stopBtn, "Stop", false, scanning),
		sp,
		btn(&ui.clearBtn, "Clear", false, !scanning),
		sp,
		btn(&ui.dupBtn, "Duplicates", false, true),
		layout.Flexed(1, layout.Spacer{}.Layout),
	}
	if ui.section == sectionGallery && !ui.settingsOpen {
		if n := ui.gallery.selectionCount(); n > 0 {
			for ui.gallery.clearSelBtn.Clicked(gtx) {
				ui.gallery.clearSelection()
			}
			children = append(children,
				btn(&ui.gallery.clearSelBtn, strconv.Itoa(n)+" selected  ✕", true, true),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			)
		}
		children = append(children,
			btn(&ui.zoomOutBtn, "−", false, true),
			sp,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				pct := int(float32(ui.gallery.zoomDp)/config.GalleryZoomDefault*100 + 0.5)
				return ui.boxedLabel(gtx, unit.Sp(12), strconv.Itoa(pct)+"%", theme.FgMuted, gtx.Dp(unit.Dp(26)))
			}),
			sp,
			btn(&ui.zoomInBtn, "+", false, true),
		)
	}

	return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
}

// toolButton is a standard toolbar button; primary uses the accent colour.
func (ui *AppUI) toolButton(gtx layout.Context, btn *widget.Clickable, label string, primary, enabled bool) layout.Dimensions {
	if !enabled {
		return ui.filledLabel(gtx, label, theme.BgField, theme.FgDisabled)
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := theme.BgField
		fg := theme.Fg
		switch {
		case primary && btn.Hovered():
			bg, fg = theme.AccentHover, theme.AccentFg
		case primary:
			bg, fg = theme.Accent, theme.AccentFg
		case btn.Hovered():
			bg = theme.BgHover
		}
		return ui.filledLabel(gtx, label, bg, fg)
	})
}

// Vertical metrics of the bundled Go font, in em units: the distance from the
// text box top to the baseline (ascent) and the height of a capital letter.
// One line of size sp is visually centred in a box of height h when its cap
// midline sits on h/2 — vCenterTop converts that into the label's y offset.
const (
	goFontAscentEm = 0.9448
	goFontCapEm    = 0.7159
)

// vCenterTop returns the y offset that vertically centres a single text line
// of size sp inside a box of height h.
func vCenterTop(gtx layout.Context, sp unit.Sp, h int) int {
	px := float64(gtx.Sp(sp))
	baseline := float64(h)/2 + goFontCapEm*px/2
	return int(math.Round(baseline - goFontAscentEm*px))
}

// boxedLabel draws one line of text vertically centred in a box of height h.
func (ui *AppUI) boxedLabel(gtx layout.Context, sp unit.Sp, txt string, col color.NRGBA, h int) layout.Dimensions {
	l := material.Label(ui.Theme, sp, txt)
	l.Color = col
	l.MaxLines = 1

	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	tdims := l.Layout(tgtx)
	call := macro.Stop()

	off := op.Offset(image.Pt(0, vCenterTop(gtx, sp, h))).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: image.Pt(tdims.Size.X, h)}
}

// filledLabel draws a fixed-height rounded button with the text centred both
// horizontally and vertically (by font metrics, not by the text line box —
// the line box carries uneven space above and below the glyphs).
func (ui *AppUI) filledLabel(gtx layout.Context, label string, bg, fg color.NRGBA) layout.Dimensions {
	l := material.Label(ui.Theme, unit.Sp(13), label)
	l.Color = fg
	l.MaxLines = 1

	macro := op.Record(gtx.Ops)
	tgtx := gtx
	tgtx.Constraints.Min = image.Point{}
	tdims := l.Layout(tgtx)
	call := macro.Stop()

	h := gtx.Dp(unit.Dp(26))
	w := tdims.Size.X + gtx.Dp(unit.Dp(24))
	rr := gtx.Dp(unit.Dp(4))
	paint.FillShape(gtx.Ops, bg, clip.UniformRRect(image.Rectangle{Max: image.Pt(w, h)}, rr).Op(gtx.Ops))
	off := op.Offset(image.Pt((w-tdims.Size.X)/2, vCenterTop(gtx, 13, h))).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: image.Pt(w, h)}
}
