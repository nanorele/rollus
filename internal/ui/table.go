package ui

import (
	"fmt"
	"image"
	"time"

	"rollus/internal/db"
	"rollus/internal/theme"

	"github.com/nanorele/gio-x/component"
	"github.com/nanorele/gio/io/clipboard"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

const pageSize = 250

// tableCol describes one column of the file table.
type tableCol struct {
	title string
	sort  db.SortColumn
	width unit.Dp // 0 => flex (fills remaining width)
	align text.Alignment
	cell  func(f db.FileData) string
}

var tableColumns = []tableCol{
	{"Name", db.SortName, 0, text.Start, func(f db.FileData) string { return f.Name }},
	{"Directory", db.SortDirectory, 260, text.Start, func(f db.FileData) string { return f.Directory }},
	{"Ext", db.SortExtension, 56, text.Start, func(f db.FileData) string { return f.Extension }},
	{"Size, MB", db.SortSize, 84, text.End, func(f db.FileData) string { return fmt.Sprintf("%.2f", f.SizeMB) }},
	{"Type", db.SortType, 92, text.Start, func(f db.FileData) string { return f.FileType }},
	{"Dups", db.SortDuplicates, 52, text.End, func(f db.FileData) string { return fmt.Sprintf("%d", f.DuplicatesCount) }},
	{"Created", db.SortCreated, 132, text.Start, func(f db.FileData) string { return formatTime(f.CreationTime) }},
}

// tableScreen renders the paginated, sortable, filterable file table.
type tableScreen struct {
	ui    *AppUI
	table *component.ColumnTable
	list  widget.List

	sort         db.SortColumn
	desc         bool
	headerClicks []widget.Clickable

	page  int
	total int

	typeChecks map[string]*widget.Bool
	dupCheck   widget.Bool

	// hashFilter narrows the table to one duplicate group.
	hashFilter     string
	hashFilterName string
	clearHashBtn   widget.Clickable

	rows      []db.FileData
	rowClicks []widget.Clickable
	rowCtx    []component.ContextArea
	selected  int64

	menu         component.AnchoredMenu
	menuTarget   db.FileData
	menuDelete   widget.Clickable
	menuOpenExp  widget.Clickable
	menuCopy     widget.Clickable
	menuProps    widget.Clickable
	menuDupGroup widget.Clickable

	prevBtn widget.Clickable
	nextBtn widget.Clickable
}

func newTableScreen(ui *AppUI) *tableScreen {
	cols := make([]component.TableColumn, len(tableColumns))
	for i, c := range tableColumns {
		cols[i] = component.TableColumn{Title: c.title, Width: c.width, Align: c.align}
	}
	ts := &tableScreen{
		ui:           ui,
		table:        component.NewColumnTable(cols),
		sort:         db.SortName,
		headerClicks: make([]widget.Clickable, len(tableColumns)),
		typeChecks:   make(map[string]*widget.Bool, len(db.AllFileTypes)),
		selected:     -1,
	}
	ts.list.Axis = layout.Vertical
	for _, t := range db.AllFileTypes {
		b := &widget.Bool{Value: true}
		ts.typeChecks[t] = b
	}
	ts.menu = component.AnchoredMenu{Theme: ui.Theme, Colors: theme.MenuColors(), MinWidthDp: 190}
	return ts
}

// query builds the DB query from the current filter/sort/page state.
func (ts *tableScreen) query() db.Query {
	var types []string
	for _, t := range db.AllFileTypes {
		if ts.typeChecks[t].Value {
			types = append(types, t)
		}
	}
	// If every type is selected, omit the filter (faster, and "all" semantics).
	if len(types) == len(db.AllFileTypes) {
		types = nil
	}
	return db.Query{
		Types:          types,
		OnlyDuplicates: ts.dupCheck.Value,
		Hash:           ts.hashFilter,
		Sort:           ts.sort,
		Desc:           ts.desc,
		Limit:          pageSize,
		Offset:         ts.page * pageSize,
	}
}

// showDuplicateGroup narrows the table to the hash group of f.
func (ts *tableScreen) showDuplicateGroup(f db.FileData) {
	ts.hashFilter = f.Hash
	ts.hashFilterName = f.Name
	ts.page = 0
	ts.reload()
	ts.ui.Window.Invalidate()
}

// clearHashFilter restores the unfiltered table.
func (ts *tableScreen) clearHashFilter() {
	ts.hashFilter = ""
	ts.hashFilterName = ""
	ts.page = 0
	ts.reload()
	ts.ui.Window.Invalidate()
}

// reload refetches the current page from the database.
func (ts *tableScreen) reload() {
	if ts.ui.DB == nil {
		return
	}
	q := ts.query()
	total, err := ts.ui.DB.Count(db.Query{Types: q.Types, OnlyDuplicates: q.OnlyDuplicates, Hash: q.Hash})
	if err != nil {
		return
	}
	ts.total = total
	// Clamp the page if filters shrank the result set.
	if maxPage := ts.pageCount() - 1; ts.page > maxPage && maxPage >= 0 {
		ts.page = maxPage
		q.Offset = ts.page * pageSize
	}
	rows, err := ts.ui.DB.Files(q)
	if err != nil {
		return
	}
	ts.rows = rows
	ts.rowClicks = make([]widget.Clickable, len(rows))
	ts.rowCtx = make([]component.ContextArea, len(rows))
}

func (ts *tableScreen) pageCount() int {
	if ts.total == 0 {
		return 1
	}
	return (ts.total + pageSize - 1) / pageSize
}

// setSort toggles/sets the active sort column and reloads.
func (ts *tableScreen) setSort(col db.SortColumn) {
	if ts.sort == col {
		ts.desc = !ts.desc
	} else {
		ts.sort = col
		ts.desc = false
	}
	ts.page = 0
	ts.reload()
	ts.ui.Window.Invalidate()
}

func (ts *tableScreen) layout(gtx layout.Context) layout.Dimensions {
	ts.handleMenu(gtx)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(ts.layoutFilters),
		layout.Rigid(ts.layoutHeader),
		layout.Flexed(1, ts.layoutRows),
		layout.Rigid(ts.layoutPager),
	)
}

