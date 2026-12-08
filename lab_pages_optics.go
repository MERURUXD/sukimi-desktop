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
	sideScroll    *ui.ScrollState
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
		sideScroll:    ui.NewScrollState(),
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
	c := ui.Current()
	ui.Dynamic(func() {
		epoch.Get()
		m := locales.In(c.Locale())
		tk := kitTokens()
		dark := c.Theme().Dark
		o := &l.optics
		o.ensureReady(dark, l.sampleCovers)
		cur := o.current(dark)

		// 1. 顶部光学模式切换、独立能力开关与实时参数面板
		l.labSpecimen(m.LabOpticsControlsTitle(), "SDF · Snell · Seen/Under · GPU Backdrop", func() {
			// 模式预设切换
			modeLabels := []string{
				m.LabOpticsModeOriginal(),
				m.LabOpticsModeInternal(),
				m.LabOpticsModeCross(),
				m.LabOpticsModeReflect(),
				m.LabOpticsModeCombined(),
			}
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Padding(focusRoom), style.Margin(-focusRoom)).Key("optics-mode-scroll").Scrollbars(false).Children(func() {
				// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				capsuleTabs(&o.modeIdx, modeLabels...).Style(style.NoShrink(true)).OnChange(act(func() {
					o.applyMode(o.modeIdx, dark)
					setGlassOptics(*o.current(dark))
					l.logEvent("Optics → " + modeLabels[o.modeIdx])
				}))
			})

			// 独立开关 + 诊断指标 + 面板折展
			ui.Row().Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
				l.opticsFlagToggle(dark, "internal", m.LabOpticsToggleInternal(), &cur.InternalRefract)
				l.opticsFlagToggle(dark, "cross", m.LabOpticsToggleCross(), &cur.CrossBoundary)
				l.opticsFlagToggle(dark, "reflect", m.LabOpticsToggleReflect(), &cur.EnvReflect)
				l.opticsFlagToggle(dark, "multi", m.LabOpticsToggleMulti(), &cur.MultiDistance)
				l.opticsFlagToggle(dark, "edgefade", m.LabOpticsToggleEdgeFade(), &cur.WindowEdgeFade)
				ui.Spacer()
				tunerLbl := m.LabOpticsTunerOpen()
				if o.showTuner {
					tunerLbl = m.LabOpticsTunerClose()
				}
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(tunerLbl, kitButtonOpts{
					Variant: btnSecondary,
					Size:    sizeSM,
					Icon:    iconLabTune,
				}).OnClick(act(func() { o.showTuner = !o.showTuner }))
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.LabOpticsResetPreset(), kitButtonOpts{
					Variant: btnGhost,
					Size:    sizeSM,
				}).OnClick(act(func() {
					o.resetTheme(dark)
					setGlassOptics(*o.current(dark))
					l.logEvent(m.LabOpticsResetPreset())
				}))
			})

			// 实时光学诊断条：当前主题独立参数槽、捕获外扩边距、侧栏纹理估算与素材来源
			look := glassLookFor(dark, glassLiquid)
			resSide := resolveOptics(*cur, sideW, look, look.rimFor(sideW), false)
			sideRect := ui.Rect{X: edge, Y: edge, W: sideW, H: 760}
			scale := o.lastScale
			if scale <= 0 {
				scale = 1.25
			}
			fw, fh := int(1280*scale), int(820*scale)
			baseFP := estimateGlassBackdropFootprint(sideRect, look.Blur, scale, 0, fw, fh)
			curFP := estimateGlassBackdropFootprint(sideRect, resSide.blur, scale, resSide.captureMargin, fw, fh)
			deltaKB := (curFP.TotalBytes - baseFP.TotalBytes) / 1024
			nStr := fmt.Sprintf("%d", len(o.covers))
			coverTag := m.LabOpticsCoversFallback(nStr)
			if o.realCovers {
				coverTag = m.LabOpticsCoversReal(nStr)
			}
			slotTag := m.LabOpticsSlotLight()
			if dark {
				slotTag = m.LabOpticsSlotDark()
			}
			if o.customized[b2i(dark)] {
				slotTag = m.LabOpticsSlotCustom(slotTag)
			}
			ui.Row().Style(style.Wrap(true), style.Gap(8), style.Align(style.Center)).Draw(func(p *ui.Painter, _ ui.Rect) {
				if s := p.Scale(); s > 0 {
					o.lastScale = s
				}
			}).Children(func() {
				kitBadge(slotTag, toneAccent)
				kitBadge(fmt.Sprintf("Margin +%.0f DIP", resSide.captureMargin), toneGlass)
				kitBadge(fmt.Sprintf("Sidebar Grab %dx%d · BD %dx%d (/%d)", curFP.GrabW, curFP.GrabH, curFP.BackdropW, curFP.BackdropH, curFP.Down), toneNeutral)
				kitBadge(fmt.Sprintf("VRAM %.2f MB (%+d KB)", float64(curFP.TotalBytes)/(1024*1024), deltaKB), toneNeutral)
				kitBadge(fmt.Sprintf("DualBlur %.0f / %.0f / Env %.0f DIP", resSide.blur, cur.BodyBlur, resSide.refract[3]), toneNeutral)
				if cur.MultiDistance {
					dMid := resSide.reflectGeom[0]
					dNear := max(dMid*(1-0.55*resSide.multiSample[1]), 6)
					dFar := dMid * (1 + 0.75*resSide.multiSample[1])
					kitBadge(fmt.Sprintf("3-Ring %.0f/%.0f/%.0f DIP", dNear, dMid, dFar), toneGlass)
				} else {
					kitBadge(fmt.Sprintf("1-Ring %.0f / In %.0f / Band %.0f DIP", resSide.reflectGeom[0], resSide.reflectGeom[1], resSide.reflectGeom[2]), toneNeutral)
				}
				kitBadge(coverTag, toneNeutral)
			})

			// 实时调参面板（三列分组：折射 / 环境反射 / 合成；仅作用于当前主题参数槽）
			ui.Show(live(func() bool { return o.showTuner }), func() {
				ui.Row().Style(style.Wrap(true), style.Gap(18), style.Align(style.Start), style.Margin(4, 0, 0, 0)).Children(func() {
					l.opticsSliderGroup(dark, m.LabOpticsGroupRefract(), look, opticsRefractSliders)
					l.opticsSliderGroup(dark, m.LabOpticsGroupReflect(), look, opticsReflectSliders)
					l.opticsSliderGroup(dark, m.LabOpticsGroupSynth(), look, opticsSynthSliders)
				})
			})
		})

		// 2. 书库侧栏 4 大对照场景（大面积玻璃）
		l.labSpecimen(m.LabOpticsSidebarTitle(), "220×460 DIP · Real Covers · 4.5:1 Nav Text", func() {
			sceneLabels := []string{
				m.LabOpticsScene1(),
				m.LabOpticsScene2(),
				m.LabOpticsScene3(),
				m.LabOpticsScene4(),
			}
			ui.Row().Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Padding(focusRoom), style.Margin(-focusRoom)).Key("optics-scene-scroll").Scrollbars(false).Children(func() {
					// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					capsuleTabs(&o.sceneIdx, sceneLabels...).Style(style.NoShrink(true)).OnChange(act(func() {
						l.logEvent("Scene → " + sceneLabels[o.sceneIdx])
					}))
				})
				// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
				kitButton(m.LabOpticsNextCover(), kitButtonOpts{
					Variant: btnSecondary,
					Size:    sizeSM,
				}).OnClick(act(func() {
					o.heroCoverIdx = (o.heroCoverIdx + 1) % max(len(o.covers), 1)
				}))
			})

			l.opticsSidebarStage(o.sceneIdx, cur)

			// 五种模式同屏并排对比条（同一封面边界切面）
			ui.Column().Style(style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
				// TODO(mygo 1.0): .TextColor(tk.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabOpticsCompareStrip()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(tk.Ink))
				l.opticsFiveModeStrip(dark)
			})
		})

		// 2b. 高饱和发光胶囊对照舞台（对标参考图 3 内折射卡片 & 图 4 外部彩光胶囊）
		l.labSpecimen(m.LabOpticsNeonTitle(), "Dual Blur · Smooth Corner · Luminous Rim", func() {
			l.opticsNeonReferenceStage()
		})

		// 3. 小型玻璃组件：Tabs · Slider · Switch
		l.labSpecimen(m.LabOpticsSmallTitle(), "SliderLens · Lift & Drag · Cross-Boundary", func() {
			l.opticsSmallControlsStage()
		})

		// 4. 中型玻璃组件：Popover · 浮动菜单 · 形变连续性沙盒
		l.labSpecimen(m.LabOpticsMediumTitle(), "popMorph · Multi-Glass · Static/Morph Parity", func() {
			l.opticsMediumAndMorphStage()
		})
	})
}

