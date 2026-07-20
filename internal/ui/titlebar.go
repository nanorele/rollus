package ui

import (
	"image"
	"time"

	"rollus/internal/theme"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/f32"
	"github.com/nanorele/gio/io/event"
	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/io/system"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// titleBar is a custom window title bar (the window is undecorated). It draws
// the app title, a Settings button, and minimize/maximize/close controls, and
// makes the empty area draggable with double-click-to-maximize.
type titleBar struct {
	btnClose    widget.Clickable
	btnMinimize widget.Clickable
	btnMaximize widget.Clickable
	settingsBtn widget.Clickable

	titleTag  struct{}
	lastClick time.Time
	maximized bool
}

const titleBarHeight = 30

// layout draws the title bar. settingsActive tints the Settings button; onSettings
// toggles the settings screen.
func (b *titleBar) layout(gtx layout.Context, th *material.Theme, win *app.Window, title string, settingsActive bool, onSettings func()) layout.Dimensions {
	height := gtx.Dp(unit.Dp(titleBarHeight))
	gtx.Constraints.Min.Y = height
	gtx.Constraints.Max.Y = height
	totalW := gtx.Constraints.Max.X

	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: image.Pt(totalW, height)}.Op())

	if win != nil {
		if b.btnClose.Clicked(gtx) {
			win.Perform(system.ActionClose)
		}
		if b.btnMinimize.Clicked(gtx) {
			win.Perform(system.ActionMinimize)
		}
		if b.btnMaximize.Clicked(gtx) {
			b.toggleMaximize(win)
		}
	}
	if b.settingsBtn.Clicked(gtx) && onSettings != nil {
		onSettings()
	}

	btnW := gtx.Dp(unit.Dp(46))
	const numBtns = 3
	minimizeStartX := totalW - btnW*numBtns

	// Window drag + double-click maximize over the empty title area.
	b.handleDrag(gtx, win)
	dragW := minimizeStartX
	if dragW > 0 {
		area := clip.Rect{Max: image.Pt(dragW, height)}.Push(gtx.Ops)
		event.Op(gtx.Ops, &b.titleTag)
		area.Pop()
	}

	// Title label.
	labelLeftPad := gtx.Dp(unit.Dp(12))
	labelMacro := op.Record(gtx.Ops)
	labelGtx := gtx
	labelGtx.Constraints.Min = image.Pt(0, height)
	lbl := material.Label(th, unit.Sp(12), title)
	lbl.Color = theme.FgMuted
	lbl.MaxLines = 1
	labelDim := layout.Center.Layout(labelGtx, lbl.Layout)
	labelCall := labelMacro.Stop()
	lo := op.Offset(image.Pt(labelLeftPad, 0)).Push(gtx.Ops)
	labelCall.Add(gtx.Ops)
	lo.Pop()

	// Settings button just after the title.
	settingsX := labelLeftPad + labelDim.Size.X + gtx.Dp(unit.Dp(10))
	so := op.Offset(image.Pt(settingsX, 0)).Push(gtx.Ops)
	b.layoutSettings(gtx, th, settingsActive)
	so.Pop()

	// Window controls (minimize / maximize / close).
	maxKind := 1
	if b.maximized {
		maxKind = 2
	}
	btns := [numBtns]struct {
		btn  *widget.Clickable
		kind int
	}{
		{&b.btnMinimize, 0},
		{&b.btnMaximize, maxKind},
		{&b.btnClose, 3},
	}
	for i, bb := range btns {
		off := op.Offset(image.Pt(minimizeStartX+i*btnW, 0)).Push(gtx.Ops)
		b.layoutCtrlBtn(gtx, th, bb.btn, bb.kind)
		off.Pop()
	}
	return layout.Dimensions{Size: image.Pt(totalW, height)}
}

func (b *titleBar) toggleMaximize(win *app.Window) {
	if b.maximized {
		win.Perform(system.ActionUnmaximize)
		b.maximized = false
	} else {
		win.Perform(system.ActionMaximize)
		b.maximized = true
	}
}

