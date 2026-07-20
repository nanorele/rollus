package ui

import (
	"image"
	"image/color"
	"strconv"

	"rollus/internal/config"
	"rollus/internal/theme"

	"github.com/nanorele/gio-x/outlay"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// settingsScreen lets the user pick a theme from the registry.
type settingsScreen struct {
	ui    *AppUI
	list  widget.List
	cards []widget.Clickable
}

func newSettingsScreen(ui *AppUI) *settingsScreen {
	s := &settingsScreen{ui: ui, cards: make([]widget.Clickable, len(theme.Registry))}
	s.list.Axis = layout.Vertical
	return s
}

func (s *settingsScreen) layout(gtx layout.Context) layout.Dimensions {
	for i := range theme.Registry {
		if s.cards[i].Clicked(gtx) {
			s.ui.applyTheme(theme.Registry[i].ID)
		}
	}

	// Gallery grouping preferences.
	prevAlways := s.ui.alwaysExpand.Value
	prevVTB := s.ui.viewerTitleBar.Value
	for s.ui.collapseDec.Clicked(gtx) {
		s.ui.collapseAfter = max(s.ui.collapseAfter-10, config.CollapseAfterMin)
		s.ui.groupingChanged()
	}
	for s.ui.collapseInc.Clicked(gtx) {
		s.ui.collapseAfter = min(s.ui.collapseAfter+10, config.CollapseAfterMax)
		s.ui.groupingChanged()
	}
	for s.ui.selBorderDec.Clicked(gtx) {
		s.ui.selBorder = max(s.ui.selBorder-1, config.SelectionBorderMin)
		_ = config.Save(s.ui.currentSettings())
		s.ui.Window.Invalidate()
	}
	for s.ui.selBorderInc.Clicked(gtx) {
		s.ui.selBorder = min(s.ui.selBorder+1, config.SelectionBorderMax)
		_ = config.Save(s.ui.currentSettings())
		s.ui.Window.Invalidate()
	}

	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	dims := layout.UniformInset(unit.Dp(18)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				t := material.Label(s.ui.Theme, unit.Sp(18), "Settings")
				t.Font.Weight = 700
				t.Color = theme.Fg
				return t.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(s.ui.Theme, unit.Sp(13), "Gallery")
				l.Color = theme.FgMuted
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.ui.checkBox(gtx, &s.ui.alwaysExpand, "Always expand groups")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.collapseThresholdRow(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.stepperRow(gtx, "Selection border", &s.ui.selBorderDec, &s.ui.selBorderInc,
					s.ui.selBorder, s.ui.selBorder > config.SelectionBorderMin, s.ui.selBorder < config.SelectionBorderMax, "px")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.ui.checkBox(gtx, &s.ui.viewerTitleBar, "Show title bar in photo viewer")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(s.ui.Theme, unit.Sp(13), "Theme")
				l.Color = theme.FgMuted
				return l.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(s.ui.Theme, &s.list).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
					return outlay.FlowWrap{Alignment: layout.Start}.Layout(gtx, len(theme.Registry),
						func(gtx layout.Context, i int) layout.Dimensions {
							return s.themeCard(gtx, i)
						})
				})
			}),
		)
	})
	// The checkboxes consumed their clicks during layout; apply changes now.
	if s.ui.alwaysExpand.Value != prevAlways {
		s.ui.groupingChanged()
	}
	if s.ui.viewerTitleBar.Value != prevVTB {
		_ = config.Save(s.ui.currentSettings())
	}
	return dims
}

// collapseThresholdRow draws "Collapse groups larger than  [−] N [+] photos".
func (s *settingsScreen) collapseThresholdRow(gtx layout.Context) layout.Dimensions {
	return s.stepperRow(gtx, "Collapse groups larger than", &s.ui.collapseDec, &s.ui.collapseInc,
		s.ui.collapseAfter, s.ui.collapseAfter > config.CollapseAfterMin, s.ui.collapseAfter < config.CollapseAfterMax, "photos")
}

