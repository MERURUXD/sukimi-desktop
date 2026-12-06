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
	"github.com/egoist/mygo/ui"
)

// Component Lab 类别标识。
const (
	labFoundations = "foundations"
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

var (
	iconLabPalette  = lucide(`<circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"/>`)
	iconLabSliders  = lucide(`<line x1="21" x2="14" y1="4" y2="4"/><line x1="10" x2="3" y1="4" y2="4"/><line x1="21" x2="12" y1="12" y2="12"/><line x1="8" x2="3" y1="12" y2="12"/><line x1="21" x2="16" y1="20" y2="20"/><line x1="12" x2="3" y1="20" y2="20"/><line x1="14" x2="14" y1="2" y2="6"/><line x1="8" x2="8" y1="10" y2="14"/><line x1="16" x2="16" y1="18" y2="22"/>`)
	iconLabCompass  = lucide(`<circle cx="12" cy="12" r="10"/><polygon points="16.24 7.76 14.12 14.12 7.76 16.24 9.88 9.88 16.24 7.76"/>`)
	iconLabGrid     = lucide(`<rect width="7" height="7" x="3" y="3" rx="1"/><rect width="7" height="7" x="14" y="3" rx="1"/><rect width="7" height="7" x="14" y="14" rx="1"/><rect width="7" height="7" x="3" y="14" rx="1"/>`)
	iconLabLayers   = lucide(`<polygon points="12 2 2 7 12 12 22 7 12 2"/><polyline points="2 17 12 22 22 17"/><polyline points="2 12 12 17 22 12"/>`)
	iconLabBell     = lucide(`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>`)
	iconLabSparkles = lucide(`<path d="m12 3-1.912 5.813a2 2 0 0 1-1.275 1.275L3 12l5.813 1.912a2 2 0 0 1 1.275 1.275L12 21l1.912-5.813a2 2 0 0 1 1.275-1.275L21 12l-5.813-1.912a2 2 0 0 1-1.275-1.275L12 3Z"/>`)
	iconLabLayout   = lucide(`<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M3 9h18"/><path d="M9 21V9"/>`)
	iconLabChart    = lucide(`<path d="M3 3v16a2 2 0 0 0 2 2h16"/><path d="M18 17V9"/><path d="M13 17V5"/><path d="M8 17v-3"/>`)
	iconLabHome     = lucide(`<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)
	iconLabTrack    = lucide(`<path d="M11.525 2.295a.53.53 0 0 1 .95 0l2.31 4.679a2.123 2.123 0 0 0 1.595 1.16l5.166.756a.53.53 0 0 1 .294.904l-3.736 3.638a2.123 2.123 0 0 0-.611 1.878l.882 5.14a.53.53 0 0 1-.771.56l-4.618-2.428a2.122 2.122 0 0 0-1.973 0L6.396 21.01a.53.53 0 0 1-.77-.56l.881-5.139a2.122 2.122 0 0 0-.611-1.879L2.16 9.795a.53.53 0 0 1 .294-.906l5.165-.755a2.122 2.122 0 0 0 1.597-1.16z"/>`)
	iconLabTune     = lucide(`<path d="M20 7h-9"/><path d="M14 17H5"/><circle cx="17" cy="17" r="3"/><circle cx="7" cy="7" r="3"/>`)
)

var labNavEntries = []labNavEntry{
	{labFoundations, locales.Messages.LabNavFoundations, "Foundations", "color typography spacing radius glass material token 色彩 字体 间距 圆角 材质 玻璃", iconLabPalette},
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
				win.Update(fn)
			}
		})
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "Sukimi UI Kit · Component Lab",
			Width:             1280,
			Height:            820,
			MinWidth:          920,
			MinHeight:         560,
			Content:           ui.View(lab.view),
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
		})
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

func (l *labState) syncEnvironment(c *ui.Context) {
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

func (l *labState) view(c *ui.Context) {
	buildStart := time.Now()
	l.syncEnvironment(c)
	l.host.now = c.Now()
	// 业务里按窗口语言取文案（a.messages），Lab 没有真实窗口外壳，跟着预览的语言走
	loc := c.Locale()
	l.host.shell.locale = func() string { return loc }
	l.host.reduceMotion = kitPrefs(c).ReduceMotion
	l.host.floor = 0

	// 主题切换支持 Sukimi 原生圆形扩散过渡
	c.SetTheme(appTheme(l.host.shiftTick(c, l.dark), kitPrefs(c).HighContrast))

	t := c.Theme()
	root := ui.Box(c).Fill().Background(t.Background)
	if s := l.host.shift; s != nil && s.stage == shiftShoot {
		root.Effect(shotCamera{&s.screenShot})
	}
	root.Children(func() {
		l.backdropLayer(c)
		l.stageView(c)
		l.host.windowChrome(c)
		l.sidebarView(c)
		l.topWorkbenchBar(c)
		l.bottomTelemetryBar(c)
		l.overlayDialogs(c)
		b := root.LayoutBounds()
		l.host.menuView(c, b.W, b.H)
		l.host.shiftCover(c)
	})

	l.host.toastView(c)
	l.host.sweepMenus()

	elapsed := float32(time.Since(buildStart).Microseconds()) / 1000.0
	l.frameCount++
	if l.frameCount == 1 {
		l.buildMS = elapsed
	} else {
		l.buildMS = l.buildMS*0.85 + elapsed*0.15
	}
}

func (l *labState) backdropLayer(c *ui.Context) {
	switch labBackdrop(l.backdropIdx) {
	case labBgStripes:
		stripes := []ui.Color{
			ui.RGB(236, 92, 112), ui.RGB(28, 28, 34), ui.RGB(250, 214, 92), ui.RGB(72, 132, 230),
			ui.RGB(245, 245, 245), ui.RGB(56, 178, 140), ui.RGB(150, 90, 210), ui.RGB(30, 30, 34),
		}
		ui.Row(c.Key("lab-bg-stripes")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).Children(func() {
			for i := range 24 {
				ui.Box(c).Grow(1).FillHeight().Background(stripes[i%len(stripes)])
			}
		})
	case labBgFlow:
		if l.flowStart.IsZero() {
			l.flowStart = c.Now()
		}
		reduce := kitPrefs(c).ReduceMotion
		ft := float32(0)
		if !reduce {
			ft = float32(c.Now().Sub(l.flowStart).Seconds()) * flowSpeed
			c.AnimationFrame()
		}
		ui.Box(c.Key("lab-bg-flow")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).
			Draw(func(p *ui.Painter, r ui.Rect) {
				if p.Accelerated() || flowShaderOnCPU {
					paintFlowShader(p, r, l.samplePal, ft, 1)
					return
				}
				// CPU 降级：计算流光纹理并平滑拉伸（与 flowShader 同公式，避免 CPU 解释器耗时）
				img := image.NewRGBA(image.Rect(0, 0, 192, 120))
				paintFlowCPU(img, l.samplePal, ft, max(r.W/max(r.H, 1), 0.5))
				bmp := ui.NewBitmap(img)
				p.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{})
			})
	case labBgCovers:
		ui.Box(c.Key("lab-bg-covers")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true).Clip().
			Children(func() {
				ui.Column(c).Fill().Gap(10).Padding(10).Opacity(pickAlpha(c.Theme().Dark, 0.38, 0.30)).Children(func() {
					for r := range 4 {
						ui.Row(c).Grow(1).Gap(10).Children(func() {
							for col := range 7 {
								bmp := l.sampleCovers[(r*7+col)%len(l.sampleCovers)]
								ui.Box(c).Grow(1).FillHeight().Radius(coverR).Clip().Children(func() {
									ui.Image(c, bmp).Fill().Fit(ui.Cover)
								})
							}
						})
					}
				})
			})
	}
}

func (l *labState) sidebarView(c *ui.Context) {
	t := c.Theme()
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	side := ui.Column(c.Key("lab-sidebar")).Absolute().Top(edge).Left(edge).Bottom(edge).Width(sideW).
		Padding(12, 0, 10, 0).Radius(chromeR).DragWindow()
	navGlass(side).Children(func() {
		// 标题栏 + Sun/Moon 圆形扩散主题切换
		ui.Row(c).Height(32).Padding(0, 10, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Sukimi Kit").FontSize(fontTitle).Bold().SingleLine()
			kitBadge(c, "v1", toneNeutral)
			ui.Spacer(c)
			l.labThemeToggle(c)
		})
		// 故事筛选搜索框
		ui.Box(c).Padding(8, navInset-1, 6, navInset-1).Children(func() {
			kitTextInput(c.Key("lab-search"), &l.search, kitInputOpts{
				Placeholder: m.LabSearchPlaceholder(),
				Label:       m.LabSearchLabel(),
				Size:        sizeSM,
				Icon:        iconSearch,
				Clearable:   true,
			})
		})
		// 导航类别
		ui.Scroll(c.Key("lab-nav-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(4, navInset-1, 8, navInset-1).Gap(2).Children(func() {
				q := strings.ToLower(strings.TrimSpace(l.search))
				navGroup(c, t, m.LabCatalogGroup())
				matched := 0
				for _, e := range labNavEntries {
					title := e.title(m)
					if q != "" && !strings.Contains(strings.ToLower(title+" "+e.en+" "+e.keywords), q) {
						continue
					}
					matched++
					on := l.page == e.id
					item := ui.ButtonBase(c.Key("lab-nav-"+e.id)).Label(title).Height(36).Padding(0, 10).Gap(9).
						Radius(itemR).AlignItems(ui.Center).Justify(ui.Start)
					if !on && item.Hovered() {
						item.Background(tk.SurfaceHover)
					}
					item.Children(func() {
						if on {
							rowSlide(c, "lab-nav", tk.SurfaceSelected, itemR)
						}
						ui.Icon(c, e.icon).Size(15, 15).TextColor(tk.Ink).Opacity(pickAlpha(on, 1.0, 0.68)).Shrink(0)
						weight := 400
						if on {
							weight = 600
						}
						ui.Text(c, title).FontSize(fontBody).FontWeight(weight).SingleLine().Grow(1).MinWidth(0)
					})
					id := e.id
					lbl := title
					item.OnClick(func() {
						l.page = id
						l.logEvent("→ " + lbl)
					})
				}
				if matched == 0 {
					ui.Text(c, m.LabSearchEmpty()).FontSize(fontSmall).TextColor(tk.InkMuted).Padding(12, 12)
				}
			})
		})
		// 底部状态摘要与重置
		ui.Column(c).Padding(8, 12, 2, 12).Gap(6).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				kitStatusDot(c, m.LabBuildMetric(fmt.Sprintf("%.1f", l.buildMS)), toneSuccess)
				ui.Spacer(c)
				kitButton(c.Key("lab-reset"), m.LabReset(), kitButtonOpts{
					Variant: btnGhost,
					Size:    sizeSM,
				}).Height(26).Padding(0, 10).Radius(13).OnClick(l.resetAll)
			})
		})
	})
}

func (l *labState) labThemeToggle(c *ui.Context) {
	dark, reduce := c.Theme().Dark, kitPrefs(c).ReduceMotion
	m := locales.In(c.Locale())
	label := m.ThemeSwitchDark()
	if dark {
		label = m.ThemeSwitchLight()
	}
	b := ui.ButtonBase(c.Key("lab-theme-toggle")).Label(label).Tooltip(label).Size(toggleSize, toggleSize).Radius(toggleSize / 2).Shrink(0)
	level := func(on bool) float32 {
		if on {
			return 1
		}
		return 0
	}
	hover, press, moon := level(b.Hovered()), level(b.Pressed()), level(dark)
	if !reduce {
		hover = b.Animate(toggleHoverKey{}, hover, 180*time.Millisecond)
		press = b.Animate(togglePressKey{}, press, 120*time.Millisecond)
		moon = b.AnimateTo(toggleMoonKey{}, moon, toggleMorph)
	}
	b.Background(ui.RGBA(128, 128, 128, pickAlpha(dark, 0.3, 0.16)*hover))
	b.Draw(func(p *ui.Painter, r ui.Rect) { paintSunMoon(p, r, moon, hover, press) })
	at := b.Bounds()
	b.OnClick(func() {
		l.host.beginShift(dark, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2})
		l.dark = !dark
		l.logEvent(label)
	})
}

// topWorkbenchBar 是顶部浮动的材质、背景与调试检查器条（避让右侧窗口按钮胶囊）。
func (l *labState) topWorkbenchBar(c *ui.Context) {
	m := locales.In(c.Locale())
	bar := ui.Row(c.Key("lab-topbar")).Absolute().Top(edge).Left(pageLeft).Right(capsRoom + 12).
		Height(barH).Padding(barPad - 1).Gap(8).Radius(capsR).AlignItems(ui.Center)
	navGlass(bar).Children(func() {
		// 窄宽或大字号缩放下左侧分组横向滚动，确保右侧 Inspector 按钮始终留在工具条内、不挤进窗口按钮区。
		// 上/下/左留足 tabsLensRoom 给抬起镜片与浮影，右侧收至 8 DIP 避免覆盖紧邻的 Inspector 按钮。
		ui.ScrollHorizontal(c.Key("lab-bar-scroll")).Scrollbars(false).Grow(1).Shrink(1).MinWidth(0).
			Padding(tabsLensRoom, 8, tabsLensRoom, tabsLensRoom).Margin(-tabsLensRoom, -8, -tabsLensRoom, -tabsLensRoom).Children(func() {
			ui.Row(c).Gap(space2).AlignItems(ui.Center).Shrink(0).Children(func() {
				// 材质切换分段控件
				matLabels := []string{m.LabMatLiquid(), m.LabMatStandard(), m.LabMatFrost(), m.LabMatSolid()}
				if capsuleTabs(c.Key("lab-mat-tabs"), &l.materialIdx, matLabels...).Shrink(0).Changed() {
					l.logEvent("Material → " + matLabels[l.materialIdx])
				}
				// 背景切换分段控件
				bgLabels := []string{m.LabBgCanvas(), m.LabBgStripes(), m.LabBgFlow(), m.LabBgCovers()}
				if capsuleTabs(c.Key("lab-bg-tabs"), &l.backdropIdx, bgLabels...).Shrink(0).Changed() {
					l.logEvent("Backdrop → " + bgLabels[l.backdropIdx])
				}
			})
		})
		// 当前激活的调试标签计数
		activeFlags := l.activeDebugFlagCount()
		insp := kitButton(c.Key("lab-inspector-btn"), m.LabInspector(), kitButtonOpts{
			Variant: btnGlass,
			Size:    sizeMD,
			Icon:    iconLabTune,
			On:      l.inspectorOpen || activeFlags > 0,
		}).Shrink(0)
		if activeFlags > 0 {
			insp.Children(func() {
				countDot(c, fmt.Sprintf("%d", activeFlags))
			})
		}
		insp.OnClick(func() { l.inspectorOpen = !l.inspectorOpen })
		l.inspectorPopover(c, insp)
	})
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

func (l *labState) inspectorPopover(c *ui.Context, anchor ui.Element) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	popMorph(c, anchor, &l.inspectorOpen, &l.inspectorAnim, popSource{glass: true}, menuR, func(p ui.Element) {
		p.AttachTo(anchor, ui.AnchorBottomEnd, ui.AnchorTopEnd).Margin(8, 0, 0, 0).Width(340).MaxHeight(560).Label(m.LabInspectorLabel()).AutoFocus()
	}, func() {
		ui.Scroll(c.Key("insp-scroll")).Shrink(1).Children(func() {
			ui.Column(c).Padding(18).Gap(14).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.LabInspectorTitle()).FontSize(fontTitle).FontWeight(600)
					ui.Spacer(c)
					kitButton(c.Key("insp-reset"), m.LabInspectorResetAll(), kitButtonOpts{Variant: btnLink}).OnClick(l.resetAll)
				})

				// 文本压力与语言模式
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, m.LabInspectorTextSection()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
					tLabels := []string{m.LabTextNormal(), m.LabTextLong(), m.LabTextOverflow(), "EN"}
					ui.ScrollHorizontal(c.Key("insp-text-scroll")).Scrollbars(false).Padding(tabsLensRoom).Margin(-tabsLensRoom).Children(func() {
						if capsuleTabsWith(c.Key("insp-text"), &l.textModeIdx, capsuleTabsOpts{Size: sizeSM}, tLabels...).Shrink(0).Changed() {
							l.logEvent("Text → " + tLabels[l.textModeIdx])
						}
					})
				})

				// 界面缩放（模拟系统字号缩放）
				ui.Column(c).Gap(6).Children(func() {
					ui.Text(c, m.LabInspectorZoomSection()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
					zLabels := []string{"1.0×", "1.15×", "1.3×"}
					ui.ScrollHorizontal(c.Key("insp-zoom-scroll")).Scrollbars(false).Padding(tabsLensRoom).Margin(-tabsLensRoom).Children(func() {
						if capsuleTabsWith(c.Key("insp-zoom"), &l.zoomIdx, capsuleTabsOpts{Size: sizeSM}, zLabels...).Shrink(0).Changed() {
							l.logEvent("Zoom → " + zLabels[l.zoomIdx])
						}
					})
				})

				// 全局控件状态覆写
				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, m.LabInspectorStateSection()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
					l.inspectorToggle(c, "disabled", m.LabStateDisabled(), &l.forceDisabled)
					l.inspectorToggle(c, "loading", m.LabStateLoading(), &l.forceLoading)
					l.inspectorToggle(c, "compact", m.LabStateCompact(), &l.forceCompact)
				})

				// 无障碍偏好模拟
				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, m.LabInspectorA11ySection()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted)
					l.inspectorToggle(c, "a11y-motion", m.LabA11yReduceMotion(), &l.a11yReduceMotion)
					l.inspectorToggle(c, "a11y-trans", m.LabA11yReduceTransparency(), &l.a11yReduceTransparency)
					l.inspectorToggle(c, "a11y-contrast", m.LabA11yHighContrast(), &l.a11yHighContrast)
				})
			})
		})
	})
}

func (l *labState) inspectorToggle(c *ui.Context, key, label string, val *bool) {
	ui.Row(c).Height(32).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c, label).FontSize(fontBody).Grow(1).MinWidth(0).SingleLine()
		if toggle(c.Key("insp-"+key), val).Label(label).Changed() {
			state := "OFF"
			if *val {
				state = "ON"
			}
			l.logEvent(label + " → " + state)
		}
	})
}

func (l *labState) bottomTelemetryBar(c *ui.Context) {
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	last := m.LabReady()
	if len(l.events) > 0 {
		last = l.events[len(l.events)-1]
	}
	l.host.raiseFloor(edge + 36)
	pillBar := ui.Row(c.Key("lab-events-bar")).Absolute().Bottom(edge).Left(pageLeft).Right(shelfRight).
		Height(34).Padding(0, 14).Gap(10).Radius(17).AlignItems(ui.Center)
	navGlass(pillBar).Children(func() {
		kitStatusDot(c, "", toneAccent)
		ui.Text(c, last).FontSize(fontSmall).TextColor(tk.Ink).SingleLine().Grow(1).MinWidth(0)
		matNames := [4]string{"Liquid", "MyGo", "Frost", "Solid"}
		themeName := "Light"
		if l.dark {
			themeName = "Dark"
		}
		meta := fmt.Sprintf("%s · %s · #%d · %.1fms", themeName, matNames[l.materialIdx], l.frameCount, l.buildMS)
		ui.Text(c, meta).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine().Shrink(0)
	})
}

func (l *labState) stageView(c *ui.Context) {
	m := locales.In(c.Locale())
	entry := labNavEntries[0]
	for _, e := range labNavEntries {
		if e.id == l.page {
			entry = e
			break
		}
	}
	// 绝对定位在 backdropLayer 之后，确保背景层始终位于主舞台之下，且顶栏/侧栏位于主舞台之上。
	ui.Box(c.Key("lab-stage-layer")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Children(func() {
		ui.Scroll(c.Key("lab-stage-" + l.page)).Fill().Children(func() {
			ui.Column(c).Padding(edge+barH+20, shelfRight, 72, pageLeft).Gap(20).Children(func() {
				// 页面大标题与状态徽章（在彩色/流光背景上包一层轻量玻璃底以保证清晰可读）
				header := ui.Row(c).Gap(12).AlignItems(ui.Baseline).Wrap()
				if labBackdrop(l.backdropIdx) != labBgCanvas {
					navGlass(header.Padding(10, 18).Radius(radiusLG))
				}
				header.Children(func() {
					title := entry.title(m)
					sub := entry.en
					if sub == title {
						sub = ""
					}
					pageTitle(c, title, sub)
					ui.Spacer(c)
					if l.a11yHighContrast {
						kitBadge(c, m.LabBadgeHighContrast(), toneAccent)
					}
					if l.a11yReduceTransparency {
						kitBadge(c, m.LabBadgeReduceTransparency(), toneNeutral)
					}
					if l.a11yReduceMotion {
						kitBadge(c, m.LabBadgeReduceMotion(), toneNeutral)
					}
				})

				switch l.page {
				case labFoundations:
					l.foundationsPage(c)
				case labOptics:
					l.opticsPage(c)
				case labControls:
					l.controlsPage(c)
				case labNavigation:
					l.navigationPage(c)
				case labCards:
					l.cardsPage(c)
				case labCharts:
					l.chartsPage(c)
				case labHome:
					l.homeCardsPage(c)
				case labTracking:
					l.trackingPage(c)
				case labOverlays:
					l.overlaysPage(c)
				case labFeedback:
					l.feedbackPage(c)
				case labMotion:
					l.motionPage(c)
				case labCompose:
					l.composePage(c)
				}
			})
		})
	})
}

// labSpecimen 是 Component Lab 的展示卡片外壳：在流光/彩条/封面背景上采用高通透半透明实底而非嵌套玻璃，
// 避免「玻璃叠玻璃」的双重折射干扰，让展示其中的液态玻璃按钮、工具栏与浮层材质边界更清晰。
func (l *labState) labSpecimen(c *ui.Context, title, spec string, body func()) {
	l.labSpecimenOn(c, kitTokens(c).Surface, title, spec, body)
}

// labSpecimenOn 换外壳底色：展示实底卡片时外壳用画布色，卡片才像在真页面里一样比底色亮一档，不必靠描边。
func (l *labState) labSpecimenOn(c *ui.Context, fill ui.Color, title, spec string, body func()) {
	tk := kitTokens(c)
	col := ui.Column(c).Padding(space5).Gap(space4).Radius(radiusLG)
	if labBackdrop(l.backdropIdx) == labBgCanvas {
		col.Background(fill)
	} else {
		col.Background(fill.Alpha(pickAlpha(tk.Dark, 0.78, 0.84)))
	}
	if tk.HighContrast {
		col.Border(1, tk.Border)
	}
	col.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(fontTitle).FontWeight(600).SingleLine()
			if spec != "" {
				kitBadge(c, spec, toneNeutral)
			}
		})
		ui.Column(c).Gap(space3).Children(body)
	})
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
