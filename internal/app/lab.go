package app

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

// Component Lab category identifiers.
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
	labScreens     = "screens"
)

type labBackdrop uint8

const (
	labBgCanvas  labBackdrop = iota // Plain monochrome canvas.
	labBgStripes                    // High-contrast color bars for checking glass refraction, dispersion, and the 4.5:1 contrast floor.
	labBgFlow                       // Animated four-color CoverFlow shader.
	labBgCovers                     // Simulated manga covers to approximate library and details screens.
)

type labTextMode uint8

const (
	labTextNormal   labTextMode = iota // Standard Chinese copy.
	labTextLong                        // Long mixed Chinese and English copy.
	labTextOverflow                    // Extra-long overflow stress case.
	labTextEnglish                     // English localization width check.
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
	{labScreens, locales.Messages.LabNavScreens, "Screen Parts", "screen detail hero header updates downloads queue browse source extension reader bar chapter menu settings 页面 详情 头部 更新 下载 队列 浏览 图源 扩展 阅读器 顶栏 底栏 换话 阅读设置", iconLabScreens},
}

// labState holds Component Lab interactions, preview options, event history, and performance measurements.
type labState struct {
	host *app // Reuse the app's windowChrome, choiceMenu, menuView, toastView, and themeShift.

	page          string
	search        string
	dark          bool
	darkInit      bool
	materialIdx   int // Indices match glassStyles.
	backdropIdx   int // 0 canvas, 1 stripes, 2 flow, 3 covers
	textModeIdx   int // 0 normal, 1 long, 2 overflow, 3 english
	zoomIdx       int // 0 -> 1.0x, 1 -> 1.15x, 2 -> 1.3x
	inspectorOpen bool
	inspectorAnim popMotion

	// Global interaction overrides.
	forceDisabled bool
	forceLoading  bool
	forceCompact  bool

	// Live accessibility preview overrides.
	a11yReduceMotion       bool
	a11yReduceTransparency bool
	a11yHighContrast       bool

	// Build telemetry measures subtree and page-switch rebuilds; the view shell mounts once.
	frameCount int
	buildMS    float32
	pendingMS  float32 // Fold this frame's longest rebuild into buildMS on the next frame.
	statsLoop  *ui.FrameLoop
	events     []string
	resets     int // Do not log option changes made as part of a reset.

	// Interactive state for individual specimen pages.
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
	chipPick     int
	chipTri      int
	chipMulti    map[int]bool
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
	sampleFrosts []*ui.Bitmap // The copies of sampleCovers that badge glass samples.
	// chapterSamples creates fictional chapter-list specimens once, retaining expansion, filtering, and selection state.
	chapterSamples map[string]*detail
	samplePal      flowPalette
	flowStart      time.Time

	// Overlays
	popOpen       bool
	popMotion     popMotion
	popFilterTab  int
	popOnlyUnread bool
	popZoom       float64
	sheetOpen     bool
	sheetChecks   [4]bool
	dialogOpen    bool
	dialogChoice  string

	// Feedback
	progressVal float64

	// Charts
	chartData *labChartData
	homeData  *labHomeData
	trackData *labTrackData
	workLinks *labWorkLinkData
	// screenData holds data and its own app for the screen specimens; see labScreenData.
	screenData *labScreenData

	// Motion
	springFired   bool
	slideTab      int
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
	// All specimen covers are generated locally, so NSFW decisions need not wait for library or mark data.
	cfg := &config{NSFWHide: "off", NSFWBlur: "off"}
	host := newApp(cfg, &backend.MemoryKeyring{}, post)
	host.screen = screenMain
	host.fpsHUD = fpsHUDEnabled()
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
		pickVal:       glassStyles[glassRegular].value,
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
	l.materialIdx = pick(glassStyles, strings.ToLower(strings.TrimSpace(os.Getenv("SUKIMI_LAB_MATERIAL"))))
	l.sampleCovers, l.sampleFrosts = makeLabSampleCovers()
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
		followMaximize(win)
		win.OnClosed(func() {
			setGlassReflectLab(nil)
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
	l.resets++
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
	setGlassReflectLab(nil)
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

// copy chooses example text for the active length and language stress mode.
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
	// Apply the material to the application-wide glassStyleNow.
	wantStyle := glassStyle(min(max(l.materialIdx, 0), len(glassStyles)-1))
	if glassStyleNow != wantStyle {
		setGlassStyle(wantStyle)
	}
	// Apply per-theme optics overrides only on the Liquid Glass optics page; restore the production defaults on exit.
	if l.page == labOptics {
		l.optics.ensureReady(l.dark, l.sampleCovers)
		want := *l.optics.current(l.dark)
		if glassReflectLab == nil || *glassReflectLab != want {
			setGlassReflectLab(&want)
		}
	} else if glassReflectLab != nil {
		setGlassReflectLab(nil)
	}
	// Apply the accessibility override to kitPrefsPreview.
	setKitPrefsOverride(kitPrefsOverride{
		Active:             l.a11yReduceMotion || l.a11yReduceTransparency || l.a11yHighContrast,
		ReduceMotion:       l.a11yReduceMotion,
		ReduceTransparency: l.a11yReduceTransparency,
		HighContrast:       l.a11yHighContrast,
	})
	// Synchronize text scale.
	zooms := [3]float32{1.0, 1.15, 1.30}
	wantZoom := zooms[min(max(l.zoomIdx, 0), 2)]
	if math.Abs(float64(c.Zoom()-wantZoom)) > 0.01 {
		c.SetZoom(wantZoom)
	}
	l.host.now = c.Now()
	l.host.reduceMotion = kitPrefs().ReduceMotion
	if want := appTheme(l.dark, kitPrefs().HighContrast); c.Theme() != want {
		c.SetTheme(want)
	}
}

// labLook is captured on build: theme supplies colors and global state supplies glass parameters. A change rebuilds the subtree.
type labLook struct {
	dark   bool
	prefs  ui.Preferences // Includes the accessibility preview override.
	glass  glassStyle
	optics bool
}

func labMatLabels(m locales.Messages) []string {
	return []string{m.LabMatLiquid(), m.LabMatFrost(), m.LabMatSolid()}
}

func labBgLabels(m locales.Messages) []string {
	return []string{m.LabBgCanvas(), m.LabBgStripes(), m.LabBgFlow(), m.LabBgCovers()}
}

func labTextLabels(m locales.Messages) []string {
	return []string{m.LabTextNormal(), m.LabTextLong(), m.LabTextOverflow(), "EN"}
}

var labZoomLabels = []string{"1.0×", "1.15×", "1.3×"}

func (l *labState) view() {
	c := ui.Current()
	// Production copy uses the window language through a.messages. The lab has no production window shell, so use the preview language.
	loc := c.Locale()
	m := locales.In(loc)
	l.host.shell.locale = func() string { return loc }

	// Apply material, optics, accessibility, scale, and theme changes globally before publishing the look for the child rebuild.
	look := ui.NewSignal(labLook{})
	type env struct {
		epoch int
		prefs ui.Preferences
	}
	ui.Watch(func() env { return env{epoch.Get(), c.Preferences()} }, func(env, env) {
		l.syncEnvironment()
		look.Set(labLook{dark: l.dark, prefs: kitPrefs(), glass: glassStyleNow, optics: glassReflectLab != nil})
	})

	type knobs struct{ resets, material, backdrop, text, zoom int }
	seen := false
	ui.Watch(live(func() knobs {
		return knobs{l.resets, l.materialIdx, l.backdropIdx, l.textModeIdx, l.zoomIdx}
	}), func(v, prev knobs) {
		if !seen || v.resets != prev.resets {
			seen = true
			return
		}
		if v.material != prev.material {
			l.logEvent("Material → " + labMatLabels(m)[v.material])
		}
		if v.backdrop != prev.backdrop {
			l.logEvent("Backdrop → " + labBgLabels(m)[v.backdrop])
		}
		if v.text != prev.text {
			l.logEvent("Text → " + labTextLabels(m)[v.text])
		}
		if v.zoom != prev.zoom {
			l.logEvent("Zoom → " + labZoomLabels[v.zoom])
		}
	})

	l.statsLoop = ui.OnFrame(func(ui.Frame) bool {
		l.frameCount++
		if l.frameCount == 1 {
			l.buildMS = l.pendingMS
		} else {
			l.buildMS = l.buildMS*0.85 + l.pendingMS*0.15
		}
		l.pendingMS = 0
		touch()
		return false
	})

	root := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	l.host.shiftDriver()
	ui.Effect(func() {
		epoch.Get()
		if s := l.host.shift; s != nil && s.stage == shiftShoot {
			root.Effect(shotCamera{&s.screenShot})
		} else {
			root.Effect(nil)
		}
	})
	root.Children(func() {
		ui.DynamicOn(look.Get, func(labLook) {
			defer l.buildTimer()()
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
	})

	l.host.toastView()
	l.host.fpsView()
	l.host.sweepMenus()
}

// buildTimer measures a rebuild until the returned closure runs. Record it on the next frame and only measure the outermost nested rebuild.
func (l *labState) buildTimer() func() {
	start := time.Now()
	return func() {
		l.pendingMS = max(l.pendingMS, float32(time.Since(start).Microseconds())/1000)
		if l.statsLoop != nil {
			l.statsLoop.Start()
		}
	}
}

func (l *labState) backdropLayer() {
	c := ui.Current()
	ui.DynamicOn(live(func() labBackdrop { return labBackdrop(l.backdropIdx) }), func(bg labBackdrop) {
		switch bg {
		case labBgStripes:
			stripes := []style.Color{
				style.RGB(236, 92, 112), style.RGB(28, 28, 34), style.RGB(250, 214, 92), style.RGB(72, 132, 230),
				style.RGB(245, 245, 245), style.RGB(56, 178, 140), style.RGB(150, 90, 210), style.RGB(30, 30, 34),
			}
			ui.Row().Key("lab-bg-stripes").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true).Children(func() {
				for i := range 24 {
					ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.Background(stripes[i%len(stripes)]))
				}
			})
		case labBgFlow:
			if l.flowStart.IsZero() {
				l.flowStart = c.Now()
			}
			ft := ui.NewSignal(float32(0))
			box := ui.Box().Key("lab-bg-flow").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).IgnoreInput(true)
			ui.Effect(func() {
				ft.Get()
				box.Repaint()
			})
			ui.OnFrame(func(frame ui.Frame) bool {
				if kitPrefs().ReduceMotion {
					return false
				}
				ft.Set(float32(frame.Now.Sub(l.flowStart).Seconds()) * flowSpeed)
				return true
			}).Start()
			box.Draw(func(p *ui.Painter, r ui.Rect) {
				t := ft.Peek()
				look := flowLook{alpha: 1, dark: ui.Untrack(c.Theme).Dark, full: true}
				if p.Accelerated() || flowShaderOnCPU {
					paintFlowShader(p, r, l.samplePal, t, look)
					return
				}
				img := image.NewRGBA(image.Rect(0, 0, 192, 120))
				paintFlowCPU(img, l.samplePal, t, max(r.W/max(r.H, 1), 0.5), look)
				bmp := ui.NewBitmap(img)
				p.ImageRegion(bmp, ui.Rect{}, r, ui.ImageOptions{})
			})
		case labBgCovers:
			ui.Box().Key("lab-bg-covers").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Overflow(style.Clip)).IgnoreInput(true).
				Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(10), style.Padding(10), style.Opacity(live(func() float32 {
						return pickAlpha(c.Theme().Dark, 0.38, 0.30)
					}))).Children(func() {
						for r := range 4 {
							ui.Row().Style(style.Grow(1), style.Gap(10)).Children(func() {
								for col := range 7 {
									bmp := l.sampleCovers[(r*7+col)%len(l.sampleCovers)]
									ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.Radius(coverR), style.Overflow(style.Clip)).Children(func() {
										ui.Image(bmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
									})
								}
							})
						}
					})
				})
		}
	})
}