func (l *labState) opticsFlagToggle(dark bool, id, label string, field *bool) {
	o := &l.optics
	cur := o.current(dark)
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Text(label).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
		// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		toggle(live(func() bool { return *field }), act1(func(v bool) {
			*field = v
			cur.Active = true
			o.customized[b2i(dark)] = true
			setGlassOptics(*cur)
		})).Label(label)
	})
}

func (l *labState) opticsSliderGroup(dark bool, heading string, look glassLook, specs []opticsSliderSpec) {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	o := &l.optics
	cur := o.current(dark)
	// TODO(mygo 1.0): .Background(tk.SurfaceSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Grow(1), style.Basis(276), style.MinWidth(256), style.Gap(4), style.Padding(12), style.Radius(radiusMD), style.Background(tk.SurfaceSubtle)).Children(func() {
		// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(heading).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted), style.Margin(0, 0, 4, 0))
		for _, sp := range specs {
			val := sp.get(cur, look)
			lbl := sp.label(m)
			ui.Row().Style(style.Height(30), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(lbl).Style(style.FontSize(fontSmall), style.Width(128), style.SingleLine(true), style.NoShrink(true))
				// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				slider(&val, sp.min, sp.max, ui.SliderOptions{Step: sp.step}).Label(lbl).Style(style.Grow(1), style.MinWidth(80)).OnChange(act(func() {
					sp.set(cur, val)
					cur.Active = true
					o.customized[b2i(dark)] = true
					setGlassOptics(*cur)
				}))
				// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf(sp.format, val).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(44), style.TextAlign(style.End), style.NoShrink(true))
			})
		}
	})
}

