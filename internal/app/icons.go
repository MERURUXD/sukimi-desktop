package app

import (
	"fmt"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Use Kubai Icons throughout the app (MIT): 24-by-24 grid, standard stroke width 2, and round caps.
// Register icons centrally so the static SVGs share MyGo's texture atlas,
// and hover or selection can look up the matching Kubai Line spring animation.

type iconEntry struct {
	icon    *lineicon.Icon
	variant lineicon.Variant
	stroke  float64
	svg     *ui.SVG
	motion  *lineicon.Motion
}

var (
	iconRegistryMu sync.RWMutex
	iconBySVG      = map[*ui.SVG]*iconEntry{}
	staticSVGCache = map[staticSVGKey]*ui.SVG{}
)

type staticSVGKey struct {
	name    string
	variant lineicon.Variant
	stroke  float64
	dark    string
	light   string
	fill    string
}

func registerLineIcon(name string, variant lineicon.Variant) *ui.SVG {
	ic := lineicon.MustGet(name)
	raw := lineicon.RenderSVG(ic, lineicon.RenderOptions{
		Stroke:  lineicon.DefaultStroke,
		Variant: variant,
	}, nil)
	svg := ui.MustParseSVG(raw)
	ent := &iconEntry{
		icon:    ic,
		variant: variant,
		stroke:  lineicon.DefaultStroke,
		svg:     svg,
		motion:  lineicon.NewMotion(ic, lineicon.DefaultStroke, variant),
	}
	iconRegistryMu.Lock()
	iconBySVG[svg] = ent
	iconRegistryMu.Unlock()
	return svg
}

func lookupLineIcon(svg *ui.SVG) *iconEntry {
	if svg == nil {
		return nil
	}
	iconRegistryMu.RLock()
	ent := iconBySVG[svg]
	iconRegistryMu.RUnlock()
	return ent
}

// cachedLineSVG caches resting SVGs by name, variant, stroke width, and resolved palette for the lab previews.
func cachedLineSVG(ic *lineicon.Icon, stroke float64, variant lineicon.Variant, colors lineicon.RenderColors) *ui.SVG {
	s := lineicon.NormalizeStroke(stroke)
	v := lineicon.NormalizeVariant(variant)
	key := staticSVGKey{
		name:    ic.Name,
		variant: v,
		stroke:  s,
		dark:    colors.Dark,
		light:   colors.Light,
		fill:    colors.Fill,
	}
	iconRegistryMu.RLock()
	svg := staticSVGCache[key]
	iconRegistryMu.RUnlock()
	if svg != nil {
		return svg
	}
	raw := lineicon.RenderSVG(ic, lineicon.RenderOptions{
		Stroke:  s,
		Variant: v,
		Colors:  colors,
	}, nil)
	svg = ui.MustParseSVG(raw)
	iconRegistryMu.Lock()
	staticSVGCache[key] = svg
	iconRegistryMu.Unlock()
	return svg
}

func colorHex(c style.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// linePaletteFor derives background blends with 42 percent ink for duotone and 20 percent for fills, on either canvas theme.
func linePaletteFor(ink, bg style.Color) lineicon.RenderColors {
	if bg.A == 0 {
		bg = style.RGB(255, 255, 255)
	}
	// Mix(other, t) = c*(1-t) + other*t, so blending 58 or 80 percent toward the background leaves 42 or 20 percent ink.
	light := ink.Mix(bg, 0.58)
	area := ink.Mix(bg, 0.80)
	return lineicon.RenderColors{
		Dark:  colorHex(ink),
		Light: colorHex(light),
		Fill:  colorHex(area),
	}
}

// Navigation and window controls.
var (
	iconHome       = registerLineIcon("home", lineicon.VariantOutline)
	iconLibrary    = registerLineIcon("library", lineicon.VariantOutline)
	iconAddLibrary = registerLineIcon("library-plus", lineicon.VariantOutline)
	iconUpdates    = registerLineIcon("bell", lineicon.VariantOutline)
	iconHistory    = registerLineIcon("history", lineicon.VariantOutline)
	iconStats      = registerLineIcon("chart-bar", lineicon.VariantOutline)
	iconBrowse     = registerLineIcon("compass", lineicon.VariantOutline)
	iconDownloads  = registerLineIcon("download", lineicon.VariantOutline)
	iconSettings   = registerLineIcon("settings", lineicon.VariantOutline)
	iconSearch     = registerLineIcon("search", lineicon.VariantOutline)
	iconServer     = registerLineIcon("server", lineicon.VariantOutline)

	iconMinimize = registerLineIcon("minus", lineicon.VariantOutline)
	iconMaximize = registerLineIcon("square", lineicon.VariantOutline)
	iconRestore  = registerLineIcon("window-restore", lineicon.VariantOutline)
	iconClose    = registerLineIcon("x", lineicon.VariantOutline)
	iconClear    = registerLineIcon("x-small", lineicon.VariantOutline) // For tags and text fields, where x looks oversized.
	iconMinus    = iconMinimize
)

// Direction, folding, and sorting.
var (
	iconBack           = registerLineIcon("chevron-left", lineicon.VariantOutline)
	iconChevron        = registerLineIcon("chevron-right", lineicon.VariantOutline)
	iconChevronRight   = iconChevron
	iconUp             = registerLineIcon("chevron-up", lineicon.VariantOutline)
	iconChevronDown    = registerLineIcon("chevron-down", lineicon.VariantOutline)
	iconDown           = iconChevronDown
	iconChevronsUpDown = registerLineIcon("chevrons-up-down", lineicon.VariantOutline)
	iconArrowUp        = registerLineIcon("arrow-up", lineicon.VariantOutline)
	iconArrowDown      = registerLineIcon("arrow-down", lineicon.VariantOutline)
	iconArrowRight     = registerLineIcon("arrow-right", lineicon.VariantOutline)
	iconArrowUpRight   = registerLineIcon("arrow-up-right", lineicon.VariantOutline)
	iconLocalFolders   = registerLineIcon("folders", lineicon.VariantOutline)
	iconOpenFolder     = registerLineIcon("folder-output", lineicon.VariantOutline)
	iconMigrate        = registerLineIcon("arrow-left-right", lineicon.VariantOutline)
	iconSortDesc       = registerLineIcon("sort-desc", lineicon.VariantOutline)
	iconSortAsc        = registerLineIcon("sort-asc", lineicon.VariantOutline)
	iconFilter         = registerLineIcon("filter", lineicon.VariantOutline)
)

// Library, reading, and marks.
var (
	iconPlay            = registerLineIcon("play", lineicon.VariantOutline)
	iconRepo            = registerLineIcon("book", lineicon.VariantOutline)
	iconBookOpen        = registerLineIcon("book-open", lineicon.VariantOutline)
	iconLibraryCheck    = registerLineIcon("book-check", lineicon.VariantFill)
	iconBookCheck       = registerLineIcon("book-check", lineicon.VariantOutline)
	iconBookmarkOutline = registerLineIcon("bookmark", lineicon.VariantOutline)
	iconBookmark        = registerLineIcon("bookmark", lineicon.VariantFill)
	iconPin             = registerLineIcon("pin", lineicon.VariantOutline)
	iconPinned          = registerLineIcon("pin", lineicon.VariantFill)
	iconStar            = registerLineIcon("star", lineicon.VariantOutline)
	iconFavorite        = registerLineIcon("heart", lineicon.VariantFill)
	iconStarFill        = registerLineIcon("star", lineicon.VariantFill)
	iconChapters        = registerLineIcon("list", lineicon.VariantOutline)
	iconMulti           = registerLineIcon("list-checks", lineicon.VariantOutline)
	iconPaged           = registerLineIcon("rectangle-vertical", lineicon.VariantOutline)
	iconSettings2       = registerLineIcon("sliders", lineicon.VariantOutline)
	iconShuffle         = registerLineIcon("shuffle", lineicon.VariantOutline)
	iconOffline         = registerLineIcon("hard-drive-download", lineicon.VariantOutline)
	iconAbout           = registerLineIcon("sparkles", lineicon.VariantOutline)
)

// General actions and states.
var (
	iconPlus        = registerLineIcon("plus", lineicon.VariantOutline)
	iconCheck       = registerLineIcon("check", lineicon.VariantOutline)
	iconCheckAll    = registerLineIcon("check-check", lineicon.VariantOutline)
	iconCircleCheck = registerLineIcon("circle-check", lineicon.VariantOutline)
	iconCircleAlert = registerLineIcon("circle-alert", lineicon.VariantOutline)
	iconInfo        = registerLineIcon("info", lineicon.VariantOutline)
	iconRefresh     = registerLineIcon("sync", lineicon.VariantOutline)
	iconDownloaded  = iconDownloads
	iconPull        = iconDownloads
	iconPush        = registerLineIcon("upload", lineicon.VariantOutline)
	iconCopy        = registerLineIcon("copy", lineicon.VariantOutline)
	iconZoom        = registerLineIcon("maximize", lineicon.VariantOutline)
	iconExternal    = registerLineIcon("external-link", lineicon.VariantOutline)
	iconGlobe       = registerLineIcon("globe", lineicon.VariantOutline)
	iconVersions    = iconLabLayers
	iconSimilar     = iconLabSparkles
	iconShelves     = iconLabLayers
	iconLink        = registerLineIcon("link", lineicon.VariantOutline)
	iconCircle      = registerLineIcon("circle", lineicon.VariantOutline)
	iconSidebar     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="3.5"/><path d="M9 4V20"/></svg>`))
	// Previous and next chapter without text: a chevron stopping at a bar.
	iconSkipBack    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 4L10 12L18 20M5 4V20"/></svg>`))
	iconSkipForward = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 4L14 12L6 20M19 4V20"/></svg>`))
	iconMore        = registerLineIcon("more-horizontal", lineicon.VariantOutline)
	iconEye         = registerLineIcon("eye", lineicon.VariantOutline)
	iconEyeOff      = registerLineIcon("eye-off", lineicon.VariantOutline)
	iconPencil      = registerLineIcon("pencil", lineicon.VariantOutline)
	iconRename      = registerLineIcon("pencil-line", lineicon.VariantOutline)
	iconFilePlus    = registerLineIcon("file-plus", lineicon.VariantOutline)
	iconTrash       = registerLineIcon("trash", lineicon.VariantOutline)
	iconArchive     = registerLineIcon("archive", lineicon.VariantOutline)
	iconClockPlus   = registerLineIcon("clock-plus", lineicon.VariantOutline)
	iconClockCheck  = registerLineIcon("clock-check", lineicon.VariantOutline)
)