func (l *labState) sidebarView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	m := locales.In(c.Locale())
	side, hasLights := sideFrame("lab-sidebar")
	sidebarGlass(side.Style(style.PaddingBottom(10))).Children(func() {
		ui.Show(hasLights, func() { sideTopRow(nil, l.labThemeToggle) })
		ui.Show(func() bool { return !hasLights() }, func() {
			sideTopRow(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text("Sukimi Kit").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true))
					kitBadge("v1", toneNeutral)
				})
			}, l.labThemeToggle)
		})
		ui.Box().Style(style.Padding(8, navInset-1, 6, navInset-1)).Children(func() {
			row, _ := kitTextInput(&l.search, kitInputOpts{
				Placeholder: m.LabSearchPlaceholder(),
				Label:       m.LabSearchLabel(),
				Size:        sizeSM,
				Icon:        iconSearch,
				Clearable:   true,
			})
			row.Key("lab-search")
		})
		ui.ScrollView().Key("lab-nav-scroll").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Padding(4, navInset-1, 8, navInset-1), style.Gap(2)).Children(func() {
				navGroup(t, m.LabCatalogGroup())
				for _, e := range labNavEntries {
					e := e
					title := e.title(m)
					match := live(func() bool {
						q := strings.ToLower(strings.TrimSpace(l.search))
						if q == "" {
							return true
						}
						return strings.Contains(strings.ToLower(title+" "+e.en+" "+e.keywords), q)
					})
					ui.Show(match, func() {
						on := live(func() bool { return l.page == e.id })
						hov := ui.NewSignal(false)
						item := ui.ButtonBase().Key("lab-nav-"+e.id).Label(title).Style(
							style.Height(32), style.Padding(0, 10), style.Gap(9), style.Radius(itemR),
							style.Align(style.Center), style.Justify(style.Start),
							style.Background(func() style.Color {
								if hov.Get() && !on() {
									return tk.SurfaceHover
								}
								return style.Transparent
							}),
						)
						item.OnHover(hov.Set)
						item.Children(func() {
							ui.Show(on, func() {
								rowSlide("lab-nav", tk.SurfaceSelected, itemR)
							})
							ui.Box().Style(style.Opacity(live(func() float32 {
								if on() {
									return 1
								}
								return 0.68
							}))).Children(func() {
								animIcon(e.icon, 15, iconAnimOpts{
									Hovered: hov.Get,
									Active:  on,
									Color:   tk.Ink,
								}).Key("lab-nav-icon")
							})
							ui.Text(title).Style(
								style.FontSize(fontBody),
								style.FontWeight(live(func() style.Weight {
									if on() {
										return style.Weight(600)
									}
									return style.Weight(400)
								})),
								style.SingleLine(true), style.Grow(1), style.MinWidth(0),
							)
						})
						id := e.id
						lbl := title
						item.OnClick(act(func() {
							l.page = id
							l.logEvent("→ " + lbl)
						}))
					})
				}
				ui.Show(live(func() bool {
					q := strings.ToLower(strings.TrimSpace(l.search))
					if q == "" {
						return false
					}
					for _, e := range labNavEntries {
						title := e.title(m)
						if strings.Contains(strings.ToLower(title+" "+e.en+" "+e.keywords), q) {
							return false
						}
					}
					return true
				}), func() {
					ui.Text(m.LabSearchEmpty()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.Padding(12, 12))
				})
			})
		})
		ui.Column().Style(style.Padding(8, 12, 2, 12), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					kitStatusDot("", toneSuccess)
					ui.Text(live(func() string { return m.LabBuildMetric(fmt.Sprintf("%.1f", l.buildMS)) })).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				})
				ui.Spacer()
				kitButton(m.LabReset(), kitButtonOpts{
					Variant: btnGhost,
					Size:    sizeSM,
				}).Key("lab-reset").Style(style.Height(26), style.Padding(0, 10), style.Radius(13)).OnClick(act(l.resetAll))
			})
		})
	})
}

