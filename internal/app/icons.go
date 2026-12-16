package app

import (
	"fmt"
	"sync"

	"github.com/MERURUXD/sukimi-desktop/internal/lineicon"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 全应用统一使用 Kubai Icons（MIT 许可）线性图标风格（24×24 网格，常规线宽 2，圆角端点）。
// 所有图标在此集中注册：静止态预编译为 *ui.SVG 复用 MyGo 纹理图集，悬停或选中时按注册表自动查出
// 对应的 Kubai Line 弹簧动效播放。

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

// cachedLineSVG 按名称、变体、线宽与解析好的色彩缓存静止态 *ui.SVG（供 Lab 实时预览四变体与四档字重）。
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

// linePaletteFor 按 Kubai Line 规范推导双色浅色（42%）与面性填充色（20%），兼容浅色与深色画布。
func linePaletteFor(ink, bg style.Color) lineicon.RenderColors {
	if bg.A == 0 {
		bg = style.RGB(255, 255, 255)
	}
	// Mix(other, t) = c*(1-t) + other*t，所以混向背景 58% 得 42% 墨色，混向背景 80% 得 20% 墨色。
	light := ink.Mix(bg, 0.58)
	area := ink.Mix(bg, 0.80)
	return lineicon.RenderColors{
		Dark:  colorHex(ink),
		Light: colorHex(light),
		Fill:  colorHex(area),
	}
}

// ── 导航与窗口控制 ────────────────────────────────────────────
var (
	iconHome      = registerLineIcon("home", lineicon.VariantOutline)
	iconLibrary   = registerLineIcon("library", lineicon.VariantOutline)
	iconUpdates   = registerLineIcon("bell", lineicon.VariantOutline)
	iconHistory   = registerLineIcon("history", lineicon.VariantOutline)
	iconStats     = registerLineIcon("chart-bar", lineicon.VariantOutline)
	iconBrowse    = registerLineIcon("compass", lineicon.VariantOutline)
	iconDownloads = registerLineIcon("download", lineicon.VariantOutline)
	iconSettings  = registerLineIcon("settings", lineicon.VariantOutline)
	iconSearch    = registerLineIcon("search", lineicon.VariantOutline)
	iconServer    = registerLineIcon("server", lineicon.VariantOutline)

	iconMinimize = registerLineIcon("minus", lineicon.VariantOutline)
	iconMaximize = registerLineIcon("square", lineicon.VariantOutline)
	iconRestore  = registerLineIcon("window-restore", lineicon.VariantOutline)
	iconClose    = registerLineIcon("x", lineicon.VariantOutline)
	iconMinus    = iconMinimize
)

// ── 方向、折叠与排序 ──────────────────────────────────────────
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
	iconMigrate        = registerLineIcon("arrow-left-right", lineicon.VariantOutline)
	iconDir            = iconMigrate
	iconSortDesc       = registerLineIcon("sort-desc", lineicon.VariantOutline)
	iconSortAsc        = registerLineIcon("sort-asc", lineicon.VariantOutline)
	iconFilter         = registerLineIcon("filter", lineicon.VariantOutline)
)

// ── 书库、阅读与标记 ──────────────────────────────────────────
var (
	iconPlay            = registerLineIcon("play", lineicon.VariantOutline)
	iconRepo            = registerLineIcon("book", lineicon.VariantOutline)
	iconBookOpen        = registerLineIcon("book-open", lineicon.VariantOutline)
	iconBooks           = registerLineIcon("books", lineicon.VariantOutline)
	iconLibraryCheck    = registerLineIcon("book-check", lineicon.VariantFill)
	iconBookCheck       = registerLineIcon("book-check", lineicon.VariantOutline)
	iconBookmarkOutline = registerLineIcon("bookmark", lineicon.VariantOutline)
	iconBookmark        = registerLineIcon("bookmark", lineicon.VariantFill)
	iconPin             = registerLineIcon("pin", lineicon.VariantOutline)
	iconPinned          = registerLineIcon("pin", lineicon.VariantFill)
	iconStar            = registerLineIcon("star", lineicon.VariantOutline)
	iconStarFill        = registerLineIcon("star", lineicon.VariantFill)
	iconChapters        = registerLineIcon("list", lineicon.VariantOutline)
	iconMulti           = registerLineIcon("list-checks", lineicon.VariantOutline)
	iconPaged           = registerLineIcon("rectangle-vertical", lineicon.VariantOutline)
	iconStrip           = registerLineIcon("gallery-vertical", lineicon.VariantOutline)
	iconSettings2       = registerLineIcon("sliders", lineicon.VariantOutline)
	iconShuffle         = registerLineIcon("shuffle", lineicon.VariantOutline)
	iconOffline         = registerLineIcon("hard-drive-download", lineicon.VariantOutline)
	iconAbout           = registerLineIcon("sparkles", lineicon.VariantOutline)
)

