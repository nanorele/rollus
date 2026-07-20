package ui

import (
	"image"
	"strconv"

	"rollus/internal/theme"

	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget/material"
)

// layoutProgress draws a gradient scan-progress bar. It is only shown while a
// scan is running.
func (ui *AppUI) layoutProgress(gtx layout.Context) layout.Dimensions {
	if !ui.scanning.Load() {
		return layout.Dimensions{}
	}
	found := ui.scFound.Load()
	proc := ui.scProc.Load()

	h := gtx.Dp(unit.Dp(22))
	w := gtx.Constraints.Max.X
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h

	pad := gtx.Dp(unit.Dp(6))
	barW := w - 2*pad
	barH := h - 2*pad
	rr := barH / 2

	// Track.
	track := image.Rect(pad, pad, pad+barW, pad+barH)
	paint.FillShape(gtx.Ops, theme.ProgressBg, clip.UniformRRect(track, rr).Op(gtx.Ops))

	// Filled portion (gradient).
	var frac float64
	if found > 0 {
		frac = min(float64(proc)/float64(found), 1)
	}
	fillW := int(float64(barW) * frac)
	if fillW > 0 {
		fill := image.Rect(pad, pad, pad+fillW, pad+barH)
		st := clip.UniformRRect(fill, rr).Push(gtx.Ops)
		paint.LinearGradientOp{
			Stop1:  f32.Pt(float32(pad), 0),
			Stop2:  f32.Pt(float32(pad+barW), 0),
			Color1: theme.ProgressLo,
			Color2: theme.ProgressHi,
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		st.Pop()
	}

	// Centered label.
	label := "Scanned " + strconv.FormatInt(proc, 10) + " / found " + strconv.FormatInt(found, 10)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Label(ui.Theme, unit.Sp(11), label)
		l.Color = theme.White
		return l.Layout(gtx)
	})
	return layout.Dimensions{Size: image.Pt(w, h)}
}