// Component Lab-only icons.
var (
	iconLabPalette  = registerLineIcon("palette", lineicon.VariantOutline)
	iconLabIcons    = registerLineIcon("shapes", lineicon.VariantOutline)
	iconLabSliders  = registerLineIcon("sliders-vertical", lineicon.VariantOutline)
	iconLabCompass  = iconBrowse
	iconLabGrid     = registerLineIcon("layout-grid", lineicon.VariantOutline)
	iconLabLayers   = registerLineIcon("layers", lineicon.VariantOutline)
	iconLabBell     = iconUpdates
	iconLabSparkles = registerLineIcon("sparkles", lineicon.VariantOutline)
	iconLabLayout   = registerLineIcon("layout-template", lineicon.VariantOutline)
	iconLabChart    = registerLineIcon("chart-bar", lineicon.VariantOutline)
	iconLabHome     = iconHome
	iconLabTrack    = iconStar
	iconLabTune     = iconSettings2
	iconLabScreens  = iconPaged
)

// appIconGroup groups icons in the lab by application use.
type appIconGroup struct {
	id    string
	icons []string
}

var appIconGroups = []appIconGroup{
	{
		id: "nav",
		icons: []string{
			"home", "library", "bell", "history", "compass", "download",
			"settings", "search", "server", "minus", "square", "window-restore", "x", "x-small",
		},
	},
	{
		id: "direction",
		icons: []string{
			"chevron-left", "chevron-right", "chevron-up", "chevron-down", "chevrons-up-down",
			"arrow-up", "arrow-down", "arrow-right", "arrow-up-right", "arrow-left-right",
			"sort-desc", "sort-asc", "filter",
		},
	},
	{
		id: "reading",
		icons: []string{
			"play", "book", "book-open", "book-check", "bookmark", "pin", "star",
			"list", "list-checks", "rectangle-vertical", "gallery-vertical",
			"sliders", "shuffle", "hard-drive-download",
		},
	},
	{
		id: "actions",
		icons: []string{
			"plus", "check", "check-check", "circle-check", "circle-alert", "info", "sync", "upload",
			"copy", "maximize", "external-link", "globe", "link", "circle",
			"more-horizontal", "eye", "eye-off", "pencil", "pencil-line",
			"file-plus", "folders", "trash", "archive", "archive-restore",
			"clock-plus", "clock-check", "loader",
		},
	},
	{
		id:    "shelf",
		icons: shelfIconNames,
	},
	{
		id: "lab",
		icons: []string{
			"palette", "shapes", "sliders-vertical", "layout-grid",
			"layout-template", "layers", "sparkles", "chart-bar",
		},
	},
}