// opticsSidebarStage 构建 4 种书库侧栏对照场景：
//
//	0: 保持现有书库布局（侧栏在纯画布底上，右侧紧邻真实封面网格，仅靠外部采样获取光学信息）
//	1: 延伸至侧栏下方的低对比度环境背景 + 右侧封面（测试内部折射）
//	2: 延伸至侧栏下方的大幅插画/封面背景（模拟详情页等强内容背景）
//	3: 环境背景延伸 + 右侧密集真实封面（内外光学全开对照）
func (l *labState) opticsSidebarStage(sceneIdx int, opt *glassOpticsParams) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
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
		ui.ScrollView().Key("optics-cover-scroll").TrackScroll(o.sideScroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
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
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	ui.Column().Style(style.Position(style.Absolute), style.Left(left), style.Top(24), style.Right(20), style.Bottom(20), style.Gap(18)).Children(func() {
		ui.Row().Style(style.Gap(20), style.Align(style.End)).Children(func() {
			ui.Box().Style(style.Width(136), style.Height(184), style.Radius(coverR), style.Overflow(style.Clip), style.NoShrink(true)).Children(func() {
				ui.Image(hero).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
				ui.Text(m.LabOpticsDetailTitle()).Style(style.FontSize(fontHead), style.FontWeight(700), style.SingleLine(true))
				// TODO(mygo 1.0): .TextColor(tk.InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.LabOpticsDetailDesc()).
					Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary))
				ui.Row().Style(style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
					kitBadge(m.LabOpticsTagOngoing(), toneAccent)
					kitBadge(m.LabOpticsTagChapters(), toneGlass)
					kitBadge(m.LabOpticsTagFullColor(), toneGlass)
				})
			})
		})
		// 下方一排关联推荐封面
		ui.Row().Style(style.Gap(12)).Children(func() {
			for i := range 4 {
				idx := (i + 1) % len(covers)
				ui.Box().Style(style.Grow(1), style.Height(156), style.Radius(coverR), style.Overflow(style.Clip)).Children(func() {
					ui.Image(covers[idx]).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
		})
	})
}

