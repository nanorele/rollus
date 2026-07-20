// Package theme holds the live application palette (package-level variables that
// widgets read directly) and adapters binding it to gio-x/component widgets.
// Palette definitions and the theme registry live in rollus/pkg/theme; Apply
// copies a chosen palette into the globals below.
package theme

import (
	"image/color"

	pkgtheme "rollus/pkg/theme"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/widget/material"
)

// Re-exports so UI code can reference themes without importing pkg/theme.
type (
	Palette = pkgtheme.Palette
	Def     = pkgtheme.Def
)

var (
	Registry   = pkgtheme.Registry
	PaletteFor = pkgtheme.PaletteFor
	Dark       = pkgtheme.Dark
)

// Live palette globals (default: Dark).
var (
	Bg          = Dark.Bg
	BgDark      = Dark.BgDark
	BgField     = Dark.BgField
	BgMenu      = Dark.BgMenu
	BgPopup     = Dark.BgPopup
	BgHover     = Dark.BgHover
	BgSelected  = withAlpha(Dark.Accent, 90)
	Border      = Dark.Border
	BorderLight = Dark.BorderLight
	Divider     = Dark.DividerLight
	Fg          = Dark.Fg
	FgMuted     = Dark.FgMuted
	FgDim       = Dark.FgDim
	FgDisabled  = Dark.FgDisabled
	White       = Dark.White
	Accent      = Dark.Accent
	AccentHover = Dark.AccentHover
	AccentDim   = Dark.AccentDim
	AccentFg    = Dark.AccentFg
	Danger      = Dark.Danger
	DangerFg    = Dark.DangerFg
	Cancel      = Dark.Cancel
	CloseHover  = Dark.CloseHover
	ScrollThumb = Dark.ScrollThumb

	// Scan progress bar colours are theme-independent by design.
	ProgressBg = color.NRGBA{R: 60, G: 60, B: 60, A: 255}
	ProgressLo = color.NRGBA{R: 0, G: 150, B: 255, A: 255}
	ProgressHi = color.NRGBA{R: 0, G: 200, B: 255, A: 255}

	Transparent = color.NRGBA{}
)

// Apply copies palette p into the live globals.
func Apply(p Palette) {
	Bg = p.Bg
	BgDark = p.BgDark
	BgField = p.BgField
	BgMenu = p.BgMenu
	BgPopup = p.BgPopup
	BgHover = p.BgHover
	BgSelected = withAlpha(p.Accent, 90)
	Border = p.Border
	BorderLight = p.BorderLight
	Divider = p.DividerLight
	Fg = p.Fg
	FgMuted = p.FgMuted
	FgDim = p.FgDim
	FgDisabled = p.FgDisabled
	White = p.White
	Accent = p.Accent
	AccentHover = p.AccentHover
	AccentDim = p.AccentDim
	AccentFg = p.AccentFg
	Danger = p.Danger
	DangerFg = p.DangerFg
	Cancel = p.Cancel
	CloseHover = p.CloseHover
	ScrollThumb = p.ScrollThumb
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA {
	c.A = a
	return c
}

// WithAlpha returns c with its alpha channel replaced.
func WithAlpha(c color.NRGBA, a uint8) color.NRGBA { return withAlpha(c, a) }

// ApplyMaterial fills the material theme's colour slots from the live globals.
func ApplyMaterial(th *material.Theme) {
	th.Bg = Bg
	th.Fg = Fg
	th.ContrastBg = Accent
	th.ContrastFg = AccentFg
}

// MenuColors adapts the palette to component.AnchoredMenu.
func MenuColors() component.MenuColors {
	return component.MenuColors{
		Surface:  BgMenu,
		Border:   BorderLight,
		Hover:    BgHover,
		Divider:  Divider,
		Fg:       Fg,
		Muted:    FgMuted,
		Disabled: FgDisabled,
		Danger:   Danger,
	}
}

// TableColors adapts the palette to component.ColumnTable.
func TableColors() component.TableColors {
	return component.TableColors{
		HeaderBg:     BgDark,
		HeaderFg:     FgMuted,
		Separator:    BorderLight,
		ResizeHandle: Accent,
	}
}