// ── 通用操作与状态 ────────────────────────────────────────────
var (
	iconPlus           = registerLineIcon("plus", lineicon.VariantOutline)
	iconCheck          = registerLineIcon("check", lineicon.VariantOutline)
	iconCheckAll       = registerLineIcon("check-check", lineicon.VariantOutline)
	iconCircleCheck    = registerLineIcon("circle-check", lineicon.VariantOutline)
	iconRefresh        = registerLineIcon("sync", lineicon.VariantOutline)
	iconDownloaded     = iconDownloads
	iconPull           = iconDownloads
	iconPush           = registerLineIcon("upload", lineicon.VariantOutline)
	iconCopy           = registerLineIcon("copy", lineicon.VariantOutline)
	iconZoom           = registerLineIcon("maximize", lineicon.VariantOutline)
	iconExternal       = registerLineIcon("external-link", lineicon.VariantOutline)
	iconGlobe          = registerLineIcon("globe", lineicon.VariantOutline)
	iconVersions       = iconLabLayers
	iconLink           = registerLineIcon("link", lineicon.VariantOutline)
	iconCircle         = registerLineIcon("circle", lineicon.VariantOutline)
	iconMore           = registerLineIcon("more-horizontal", lineicon.VariantOutline)
	iconEye            = registerLineIcon("eye", lineicon.VariantOutline)
	iconEyeOff         = registerLineIcon("eye-off", lineicon.VariantOutline)
	iconPencil         = registerLineIcon("pencil", lineicon.VariantOutline)
	iconRename         = registerLineIcon("pencil-line", lineicon.VariantOutline)
	iconFilePlus       = registerLineIcon("file-plus", lineicon.VariantOutline)
	iconFolders        = registerLineIcon("folders", lineicon.VariantOutline)
	iconTrash          = registerLineIcon("trash", lineicon.VariantOutline)
	iconArchive        = registerLineIcon("archive", lineicon.VariantOutline)
	iconArchiveRestore = registerLineIcon("archive-restore", lineicon.VariantOutline)
	iconClockPlus      = registerLineIcon("clock-plus", lineicon.VariantOutline)
	iconClockCheck     = registerLineIcon("clock-check", lineicon.VariantOutline)
)

// ── Component Lab 专用图标 ───────────────────────────────────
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

// appIconGroup 用于 Component Lab 的图标页面按业务场景分组展示全部图标。
type appIconGroup struct {
	id    string
	icons []string
}

var appIconGroups = []appIconGroup{
	{
		id: "nav",
		icons: []string{
			"home", "library", "bell", "history", "compass", "download",
			"settings", "search", "server", "minus", "square", "window-restore", "x",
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
			"plus", "check", "check-check", "circle-check", "sync", "upload",
			"copy", "maximize", "external-link", "globe", "link", "circle",
			"more-horizontal", "eye", "eye-off", "pencil", "pencil-line",
			"file-plus", "folders", "trash", "archive", "archive-restore",
			"clock-plus", "clock-check", "loader",
		},
	},
	{
		id: "lab",
		icons: []string{
			"palette", "shapes", "sliders-vertical", "layout-grid",
			"layout-template", "layers", "sparkles", "chart-bar",
		},
	},
}