func (l *labState) opticsMockSidebarContent() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	m := locales.In(c.Locale())
	o := &l.optics

	ui.Row().Style(style.Height(32), style.Padding(0, 10, 0, 16), style.Align(style.Center)).Children(func() {
		ui.Text("Sukimi").Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.SingleLine(true))
		ui.Spacer()
		kitBadge("OPTICS", toneNeutral)
	})
	ui.Box().Style(style.Padding(8, navInset-1, 6, navInset-1)).Children(func() {
		// TODO(mygo 1.0): kitTextInput no longer takes a context: give the key to the element it makes with .Key
		kitTextInput(&o.sideSearch, kitInputOpts{
			Placeholder: m.NavSearch(),
			Label:       m.NavSearchAll(),
			Size:        sizeSM,
			Icon:        iconSearch,
			Clearable:   true,
		})
	})
	entries := []struct {
		id    string
		label string
		icon  *ui.SVG
		badge string
	}{
		{sectionHome, m.NavHome(), iconLabHome, ""},
		{sectionLib, m.NavLibrary(), iconLabGrid, ""},
		{sectionUpdate, m.NavUpdates(), iconLabBell, "12"},
		{sectionHistory, m.NavHistory(), iconLabCompass, ""},
		{sectionBrowse, m.NavBrowse(), iconLabSparkles, ""},
		{sectionDownload, m.NavDownloads(), iconLabLayers, "3"},
	}
	ui.Column().Style(style.Grow(1), style.Padding(4, navInset-1, 6, navInset-1), style.Gap(2)).Children(func() {
		navGroup(t, m.NavReadingGroup())
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, it := range entries {
			if it.id == sectionBrowse {
				navGroup(t, m.NavDiscoverGroup())
			}
			on := o.sideNav == it.id
			row := ui.ButtonBase().Key("optics-snav-"+it.id).Label(it.label).Style(
				style.Height(34), style.Padding(0, 10), style.Gap(9), style.Radius(itemR), style.Align(style.Center), style.Justify(style.Start),
				style.Hover(style.Background(tk.SurfaceHover)),
			)
			rowHov := ui.NewSignal(false)
			row.OnHover(rowHov.Set)
			if on {
				row.Style(style.Background(navSelected(t)))
			}
			id := it.id
			row.OnClick(act(func() { o.sideNav = id }))
			row.Children(func() {
				ui.Icon(it.icon).Style(style.Width(15), style.Height(15), style.TextColor(tk.Ink), style.Opacity(pickAlpha(on, 1, 0.72)), style.NoShrink(true))
				weight := 400
				if on {
					weight = 600
				}
				ui.Text(it.label).Style(style.FontSize(fontBody), style.FontWeight(style.Weight(weight)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if it.badge != "" {
					ui.Badge(it.badge).Label(it.badge)
				}
			})
		}
		ui.Spacer()
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(6, 4, 2, 4)).Children(func() {
			kitStatusDot(m.NavLiveOnline(), toneSuccess)
			ui.Spacer()
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("127.0.0.1").Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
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
	cur := o.current(ui.Untrack(c.Theme).Dark)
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
				}).OnClick(act(func() { l.logEvent("Optics small pill") }))
			})

			// 第二行：玻璃承载 Slider + Switch（拖动即可观察镜片抬起时的内外光学）
			ctrlRow := ui.Row().Style(style.Padding(10, 16), style.Gap(18), style.Radius(radiusLG), style.Align(style.Center), style.Background(style.Transparent)).Material(liquid{optics: cur})
			ctrlRow.Children(func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(180), style.Gap(10), style.Align(style.Center)).Children(func() {
					lensLbl := m.LabOpticsLensSlider()
					ui.Text(lensLbl).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
					// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
					slider(&o.smallSlider, 0, 100, ui.SliderOptions{Step: 1}).Label(lensLbl).Style(style.Grow(1))
					// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("%.0f", o.smallSlider).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(28), style.TextAlign(style.End))
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					swA := m.LabOpticsSwitchA()
					ui.Text(swA).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					toggle(live(func() bool { return o.smallSwitchA }), act1(func(v bool) { o.smallSwitchA = v })).Label(swA)
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					swB := m.LabOpticsSwitchB()
					ui.Text(swB).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
					// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
					toggle(live(func() bool { return o.smallSwitchB }), act1(func(v bool) { o.smallSwitchB = v })).Label(swB)
				})
			})
		})
	})
}

