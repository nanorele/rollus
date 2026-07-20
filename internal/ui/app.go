package ui

import (
	"context"
	"image"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"rollus/internal/config"
	"rollus/internal/db"
	"rollus/internal/scanner"
	"rollus/internal/theme"
	"rollus/pkg/folderpick"

	"github.com/nanorele/gio/app"
	"github.com/nanorele/gio/font/gofont"
	"github.com/nanorele/gio/layout"
	"github.com/nanorele/gio/op"
	"github.com/nanorele/gio/op/clip"
	"github.com/nanorele/gio/op/paint"
	"github.com/nanorele/gio/text"
	"github.com/nanorele/gio/unit"
	"github.com/nanorele/gio/widget"
	"github.com/nanorele/gio/widget/material"
)

// section identifies the active main-area screen.
type section string

const (
	sectionTable   section = "table"
	sectionGallery section = "gallery"
)

// AppUI is the root orchestrator: it owns the window, theme, database and all
// UI state, and drives the event loop. Feature screens read shared state here.
type AppUI struct {
	Title  string
	Window *app.Window
	Theme  *material.Theme
	DB     *db.DB

	section section

	// scan controller
	scanCancel context.CancelFunc
	scanning   atomic.Bool
	scFound    atomic.Int64
	scProc     atomic.Int64
	scStatus   atomic.Value // string
	dbDirty    atomic.Bool

	// chrome
	title        titleBar
	settingsOpen bool
	themeID      string

	// gallery grouping preferences (mirrored in settings.json)
	alwaysExpand   widget.Bool
	collapseAfter  int
	collapseDec    widget.Clickable
	collapseInc    widget.Clickable
	selBorder      int // selected-tile outline width, px
	selBorderDec   widget.Clickable
	selBorderInc   widget.Clickable
	viewerTitleBar widget.Bool

	// sidebar rail
	railTableBtn   widget.Clickable
	railGalleryBtn widget.Clickable

	// toolbar widget state
	searchBtn  widget.Clickable
	stopBtn    widget.Clickable
	clearBtn   widget.Clickable
	zoomInBtn  widget.Clickable
	zoomOutBtn widget.Clickable

	// pendingScan carries a folder picked in the async dialog to the UI loop.
	pendingScan atomic.Pointer[string]
	// zoomSaveTimer debounces persisting the zoom level during wheel zooming.
	zoomSaveTimer *time.Timer

	table    *tableScreen
	gallery  *galleryScreen
	settings *settingsScreen
	viewer   *viewerScreen
	dialog   *modal
	dup      *dupDialog

	dupBtn widget.Clickable
}

// NewAppUI constructs the application with its window, theme and database.
func NewAppUI() *AppUI {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))
	theme.ApplyMaterial(th)

	win := new(app.Window)
	win.Option(
		app.Title("Rollus"),
		app.Decorated(false),
		app.MinSize(unit.Dp(760), unit.Dp(480)),
		app.Size(unit.Dp(1150), unit.Dp(740)),
	)

	ui := &AppUI{
		Window:  win,
		Theme:   th,
		section: sectionTable,
	}
	ui.scStatus.Store("Ready")

	// Load and apply the persisted theme before building screens.
	cfg := config.Load()
	if cfg.Section == string(sectionGallery) {
		ui.section = sectionGallery
	}
	ui.alwaysExpand.Value = cfg.AlwaysExpandGroups
	ui.collapseAfter = cfg.CollapseAfter
	ui.selBorder = cfg.SelectionBorder
	ui.viewerTitleBar.Value = cfg.ViewerTitleBar
	ui.themeID = cfg.Theme
	theme.Apply(theme.PaletteFor(ui.themeID))
	theme.ApplyMaterial(th)

	ui.table = newTableScreen(ui)
	ui.gallery = newGalleryScreen(ui, cfg.GalleryZoom)
	ui.settings = newSettingsScreen(ui)
	ui.viewer = newViewerScreen(ui)

	database, err := db.Open("files.db")
	if err != nil {
		ui.scStatus.Store("DB error: " + err.Error())
	} else {
		ui.DB = database
		ui.table.reload()
		// Finish any duplicate resolution interrupted by a previous shutdown.
		go ui.resolvePendingDuplicates()
	}
	// Debug helper: choose the initial screen (used by automated UI checks).
	switch os.Getenv("ROLLUS_SECTION") {
	case "gallery":
		ui.section = sectionGallery
	case "table":
		ui.section = sectionTable
	case "settings":
		ui.settingsOpen = true
	}
	if ui.section == sectionGallery {
		ui.gallery.reload()
	}
	return ui
}