func (b *titleBar) handleDrag(gtx layout.Context, win *app.Window) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &b.titleTag, Kinds: pointer.Press | pointer.Drag})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok || e.Buttons != pointer.ButtonPrimary || win == nil {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			now := time.Now()
			if now.Sub(b.lastClick) <= 300*time.Millisecond {
				b.toggleMaximize(win)
				b.lastClick = time.Time{}
			} else {
				b.lastClick = now
			}
		case pointer.Drag:
			win.Perform(system.ActionMove)
		}
	}
}

func (b *titleBar) layoutSettings(gtx layout.Context, th *material.Theme, active bool) layout.Dimensions {
	size := image.Pt(gtx.Dp(unit.Dp(100)), gtx.Dp(unit.Dp(titleBarHeight)))
	gtx.Constraints.Min = size
	gtx.Constraints.Max = size
	col := theme.FgMuted
	if active {
		col = theme.Accent
	}
	return b.settingsBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		// Raise the window so the button remains clickable while dragging is armed.
		areaStack := clip.Rect{Max: size}.Push(gtx.Ops)
		system.ActionInputOp(system.ActionRaise).Add(gtx.Ops)
		areaStack.Pop()

		bg := theme.Bg
		if b.settingsBtn.Hovered() {
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					s := gtx.Dp(unit.Dp(15))
					gtx.Constraints = layout.Exact(image.Pt(s, s))
					return iconSettings.Layout(gtx, col)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, unit.Sp(12), "Settings")
					l.Color = col
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		})
	})
}

// layoutCtrlBtn draws one window control: kind 0=minimize, 1=maximize,
// 2=restore, 3=close.
func (b *titleBar) layoutCtrlBtn(gtx layout.Context, th *material.Theme, btn *widget.Clickable, kind int) layout.Dimensions {
	size := image.Pt(gtx.Dp(unit.Dp(46)), gtx.Dp(unit.Dp(titleBarHeight)))
	gtx.Constraints.Min = size
	gtx.Constraints.Max = size
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bg := theme.Bg
		fg := theme.Fg
		if btn.Hovered() {
			bg = theme.BgHover
			if kind == 3 {
				bg = theme.CloseHover
				fg = theme.White
			}
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		pointer.CursorPointer.Add(gtx.Ops)

		cx := float32(size.X/2) + 0.5
		cy := float32(size.Y/2) + 0.5
		rectPath := func(x, y, s float32) clip.PathSpec {
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(x, y))
			p.LineTo(f32.Pt(x+s, y))
			p.LineTo(f32.Pt(x+s, y+s))
			p.LineTo(f32.Pt(x, y+s))
			p.Close()
			return p.End()
		}
		switch kind {
		case 0: // minimize
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-5, cy))
			p.LineTo(f32.Pt(cx+5, cy))
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: p.End(), Width: 1}.Op())
		case 1: // maximize
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: rectPath(cx-4, cy-4, 8), Width: 1}.Op())
		case 2: // restore
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: rectPath(cx-1, cy-4, 7), Width: 1}.Op())
			paint.FillShape(gtx.Ops, bg, clip.Rect{
				Min: image.Pt(int(cx-4)-1, int(cy-1)-1),
				Max: image.Pt(int(cx-4+7)+2, int(cy-1+7)+2),
			}.Op())
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: rectPath(cx-4, cy-1, 7), Width: 1}.Op())
		case 3: // close
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(f32.Pt(cx-5, cy-5))
			p.LineTo(f32.Pt(cx+5, cy+5))
			p.MoveTo(f32.Pt(cx+5, cy-5))
			p.LineTo(f32.Pt(cx-5, cy+5))
			paint.FillShape(gtx.Ops, fg, clip.Stroke{Path: p.End(), Width: 1}.Op())
		}
		return layout.Dimensions{Size: size}
	})
}