// layoutFilters draws the type checkboxes and the duplicates toggle.
func (ts *tableScreen) layoutFilters(gtx layout.Context) layout.Dimensions {
	changed := false
	for _, t := range db.AllFileTypes {
		if ts.typeChecks[t].Update(gtx) {
			changed = true
		}
	}
	if ts.dupCheck.Update(gtx) {
		changed = true
	}
	if changed {
		ts.page = 0
		ts.reload()
		ts.ui.Window.Invalidate()
	}

	return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			var children []layout.FlexChild
			for _, t := range db.AllFileTypes {
				t := t
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ts.ui.checkBox(gtx, ts.typeChecks[t], t)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				)
			}
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ts.ui.checkBox(gtx, &ts.dupCheck, "Only duplicates")
				}),
			)
			// Active duplicate-group filter chip: click to clear.
			if ts.hashFilter != "" {
				for ts.clearHashBtn.Clicked(gtx) {
					ts.clearHashFilter()
				}
				children = append(children,
					layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return ts.ui.toolButton(gtx, &ts.clearHashBtn, "Group: "+ts.hashFilterName+"  ✕", true, true)
					}),
				)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
}

// layoutHeader draws a clickable, sortable header aligned to the row columns,
// with column separators and drag-resize handles from the table component.
func (ts *tableScreen) layoutHeader(gtx layout.Context) layout.Dimensions {
	for i := range tableColumns {
		if ts.headerClicks[i].Clicked(gtx) {
			ts.setSort(tableColumns[i].sort)
		}
	}
	colors := component.TableColors{
		HeaderBg:     theme.BgDark,
		HeaderFg:     theme.FgMuted,
		Separator:    theme.BorderLight,
		ResizeHandle: theme.Accent,
	}
	return ts.table.HeaderCells(gtx, colors, func(i int) layout.Widget {
		col := tableColumns[i]
		return func(gtx layout.Context) layout.Dimensions {
			return ts.headerClicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				title := col.title
				if ts.sort == col.sort {
					if ts.desc {
						title += " ▼"
					} else {
						title += " ▲"
					}
				}
				l := material.Label(ts.ui.Theme, unit.Sp(11), title)
				l.Color = theme.FgMuted
				l.Font.Weight = 600
				l.Alignment = col.align
				l.MaxLines = 1
				// Fill the cell so End/Start alignment spans the full column
				// width exactly like the row cells below.
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return l.Layout(gtx)
			})
		}
	})
}

// layoutRows draws the virtualized row list with a scrollbar.
func (ts *tableScreen) layoutRows(gtx layout.Context) layout.Dimensions {
	if len(ts.rows) == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(ts.ui.Theme, "No files. Scan a folder to begin.")
			l.Color = theme.FgDim
			return l.Layout(gtx)
		})
	}
	// Overlay scrollbar: reserving a gutter would make the rows narrower than
	// the header, shifting every column of the content out of alignment.
	return vScrollListOverlay(gtx, ts.ui.Theme, &ts.list, len(ts.rows), func(gtx layout.Context, i int) layout.Dimensions {
		return ts.layoutRow(gtx, i)
	})
}