func (l *labState) labThemeToggle() {
	c := ui.Current()
	dark := ui.Untrack(c.Theme).Dark
	reduce := kitPrefs().ReduceMotion
	m := locales.In(c.Locale())
	label := live(func() string {
		if l.dark {
			return m.ThemeSwitchLight()
		}
		return m.ThemeSwitchDark()
	})
	hover := ui.NewAnimated(0, ui.Animation{Duration: 180 * time.Millisecond})
	press := ui.NewAnimated(0, ui.Animation{Duration: 120 * time.Millisecond})
	moon := ui.NewAnimated(float32(b2i(dark)), toggleMorph)
	ui.Watch(live(func() float32 { return float32(b2i(l.dark)) }), func(v, _ float32) {
		if reduce {
			moon.Jump(v)
		} else {
			moon.Set(v)
		}
	})

	b := ui.ButtonBase().Key("lab-theme-toggle").Label(label).Tooltip(label).Style(
		style.Width(toggleSize), style.Height(toggleSize), style.Radius(toggleSize/2), style.NoShrink(true),
		style.Background(func() style.Color {
			return style.RGBA(128, 128, 128, pickAlpha(l.dark, 0.3, 0.16)*hover.Get())
		}),
	)
	b.OnHover(func(in bool) {
		target := float32(b2i(in))
		if reduce {
			hover.Jump(target)
		} else {
			hover.Set(target)
		}
	})
	b.OnPress(func(down bool) {
		target := float32(b2i(down))
		if reduce {
			press.Jump(target)
		} else {
			press.Set(target)
		}
	})
	ui.Effect(func() {
		hover.Get()
		press.Get()
		moon.Get()
		b.Repaint()
	})
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		paintSunMoon(p, r, moon.Peek(), hover.Peek(), press.Peek())
	})
	b.OnClick(act(func() {
		from := l.dark
		at := b.Bounds()
		l.host.beginShift(from, reduce, ui.Point{X: at.X + at.W/2, Y: at.Y + at.H/2}, func() { l.dark = !from })
		if from {
			l.logEvent(m.ThemeSwitchLight())
		} else {
			l.logEvent(m.ThemeSwitchDark())
		}
	}))
}

