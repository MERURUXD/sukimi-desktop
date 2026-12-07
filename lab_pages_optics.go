package main

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"sort"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

const labOptics = "optics"

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// labOpticsState 保存 Component Lab 玻璃光学实验页的全部交互状态。
// params 与 customized 按 [0]=浅色、[1]=深色独立保存，切换明暗主题时互不覆盖。
type labOpticsState struct {
	modeIdx     int // 0 原版, 1 仅内部折射, 2 仅跨边界折射, 3 仅外部反射, 4 组合效果
	sceneIdx    int // 0 现有布局(外部采样), 1 低对比氛围底, 2 大幅插画(详情页), 3 内外全开
	params      [2]glassOpticsParams
	paramsInit  bool
	customized  [2]bool
	showTuner   bool
	covers      []*ui.Bitmap
	realCovers  bool
	coversReady bool

	// 书库侧栏场景的交互状态
	sideNav       string
	sideSearch    string
	sideScroll    ui.ScrollState
	lastScale     float32
	heroCoverIdx  int
	smallTab      int
	smallSlider   float64
	smallSwitchA  bool
	smallSwitchB  bool
	medPopOpen    bool
	medPopMotion  popMotion
	medPopTab     int
	medPopSwitch  bool
	medMenuChoice string
	morphScrub    float64
}

func newLabOpticsState() labOpticsState {
	return labOpticsState{
		modeIdx:       int(glassOpticsCombined),
		sceneIdx:      0,
		showTuner:     true,
		sideNav:       sectionLib,
		smallSlider:   58,
		smallSwitchA:  true,
		smallSwitchB:  false,
		medPopSwitch:  true,
		medMenuChoice: "updated",
		morphScrub:    0.45,
	}
}

func (o *labOpticsState) ensureReady(dark bool, fallback []*ui.Bitmap) {
	if !o.coversReady {
		o.covers, o.realCovers = loadLabOpticsCovers(fallback)
		o.coversReady = true
	}
	if !o.paramsInit {
		mode := glassOpticsMode(min(max(o.modeIdx, 0), 4))
		o.params[0] = glassOpticsPreset(mode, false)
		o.params[1] = glassOpticsPreset(mode, true)
		o.paramsInit = true
	}
	_ = dark
}

func (o *labOpticsState) current(dark bool) *glassOpticsParams {
	return &o.params[b2i(dark)]
}

func (o *labOpticsState) applyMode(modeIdx int, _ bool) {
	o.modeIdx = min(max(modeIdx, 0), 4)
	mode := glassOpticsMode(o.modeIdx)
	o.params[0] = glassOpticsPreset(mode, false)
	o.params[1] = glassOpticsPreset(mode, true)
	o.paramsInit = true
	o.customized = [2]bool{}
}

func (o *labOpticsState) resetTheme(dark bool) {
	mode := glassOpticsMode(min(max(o.modeIdx, 0), 4))
	idx := b2i(dark)
	o.params[idx] = glassOpticsPreset(mode, dark)
	o.customized[idx] = false
}

// loadLabOpticsCovers 优先读取本地 SUKIMI_DEMO_DATA / demo-data/covers 真实漫画封面（不入库），
// 缺失时回退到内置高复杂度测试封面，确保在无外置素材的测试环境也能稳定渲染。
func loadLabOpticsCovers(fallback []*ui.Bitmap) ([]*ui.Bitmap, bool) {
	dir := os.Getenv("SUKIMI_DEMO_DATA")
	if dir == "" {
		dir = demoDataDir
	}
	coverDir := filepath.Join(dir, "covers")
	entries, err := os.ReadDir(coverDir)
	if err != nil {
		return fallback, false
	}
	var paths []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := filepath.Ext(e.Name())
		switch ext {
		case ".webp", ".png", ".jpg", ".jpeg":
			paths = append(paths, filepath.Join(coverDir, e.Name()))
		}
	}
	sort.Strings(paths)
	if len(paths) > 18 {
		paths = paths[:18]
	}
	out := make([]*ui.Bitmap, 0, len(paths))
	for _, p := range paths {
		bmp, ok := decodeOpticsCoverBitmap(p, 360)
		if ok {
			out = append(out, bmp)
		}
	}
	if len(out) == 0 {
		return fallback, false
	}
	return out, true
}