// stepperRow draws "<label>  [−] N [+] <suffix>" with all text vertically
// centred against the 26dp buttons.
func (s *settingsScreen) stepperRow(gtx layout.Context, label string, dec, inc *widget.Clickable, val int, canDec, canInc bool, suffix string) layout.Dimensions {
	h := gtx.Dp(unit.Dp(26))
	lbl := func(sp unit.Sp, txt string, col color.NRGBA) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.ui.boxedLabel(gtx, sp, txt, col, h)
		})
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		lbl(unit.Sp(13), label, theme.Fg),
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.ui.toolButton(gtx, dec, "−", false, canDec)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		lbl(unit.Sp(13), strconv.Itoa(val), theme.Fg),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.ui.toolButton(gtx, inc, "+", false, canInc)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		lbl(unit.Sp(12), suffix, theme.FgDim),
	)
}

func (s *settingsScreen) themeCard(gtx layout.Context, i int) layout.Dimensions {
	def := theme.Registry[i]
	selected := s.ui.themeID == def.ID
	p := def.Palette

	return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		cw := gtx.Dp(unit.Dp(190))
		ch := gtx.Dp(unit.Dp(120))
		return s.cards[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(cw, ch))
			rr := gtx.Dp(unit.Dp(6))

			// Card background = theme's own Bg (a live preview).
			paint.FillShape(gtx.Ops, p.Bg, clip.UniformRRect(image.Rectangle{Max: image.Pt(cw, ch)}, rr).Op(gtx.Ops))

			// Preview content: accent title bar + a few text lines.
			s.previewContent(gtx, def, cw)

			// Selection / hover border.
			border := p.BorderLight
			bw := float32(gtx.Dp(unit.Dp(1)))
			if selected {
				border = theme.Accent
				bw = float32(gtx.Dp(unit.Dp(2)))
			} else if s.cards[i].Hovered() {
				border = p.Fg
			}
			paint.FillShape(gtx.Ops, border, clip.Stroke{
				Path:  clip.UniformRRect(image.Rectangle{Max: image.Pt(cw, ch)}, rr).Path(gtx.Ops),
				Width: bw,
			}.Op())
			return layout.Dimensions{Size: image.Pt(cw, ch)}
		})
	})
}

func (s *settingsScreen) previewContent(gtx layout.Context, def theme.Def, cw int) {
	p := def.Palette

	// Accent header strip with the vertically centered theme name.
	hb := gtx.Dp(unit.Dp(24))
	paint.FillShape(gtx.Ops, p.Accent, clip.Rect{Max: image.Pt(cw, hb)}.Op())

	strip := gtx
	strip.Constraints = layout.Exact(image.Pt(cw, hb))
	layout.W.Layout(strip, func(gtx layout.Context) layout.Dimensions {
		// Labels stretch to Min.Y; zero it so the text keeps its natural
		// height and Direction.W can actually centre it vertically.
		gtx.Constraints.Min.Y = 0
		return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				l := material.Label(s.ui.Theme, unit.Sp(12), def.Name)
				l.Color = p.AccentFg
				l.MaxLines = 1
				l.Truncator = "…"
				l.LineHeightScale = 1.0
				return l.Layout(gtx)
			})
	})

	// A few mock text lines in decreasing emphasis, plus a field swatch.
	x := gtx.Dp(unit.Dp(12))
	y := hb + gtx.Dp(unit.Dp(14))
	lineH := gtx.Dp(unit.Dp(8))
	gap := gtx.Dp(unit.Dp(10))
	inner := cw - 2*x
	rows := []struct {
		w int
		c color.NRGBA
	}{
		{inner, p.Fg},
		{inner * 3 / 4, p.FgMuted},
		{inner / 2, p.FgDim},
	}
	for _, r := range rows {
		paint.FillShape(gtx.Ops, r.c, clip.UniformRRect(
			image.Rect(x, y, x+r.w, y+lineH), lineH/2).Op(gtx.Ops))
		y += lineH + gap
	}
}