// topWorkbenchBar floats at the top with material, backdrop, and debug controls, clear of the window controls on the right.
func (l *labState) topWorkbenchBar() {
	c := ui.Current()
	m := locales.In(c.Locale())
	bar := ui.Row().Key("lab-topbar").Style(style.Position(style.Absolute), style.Top(edge), style.Left(pageLeft), style.Right(capsRoom()+12), style.Height(barH), style.Padding(barPad-1), style.Gap(8), style.Radius(capsR), style.Align(style.Center))
	navGlass(bar).Children(func() {
		ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Padding(tabsLensRoom, 8, tabsLensRoom, tabsLensRoom), style.Margin(-tabsLensRoom, -8, -tabsLensRoom, -tabsLensRoom)).Key("lab-bar-scroll").Scrollbars(false).
			Children(func() {
				ui.Row().Style(style.Gap(space2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					capsuleTabs(&l.materialIdx, labMatLabels(m)...).Key("lab-mat-tabs").Style(style.NoShrink(true))
					capsuleTabs(&l.backdropIdx, labBgLabels(m)...).Key("lab-bg-tabs").Style(style.NoShrink(true))
				})
			})
		src := popSource{glass: true}
		insp := kitButton(m.LabInspector(), kitButtonOpts{
			Pop:     &src,
			Variant: btnGlass,
			Size:    sizeMD,
			Icon:    iconLabTune,
		}).Key("lab-inspector-btn").Style(style.NoShrink(true))
		t := ui.Untrack(c.Theme)
		insp.MaterialFunc(live(func() ui.Material {
			g := liquid{interactive: true, role: glassClear}
			if l.inspectorOpen || l.activeDebugFlagCount() > 0 {
				g.tint = glassOnTint(t)
			}
			return g
		}))
		badge := func() {
			ui.DynamicOn(live(l.activeDebugFlagCount), func(n int) {
				if n > 0 {
					countDot(fmt.Sprintf("%d", n))
				}
			})
		}
		insp.Children(badge)
		glyph := src.glyph
		src.glyph = func() {
			glyph()
			badge()
		}
		insp.OnClick(act(func() { l.inspectorOpen = !l.inspectorOpen }))
		l.inspectorPopover(insp, src)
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

func (l *labState) inspectorPopover(anchor ui.Element, src popSource) {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	popMorph(anchor, &l.inspectorOpen, &l.inspectorAnim, src, menuR,
		func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 8} },
		func(p ui.Element) {
			p.Style(style.Width(340), style.MaxHeight(560)).Label(m.LabInspectorLabel()).AutoFocus()
		},
		func() {
			ui.ScrollView().Key("insp-scroll").Style(style.Shrink(1)).Children(func() {
				ui.Column().Style(style.Padding(18), style.Gap(14)).Children(func() {
					ui.Row().Style(style.Align(style.Center)).Children(func() {
						ui.Text(m.LabInspectorTitle()).Style(style.FontSize(fontTitle), style.FontWeight(600))
						ui.Spacer()
						kitButton(m.LabInspectorResetAll(), kitButtonOpts{Variant: btnLink}).Key("insp-reset").OnClick(act(l.resetAll))
					})

					ui.Column().Style(style.Gap(6)).Children(func() {
						ui.Text(m.LabInspectorTextSection()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
						ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Padding(tabsLensRoom), style.Margin(-tabsLensRoom)).Key("insp-text-scroll").Scrollbars(false).Children(func() {
							capsuleTabsWith(&l.textModeIdx, capsuleTabsOpts{Size: sizeSM}, labTextLabels(m)...).Key("insp-text-tabs").Style(style.NoShrink(true))
						})
					})

					ui.Column().Style(style.Gap(6)).Children(func() {
						ui.Text(m.LabInspectorZoomSection()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
						ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Padding(tabsLensRoom), style.Margin(-tabsLensRoom)).Key("insp-zoom-scroll").Scrollbars(false).Children(func() {
							capsuleTabsWith(&l.zoomIdx, capsuleTabsOpts{Size: sizeSM}, labZoomLabels...).Key("insp-zoom-tabs").Style(style.NoShrink(true))
						})
					})

					ui.Column().Style(style.Gap(4)).Children(func() {
						ui.Text(m.LabInspectorStateSection()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
						l.inspectorToggle("disabled", m.LabStateDisabled(), &l.forceDisabled)
						l.inspectorToggle("loading", m.LabStateLoading(), &l.forceLoading)
						l.inspectorToggle("compact", m.LabStateCompact(), &l.forceCompact)
					})

					ui.Column().Style(style.Gap(4)).Children(func() {
						ui.Text(m.LabInspectorA11ySection()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted))
						l.inspectorToggle("a11y-motion", m.LabA11yReduceMotion(), &l.a11yReduceMotion)
						l.inspectorToggle("a11y-trans", m.LabA11yReduceTransparency(), &l.a11yReduceTransparency)
						l.inspectorToggle("a11y-contrast", m.LabA11yHighContrast(), &l.a11yHighContrast)
					})
				})
			})
		})
}

