package ui

import (
	"image"
	"image/color"

	"rollus/internal/theme"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

type modalKind int

const (
	modalInfo modalKind = iota
	modalError
	modalConfirm
)

// modal is a centered message box overlaying the whole window. Confirm dialogs
// invoke onYes when the primary button is clicked.
type modal struct {
	kind    modalKind
	title   string
	message string
	onYes   func()

	scrim  widget.Clickable
	okBtn  widget.Clickable
	yesBtn widget.Clickable
	noBtn  widget.Clickable
}

func (ui *AppUI) showInfo(title, message string) {
	ui.dialog = &modal{kind: modalInfo, title: title, message: message}
	ui.Window.Invalidate()
}

func (ui *AppUI) showError(title, message string) {
	ui.dialog = &modal{kind: modalError, title: title, message: message}
	ui.Window.Invalidate()
}

func (ui *AppUI) confirm(title, message string, onYes func()) {
	ui.dialog = &modal{kind: modalConfirm, title: title, message: message, onYes: onYes}
	ui.Window.Invalidate()
}

func (ui *AppUI) closeDialog() {
	ui.dialog = nil
	ui.Window.Invalidate()
}

// layoutModal draws the scrim and the centered card. It must be called last so
// it paints above everything else.
func (ui *AppUI) layoutModal(gtx layout.Context) layout.Dimensions {
	m := ui.dialog
	if m == nil {
		return layout.Dimensions{}
	}

	// Button handling.
	if m.scrim.Clicked(gtx) {
		ui.closeDialog()
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if m.okBtn.Clicked(gtx) {
		ui.closeDialog()
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if m.noBtn.Clicked(gtx) {
		ui.closeDialog()
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if m.yesBtn.Clicked(gtx) {
		fn := m.onYes
		ui.closeDialog()
		if fn != nil {
			fn()
		}
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	full := gtx.Constraints.Max

	// Scrim: dim the background and swallow clicks (cancel on outside click).
	m.scrim.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		paint.FillShape(gtx.Ops, theme.WithAlpha(theme.BgDark, 180), clip.Rect{Max: full}.Op())
		pointer.CursorDefault.Add(gtx.Ops)
		return layout.Dimensions{Size: full}
	})

	// Card.
	gtx.Constraints.Max = full
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = min(gtx.Dp(unit.Dp(420)), full.X-40)
		gtx.Constraints.Max.X = gtx.Constraints.Min.X
		return ui.modalCard(gtx, m)
	})
	return layout.Dimensions{Size: full}
}

func (ui *AppUI) modalCard(gtx layout.Context, m *modal) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := layout.UniformInset(unit.Dp(18)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				t := material.Label(ui.Theme, unit.Sp(16), m.title)
				t.Font.Weight = 700
				t.Color = m.titleColor()
				return t.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				b := material.Body2(ui.Theme, m.message)
				b.Color = theme.Fg
				return b.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(18)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return ui.modalButtons(gtx, m)
				})
			}),
		)
	})
	call := macro.Stop()

	rr := gtx.Dp(unit.Dp(6))
	paint.FillShape(gtx.Ops, theme.BgMenu, clip.UniformRRect(image.Rectangle{Max: dims.Size}, rr).Op(gtx.Ops))
	call.Add(gtx.Ops)
	return dims
}

func (ui *AppUI) modalButtons(gtx layout.Context, m *modal) layout.Dimensions {
	if m.kind == modalConfirm {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ui.toolButton(gtx, &m.noBtn, "Cancel", false, true)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ui.toolButton(gtx, &m.yesBtn, "OK", true, true)
			}),
		)
	}
	return ui.toolButton(gtx, &m.okBtn, "OK", true, true)
}

func (m *modal) titleColor() color.NRGBA {
	if m.kind == modalError {
		return theme.Danger
	}
	return theme.Fg
}