func decodeOpticsCoverBitmap(path string, maxW int) (*ui.Bitmap, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	src, err := decodeImage(data)
	if err != nil {
		return nil, false
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, false
	}
	dstW, dstH := w, h
	if maxW > 0 && w > maxW {
		dstW = maxW
		dstH = max(int(math.Round(float64(h)*float64(maxW)/float64(w))), 1)
	}
	rgba := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == w && dstH == h {
		draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(rgba, rgba.Bounds(), src, b, draw.Over, nil)
	}
	return ui.NewBitmap(rgba), true
}

type opticsSliderSpec struct {
	id       string
	label    func(locales.Messages) string
	min, max float64
	step     float64
	format   string
	get      func(*glassOpticsParams, glassLook) float64
	set      func(*glassOpticsParams, float64)
}

var opticsRefractSliders = []opticsSliderSpec{
	{"profile", locales.Messages.LabOpticsParamProfile, 1.8, 6.0, 0.1, "%.1f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.ProfilePow) },
		func(p *glassOpticsParams, v float64) { p.ProfilePow = float32(v) }},
	{"ior", locales.Messages.LabOpticsParamIOR, 1.10, 2.00, 0.02, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.IOR) },
		func(p *glassOpticsParams, v float64) { p.IOR = float32(v) }},
	{"dir", locales.Messages.LabOpticsParamDir, -1.0, 1.0, 0.05, "%+.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.RefractDir) },
		func(p *glassOpticsParams, v float64) { p.RefractDir = float32(v) }},
	{"rim", locales.Messages.LabOpticsParamRim, 0.0, 2.2, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.RimScale) },
		func(p *glassOpticsParams, v float64) { p.RimScale = float32(v) }},
	{"shift", locales.Messages.LabOpticsParamShift, 0.0, 2.5, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.ShiftScale) },
		func(p *glassOpticsParams, v float64) { p.ShiftScale = float32(v) }},
	{"disp", locales.Messages.LabOpticsParamDisp, 0.0, 3.0, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.DispersionScale) },
		func(p *glassOpticsParams, v float64) { p.DispersionScale = float32(v) }},
}

var opticsReflectSliders = []opticsSliderSpec{
	{"outside", locales.Messages.LabOpticsParamOutside, 8, 120, 2, "%.0f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.OutsideDist) },
		func(p *glassOpticsParams, v float64) { p.OutsideDist = float32(v) }},
	{"inside", locales.Messages.LabOpticsParamInside, 4, 56, 2, "%.0f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.InsideDist) },
		func(p *glassOpticsParams, v float64) { p.InsideDist = float32(v) }},
	{"band", locales.Messages.LabOpticsParamBand, 8, 88, 2, "%.0f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.ReflectBand) },
		func(p *glassOpticsParams, v float64) { p.ReflectBand = float32(v) }},
	{"falloff", locales.Messages.LabOpticsParamFalloff, 1.0, 4.0, 0.1, "%.1f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.ReflectFalloff) },
		func(p *glassOpticsParams, v float64) { p.ReflectFalloff = float32(v) }},
	{"strength", locales.Messages.LabOpticsParamStrength, 0.0, 1.4, 0.02, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.ReflectStrength) },
		func(p *glassOpticsParams, v float64) { p.ReflectStrength = float32(v) }},
	{"gain", locales.Messages.LabOpticsParamGain, 0.2, 3.0, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.DeltaGain) },
		func(p *glassOpticsParams, v float64) { p.DeltaGain = float32(v) }},
	{"maxdelta", locales.Messages.LabOpticsParamMaxDelta, 0.10, 1.20, 0.02, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.MaxDelta) },
		func(p *glassOpticsParams, v float64) { p.MaxDelta = float32(v) }},
	{"spread", locales.Messages.LabOpticsParamSpread, 0.10, 1.40, 0.05, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.MultiSpread) },
		func(p *glassOpticsParams, v float64) { p.MultiSpread = float32(v) }},
	{"farbias", locales.Messages.LabOpticsParamFarBias, 0.00, 1.00, 0.05, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.MultiFarBias) },
		func(p *glassOpticsParams, v float64) { p.MultiFarBias = float32(v) }},
}