// ScanOnStart begins scanning path. Intended for a command-line folder argument.
func (ui *AppUI) ScanOnStart(path string) {
	ui.startScan(path)
}

// SetSection switches the active main-area screen and remembers the choice.
func (ui *AppUI) SetSection(s section) {
	if ui.section == s {
		return
	}
	ui.section = s
	if s == sectionGallery {
		ui.gallery.reload()
	}
	_ = config.Save(ui.currentSettings())
	ui.Window.Invalidate()
}

// Run is the main event loop. It blocks until the window is destroyed.
func (ui *AppUI) Run() error {
	var ops op.Ops
	for {
		ev := ui.Window.Event()
		// Files dropped onto the window (fork feature, via duck-typed interface).
		if dp, ok := ev.(interface{ DroppedPaths() []string }); ok {
			ui.onFilesDropped(dp.DroppedPaths())
		}
		switch e := ev.(type) {
		case app.DestroyEvent:
			ui.stopScan()
			if ui.DB != nil {
				ui.DB.Close()
			}
			return e.Err
		case app.ConfigEvent:
			ui.title.maximized = e.Config.Mode == app.Maximized
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			// A folder picked in the async dialog starts its scan here, on
			// the UI loop.
			if p := ui.pendingScan.Swap(nil); p != nil {
				ui.startScan(*p)
			}
			// Pull fresh data if a background scan committed a batch.
			if ui.dbDirty.CompareAndSwap(true, false) {
				ui.table.reload()
				if ui.section == sectionGallery {
					ui.gallery.reload()
				}
				// A finished scan arms background thumbnail pregeneration; it
				// starts on the next gallery layout, when the tile resolution
				// is known.
				if !ui.scanning.Load() {
					ui.gallery.pregenPending = true
				}
			}
			ui.layoutApp(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// --- scanning ---------------------------------------------------------------

func (ui *AppUI) startScan(root string) {
	if ui.scanning.Load() || ui.DB == nil {
		return
	}
	existing, _ := ui.DB.ExistingFilePaths()

	ctx, cancel := context.WithCancel(context.Background())
	ui.scanCancel = cancel
	ui.scanning.Store(true)
	ui.scFound.Store(0)
	ui.scProc.Store(0)

	var roots []string
	if root != "" {
		roots = []string{root}
	}

	go func() {
		_ = scanner.Scan(ctx, scanner.Options{
			Roots:         roots,
			ExistingPaths: existing,
			OnBatch: func(b []db.FileData) {
				if ui.DB != nil {
					_ = ui.DB.AddFiles(b)
					ui.dbDirty.Store(true)
					ui.Window.Invalidate()
				}
			},
			OnProgress: func(found, processed int64, status string) {
				ui.scFound.Store(found)
				ui.scProc.Store(processed)
				ui.scStatus.Store(status)
				ui.Window.Invalidate()
			},
		})
		// The scan itself never reads file contents; hash only the files whose
		// sizes collide (the only possible duplicates), then refresh counters.
		ui.scStatus.Store("Resolving duplicates…")
		ui.Window.Invalidate()
		if ui.DB != nil {
			_ = scanner.ResolveDuplicates(ctx, ui.DB, func(done, total int64) {
				ui.scStatus.Store("Hashing duplicate candidates… " +
					strconv.FormatInt(done, 10) + "/" + strconv.FormatInt(total, 10))
				ui.Window.Invalidate()
			})
		}
		ui.scanning.Store(false)
		ui.scStatus.Store("Scan finished")
		ui.dbDirty.Store(true)
		ui.Window.Invalidate()
	}()
}

// resolvePendingDuplicates runs the post-scan duplicate resolution if rows
// with unresolved size collisions remain (e.g. the app was closed mid-way).
func (ui *AppUI) resolvePendingDuplicates() {
	if !ui.scanning.CompareAndSwap(false, true) {
		return
	}
	defer ui.scanning.Store(false)
	if err := scanner.ResolveDuplicates(context.Background(), ui.DB, nil); err == nil {
		ui.dbDirty.Store(true)
		ui.Window.Invalidate()
	}
}

func (ui *AppUI) stopScan() {
	if ui.scanCancel != nil {
		ui.scanCancel()
		ui.scanCancel = nil
	}
}

// onFilesDropped starts a scan of the first dropped folder (or a dropped file's
// containing directory).
func (ui *AppUI) onFilesDropped(paths []string) {
	if len(paths) == 0 {
		return
	}
	p := paths[0]
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		p = filepath.Dir(p)
	}
	ui.startScan(p)
	ui.Window.Invalidate()
}

// scanViaPicker opens the folder dialog and scans the chosen folder.
func (ui *AppUI) scanViaPicker() {
	go func() {
		if path, ok := folderpick.PickFolderDialog("Select folder to scan"); ok {
			ui.pendingScan.Store(&path)
			ui.Window.Invalidate()
		}
	}()
}

// --- layout -----------------------------------------------------------------

func (ui *AppUI) toggleSettings() {
	ui.settingsOpen = !ui.settingsOpen
	ui.Window.Invalidate()
}

// applyTheme switches the live palette, updates the material theme, and persists
// the choice.
func (ui *AppUI) applyTheme(id string) {
	if id == ui.themeID {
		return
	}
	ui.themeID = id
	theme.Apply(theme.PaletteFor(id))
	theme.ApplyMaterial(ui.Theme)
	_ = config.Save(ui.currentSettings())
	ui.Window.Invalidate()
}

// currentSettings snapshots the persistable state.
func (ui *AppUI) currentSettings() config.Settings {
	return config.Settings{
		Theme:              ui.themeID,
		GalleryZoom:        int(ui.gallery.zoomDp),
		Section:            string(ui.section),
		AlwaysExpandGroups: ui.alwaysExpand.Value,
		CollapseAfter:      ui.collapseAfter,
		SelectionBorder:    ui.selBorder,
		ViewerTitleBar:     ui.viewerTitleBar.Value,
	}
}

// groupingChanged persists the grouping preferences and re-applies them to the
// gallery, resetting any manual expand/collapse state.
func (ui *AppUI) groupingChanged() {
	_ = config.Save(ui.currentSettings())
	clear(ui.gallery.expanded)
	ui.gallery.reload()
	ui.Window.Invalidate()
}

// stepGalleryZoom moves the gallery zoom one step along a fixed ladder of 10%
// increments of the default tile size. Off-ladder values (from older configs)
// snap to the ladder in the direction of travel, so repeated steps always land
// exactly on 100%.
func (ui *AppUI) stepGalleryZoom(dir int) {
	p := int(math.Round(float64(ui.gallery.zoomDp) / config.GalleryZoomDefault * 100))
	if dir > 0 {
		p = (p/10 + 1) * 10
	} else {
		p = (p - 1) / 10 * 10
	}
	p = min(max(p, 30), 250)
	ui.setGalleryZoom(unit.Dp(config.GalleryZoomDefault * float32(p) / 100))
}

// setGalleryZoom changes the gallery tile size (clamped) and persists it,
// debounced so wheel zooming does not write the config on every tick.
func (ui *AppUI) setGalleryZoom(z unit.Dp) {
	z = min(max(z, config.GalleryZoomMin), config.GalleryZoomMax)
	if z == ui.gallery.zoomDp {
		return
	}
	ui.gallery.zoomDp = z
	s := ui.currentSettings() // snapshot: the timer fires off the UI loop
	if ui.zoomSaveTimer != nil {
		ui.zoomSaveTimer.Stop()
	}
	ui.zoomSaveTimer = time.AfterFunc(time.Second, func() { _ = config.Save(s) })
	ui.Window.Invalidate()
}

func (ui *AppUI) layoutApp(gtx layout.Context) layout.Dimensions {
	paint.FillShape(gtx.Ops, theme.Bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	titleH := 0
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := ui.title.layout(gtx, ui.Theme, ui.Window, ui.Title, ui.settingsOpen, ui.toggleSettings)
			titleH = d.Size.Y
			return d
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(ui.layoutRail),
				layout.Flexed(1, ui.layoutMain),
			)
		}),
		layout.Rigid(ui.layoutProgress),
	)
	if ui.viewer.visible {
		// By default the viewer owns the whole window; optionally the title
		// bar stays visible and interactive above it.
		top := 0
		if ui.viewerTitleBar.Value {
			top = titleH
		}
		off := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
		vgtx := gtx
		vgtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Max.Y-top))
		ui.viewer.layout(vgtx)
		off.Pop()
	}
	if ui.dup != nil {
		ui.layoutDuplicates(gtx)
	}
	if ui.dialog != nil {
		ui.layoutModal(gtx)
	}
	return dims
}

