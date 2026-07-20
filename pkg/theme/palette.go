// Package theme holds the brand-neutral colour palette definitions and the
// derivation utilities used to generate full palettes from a few base colours.
// It is UI-framework agnostic (only image/color) and carries no syntax-
// highlighting concerns, unlike the go-tracto original it derives from.
package theme

import "image/color"

// Palette is a complete set of UI colours for one theme.
type Palette struct {
	Bg           color.NRGBA
	BgDark       color.NRGBA
	BgField      color.NRGBA
	BgMenu       color.NRGBA
	BgPopup      color.NRGBA
	BgHover      color.NRGBA
	BgSecondary  color.NRGBA
	BgLoadMore   color.NRGBA
	BgDragHolder color.NRGBA
	BgDragGhost  color.NRGBA
	Border       color.NRGBA
	BorderLight  color.NRGBA
	Fg           color.NRGBA
	FgMuted      color.NRGBA
	FgDim        color.NRGBA
	FgHint       color.NRGBA
	FgDisabled   color.NRGBA
	White        color.NRGBA
	Accent       color.NRGBA
	AccentHover  color.NRGBA
	AccentDim    color.NRGBA
	AccentFg     color.NRGBA
	Danger       color.NRGBA
	DangerFg     color.NRGBA
	Cancel       color.NRGBA
	CloseHover   color.NRGBA
	ScrollThumb  color.NRGBA
	VarFound     color.NRGBA
	VarMissing   color.NRGBA
	DividerLight color.NRGBA
}
