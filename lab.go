package main

import (
	"fmt"
	"image"
	"log"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Component Lab 类别标识。
const (
	labFoundations = "foundations"
	labIcons       = "icons"
	labControls    = "controls"
	labNavigation  = "navigation"
	labCards       = "cards"
	labCharts      = "charts"
	labHome        = "home"
	labTracking    = "tracking"
	labOverlays    = "overlays"
	labFeedback    = "feedback"
	labMotion      = "motion"
	labCompose     = "compose"
)

type labBackdrop uint8

const (
	labBgCanvas  labBackdrop = iota // 纯单色主题画布
	labBgStripes                    // 高对比彩条（检验液态玻璃折射、色散与 4.5:1 对比度保底）
	labBgFlow                       // CoverFlow 动态 4 色流光着色器
	labBgCovers                     // 模拟漫画封面网格（贴近真实书库/详情场景）
)

type labTextMode uint8

const (
	labTextNormal   labTextMode = iota // 标准中文文案
	labTextLong                        // 长文案（中英混排）
	labTextOverflow                    // 极长溢出压力测试
	labTextEnglish                     // English i18n 宽度校验
)

type labNavEntry struct {
	id       string
	title    func(locales.Messages) string
	en       string
	keywords string
	icon     *ui.SVG
}

var labNavEntries = []labNavEntry{
	{labFoundations, locales.Messages.LabNavFoundations, "Foundations", "color typography spacing radius glass material token 色彩 字体 间距 圆角 材质 玻璃", iconLabPalette},
	{labIcons, locales.Messages.LabNavIcons, "Icons", "icon glyph svg line stroke motion kubai variant 图标 线性 线宽 动效 变体", iconLabIcons},
	{labOptics, locales.Messages.LabNavOptics, "Glass Optics", "liquid glass optics refraction reflection sdf snell seen under sidebar 液态玻璃 光学 折射 反射 侧栏", iconLabSparkles},
	{labControls, locales.Messages.LabNavControls, "Controls", "button icon switch toggle slider segmented input checkbox radio select 按钮 开关 滑块 分段 输入 选择", iconLabSliders},
	{labNavigation, locales.Messages.LabNavNavigation, "Navigation", "toolbar sidebar island pickbar breadcrumb nav 导航 工具栏 吸顶 多选", iconLabCompass},
	{labCards, locales.Messages.LabNavCards, "Cards & Lists", "card cover tile list row setting keycap 卡片 封面 列表 设置 快捷键", iconLabGrid},
	{labCharts, locales.Messages.LabNavCharts, "Charts & Data", "chart heatmap rating bangumi stats week month calendar bar 图表 热力图 评分 统计 这一周 本月 日历 柱状", iconLabChart},
	{labHome, locales.Messages.LabNavHome, "Home Widgets", "home widget continue reading ticket stale later random shuffle downloads queue 首页 小组件 继续阅读 票根 好久没看 稍后再看 随便看看 换一批 下载", iconLabHome},
	{labTracking, locales.Messages.LabNavTracking, "Tracking & Bangumi", "tracking tracker bangumi myanimelist anilist sheet score status match 追踪 记录 评分 匹配 条目 面板", iconLabTrack},
	{labOverlays, locales.Messages.LabNavOverlays, "Overlays", "menu popover sheet dialog morph context 浮层 菜单 面板 对话框 形变", iconLabLayers},
	{labFeedback, locales.Messages.LabNavFeedback, "Feedback", "toast badge status progress skeleton shimmer empty error 提示 徽章 进度 骨架屏 空状态", iconLabBell},
	{labMotion, locales.Messages.LabNavMotion, "Motion", "spring morph sdf lens slide theme reveal 动效 弹簧 水滴 折射 过渡", iconLabSparkles},
	{labCompose, locales.Messages.LabNavCompose, "Compositions", "compose scene settings toolbar detail 组合 场景 设置 工具条 详情", iconLabLayout},
}

// labState 持有 Component Lab 的全部交互状态、预览开关、事件日志与性能指标。
type labState struct {
	host *app // 复用真实应用的 windowChrome / choiceMenu / menuView / toastView / themeShift

	page          string
	search        string
	dark          bool
	darkInit      bool
	materialIdx   int // 0 liquid, 1 mygo, 2 frost, 3 solid
	backdropIdx   int // 0 canvas, 1 stripes, 2 flow, 3 covers
	textModeIdx   int // 0 normal, 1 long, 2 overflow, 3 english
	zoomIdx       int // 0 -> 1.0x, 1 -> 1.15x, 2 -> 1.3x
	inspectorOpen bool
	inspectorAnim popMotion

	// 全局交互状态覆写
	forceDisabled bool
	forceLoading  bool
	forceCompact  bool

	// 无障碍实时预览覆写
	a11yReduceMotion       bool
	a11yReduceTransparency bool
	a11yHighContrast       bool

	// 性能与调试遥测
	frameCount int
	buildMS    float32
	events     []string

	// 各展示页互动状态
	// Foundations
	showGlassTuner bool

	// Controls
	btnSelected  bool
	toggleA      bool
	toggleB      bool
	toggleC      bool
	sliderVal    float64
	sliderBright float64
	seg3         int
	seg4         int
	segSM        int
	segMD        int
	segLG        int
	inputText    string
	inputSearch  string
	inputPwd     string
	inputNum     string
	inputInvalid string
	checkA       bool
	checkB       bool
	checkC       bool
	radioVal     string
	pickVal      string
	pickSortVal  string
	navBarTab    int
	navBarFilter bool
	navBarMulti  bool
	navSideDemo  string
	cardsPicking bool
	cardsPicked  map[int]bool
	sampleCovers []*ui.Bitmap
	samplePal    flowPalette
	flowStart    time.Time

	// Overlays
	popOpen        bool
	popMotion      popMotion
	popFilterTab   int
	popOnlyUnread  bool
	popZoom        float64
	sheetOpen      bool
	sheetChecks    [4]bool
	dialogOpen     bool
	dialogChoice   string
	lastOverlayMsg string

	// Feedback
	progressVal float64

	// Charts
	chartData *labChartData
	homeData  *labHomeData
	trackData *labTrackData

	// Motion
	springFired   bool
	slideTab      int
	slideRow      int
	morphScrub    float64
	lensScrub     float64
	lensZoom      float64
	lensAutoSweep bool

	// Icons
	iconSearch    string
	iconVariant   int
	iconStrokeIdx int
	iconSizeIdx   int
	iconSelected  string
	iconGridGuide bool
	iconPlaySeq   uint64
	iconSpotSeq   uint64
	iconCtxQuery  string

	// Glass Optics Experiment
	optics labOpticsState
}

func isComponentLabLaunch(args []string) bool {
	if os.Getenv("SUKIMI_LAB") != "" {
		return true
	}
	return slices.Contains(args, "--lab") || slices.Contains(args, "-lab")
}

func newLabState(post func(func())) *labState {
	// 示例作品都是程序画的封面，不必等书库与标记判断 NSFW
	cfg := &config{NSFWHide: "off", NSFWBlur: "off"}
	host := newApp(cfg, &backend.MemoryKeyring{}, post)
	host.screen = screenMain
	l := &labState{
		host:          host,
		page:          labFoundations,
		toggleA:       true,
		toggleB:       false,
		toggleC:       true,
		sliderVal:     64,
		sliderBright:  85,
		seg3:          0,
		seg4:          1,
		inputText:     "铃芽之旅 · Sukimi",
		inputSearch:   "",
		inputPwd:      "demo-secret-key",
		inputNum:      "12",
		inputInvalid:  "http://[invalid-host",
		checkA:        true,
		checkB:        false,
		checkC:        true,
		radioVal:      "liquid",
		pickVal:       "liquid",
		pickSortVal:   "updated",
		navSideDemo:   "library",
		cardsPicked:   map[int]bool{0: true, 2: true},
		popOnlyUnread: true,
		popZoom:       72,
		sheetChecks:   [4]bool{true, false, true, false},
		dialogChoice:  "tray",
		progressVal:   0.68,
		morphScrub:    0.46,
		lensScrub:     0.50,
		lensZoom:      0.12,
		iconStrokeIdx: 1,
		iconSizeIdx:   2,
		iconSelected:  "home",
		optics:        newLabOpticsState(),
		samplePal: flowPalette{
			ok: true,
			colors: [4][3]float32{
				{0.10, 0.14, 0.24},
				{0.22, 0.36, 0.62},
				{0.66, 0.28, 0.44},
				{0.82, 0.56, 0.34},
			},
			weights: [4]float32{0.28, 0.26, 0.24, 0.22},
		},
	}
	if p := strings.TrimSpace(os.Getenv("SUKIMI_LAB_PAGE")); p != "" {
		for _, e := range labNavEntries {
			if e.id == p {
				l.page = p
				break
			}
		}
	}
	if th := strings.ToLower(strings.TrimSpace(os.Getenv("SUKIMI_LAB_THEME"))); th == "dark" || th == "light" {
		l.darkInit = true
		l.dark = th == "dark"
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SUKIMI_LAB_MATERIAL"))) {
	case "mygo", "standard":
		l.materialIdx = 1
	case "frost":
		l.materialIdx = 2
	case "solid":
		l.materialIdx = 3
	}
	l.sampleCovers = makeLabSampleCovers()
	return l
}

func runComponentLab() {
	mygo.App.WhenReady(func() {
		var win *mygo.Window
		lab := newLabState(func(fn func()) {
			if win != nil {
				win.Update(act(fn))
			}
		})
		win = mygo.NewWindow(chromeWindow(mygo.WindowOptions{
			Title:     "Sukimi UI Kit · Component Lab",
			Width:     1280,
			Height:    820,
			MinWidth:  920,
			MinHeight: 560,
			Content:   ui.View(lab.view),
		}))
		lab.host.shell = shell{
			minimize: win.Minimize,
			toggleMaximize: func() {
				if win.IsMaximized() {
					win.Unmaximize()
				} else {
					win.Maximize()
				}
			},
			close:     win.Close,
			maximized: win.IsMaximized,
		}
		win.OnClosed(func() {
			setGlassOptics(glassOpticsParams{})
			setKitPrefsOverride(kitPrefsOverride{})
			mygo.App.Quit()
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (l *labState) logEvent(msg string) {
	if msg == "" {
		return
	}
	l.events = append(l.events, msg)
	if len(l.events) > 6 {
		l.events = l.events[len(l.events)-6:]
	}
}

func (l *labState) resetAll() {
	l.materialIdx = 0
	l.backdropIdx = 0
	l.textModeIdx = 0
	l.zoomIdx = 0
	l.forceDisabled = false
	l.forceLoading = false
	l.forceCompact = false
	l.a11yReduceMotion = false
	l.a11yReduceTransparency = false
	l.a11yHighContrast = false
	setGlassTuning(false, glassDefaults(false))
	setGlassTuning(true, glassDefaults(true))
	setGlassOptics(glassOpticsParams{})
	l.optics = newLabOpticsState()
	l.iconSearch = ""
	l.iconVariant = 0
	l.iconStrokeIdx = 1
	l.iconSizeIdx = 2
	l.iconGridGuide = false
	l.events = nil
}

func (l *labState) activeSize() kitSize {
	if l.forceCompact {
		return sizeSM
	}
	return sizeMD
}

// copy 按当前文本压力模式返回对应长度/语言的示例文案。
func (l *labState) copy(normal, long, overflow, english string) string {
	switch labTextMode(l.textModeIdx) {
	case labTextLong:
		return long
	case labTextOverflow:
		return overflow
	case labTextEnglish:
		return english
	default:
		return normal
	}
}

func (l *labState) syncEnvironment() {
	c := ui.Current()
	if !l.darkInit {
		l.dark = c.Theme().Dark
		l.darkInit = true
	}
	// 材质同步到真实全局 glassStyleNow
	wantStyle := glassStyle(min(max(l.materialIdx, 0), 3))
	if glassStyleNow != wantStyle {
		setGlassStyle(wantStyle)
	}
	// 光学实验覆写仅在停留在液态玻璃光学页时生效，按当前深浅主题读取各自独立的参数槽，离开后自动恢复原版默认。
	if l.page == labOptics {
		l.optics.ensureReady(l.dark, l.sampleCovers)
		wantOpt := *l.optics.current(l.dark)
		if glassOpticsNow != wantOpt {
			setGlassOptics(wantOpt)
		}
	} else if glassOpticsNow.Active {
		setGlassOptics(glassOpticsParams{})
	}
	// 无障碍预览同步到 kitPrefsPreview
	setKitPrefsOverride(kitPrefsOverride{
		Active:             l.a11yReduceMotion || l.a11yReduceTransparency || l.a11yHighContrast,
		ReduceMotion:       l.a11yReduceMotion,
		ReduceTransparency: l.a11yReduceTransparency,
		HighContrast:       l.a11yHighContrast,
	})
	// 字号缩放同步
	zooms := [3]float32{1.0, 1.15, 1.30}
	wantZoom := zooms[min(max(l.zoomIdx, 0), 2)]
	if math.Abs(float64(c.Zoom()-wantZoom)) > 0.01 {
		c.SetZoom(wantZoom)
	}
}

func (l *labState) view() {
	c := ui.Current()
	buildStart := time.Now()
	l.syncEnvironment()
	l.host.now = c.Now()
	// 业务里按窗口语言取文案（a.messages），Lab 没有真实窗口外壳，跟着预览的语言走
	loc := c.Locale()
	l.host.shell.locale = func() string { return loc }
	l.host.reduceMotion = kitPrefs().ReduceMotion
	l.host.floor = 0

	// 主题切换支持 Sukimi 原生圆形扩散过渡
	c.SetTheme(appTheme(l.host.shiftTick(l.dark), kitPrefs().HighContrast))

	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	if s := l.host.shift; s != nil && s.stage == shiftShoot {
		root.Effect(shotCamera{&s.screenShot})
	}
	root.Children(func() {
		l.backdropLayer()
		l.stageView()
		l.host.windowChrome()
		l.sidebarView()
		l.topWorkbenchBar()
		l.bottomTelemetryBar()
		l.overlayDialogs()
		b := root.LayoutBounds()
		l.host.menuView(b.W, b.H)
		l.host.shiftCover()
	})

	l.host.toastView()
	l.host.sweepMenus()

	elapsed := float32(time.Since(buildStart).Microseconds()) / 1000.0
	l.frameCount++
	if l.frameCount == 1 {
		l.buildMS = elapsed
	} else {
		l.buildMS = l.buildMS*0.85 + elapsed*0.15
	}
}

func (l *labState) backdropLayer() {
	unported("lab.go:labState.backdropLayer")
}

func (l *labState) sidebarView() {
	unported("lab.go:labState.sidebarView")
}

func (l *labState) labThemeToggle() {
	unported("lab.go:labState.labThemeToggle")
}

// topWorkbenchBar 是顶部浮动的材质、背景与调试检查器条（避让右侧窗口按钮胶囊）。
func (l *labState) topWorkbenchBar() {
	unported("lab.go:labState.topWorkbenchBar")
}

func (l *labState) activeDebugFlagCount() int {
	n := 0
	for _, b := range []bool{
		l.forceDisabled, l.forceLoading, l.forceCompact,
		l.a11yReduceMotion, l.a11yReduceTransparency, l.a11yHighContrast,
		l.textModeIdx != 0, l.zoomIdx != 0,
	} {
		if b {
			n++
		}
	}
	return n
}

func (l *labState) inspectorPopover(anchor ui.Element) {
	unported("lab.go:labState.inspectorPopover")
}

func (l *labState) inspectorToggle(key, label string, val *bool) {
	unported("lab.go:labState.inspectorToggle")
}

func (l *labState) bottomTelemetryBar() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	last := m.LabReady()
	if len(l.events) > 0 {
		last = l.events[len(l.events)-1]
	}
	l.host.raiseFloor(edge + 36)
	pillBar := ui.Row().Key("lab-events-bar").Style(style.Position(style.Absolute), style.Bottom(edge), style.Left(pageLeft), style.Right(shelfRight), style.Height(34), style.Padding(0, 14), style.Gap(10), style.Radius(17), style.Align(style.Center))
	navGlass(pillBar).Children(func() {
		kitStatusDot("", toneAccent)
		// TODO(mygo 1.0): .TextColor(tk.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(last).Style(style.FontSize(fontSmall), style.TextColor(tk.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		matNames := [4]string{"Liquid", "MyGo", "Frost", "Solid"}
		themeName := "Light"
		if l.dark {
			themeName = "Dark"
		}
		meta := fmt.Sprintf("%s · %s · #%d · %.1fms", themeName, matNames[l.materialIdx], l.frameCount, l.buildMS)
		// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(meta).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
	})
}

func (l *labState) stageView() {
	unported("lab.go:labState.stageView")
}

// labSpecimen 是 Component Lab 的展示卡片外壳：在流光/彩条/封面背景上采用高通透半透明实底而非嵌套玻璃，
// 避免「玻璃叠玻璃」的双重折射干扰，让展示其中的液态玻璃按钮、工具栏与浮层材质边界更清晰。
func (l *labState) labSpecimen(title, spec string, body func()) {
	l.labSpecimenOn(kitTokens().Surface, title, spec, body)
}

// labSpecimenOn 换外壳底色：展示实底卡片时外壳用画布色，卡片才像在真页面里一样比底色亮一档，不必靠描边。
func (l *labState) labSpecimenOn(fill style.Color, title, spec string, body func()) {
	unported("lab.go:labState.labSpecimenOn")
}

// makeLabSampleCovers 生成 6 张程序化漫画感封面（带斜向构图与高饱和色块），供卡片与流光背景预览。
func makeLabSampleCovers() []*ui.Bitmap {
	palettes := [][3][3]uint8{
		{{24, 34, 62}, {68, 126, 214}, {238, 174, 92}},
		{{44, 20, 38}, {188, 66, 108}, {246, 204, 152}},
		{{18, 42, 38}, {46, 156, 128}, {214, 240, 178}},
		{{32, 26, 56}, {128, 92, 216}, {240, 134, 174}},
		{{52, 28, 20}, {218, 108, 64}, {248, 222, 136}},
		{{24, 28, 34}, {96, 110, 128}, {230, 232, 238}},
	}
	out := make([]*ui.Bitmap, 0, len(palettes))
	const w, h = 150, 200
	for idx, pal := range palettes {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			fy := float64(y) / float64(h)
			for x := range w {
				fx := float64(x) / float64(w)
				// 渐变基底 + 几何圆盘 + 漫画斜向网点高光
				k := min(max(fx*0.45+fy*0.75, 0), 1)
				r := float64(pal[0][0])*(1-k) + float64(pal[1][0])*k
				g := float64(pal[0][1])*(1-k) + float64(pal[1][1])*k
				b := float64(pal[0][2])*(1-k) + float64(pal[1][2])*k
				cx, cy := 0.32+0.09*float64(idx%3), 0.34+0.08*float64(idx/3)
				dist := math.Hypot(fx-cx, (fy-cy)*1.33)
				if dist < 0.28 {
					s := 1 - dist/0.28
					s = s * s
					r = r*(1-s*0.85) + float64(pal[2][0])*s*0.85
					g = g*(1-s*0.85) + float64(pal[2][1])*s*0.85
					b = b*(1-s*0.85) + float64(pal[2][2])*s*0.85
				}
				if (x+y+idx*7)%19 == 0 && fy > 0.65 {
					r = min(r+24, 255)
					g = min(g+24, 255)
					b = min(b+24, 255)
				}
				off := img.PixOffset(x, y)
				img.Pix[off+0] = uint8(min(max(r, 0), 255))
				img.Pix[off+1] = uint8(min(max(g, 0), 255))
				img.Pix[off+2] = uint8(min(max(b, 0), 255))
				img.Pix[off+3] = 255
			}
		}
		out = append(out, ui.NewBitmap(img))
	}
	return out
}