// layoutMain draws the scan toolbar (for data screens) plus the active content.
func (ui *AppUI) layoutMain(gtx layout.Context) layout.Dimensions {
	if ui.settingsOpen {
		return ui.settings.layout(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(ui.layoutToolbar),
		layout.Flexed(1, ui.layoutContent),
	)
}

func (ui *AppUI) layoutContent(gtx layout.Context) layout.Dimensions {
	switch ui.section {
	case sectionGallery:
		return ui.gallery.layout(gtx)
	default:
		return ui.table.layout(gtx)
	}
}

// layoutRail draws the left vertical section rail (Table / Gallery).
func (ui *AppUI) layoutRail(gtx layout.Context) layout.Dimensions {
	for ui.railTableBtn.Clicked(gtx) {
		ui.settingsOpen = false
		ui.SetSection(sectionTable)
	}
	for ui.railGalleryBtn.Clicked(gtx) {
		ui.settingsOpen = false
		ui.SetSection(sectionGallery)
	}

	// 36dp gutter, matching tracto's sidebar rail.
	w := gtx.Dp(unit.Dp(36))
	gtx.Constraints.Min.X = w
	gtx.Constraints.Max.X = w
	paint.FillShape(gtx.Ops, theme.BgDark, clip.Rect{Max: image.Pt(w, gtx.Constraints.Max.Y)}.Op())

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ui.railButton(gtx, &ui.railGalleryBtn, iconGallery, ui.section == sectionGallery && !ui.settingsOpen)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ui.railButton(gtx, &ui.railTableBtn, iconTable, ui.section == sectionTable && !ui.settingsOpen)
		}),
	)
}

// railButton draws one rail icon with an active accent indicator bar.
func (ui *AppUI) railButton(gtx layout.Context, btn *widget.Clickable, ic *widget.Icon, active bool) layout.Dimensions {
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(40)))
		bg := theme.Transparent
		switch {
		case active:
			bg = theme.BgHover
		case btn.Hovered():
			bg = theme.BgHover
		}
		paint.FillShape(gtx.Ops, bg, clip.Rect{Max: size}.Op())
		if active {
			indW := gtx.Dp(unit.Dp(2))
			paint.FillShape(gtx.Ops, theme.Accent, clip.Rect{Max: image.Pt(indW, size.Y)}.Op())
		}
		col := theme.FgMuted
		if active {
			col = theme.Fg
		}
		gtx.Constraints.Min = size
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(unit.Dp(18))
			gtx.Constraints = layout.Exact(image.Pt(s, s))
			return ic.Layout(gtx, col)
		})
	})
}
