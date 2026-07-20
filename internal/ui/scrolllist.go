package ui

// vScrollListOverlay is a variant of the gio-x VScrollList that overlays the
// scrollbar on top of the content instead of reserving a right-hand gutter:
// gallery tiles fill the row to the very window edge, with the scrollbar
// floating above them.

import (
	"image"

	"github.com/nanorele/gio/io/pointer"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

func clampVS(v float32) float32 {
	if v >= 1 {
		return 1
	} else if v <= 0 {
		return 0
	}
	return v
}

// listViewport estimates the visible fraction of the list for the scrollbar.
func listViewport(lp layout.Position, elements, majorAxisSize int) (float32, float32) {
	if elements <= 0 || lp.Length <= 0 {
		return 0, 1
	}
	lengthEstPx := float32(lp.Length)
	elementLenEstPx := lengthEstPx / float32(elements)
	viewportStart := clampVS((float32(lp.First)*elementLenEstPx + float32(lp.Offset)) / lengthEstPx)
	viewportEnd := clampVS((float32(lp.First+lp.Count)*elementLenEstPx + float32(lp.OffsetLast)) / lengthEstPx)
	viewportFraction := viewportEnd - viewportStart
	visibleFraction := float32(majorAxisSize) / lengthEstPx
	err := visibleFraction - viewportFraction
	adjStart := viewportStart
	adjEnd := viewportEnd
	if viewportFraction < 1 {
		adjStart -= viewportStart / (1 - viewportFraction) * err
		adjEnd += (1 - viewportEnd) / (1 - viewportFraction) * err
	}
	return adjStart, adjEnd
}

// vScrollListOverlay lays out a vertical widget.List at full width and draws
// an overlay scrollbar on the right edge when the content overflows.
func vScrollListOverlay(gtx layout.Context, th *material.Theme, list *widget.List, length int, element layout.ListElement) layout.Dimensions {
	dims := list.Layout(gtx, length, element)

	start, end := listViewport(list.Position, length, dims.Size.Y)
	if start > 0 || end < 1 {
		sb := material.Scrollbar(th, &list.Scrollbar)
		sgtx := gtx
		sgtx.Constraints.Min = image.Pt(dims.Size.X, dims.Size.Y)
		sgtx.Constraints.Max = image.Pt(dims.Size.X, dims.Size.Y)
		bounds := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		layout.E.Layout(sgtx, func(gtx layout.Context) layout.Dimensions {
			bar := sb.Layout(gtx, layout.Vertical, start, end)
			if bar.Size.X > 0 {
				cl := clip.Rect{Max: bar.Size}.Push(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				cl.Pop()
			}
			return bar
		})
		bounds.Pop()

		if delta := list.Scrollbar.ScrollDistance(); delta != 0 {
			list.List.ScrollBy(delta * float32(length))
		}
	}
	return dims
}