var opticsSynthSliders = []opticsSliderSpec{
	{"blur", locales.Messages.LabOpticsParamBlur, 0.0, 16.0, 0.5, "%.1f",
		func(p *glassOpticsParams, l glassLook) float64 {
			if p.BlurOverride >= 0 {
				return float64(p.BlurOverride)
			}
			return float64(l.Blur)
		},
		func(p *glassOpticsParams, v float64) { p.BlurOverride = float32(v) }},
	{"bodyblur", locales.Messages.LabOpticsParamBodyBlur, 0.0, 22.0, 0.5, "%.1f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.BodyBlur) },
		func(p *glassOpticsParams, v float64) { p.BodyBlur = float32(v) }},
	{"envblur", locales.Messages.LabOpticsParamEnvBlur, 0.0, 28.0, 0.5, "%.1f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.EnvBlur) },
		func(p *glassOpticsParams, v float64) { p.EnvBlur = float32(v) }},
	{"rimglow", locales.Messages.LabOpticsParamRimGlow, 0.0, 1.6, 0.04, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.RimGlowStrength) },
		func(p *glassOpticsParams, v float64) { p.RimGlowStrength = float32(v) }},
	{"rimwidth", locales.Messages.LabOpticsParamRimWidth, 0.8, 10.0, 0.2, "%.1f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.RimGlowWidth) },
		func(p *glassOpticsParams, v float64) { p.RimGlowWidth = float32(v) }},
	{"bloom", locales.Messages.LabOpticsParamBloom, 0.0, 1.4, 0.04, "%.2f",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.InnerBloomStrength) },
		func(p *glassOpticsParams, v float64) { p.InnerBloomStrength = float32(v) }},
	{"chroma", locales.Messages.LabOpticsParamChroma, 0.6, 2.4, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.GlowChroma) },
		func(p *glassOpticsParams, v float64) { p.GlowChroma = float32(v) }},
	{"density", locales.Messages.LabOpticsParamDensity, 0.30, 1.40, 0.02, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.DensityScale) },
		func(p *glassOpticsParams, v float64) { p.DensityScale = float32(v) }},
	{"sat", locales.Messages.LabOpticsParamSat, 0.60, 1.60, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.SatScale) },
		func(p *glassOpticsParams, v float64) { p.SatScale = float32(v) }},
	{"hair", locales.Messages.LabOpticsParamHair, 0.0, 2.0, 0.05, "%.2f×",
		func(p *glassOpticsParams, _ glassLook) float64 { return float64(p.HairScale) },
		func(p *glassOpticsParams, v float64) { p.HairScale = float32(v) }},
}

func (l *labState) opticsPage() {
	unported("lab_pages_optics.go:labState.opticsPage")
}

func (l *labState) opticsFlagToggle(dark bool, id, label string, field *bool) {
	unported("lab_pages_optics.go:labState.opticsFlagToggle")
}

func (l *labState) opticsSliderGroup(dark bool, heading string, look glassLook, specs []opticsSliderSpec) {
	unported("lab_pages_optics.go:labState.opticsSliderGroup")
}