func (l *labState) opticsMediumAndMorphStage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	o := &l.optics
	cur := o.current(ui.Untrack(c.Theme).Dark)
	if len(o.covers) == 0 {
		return
	}

	// TODO(mygo 1.0): .Border(tk.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Box().Key("optics-medium-stage").Style(style.Height(320), style.Radius(radiusLG), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
		// 背景：真实漫画封面网格，检验中型 Popover、浮动菜单与形变水滴在复杂图像上的表现
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Gap(6), style.Padding(6)).Children(func() {
			for i := range 5 {
				ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.Radius(coverR), style.Overflow(style.Clip)).Children(func() {
					ui.Image(o.covers[(i+o.heroCoverIdx+3)%len(o.covers)]).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
		})

		// 左上：交互式 Popover + 浮动菜单触发按钮（并排多玻璃共存）
		ui.Row().Style(style.Position(style.Absolute), style.Left(16), style.Top(16), style.Gap(10), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			popBtn := kitButton(m.LabOpticsOpenPopover(), kitButtonOpts{
				Variant: btnGlass,
				Size:    sizeMD,
				Icon:    iconFilter,
				On:      o.medPopOpen,
			})
			popBtn.OnClick(act(func() {
				o.medPopOpen = !o.medPopOpen
				l.logEvent(fmt.Sprintf("Optics Popover → %v", o.medPopOpen))
			}))
			popMorph(popBtn, &o.medPopOpen, &o.medPopMotion, popSource{glass: true}, menuR,
				func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8} },
				func(p ui.Element) {
					p.Style(style.Width(280)).Label(m.LabOpticsOpenPopover()).AutoFocus()
				}, func() {
					ui.Column().Style(style.Padding(16), style.Gap(10)).Children(func() {
						ui.Text(m.LabOpticsPopoverHeading()).Style(style.FontSize(fontTitle), style.FontWeight(600))
						// TODO(mygo 1.0): capsuleTabs no longer takes a context: give the key to the element it makes with .Key
						capsuleTabs(&o.medPopTab,
							m.CommonAll(), m.LabOpticsTabOngoing(), m.LabOpticsTabDone())
						ui.Row().Style(style.Align(style.Center)).Children(func() {
							unreadLbl := m.LabOpticsUnreadOnly()
							ui.Text(unreadLbl).Style(style.FontSize(fontBody), style.Grow(1))
							// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
							toggle(live(func() bool { return o.medPopSwitch }), act1(func(v bool) { o.medPopSwitch = v })).Label(unreadLbl)
						})
					})
				})

			// TODO(mygo 1.0): kitButton no longer takes a context: give the key to the element it makes with .Key
			menuBtn := kitButton(m.LabOpticsOpenFloatMenu(), kitButtonOpts{
				Variant:   btnGlass,
				Size:      sizeMD,
				Icon:      iconMore,
				TrailIcon: iconChevronsUpDown,
			})
			l.host.choiceMenu("optics-med-menu", menuBtn, style.AnchorTopStart, m.LabOpticsOpenFloatMenu(), popSource{glass: true}, []menuChoice{
				{label: m.LibrarySortUpdated(), on: o.medMenuChoice == "updated", do: act(func() { o.medMenuChoice = "updated" })},
				{label: m.LibrarySortRead(), on: o.medMenuChoice == "read", do: act(func() { o.medMenuChoice = "read" })},
				{label: m.LabOpticsMenuSortTitle(), on: o.medMenuChoice == "title", gap: true, do: act(func() { o.medMenuChoice = "title" })},
			})
		})

		// 右侧常驻中型浮动玻璃菜单卡片（不需点击即能直接对照与截屏，并测试相邻玻璃边界）
		ui.Column().Key("optics-static-float-menu").Style(style.Position(style.Absolute), style.Right(18), style.Top(18), style.Width(236), style.Padding(menuPad), style.Gap(4), style.Radius(menuR), style.Background(style.Transparent)).Material(liquid{optics: cur}).Children(func() {
			// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(m.LabOpticsFloatMenuHeading()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted), style.Padding(4, 10, 4, 10))
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, it := range []struct {
				id, text string
				selected bool
			}{
				{"a", m.LabOpticsMenuItemUpdated(), true},
				{"b", m.LabOpticsMenuItemOffline(), false},
				{"c", m.LabOpticsMenuItemCheckAll(), false},
				{"d", m.LabOpticsMenuItemDensity(), false},
			} {
				row := ui.Row().Style(style.Height(34), style.Padding(0, 10), style.Radius(menuItemR), style.Align(style.Center))
				if it.selected {
					row.Style(style.Background(navSelected(ui.Untrack(c.Theme))))
				}
				row.Children(func() {
					ui.Text(it.text).Style(style.FontSize(fontBody), style.SingleLine(true))
				})
			}
		})

		// 左下：静止态 ↔ 形变态连续性沙盒（morphSurface 与 liquid 共用同一光学模型）
		t := float32(o.morphScrub)
		ui.Box().Key("optics-morph-preview").Style(style.Position(style.Absolute), style.Left(16), style.Bottom(16)).Style(style.Width(360), style.Height(184)).Material(morphSurface{
			Platter: ui.Rect{
				X: lerp(12, 8, t),
				Y: lerp(12, 48, t),
				W: lerp(96, 320, t),
				H: lerp(38, 126, t),
			},
			PlatterR:           lerp(19, menuR, t),
			Drop:               ui.Rect{X: 12, Y: 10, W: 96, H: 38},
			DropR:              19,
			Merge:              float32(math.Sin(float64(t)*math.Pi)) * 34,
			StyleMix:           t,
			Alpha:              1,
			PlatterInteractive: false,
			DropInteractive:    true,
			AnchorMinSide:      38,
			CardMinSide:        126,
			Rev:                glassRev,
			Optics:             cur,
		})
		ui.Box().Style(style.Position(style.Absolute), style.Left(24), style.Bottom(10)).Children(func() {
			kitBadge(m.LabOpticsMorphBadge(fmt.Sprintf("%.0f", o.morphScrub*100)), toneGlass)
		})
	})

	// 形变连续性微调滑条
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Margin(4, 0, 0, 0)).Children(func() {
		ui.Text(m.LabOpticsMorphScrub()).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
		// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
		slider(&o.morphScrub, 0, 1, ui.SliderOptions{Step: 0.01}).Label(m.LabOpticsMorphScrub()).Style(style.Width(260))
		// TODO(mygo 1.0): .TextColor(tk.InkMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("%.0f%%", o.morphScrub*100).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(44))
	})
}