func (l *labState) inspectorToggle(key, label string, val *bool) {
	ui.Row().Key("insp-"+key).Style(style.Height(32), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		toggle(live(func() bool { return *val }), act1(func(on bool) {
			*val = on
			state := "OFF"
			if on {
				state = "ON"
			}
			l.logEvent(label + " → " + state)
		})).Label(label).Key("insp-toggle-" + key)
	})
}

func (l *labState) bottomTelemetryBar() {
	c := ui.Current()
	tk := kitTokens()
	m := locales.In(c.Locale())
	l.host.raiseFloor(edge + 36)
	pillBar := ui.Row().Key("lab-events-bar").Style(style.Position(style.Absolute), style.Bottom(edge), style.Left(pageLeft), style.Right(shelfRight), style.Height(34), style.Padding(0, 14), style.Gap(10), style.Radius(17), style.Align(style.Center))
	navGlass(pillBar).Children(func() {
		kitStatusDot("", toneAccent)
		ui.Text(live(func() string {
			if len(l.events) > 0 {
				return l.events[len(l.events)-1]
			}
			return m.LabReady()
		})).Style(style.FontSize(fontSmall), style.TextColor(tk.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		ui.Text(live(func() string {
			matNames := [...]string{"Liquid", "Frost", "Solid"}
			themeName := "Light"
			if l.dark {
				themeName = "Dark"
			}
			return fmt.Sprintf("%s · %s · #%d · %.1fms", themeName, matNames[l.materialIdx], l.frameCount, l.buildMS)
		})).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.NoShrink(true))
	})
}

func (l *labState) stageView() {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Box().Key("lab-stage-layer").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0)).Children(func() {
		ui.DynamicOn(live(func() string { return l.page }), func(page string) {
			defer l.buildTimer()()
			entry := labNavEntries[0]
			for _, e := range labNavEntries {
				if e.id == page {
					entry = e
					break
				}
			}
			ui.ScrollView().Key("lab-stage-"+page).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Column().Style(style.Padding(edge+barH+20, shelfRight, 72, pageLeft), style.Gap(20)).Children(func() {
					// Use a lightweight glass surface so the heading remains legible over colorful or animated backdrops.
					ui.DynamicOn(live(func() bool { return labBackdrop(l.backdropIdx) != labBgCanvas }), func(glassy bool) {
						header := ui.Row().Key("lab-stage-header").Style(style.Gap(12), style.Align(style.Baseline), style.Wrap(true))
						if glassy {
							navGlass(header.Style(style.Padding(10, 18), style.Radius(radiusLG)))
						}
						header.Children(func() {
							title := entry.title(m)
							sub := entry.en
							if sub == title {
								sub = ""
							}
							pageTitle(title, sub)
							ui.Spacer()
							ui.Show(live(func() bool { return l.a11yHighContrast }), func() {
								kitBadge(m.LabBadgeHighContrast(), toneAccent)
							})
							ui.Show(live(func() bool { return l.a11yReduceTransparency }), func() {
								kitBadge(m.LabBadgeReduceTransparency(), toneNeutral)
							})
							ui.Show(live(func() bool { return l.a11yReduceMotion }), func() {
								kitBadge(m.LabBadgeReduceMotion(), toneNeutral)
							})
						})
					})

					switch page {
					case labFoundations:
						l.foundationsPage()
					case labIcons:
						l.iconsPage()
					case labOptics:
						l.opticsPage()
					case labControls:
						l.controlsPage()
					case labNavigation:
						l.navigationPage()
					case labCards:
						l.cardsPage()
					case labCharts:
						l.chartsPage()
					case labHome:
						l.homeCardsPage()
					case labTracking:
						l.trackingPage()
					case labOverlays:
						l.overlaysPage()
					case labFeedback:
						l.feedbackPage()
					case labMotion:
						l.motionPage()
					case labCompose:
						l.composePage()
					case labScreens:
						l.screensPage()
					}
				})
			})
		})
	})
}