// opticsSidebarStage 构建 4 种书库侧栏对照场景：
//
//	0: 保持现有书库布局（侧栏在纯画布底上，右侧紧邻真实封面网格，仅靠外部采样获取光学信息）
//	1: 延伸至侧栏下方的低对比度环境背景 + 右侧封面（测试内部折射）
//	2: 延伸至侧栏下方的大幅插画/封面背景（模拟详情页等强内容背景）
//	3: 环境背景延伸 + 右侧密集真实封面（内外光学全开对照）
func (l *labState) opticsSidebarStage(sceneIdx int, opt *glassOpticsParams) {
	c := ui.Current()
	t := c.Theme()
	tk := kitTokens()
	o := &l.optics
	covers := o.covers
	if len(covers) == 0 {
		return
	}

	// 场景 4 若用户当前停在“仅外部反射/原版”，仍忠实按当前顶部模式渲染，方便切模式对照；
	// 场景底图按 sceneIdx 独立切换。
	// TODO(mygo 1.0): .Border(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("optics-sidebar-stage").Style(style.Height(472), style.Radius(chromeR), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
		// 底层场景背景
		switch sceneIdx {
		case 1:
			// 场景 2：低对比度柔和氛围背景延伸至侧栏下方
			l.paintLowContrastAmbientBackdrop(t.Dark)
		case 2:
			// 场景 3：大幅封面/插画直接延伸至侧栏下方（模拟详情页）
			hero := covers[o.heroCoverIdx%len(covers)]
			ui.Image(hero).Fit(ui.Cover).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
			// 叠加轻微纵向可读性渐变（同详情页背景氛围，但保留足够纹理与色彩层次以验证折射）
			wash := style.Palette.Background
			// TODO(mygo 1.0): .LinearGradient(ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{{Color: wash.Alpha(pickAlpha(t.Dark, 0.24, 0.14)), At: 0}, {Color: wash.Alpha(pickAlpha(t.Dark, 0.56, 0.42)), At: 0.72}, {Color: wash.Alpha(pickAlpha(t.Dark, 0.82, 0.74)), At: 1}}}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LinearGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.24, 0.14)), At: 0},
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.56, 0.42)), At: 0.72},
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.82, 0.74)), At: 1},
				},
			}))
		case 3:
			// 场景 4：环境氛围底延伸至侧栏下方 + 右侧密集真实封面紧贴侧栏右缘
			l.paintLowContrastAmbientBackdrop(t.Dark)
		}

		// 右侧书库内容区（保持与正式书库一致的间距：侧栏 left=12, width=220, gap=12 -> 内容区 left=244）
		contentLeft := float32(edge + sideW + edge)
		if sceneIdx == 2 {
			// 场景 3 右侧呈现详情页风格布局 + 底部延伸画作
			l.opticsDetailRightPane(contentLeft, covers[o.heroCoverIdx%len(covers)], covers)
		} else {
			l.opticsLibraryCoverGrid(contentLeft, covers)
		}

		// 左侧真实结构书库侧栏（220 DIP 宽，完整导航文字以严格检验可读性）
		side := ui.Column().Key("optics-mock-sidebar").Style(style.Position(style.Absolute), style.Top(edge), style.Left(edge), style.Bottom(edge), style.Width(sideW), style.Padding(12, 0, 10, 0), style.Radius(chromeR), style.Background(style.Transparent)).Material(liquid{optics: opt})
		side.Children(func() {
			l.opticsMockSidebarContent()
		})
	})
}

func (l *labState) paintLowContrastAmbientBackdrop(dark bool) {
	// 低对比度柔和多色渐变，确保在 CPU 与 GPU 上都呈现稳定的氛围过渡。
	var stops []ui.GradientStop
	if dark {
		stops = []ui.GradientStop{
			{Color: style.RGB(24, 34, 58), At: 0},
			{Color: style.RGB(52, 30, 56), At: 0.36},
			{Color: style.RGB(26, 48, 52), At: 0.72},
			{Color: style.RGB(44, 34, 28), At: 1},
		}
	} else {
		stops = []ui.GradientStop{
			{Color: style.RGB(214, 228, 248), At: 0},
			{Color: style.RGB(242, 220, 232), At: 0.36},
			{Color: style.RGB(212, 238, 230), At: 0.72},
			{Color: style.RGB(246, 234, 214), At: 1},
		}
	}
	// TODO(mygo 1.0): .LinearGradient(ui.LinearGradient{Angle: 132, Stops: stops}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LinearGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("optics-ambient-bg").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{Angle: 132, Stops: stops}))
	// 再叠加一层低饱和斜向色带，提供温和的内部折射梯度变化
	accentA := style.RGBA(96, 152, 240, pickAlpha(dark, 0.22, 0.24))
	accentB := style.RGBA(236, 124, 148, pickAlpha(dark, 0.20, 0.22))
	// TODO(mygo 1.0): .LinearGradient(ui.LinearGradient{Angle: 42, Stops: []ui.GradientStop{{Color: accentA, At: 0.08}, {Color: style.Transparent, At: 0.48}, {Color: accentB, At: 0.88}}}) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.LinearGradient(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{
		Angle: 42,
		Stops: []ui.GradientStop{
			{Color: accentA, At: 0.08},
			{Color: style.Transparent, At: 0.48},
			{Color: accentB, At: 0.88},
		},
	}))
}

