package ui

import (
	"image"

	"rollus/internal/theme"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// checkBox draws a flat labelled checkbox: a bordered box with an accent fill
// and check mark when set. Unlike material.CheckBox it has no hover circle —
// hover only brightens the border.
func (ui *AppUI) checkBox(gtx layout.Context, b *widget.Bool, label string) layout.Dimensions {
	// Immediate mode: a state change must schedule the next frame explicitly.
	if b.Update(gtx) {
		ui.Window.Invalidate()
	}
	return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				box := gtx.Dp(unit.Dp(15))
				rr := gtx.Dp(unit.Dp(3))
				rect := image.Rectangle{Max: image.Pt(box, box)}
				if b.Value {
					paint.FillShape(gtx.Ops, theme.Accent, clip.UniformRRect(rect, rr).Op(gtx.Ops))
					cGtx := gtx
					cGtx.Constraints = layout.Exact(image.Pt(box, box))
					layout.Center.Layout(cGtx, func(gtx layout.Context) layout.Dimensions {
						s := gtx.Dp(unit.Dp(12))
						gtx.Constraints = layout.Exact(image.Pt(s, s))
						return iconCheck.Layout(gtx, theme.AccentFg)
					})
				} else {
					border := theme.BorderLight
					if b.Hovered() {
						border = theme.FgMuted
					}
					paint.FillShape(gtx.Ops, theme.BgField, clip.UniformRRect(rect, rr).Op(gtx.Ops))
					paint.FillShape(gtx.Ops, border, clip.Stroke{
						Path:  clip.UniformRRect(rect, rr).Path(gtx.Ops),
						Width: float32(gtx.Dp(unit.Dp(1))),
					}.Op())
				}
				return layout.Dimensions{Size: image.Pt(box, box)}
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(ui.Theme, unit.Sp(12), label)
				l.Color = theme.Fg
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
		)
	})
}