// labSpecimen uses a translucent solid shell rather than nested glass over backdrop specimens,
// avoiding double refraction and letting the glass buttons, toolbars, and overlays inside show their own material boundaries.
func (l *labState) labSpecimen(title, spec string, body func()) {
	l.labSpecimenOn(kitTokens().Surface, title, spec, body)
}

// labSpecimenOn uses the canvas behind a solid card so the card is visibly brighter without requiring a border.
func (l *labState) labSpecimenOn(fill style.Color, title, spec string, body func()) {
	tk := kitTokens()
	col := ui.Column().Style(
		style.Padding(space5), style.Gap(space4), style.Radius(radiusLG),
		style.Background(live(func() style.Color {
			if labBackdrop(l.backdropIdx) == labBgCanvas {
				return fill
			}
			return fill.Alpha(pickAlpha(tk.Dark, 0.78, 0.84))
		})),
		style.BorderWidth(live(func() float32 {
			if tk.HighContrast {
				return 1
			}
			return 0
		})),
		style.BorderColor(tk.Border),
	)
	col.Children(func() {
		ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(title).Style(style.FontSize(fontTitle), style.FontWeight(600), style.SingleLine(true))
			if spec != "" {
				kitBadge(spec, toneNeutral)
			}
		})
		ui.Column().Style(style.Gap(space3)).Children(body)
	})
}