func (l *labState) opticsLibraryCoverGrid(left float32, covers []*ui.Bitmap) {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	o := &l.optics
	ui.Box().Key("optics-cover-grid-wrap").Style(style.Position(style.Absolute), style.Left(left), style.Top(edge), style.Right(edge), style.Bottom(edge), style.Overflow(style.Clip)).Children(func() {
		ui.ScrollView().Key("optics-cover-scroll").TrackScroll(&o.sideScroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Style(style.Padding(0, 6, 16, 0), style.Gap(12)).Children(func() {
				// 顶部书库标题行
				ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Text(m.NavLibrary()).Style(style.FontSize(fontHead), style.FontWeight(700), style.SingleLine(true))
					kitBadge(fmt.Sprintf("%d", len(covers)), toneNeutral)
					ui.Spacer()
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(m.LabOpticsScrollHint()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				})
				// 3 行 × 4 列真实封面网格（第一列紧贴侧栏右沿 12 DIP 处！）
				for row := range 3 {
					ui.Row().Style(style.Gap(12)).Children(func() {
						for col := range 4 {
							idx := (row*4 + col + o.heroCoverIdx) % len(covers)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
								ui.Box().Style(style.Height(168), style.Radius(coverR), style.Overflow(style.Clip)).Children(func() {
									ui.Image(covers[idx]).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
								})
								ui.Text(m.LabOpticsSampleTitle(fmt.Sprintf("%02d", idx+1))).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
							})
						}
					})
				}
			})
		})
	})
}

func (l *labState) opticsDetailRightPane(left float32, hero *ui.Bitmap, covers []*ui.Bitmap) {
	unported("lab_pages_optics.go:labState.opticsDetailRightPane")
}

func (l *labState) opticsMockSidebarContent() {
	unported("lab_pages_optics.go:labState.opticsMockSidebarContent")
}

// opticsFiveModeStrip 同屏并排呈现 5 种光学模式在相同封面边界上的直观对比（各元素自带独立 optics 覆写）。
func (l *labState) opticsFiveModeStrip(dark bool) {
	c := ui.Current()
	m := locales.In(c.Locale())

	tk := kitTokens()
	o := &l.optics
	if len(o.covers) == 0 {
		return
	}
	modes := []struct {
		mode  glassOpticsMode
		label string
	}{
		{glassOpticsOriginal, m.LabOpticsModeOriginal()},
		{glassOpticsInternalOnly, m.LabOpticsModeInternal()},
		{glassOpticsCrossOnly, m.LabOpticsModeCross()},
		{glassOpticsReflectOnly, m.LabOpticsModeReflect()},
		{glassOpticsCombined, m.LabOpticsModeCombined()},
	}
	coverA := o.covers[o.heroCoverIdx%len(o.covers)]
	coverB := o.covers[(o.heroCoverIdx+2)%len(o.covers)]

	ui.Row().Style(style.Wrap(true), style.Gap(10)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, item := range modes {
			opt := glassOpticsPreset(item.mode, dark)
			optCopy := opt
			ui.Column().Style(style.Grow(1), style.Basis(158), style.MinWidth(148), style.Gap(6)).Children(func() {
				// TODO(mygo 1.0): .Border(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Key(fmt.Sprintf("optics-cmp-%d", item.mode)).Style(style.Height(138), style.Radius(radiusMD), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
					// 左半纯画布（模拟侧栏区），右半紧贴两张高饱和真实封面（模拟书库相邻封面）
					ui.Column().Style(style.Position(style.Absolute), style.Left(92), style.Top(6), style.Right(6), style.Bottom(6), style.Gap(6)).Children(func() {
						ui.Box().Style(style.Grow(1), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
							ui.Image(coverA).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
						})
						ui.Box().Style(style.Grow(1), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
							ui.Image(coverB).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
						})
					})
					// 左侧玻璃条，距右侧封面仅 10 DIP
					ui.Column().Style(style.Position(style.Absolute), style.Left(8), style.Top(8), style.Bottom(8), style.Width(74), style.Padding(10, 8), style.Gap(6), style.Radius(14), style.Background(style.Transparent)).Material(liquid{optics: &optCopy}).Children(func() {
						ui.Text(m.NavLibrary()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						// TODO(mygo 1.0): .TextColor(tk.InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.NavUpdates()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkSecondary), style.SingleLine(true))
						// TODO(mygo 1.0): .TextColor(tk.InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(m.NavHistory()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkSecondary), style.SingleLine(true))
						ui.Spacer()
						// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("4.5:1").Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
					})
				})
				ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Text(item.label).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
				})
			})
		}
	})
}