// opticsNeonReferenceStage 在深色炭灰画布上用高饱和发光胶囊复刻参考图 3（内折射卡片）与参考图 4（外折射发光胶囊），
// 直观检验拐角平滑度、双模糊主体柔化与外部彩光点亮边缘的效果。
func (l *labState) opticsNeonReferenceStage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	o := &l.optics
	darkCanvas := style.RGB(28, 30, 36)
	ui.Themed(darkTheme).Key("optics-neon-theme").Children(func() {
		ui.Row().Style(style.Wrap(true), style.Gap(14)).Children(func() {
			// 左舞台：内折射卡片（始终读深色参数槽，与深色画布匹配）
			inOpt := *o.current(true)
			if !inOpt.Active {
				inOpt = glassOpticsPreset(glassOpticsInternalOnly, true)
			} else {
				inOpt.DensityScale = min(inOpt.DensityScale, 0.62)
			}
			ui.Box().Key("optics-neon-internal").Style(style.Grow(1), style.Basis(420), style.Height(220), style.Radius(radiusLG), style.Background(darkCanvas), style.Overflow(style.Clip)).Children(func() {
				// 两排高饱和彩色胶囊横穿卡片背后
				row1 := []struct {
					x, w float32
					col  style.Color
				}{
					{-24, 96, style.RGB(56, 238, 128)},
					{86, 120, style.RGB(244, 62, 108)},
					{220, 118, style.RGB(178, 86, 246)},
					{352, 122, style.RGB(52, 134, 250)},
				}
				row2 := []struct {
					x, w float32
					col  style.Color
				}{
					{-12, 112, style.RGB(246, 98, 146)},
					{114, 126, style.RGB(238, 198, 56)},
					{254, 116, style.RGB(56, 142, 248)},
					{384, 118, style.RGB(248, 142, 74)},
				}
				for _, p := range row1 {
					// TODO(mygo 1.0): .Left(p.x) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(p.col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Position(style.Absolute), style.Left(p.x), style.Top(56), style.Radius(23), style.Background(p.col)).Style(style.Width(p.w), style.Height(46))
				}
				for _, p := range row2 {
					// TODO(mygo 1.0): .Left(p.x) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .Background(p.col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Style(style.Position(style.Absolute), style.Left(p.x), style.Top(114), style.Radius(23), style.Background(p.col)).Style(style.Width(p.w), style.Height(46))
				}
				// 两张圆角玻璃卡片覆于彩色胶囊之上
				ui.Column().Key("optics-neon-card1").Style(style.Position(style.Absolute), style.Left(44), style.Top(30), style.Padding(16), style.Gap(4), style.Radius(24), style.Background(style.Transparent)).Style(style.Width(152), style.Height(160)).
					Material(liquid{optics: &inOpt}).Children(func() {
					ui.Text("Sukimi").Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.RGB(245, 245, 247)))
					ui.Text("16°").Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)))
					ui.Spacer()
					ui.Text("Dual Blur · Smooth").Style(style.FontSize(fontSmall), style.TextColor(style.RGB(235, 235, 242)))
				})
				ui.Column().Key("optics-neon-card2").Style(style.Position(style.Absolute), style.Left(212), style.Top(30), style.Padding(16), style.Gap(6), style.Radius(24), style.Background(style.Transparent)).Style(style.Width(196), style.Height(160)).
					Material(liquid{optics: &inOpt}).Children(func() {
					ui.Row().Style(style.Align(style.Center)).Children(func() {
						ui.Text(m.LabOpticsNeonDay()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.RGB(255, 255, 255)))
						ui.Spacer()
						ui.Text("6").Style(style.FontSize(fontHead), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)))
					})
					ui.Spacer()
					ui.Text(m.LabOpticsNeonInTitle()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(style.RGB(255, 255, 255)))
					ui.Text(m.LabOpticsNeonInSub()).Style(style.FontSize(fontSmall), style.TextColor(style.RGB(224, 224, 232)))
				})
			})

			// 右舞台：外部环境发光胶囊（始终读深色参数槽，上下留暗缝，仅靠外部采样让绿/珊瑚/青/紫胶囊点亮玻璃边缘）
			extOpt := *o.current(true)
			if !extOpt.Active {
				extOpt = glassOpticsPreset(glassOpticsReflectOnly, true)
			}
			extOpt.EnvReflect = true
			extOpt.Active = true
			ui.Box().Key("optics-neon-external").Style(style.Grow(1), style.Basis(360), style.Height(220), style.Radius(radiusLG), style.Background(darkCanvas), style.Overflow(style.Clip)).Children(func() {
				// 上排发光胶囊（位于玻璃胶囊上方 12 DIP 外部）
				ui.Box().Style(style.Position(style.Absolute), style.Left(14), style.Top(10), style.Radius(24), style.Background(style.RGB(62, 246, 134))).Style(style.Width(136), style.Height(48))
				ui.Box().Style(style.Position(style.Absolute), style.Left(166), style.Top(10), style.Radius(24), style.Background(style.RGB(252, 100, 82))).Style(style.Width(172), style.Height(48))
				ui.Box().Style(style.Position(style.Absolute), style.Left(352), style.Top(10), style.Radius(24), style.Background(style.RGB(84, 240, 248))).Style(style.Width(90), style.Height(48))
				// 下排发光胶囊（位于玻璃胶囊下方 14 DIP 外部）
				ui.Box().Style(style.Position(style.Absolute), style.Left(18), style.Top(162), style.Radius(24), style.Background(style.RGB(44, 238, 244))).Style(style.Width(148), style.Height(48))
				ui.Box().Style(style.Position(style.Absolute), style.Left(182), style.Top(162), style.Radius(24), style.Background(style.RGB(142, 132, 252))).Style(style.Width(176), style.Height(48))
				// 中央深色玻璃胶囊：背后纯炭灰，上下边缘仅通过外部宽模糊采样被邻近胶囊点亮
				ui.Column().Key("optics-neon-pill").Style(style.Position(style.Absolute), style.Left(78), style.Top(70), style.Radius(39), style.Align(style.Center), style.Justify(style.Center), style.Gap(2), style.Background(style.Transparent)).Style(style.Width(210), style.Height(78)).
					Material(liquid{optics: &extOpt}).Children(func() {
					ui.Text(m.LabOpticsNeonPillTitle()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)))
					ui.Text(m.LabOpticsNeonPillSub()).Style(style.FontSize(fontSmall), style.TextColor(style.RGB(220, 224, 234)))
				})
			})
		})
	})
}