func (ts *tableScreen) layoutRow(gtx layout.Context, i int) layout.Dimensions {
	f := ts.rows[i]
	for ts.rowClicks[i].Clicked(gtx) {
		ts.selected = f.ID
		ts.ui.Window.Invalidate()
	}
	if ts.rowCtx[i].Activated() {
		ts.selected = f.ID
		ts.menuTarget = f
	}

	selected := ts.selected == f.ID
	content := func(gtx layout.Context) layout.Dimensions {
		return ts.rowClicks[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			bg := theme.Transparent
			switch {
			case selected:
				bg = theme.BgSelected
			case ts.rowClicks[i].Hovered():
				bg = theme.BgHover
			case i%2 == 1:
				bg = theme.WithAlpha(theme.White, 6)
			}
			macro := op.Record(gtx.Ops)
			dims := layout.Inset{Left: unit.Dp(component.TableHInset), Right: unit.Dp(component.TableHInset), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return ts.table.Row(gtx, func(ci int) layout.Widget {
						col := tableColumns[ci]
						return func(gtx layout.Context) layout.Dimensions {
							l := material.Label(ts.ui.Theme, unit.Sp(12), col.cell(f))
							l.Color = theme.Fg
							l.Alignment = col.align
							l.MaxLines = 1
							l.Truncator = "…"
							return l.Layout(gtx)
						}
					})
				})
			call := macro.Stop()
			paint.FillShape(gtx.Ops, bg, clip.Rect{Max: dims.Size}.Op())
			call.Add(gtx.Ops)
			return dims
		})
	}

	// Overlay a context area for the right-click menu.
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(content),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return ts.rowCtx[i].Layout(gtx, ts.contextMenu)
		}),
	)
}

func (ts *tableScreen) contextMenu(gtx layout.Context) layout.Dimensions {
	entries := []component.MenuEntry{
		{Label: "Open in Explorer", Click: &ts.menuOpenExp},
		{Label: "Copy path", Click: &ts.menuCopy},
		{Label: "Properties", Click: &ts.menuProps},
		{Label: "Show duplicate group", Click: &ts.menuDupGroup},
		{Separator: true},
		{Label: "Delete", Click: &ts.menuDelete, Danger: true},
	}
	return ts.menu.List(gtx, &ts.menuTarget, entries)
}

// handleMenu processes context-menu item clicks against the current target.
func (ts *tableScreen) handleMenu(gtx layout.Context) {
	if ts.menuOpenExp.Clicked(gtx) {
		go revealInExplorer(ts.menuTarget.Path())
	}
	if ts.menuCopy.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: readCloser(ts.menuTarget.Path())})
	}
	if ts.menuProps.Clicked(gtx) {
		f := ts.menuTarget
		msg := "Name: " + f.Name +
			"\nDirectory: " + f.Directory +
			"\nType: " + f.FileType +
			"\nSize: " + fmt.Sprintf("%.2f MB", f.SizeMB) +
			"\nCreated: " + formatTime(f.CreationTime) +
			"\nDuplicates: " + fmt.Sprintf("%d", f.DuplicatesCount) +
			"\nHash: " + f.Hash
		ts.ui.showInfo("File properties", msg)
	}
	if ts.menuDupGroup.Clicked(gtx) {
		if ts.menuTarget.DuplicatesCount > 1 {
			ts.showDuplicateGroup(ts.menuTarget)
		} else {
			ts.ui.showInfo("Duplicates", "\""+ts.menuTarget.Name+"\" has no duplicates.")
		}
	}
	if ts.menuDelete.Clicked(gtx) {
		target := ts.menuTarget
		ts.ui.confirm("Delete file", "Remove \""+target.Name+"\" from the database?", func() {
			if ts.ui.DB != nil {
				_ = ts.ui.DB.DeleteFile(target.ID)
				ts.reload()
			}
		})
	}
}

// layoutPager draws the pagination footer.
func (ts *tableScreen) layoutPager(gtx layout.Context) layout.Dimensions {
	for ts.prevBtn.Clicked(gtx) {
		if ts.page > 0 {
			ts.page--
			ts.reload()
			ts.ui.Window.Invalidate()
		}
	}
	for ts.nextBtn.Clicked(gtx) {
		if ts.page < ts.pageCount()-1 {
			ts.page++
			ts.reload()
			ts.ui.Window.Invalidate()
		}
	}
	h := gtx.Dp(unit.Dp(30))
	gtx.Constraints.Min.Y = h
	gtx.Constraints.Max.Y = h
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	label := fmt.Sprintf("Page %d / %d   (%d files)", ts.page+1, ts.pageCount(), ts.total)
	return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8), Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ts.ui.toolButton(gtx, &ts.prevBtn, "‹ Prev", false, ts.page > 0)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ts.ui.toolButton(gtx, &ts.nextBtn, "Next ›", false, ts.page < ts.pageCount()-1)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(ts.ui.Theme, unit.Sp(12), label)
					l.Color = theme.FgMuted
					return l.Layout(gtx)
				}),
			)
		})
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02 15:04")
}