func (l *labState) opticsSmallControlsStage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	o := &l.optics
	cur := o.current(c.Theme().Dark)
	if len(o.covers) == 0 {
		return
	}
	// 真实封面拼接条做背景，在上面直接操作 Tabs、Slider、Switch，观察小尺寸镜片与玻璃按钮的折射和环境反射。
	// TODO(mygo 1.0): .Border(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("optics-small-stage").Style(style.Height(196), style.Radius(radiusLG), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Gap(4)).Children(func() {
			for i := range 6 {
				ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
					ui.Image(o.covers[(i+o.heroCoverIdx)%len(o.covers)]).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
		})
		ui.Column().Style(style.Position(style.Absolute), style.Left(16), style.Top(16), style.Right(16), style.Bottom(16), style.Gap(12), style.Justify(style.Center)).Children(func() {
			// 第一行：玻璃胶囊承载 Tabs + 独立玻璃胶囊按钮
			bar := ui.Row().Style(style.Height(barH), style.Padding(barPad-1), style.Gap(8), style.Radius(capsR), style.Align(style.Center), style.Background(style.Transparent)).Material(liquid{optics: cur})
			bar.Children(func() {
				// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
				capsuleTabs(&o.smallTab,
					m.CommonAll(), m.LabOpticsTabFollowing(), m.LabOpticsTabCompleted(), m.LabOpticsTabLater())
				ui.Spacer()
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.LabOpticsGlassPill(), kitButtonOpts{
					Variant: btnGlass,
					Size:    sizeSM,
					Icon:    iconLabSparkles,
				}).OnClick(func() { l.logEvent("Optics small pill") })
			})

			// 第二行：玻璃承载 Slider + Switch（拖动即可观察镜片抬起时的内外光学）
			ctrlRow := ui.Row().Style(style.Padding(10, 16), style.Gap(18), style.Radius(radiusLG), style.Align(style.Center), style.Background(style.Transparent)).Material(liquid{optics: cur})
			ctrlRow.Children(func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(180), style.Gap(10), style.Align(style.Center)).Children(func() {
					lensLbl := m.LabOpticsLensSlider()
					ui.Text(lensLbl).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
					// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
					slider(&o.smallSlider, 0, 100).Step(1).Label(lensLbl).Style(style.Grow(1))
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%.0f", o.smallSlider).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(28), style.TextAlign(style.End))
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					swA := m.LabOpticsSwitchA()
					ui.Text(swA).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					toggle(&o.smallSwitchA).Label(swA)
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					swB := m.LabOpticsSwitchB()
					ui.Text(swB).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					toggle(&o.smallSwitchB).Label(swB)
				})
			})
		})
	})
}

func (l *labState) opticsMediumAndMorphStage() {
	unported("lab_pages_optics.go:labState.opticsMediumAndMorphStage")
}

// opticsNeonReferenceStage 在深色炭灰画布上用高饱和发光胶囊复刻参考图 3（内折射卡片）与参考图 4（外折射发光胶囊），
// 直观检验拐角平滑度、双模糊主体柔化与外部彩光点亮边缘的效果。
func (l *labState) opticsNeonReferenceStage() {
	unported("lab_pages_optics.go:labState.opticsNeonReferenceStage")
}
