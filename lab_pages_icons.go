package main

import (
	"github.com/MERURUXD/sukimi-desktop/locales"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (l *labState) iconsPage() {
	unported("lab_pages_icons.go:labState.iconsPage")
}

func pickColor(cond bool, a, b s.Color) s.Color {
	if cond {
		return a
	}
	return b
}

func pickWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}

// labIconLabel 返回当前语言下展示给用户的图标名称；所有 72 个图标均通过消息目录本地化，
// 技术标识仍由 ic.Name 单独展示。
func labIconLabel(m locales.Messages, name string) string {
	switch name {
	case "archive":
		return m.LabIconNameArchive()
	case "archive-restore":
		return m.LabIconNameArchiveRestore()
	case "arrow-down":
		return m.LabIconNameArrowDown()
	case "arrow-left-right":
		return m.LabIconNameArrowLeftRight()
	case "arrow-right":
		return m.LabIconNameArrowRight()
	case "arrow-up":
		return m.LabIconNameArrowUp()
	case "arrow-up-right":
		return m.LabIconNameArrowUpRight()
	case "bell":
		return m.LabIconNameBell()
	case "book":
		return m.LabIconNameBook()
	case "book-check":
		return m.LabIconNameBookCheck()
	case "book-open":
		return m.LabIconNameBookOpen()
	case "bookmark":
		return m.LabIconNameBookmark()
	case "chart-bar":
		return m.LabIconNameChartBar()
	case "check":
		return m.LabIconNameCheck()
	case "check-check":
		return m.LabIconNameCheckCheck()
	case "chevron-down":
		return m.LabIconNameChevronDown()
	case "chevron-left":
		return m.LabIconNameChevronLeft()
	case "chevron-right":
		return m.LabIconNameChevronRight()
	case "chevron-up":
		return m.LabIconNameChevronUp()
	case "chevrons-up-down":
		return m.LabIconNameChevronsUpDown()
	case "circle":
		return m.LabIconNameCircle()
	case "circle-check":
		return m.LabIconNameCircleCheck()
	case "clock-check":
		return m.LabIconNameClockCheck()
	case "clock-plus":
		return m.LabIconNameClockPlus()
	case "compass":
		return m.LabIconNameCompass()
	case "copy":
		return m.LabIconNameCopy()
	case "download":
		return m.LabIconNameDownload()
	case "external-link":
		return m.LabIconNameExternalLink()
	case "eye":
		return m.LabIconNameEye()
	case "eye-off":
		return m.LabIconNameEyeOff()
	case "file-plus":
		return m.LabIconNameFilePlus()
	case "filter":
		return m.LabIconNameFilter()
	case "folders":
		return m.LabIconNameFolders()
	case "gallery-vertical":
		return m.LabIconNameGalleryVertical()
	case "globe":
		return m.LabIconNameGlobe()
	case "hard-drive-download":
		return m.LabIconNameHardDriveDownload()
	case "history":
		return m.LabIconNameHistory()
	case "home":
		return m.LabIconNameHome()
	case "layers":
		return m.LabIconNameLayers()
	case "layout-grid":
		return m.LabIconNameLayoutGrid()
	case "layout-template":
		return m.LabIconNameLayoutTemplate()
	case "library":
		return m.LabIconNameLibrary()
	case "link":
		return m.LabIconNameLink()
	case "list":
		return m.LabIconNameList()
	case "list-checks":
		return m.LabIconNameListChecks()
	case "loader":
		return m.LabIconNameLoader()
	case "maximize":
		return m.LabIconNameMaximize()
	case "minus":
		return m.LabIconNameMinus()
	case "more-horizontal":
		return m.LabIconNameMoreHorizontal()
	case "palette":
		return m.LabIconNamePalette()
	case "pencil":
		return m.LabIconNamePencil()
	case "pencil-line":
		return m.LabIconNamePencilLine()
	case "pin":
		return m.LabIconNamePin()
	case "play":
		return m.LabIconNamePlay()
	case "plus":
		return m.LabIconNamePlus()
	case "rectangle-vertical":
		return m.LabIconNameRectangleVertical()
	case "search":
		return m.LabIconNameSearch()
	case "server":
		return m.LabIconNameServer()
	case "settings":
		return m.LabIconNameSettings()
	case "shapes":
		return m.LabIconNameShapes()
	case "shuffle":
		return m.LabIconNameShuffle()
	case "sliders":
		return m.LabIconNameSliders()
	case "sliders-vertical":
		return m.LabIconNameSlidersVertical()
	case "sort-asc":
		return m.LabIconNameSortAsc()
	case "sort-desc":
		return m.LabIconNameSortDesc()
	case "sparkles":
		return m.LabIconNameSparkles()
	case "square":
		return m.LabIconNameSquare()
	case "star":
		return m.LabIconNameStar()
	case "sync":
		return m.LabIconNameSync()
	case "trash":
		return m.LabIconNameTrash()
	case "upload":
		return m.LabIconNameUpload()
	case "window-restore":
		return m.LabIconNameWindowRestore()
	case "x":
		return m.LabIconNameX()
	default:
		return name
	}
}

// paintIconGridGuides 在放大舞台上画出 Kubai Line 的 24×24 参考框（2..22 可用区与十字中线）。
func paintIconGridGuides(p *ui.Painter, r ui.Rect, col s.Color) {
	lineCol := col.Alpha(0.7)
	inset := r.W / 12 // 2/24 可用区边距
	inner := ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}
	p.Border(inner, lineCol, 1, 4)
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	p.Line(r.X+4, cy, r.X+r.W-4, cy, 1, lineCol)
	p.Line(cx, r.Y+4, cx, r.Y+r.H-4, 1, lineCol)
}
