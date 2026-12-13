// Package touchbar 把应用控制台放到 Touch Bar 上：栏的绘制、触摸、动效和何时让出整条在 swift/，
// 页面的状态和动作在主程序。接口按「推状态、收意图」：主程序每次推完整的 State，栏上拖动中的预览不经主程序来回，
// 松手才发 Intent。
//
// 其余平台没有实现，NewBar 返回 errors.ErrUnsupported。生成文件用 go tool mygo generate 更新。
package touchbar

import (
	"io"

	"github.com/egoist/mygo"
)

// Bar 是应用的 Touch Bar 控制台。
//
//mygo:native
//mygo:mainthread
type Bar interface {
	// Present 表示这台 Mac 有 Touch Bar。
	Present() bool
	// Attach 把控制台挂到 win 上，关闭返回值即撤下并把整条还给系统。
	// 挂着期间仅在应用在前台、win 是主窗口且没有最小化时占用 Touch Bar，其余时候自己归还，回来再占。
	// onIntent 在主线程收到用户在栏上做的事。
	Attach(win *mygo.Window, onIntent func(Intent)) io.Closer
	// Show 推送完整状态；没挂着时忽略。
	Show(s State)
}

// Placement 是控制台占用 Touch Bar 的方式。
type Placement string

const (
	// Full 用私有接口盖住整条（含控制条）；取不到时自动改用 Shared。
	Full Placement = "full"
	// Shared 走 window.touchBar，右侧留给系统控制条。
	Shared Placement = "shared"
)

// State 是控制台要显示的一切。页码从 1 起，都按正读的这一话算。
type State struct {
	Placement Placement
	// BrowseID 非空时显示浏览控件。意图带回同一个标识，避免切页后操作新的对象。
	BrowseID string
	// BrowseGroup 只在页面或面板切换时变化，同一组内更新选中值时保留翻页位置。
	BrowseGroup int
	Controls    []Control
	// Suspended 为真时暂时把整条还给系统（如换话菜单的搜索框要显示输入法候选），为假时再占回。
	Suspended bool

	// Chapter 是这一话的名字，显示在计数下面。
	Chapter string
	// First 与 Last 是这一屏的首末页；单页时相等，双页时是并排的两页。
	First, Last int
	Total       int
	// Loaded 按页记着图片到了没有，长度为 Total。
	Loaded []bool
	// CanMark 为假时没有书签（未连接或书签不可信），书签按钮与面板不出现。
	CanMark bool
	// Marks 是本话加了书签的页，从小到大。
	Marks            []Mark
	CanPrev, CanNext bool

	Strip bool // 长条；为假时是分页
	RTL   bool // 分页时右往左翻
	TwoUp bool
	// Offset 是双页时首页单独一屏。
	Offset     bool
	Fit        string
	Gap        bool
	StripWidth int // 百分比，20–100
	Bright     int // 百分比，30–100
	Warm       int // 百分比，0–60
	Gray       bool
	Invert     bool
	Enhance    string
	Background string
	// Fits、Enhances、Backgrounds 是这三项的选项，值与 Fit、Enhance、Background 同一套；
	// Enhances 只含这台电脑能用的。
	Fits, Enhances, Backgrounds []Option

	// Accent 是强调色 0xRRGGBB：作品封面取色在深色外观下的那一支，黑白封面时是近白。
	Accent uint32
	// OnAccent 是强调色上的文字色。
	OnAccent uint32
	Text     Labels
}

// Control 是浏览页上的一项。轨道的 Current 和回传的 Position 均从 0 起。
type Control struct {
	Kind, Label       string
	Selected, Enabled bool
	Current, Total    int
	Labels            []string
	// Chapters 与章节标签一一对应，日期和分类轨道留空。
	Chapters []ChapterState
}

type ChapterState struct {
	Read, Started, Downloaded, Bookmarked bool
}

// Mark 是一个页书签。
type Mark struct {
	Page  int
	Label string // 如「第 4 页」
}

// Option 是几选一里的一项。
type Option struct {
	Value, Label string
	// Swatch 是背景色块的颜色 0xRRGGBB；Split 为真时色块斜分成 Swatch 与 SwatchAlt 两半（跟随外观）。
	Swatch, SwatchAlt uint32
	Split             bool
}

// Labels 是栏上的文字与读屏标签，由主程序按界面语言给出。
type Labels struct {
	PrevChapter, NextChapter string
	Track                    string // 页轨的读屏标签
	StayHere                 string // 镜片：松手不跳页
	PageRead, PageLoaded     string
	PagePending, PageMarked  string
	MarkAdd, MarkRemove      string // 书签按钮的读屏标签（含按住看全部书签）
	MarkThis                 string // 书签面板里本页的开关：本页加书签
	MarkedThis               string // 本页已有书签时的同一开关，如「第 12 页已加书签」
	Layout, Picture          string
	Bookmarks                string
	Settings                 string // 并存版的「阅读设置」按钮
	ShowControlStrip         string // 临时显示系统控制条
	BackToConsole            string // 控制条上「回到整条阅读控制台」的读屏标签
	Back, Done, Reset        string
	ReadingMode, Paged       string
	StripMode                string
	Direction, RTL, LTR      string
	Pages, Single, Double    string
	Fit, Offset              string
	StripWidth, Gap          string
	Bright, Warm             string
	Gray, Invert             string
	Enhance, Background      string
}

// Kind 是 Intent 的种类。
type Kind string

const (
	Browse        Kind = "browse"
	BrowsePreview Kind = "browsePreview"
	// Jump 跳到 Value 页（松手提交）。
	Jump Kind = "jump"
	// Scrub 是按住页轨时指着的页 Value，主窗口只显示页码；Value 为 0 表示松手或取消。
	Scrub Kind = "scrub"
	// Chapter 换到前一话（Value -1）或后一话（Value 1）。
	Chapter Kind = "chapter"
	// ToggleMark 切换这一屏首页的书签。
	ToggleMark Kind = "mark"
	// Set 改一项阅读设置，见 Setting。
	Set Kind = "set"
	// Preview 是拖动刻度尺时的 Set：只改显示不存配置，松手时还会发一次 Set。
	Preview Kind = "preview"
	// Escape 是虚拟 Esc 键。
	Escape Kind = "escape"
)

// Setting 是 Set 改的那一项；值放在 Intent 的哪一格见各项。
type Setting string

const (
	SetMode       Setting = "mode"       // Text：paged / strip
	SetDirection  Setting = "direction"  // Text：rtl / ltr
	SetTwoUp      Setting = "twoUp"      // On
	SetOffset     Setting = "offset"     // On
	SetFit        Setting = "fit"        // Text
	SetGap        Setting = "gap"        // On
	SetStripWidth Setting = "stripWidth" // Value
	SetBright     Setting = "bright"     // Value
	SetWarm       Setting = "warm"       // Value
	SetGray       Setting = "gray"       // On
	SetInvert     Setting = "invert"     // On
	SetEnhance    Setting = "enhance"    // Text
	SetBackground Setting = "background" // Text
)

// Intent 是用户在栏上做的一件事。
type Intent struct {
	Kind     Kind
	Position int
	Setting  Setting
	Value    int
	Text     string
	On       bool
}