// badgesOn gives a specimen's badges sample cover i, drawn in el.
func (l *labState) badgesOn(el ui.Element, i int) badgeCover {
	return badgeCover{el, func() *ui.Bitmap { return l.sampleFrosts[i%len(l.sampleFrosts)] }}
}

// makeLabSampleCovers generates six stylized manga covers with diagonal composition and saturated color blocks for card and backdrop previews.
func makeLabSampleCovers() (covers, frosts []*ui.Bitmap) {
	palettes := [][3][3]uint8{
		{{24, 34, 62}, {68, 126, 214}, {238, 174, 92}},
		{{44, 20, 38}, {188, 66, 108}, {246, 204, 152}},
		{{18, 42, 38}, {46, 156, 128}, {214, 240, 178}},
		{{32, 26, 56}, {128, 92, 216}, {240, 134, 174}},
		{{52, 28, 20}, {218, 108, 64}, {248, 222, 136}},
		{{24, 28, 34}, {96, 110, 128}, {230, 232, 238}},
	}
	const w, h = 150, 200
	for idx, pal := range palettes {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			fy := float64(y) / float64(h)
			for x := range w {
				fx := float64(x) / float64(w)
				// Gradient base, geometric discs, and diagonal halftone highlights.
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
		covers, frosts = append(covers, ui.NewBitmap(img)), append(frosts, coverFrost(img))
	}
	return covers, frosts
}
