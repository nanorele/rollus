package ui

import (
	"image"
	"sort"
	"strconv"
	"strings"

	"rollus/internal/theme"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// dupGroup is a set of files sharing one hash.
type dupGroup struct {
	hash  string
	paths []string
}

// dupDialog is the duplicates browser overlay: a searchable, two-level list of
// hash groups and their file paths.
type dupDialog struct {
	groups   []dupGroup
	list     widget.List
	search   widget.Editor
	fullHash widget.Bool
	scrim    widget.Clickable
	closeBtn widget.Clickable
}

func (ui *AppUI) openDuplicates() {
	if ui.DB == nil {
		return
	}
	raw, err := ui.DB.DuplicateGroups()
	if err != nil {
		ui.showError("Duplicates", "Failed to load duplicates: "+err.Error())
		return
	}
	if len(raw) == 0 {
		ui.showInfo("Duplicates", "No duplicate files found.")
		return
	}
	groups := make([]dupGroup, 0, len(raw))
	for h, paths := range raw {
		groups = append(groups, dupGroup{hash: h, paths: paths})
	}
	sort.Slice(groups, func(i, j int) bool { return len(groups[i].paths) > len(groups[j].paths) })

	d := &dupDialog{groups: groups}
	d.list.Axis = layout.Vertical
	d.search.SingleLine = true
	ui.dup = d
	ui.Window.Invalidate()
}

func (ui *AppUI) closeDuplicates() {
	ui.dup = nil
	ui.Window.Invalidate()
}

// filtered returns the groups whose hash or any path matches the search text.
func (d *dupDialog) filtered() []dupGroup {
	q := strings.ToLower(strings.TrimSpace(d.search.Text()))
	if q == "" {
		return d.groups
	}
	var out []dupGroup
	for _, g := range d.groups {
		if strings.Contains(strings.ToLower(g.hash), q) {
			out = append(out, g)
			continue
		}
		var matched []string
		for _, p := range g.paths {
			if strings.Contains(strings.ToLower(p), q) {
				matched = append(matched, p)
			}
		}
		if len(matched) > 0 {
			out = append(out, dupGroup{hash: g.hash, paths: matched})
		}
	}
	return out
}

func (ui *AppUI) layoutDuplicates(gtx layout.Context) layout.Dimensions {
	d := ui.dup
	if d == nil {
		return layout.Dimensions{}
	}
	if d.scrim.Clicked(gtx) || d.closeBtn.Clicked(gtx) {
		ui.closeDuplicates()
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}

	full := gtx.Constraints.Max
	d.scrim.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		paint.FillShape(gtx.Ops, theme.WithAlpha(theme.BgDark, 180), clip.Rect{Max: full}.Op())
		return layout.Dimensions{Size: full}
	})

	gtx.Constraints.Max = full
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := min(gtx.Dp(unit.Dp(760)), full.X-40)
		h := min(gtx.Dp(unit.Dp(560)), full.Y-40)
		gtx.Constraints = layout.Exact(image.Pt(w, h))
		return ui.dupCard(gtx, d)
	})
	return layout.Dimensions{Size: full}
}

func (ui *AppUI) dupCard(gtx layout.Context, d *dupDialog) layout.Dimensions {
	sz := gtx.Constraints.Max
	rr := gtx.Dp(unit.Dp(6))
	paint.FillShape(gtx.Ops, theme.BgMenu, clip.UniformRRect(image.Rectangle{Max: sz}, rr).Op(gtx.Ops))

	groups := d.filtered()
	return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Header row: title + close.
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						t := material.Label(ui.Theme, unit.Sp(16), "Duplicate files")
						t.Font.Weight = 700
						t.Color = theme.Fg
						return t.Layout(gtx)
					}),
					layout.Flexed(1, layout.Spacer{}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ui.toolButton(gtx, &d.closeBtn, "Close", false, true)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			// Search + full-hash toggle.
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return ui.searchField(gtx, &d.search, "Filter by path or hash…")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ui.checkBox(gtx, &d.fullHash, "Full hash")
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			// Group list.
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(groups) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Body2(ui.Theme, "No matches.")
						l.Color = theme.FgDim
						return l.Layout(gtx)
					})
				}
				return component.VScrollList(gtx, ui.Theme, &d.list, len(groups), func(gtx layout.Context, i int) layout.Dimensions {
					return ui.dupGroupRow(gtx, d, groups[i])
				})
			}),
		)
	})
}

func (ui *AppUI) dupGroupRow(gtx layout.Context, d *dupDialog, g dupGroup) layout.Dimensions {
	hash := g.hash
	if !d.fullHash.Value && len(hash) > 16 {
		hash = hash[:16] + "…"
	}
	return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				macro := op.Record(gtx.Ops)
				lbl := material.Label(ui.Theme, unit.Sp(12), hash+"  ×"+strconv.Itoa(len(g.paths)))
				lbl.Font.Weight = 700
				lbl.Color = theme.Accent
				lbl.MaxLines = 1
				dims := layout.Inset{Left: unit.Dp(6), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, lbl.Layout)
				call := macro.Stop()
				paint.FillShape(gtx.Ops, theme.WithAlpha(theme.Accent, 24), clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Op())
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var children []layout.FlexChild
				for _, p := range g.paths {
					p := p
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(18), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx,
							func(gtx layout.Context) layout.Dimensions {
								l := material.Label(ui.Theme, unit.Sp(12), p)
								l.Color = theme.Fg
								l.MaxLines = 1
								l.Truncator = "…"
								return l.Layout(gtx)
							})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}),
		)
	})
}

// searchField draws a bordered editor field (shared style for filters/search).
func (ui *AppUI) searchField(gtx layout.Context, ed *widget.Editor, hint string) layout.Dimensions {
	return widget.Border{Color: theme.BorderLight, Width: unit.Dp(1), CornerRadius: unit.Dp(4)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					rr := gtx.Dp(unit.Dp(4))
					paint.FillShape(gtx.Ops, theme.BgField, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, rr).Op(gtx.Ops))
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							e := material.Editor(ui.Theme, ed, hint)
							e.Color = theme.Fg
							e.HintColor = theme.FgDim
							return e.Layout(gtx)
						})
				}),
			)
		})
}
