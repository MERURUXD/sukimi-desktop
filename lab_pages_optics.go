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
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
)

const labOptics = "optics"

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

func (l *labState) opticsPage(c *ui.Context) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
	dark := c.Theme().Dark
	o := &l.optics
	o.ensureReady(dark, l.sampleCovers)
	cur := o.current(dark)

	// 1. 顶部光学模式切换、独立能力开关与实时参数面板
	l.labSpecimen(c, m.LabOpticsControlsTitle(), "SDF · Snell · Seen/Under · GPU Backdrop", func() {
		// 模式预设切换
		modeLabels := []string{
			m.LabOpticsModeOriginal(),
			m.LabOpticsModeInternal(),
			m.LabOpticsModeCross(),
			m.LabOpticsModeReflect(),
			m.LabOpticsModeCombined(),
		}
		ui.ScrollHorizontal(c.Key("optics-mode-scroll")).Scrollbars(false).Padding(focusRoom).Margin(-focusRoom).Children(func() {
			if capsuleTabs(c.Key("optics-mode-tabs"), &o.modeIdx, modeLabels...).Shrink(0).Changed() {
				o.applyMode(o.modeIdx, dark)
				setGlassOptics(*o.current(dark))
				l.logEvent("Optics → " + modeLabels[o.modeIdx])
			}
		})

		// 独立开关 + 诊断指标 + 面板折展
		ui.Row(c).Wrap().Gap(12).AlignItems(ui.Center).Children(func() {
			l.opticsFlagToggle(c, dark, "internal", m.LabOpticsToggleInternal(), &cur.InternalRefract)
			l.opticsFlagToggle(c, dark, "cross", m.LabOpticsToggleCross(), &cur.CrossBoundary)
			l.opticsFlagToggle(c, dark, "reflect", m.LabOpticsToggleReflect(), &cur.EnvReflect)
			l.opticsFlagToggle(c, dark, "multi", m.LabOpticsToggleMulti(), &cur.MultiDistance)
			l.opticsFlagToggle(c, dark, "edgefade", m.LabOpticsToggleEdgeFade(), &cur.WindowEdgeFade)
			ui.Spacer(c)
			tunerLbl := m.LabOpticsTunerOpen()
			if o.showTuner {
				tunerLbl = m.LabOpticsTunerClose()
			}
			kitButton(c.Key("optics-tuner-btn"), tunerLbl, kitButtonOpts{
				Variant: btnSecondary,
				Size:    sizeSM,
				Icon:    iconLabTune,
			}).OnClick(func() { o.showTuner = !o.showTuner })
			kitButton(c.Key("optics-reset-btn"), m.LabOpticsResetPreset(), kitButtonOpts{
				Variant: btnGhost,
				Size:    sizeSM,
			}).OnClick(func() {
				o.resetTheme(dark)
				setGlassOptics(*o.current(dark))
				l.logEvent(m.LabOpticsResetPreset())
			})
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
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Draw(func(p *ui.Painter, _ ui.Rect) {
			if s := p.Scale(); s > 0 {
				o.lastScale = s
			}
		}).Children(func() {
			kitBadge(c, slotTag, toneAccent)
			kitBadge(c, fmt.Sprintf("Margin +%.0f DIP", resSide.captureMargin), toneGlass)
			kitBadge(c, fmt.Sprintf("Sidebar Grab %dx%d · BD %dx%d (/%d)", curFP.GrabW, curFP.GrabH, curFP.BackdropW, curFP.BackdropH, curFP.Down), toneNeutral)
			kitBadge(c, fmt.Sprintf("VRAM %.2f MB (%+d KB)", float64(curFP.TotalBytes)/(1024*1024), deltaKB), toneNeutral)
			kitBadge(c, fmt.Sprintf("DualBlur %.0f / %.0f / Env %.0f DIP", resSide.blur, cur.BodyBlur, resSide.refract[3]), toneNeutral)
			if cur.MultiDistance {
				dMid := resSide.reflectGeom[0]
				dNear := max(dMid*(1-0.55*resSide.multiSample[1]), 6)
				dFar := dMid * (1 + 0.75*resSide.multiSample[1])
				kitBadge(c, fmt.Sprintf("3-Ring %.0f/%.0f/%.0f DIP", dNear, dMid, dFar), toneGlass)
			} else {
				kitBadge(c, fmt.Sprintf("1-Ring %.0f / In %.0f / Band %.0f DIP", resSide.reflectGeom[0], resSide.reflectGeom[1], resSide.reflectGeom[2]), toneNeutral)
			}
			kitBadge(c, coverTag, toneNeutral)
		})

		// 实时调参面板（三列分组：折射 / 环境反射 / 合成；仅作用于当前主题参数槽）
		if o.showTuner {
			ui.Row(c).Wrap().Gap(18).AlignItems(ui.Start).Margin(4, 0, 0, 0).Children(func() {
				l.opticsSliderGroup(c, dark, m.LabOpticsGroupRefract(), look, opticsRefractSliders)
				l.opticsSliderGroup(c, dark, m.LabOpticsGroupReflect(), look, opticsReflectSliders)
				l.opticsSliderGroup(c, dark, m.LabOpticsGroupSynth(), look, opticsSynthSliders)
			})
		}
	})

	// 2. 书库侧栏 4 大对照场景（大面积玻璃）
	l.labSpecimen(c, m.LabOpticsSidebarTitle(), "220×460 DIP · Real Covers · 4.5:1 Nav Text", func() {
		sceneLabels := []string{
			m.LabOpticsScene1(),
			m.LabOpticsScene2(),
			m.LabOpticsScene3(),
			m.LabOpticsScene4(),
		}
		ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.ScrollHorizontal(c.Key("optics-scene-scroll")).Scrollbars(false).Grow(1).MinWidth(0).Padding(focusRoom).Margin(-focusRoom).Children(func() {
				if capsuleTabs(c.Key("optics-scene-tabs"), &o.sceneIdx, sceneLabels...).Shrink(0).Changed() {
					l.logEvent("Scene → " + sceneLabels[o.sceneIdx])
				}
			})
			kitButton(c.Key("optics-next-hero"), m.LabOpticsNextCover(), kitButtonOpts{
				Variant: btnSecondary,
				Size:    sizeSM,
			}).OnClick(func() {
				o.heroCoverIdx = (o.heroCoverIdx + 1) % max(len(o.covers), 1)
			})
		})

		l.opticsSidebarStage(c, o.sceneIdx, cur)

		// 五种模式同屏并排对比条（同一封面边界切面）
		ui.Column(c).Gap(8).Margin(8, 0, 0, 0).Children(func() {
			ui.Text(c, m.LabOpticsCompareStrip()).FontSize(fontBody).FontWeight(600).TextColor(tk.Ink)
			l.opticsFiveModeStrip(c, dark)
		})
	})

	// 2b. 高饱和发光胶囊对照舞台（对标参考图 3 内折射卡片 & 图 4 外部彩光胶囊）
	l.labSpecimen(c, m.LabOpticsNeonTitle(), "Dual Blur · Smooth Corner · Luminous Rim", func() {
		l.opticsNeonReferenceStage(c)
	})

	// 3. 小型玻璃组件：Tabs · Slider · Switch
	l.labSpecimen(c, m.LabOpticsSmallTitle(), "SliderLens · Lift & Drag · Cross-Boundary", func() {
		l.opticsSmallControlsStage(c)
	})

	// 4. 中型玻璃组件：Popover · 浮动菜单 · 形变连续性沙盒
	l.labSpecimen(c, m.LabOpticsMediumTitle(), "popMorph · Multi-Glass · Static/Morph Parity", func() {
		l.opticsMediumAndMorphStage(c)
	})
}

func (l *labState) opticsFlagToggle(c *ui.Context, dark bool, id, label string, field *bool) {
	o := &l.optics
	cur := o.current(dark)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(fontSmall).FontWeight(500).SingleLine()
		if toggle(c.Key("optics-flag-"+id), field).Label(label).Changed() {
			cur.Active = true
			o.customized[b2i(dark)] = true
			setGlassOptics(*cur)
		}
	})
}

func (l *labState) opticsSliderGroup(c *ui.Context, dark bool, heading string, look glassLook, specs []opticsSliderSpec) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
	o := &l.optics
	cur := o.current(dark)
	ui.Column(c).Grow(1).Basis(276).MinWidth(256).Gap(4).Padding(12).Radius(radiusMD).Background(tk.SurfaceSubtle).Children(func() {
		ui.Text(c, heading).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).Margin(0, 0, 4, 0)
		for _, sp := range specs {
			val := sp.get(cur, look)
			lbl := sp.label(m)
			ui.Row(c).Height(30).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, lbl).FontSize(fontSmall).Width(128).SingleLine().Shrink(0)
				if slider(c.Key("optics-sl-"+sp.id), &val, sp.min, sp.max).Step(sp.step).Label(lbl).Grow(1).MinWidth(80).Changed() {
					sp.set(cur, val)
					cur.Active = true
					o.customized[b2i(dark)] = true
					setGlassOptics(*cur)
				}
				ui.Text(c, fmt.Sprintf(sp.format, val)).FontSize(fontSmall).TextColor(tk.InkMuted).
					FontFeatures("tnum").Width(44).TextAlign(ui.End).Shrink(0)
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
func (l *labState) opticsSidebarStage(c *ui.Context, sceneIdx int, opt *glassOpticsParams) {
	t := c.Theme()
	tk := kitTokens(c)
	o := &l.optics
	covers := o.covers
	if len(covers) == 0 {
		return
	}

	// 场景 4 若用户当前停在“仅外部反射/原版”，仍忠实按当前顶部模式渲染，方便切模式对照；
	// 场景底图按 sceneIdx 独立切换。
	ui.Box(c.Key("optics-sidebar-stage")).Height(472).Radius(chromeR).Background(t.Background).Border(1, tk.Border).Clip().Children(func() {
		// 底层场景背景
		switch sceneIdx {
		case 1:
			// 场景 2：低对比度柔和氛围背景延伸至侧栏下方
			l.paintLowContrastAmbientBackdrop(c, t.Dark)
		case 2:
			// 场景 3：大幅封面/插画直接延伸至侧栏下方（模拟详情页）
			hero := covers[o.heroCoverIdx%len(covers)]
			ui.Image(c, hero).Absolute().Left(0).Top(0).Right(0).Bottom(0).Fit(ui.Cover)
			// 叠加轻微纵向可读性渐变（同详情页背景氛围，但保留足够纹理与色彩层次以验证折射）
			wash := t.Background
			ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).LinearGradient(ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.24, 0.14)), At: 0},
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.56, 0.42)), At: 0.72},
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.82, 0.74)), At: 1},
				},
			})
		case 3:
			// 场景 4：环境氛围底延伸至侧栏下方 + 右侧密集真实封面紧贴侧栏右缘
			l.paintLowContrastAmbientBackdrop(c, t.Dark)
		}

		// 右侧书库内容区（保持与正式书库一致的间距：侧栏 left=12, width=220, gap=12 -> 内容区 left=244）
		contentLeft := float32(edge + sideW + edge)
		if sceneIdx == 2 {
			// 场景 3 右侧呈现详情页风格布局 + 底部延伸画作
			l.opticsDetailRightPane(c, contentLeft, covers[o.heroCoverIdx%len(covers)], covers)
		} else {
			l.opticsLibraryCoverGrid(c, contentLeft, covers)
		}

		// 左侧真实结构书库侧栏（220 DIP 宽，完整导航文字以严格检验可读性）
		side := ui.Column(c.Key("optics-mock-sidebar")).Absolute().Top(edge).Left(edge).Bottom(edge).Width(sideW).
			Padding(12, 0, 10, 0).Radius(chromeR).Background(ui.Transparent).Material(liquid{optics: opt})
		side.Children(func() {
			l.opticsMockSidebarContent(c)
		})
	})
}

func (l *labState) paintLowContrastAmbientBackdrop(c *ui.Context, dark bool) {
	// 低对比度柔和多色渐变，确保在 CPU 与 GPU 上都呈现稳定的氛围过渡。
	var stops []ui.GradientStop
	if dark {
		stops = []ui.GradientStop{
			{Color: ui.RGB(24, 34, 58), At: 0},
			{Color: ui.RGB(52, 30, 56), At: 0.36},
			{Color: ui.RGB(26, 48, 52), At: 0.72},
			{Color: ui.RGB(44, 34, 28), At: 1},
		}
	} else {
		stops = []ui.GradientStop{
			{Color: ui.RGB(214, 228, 248), At: 0},
			{Color: ui.RGB(242, 220, 232), At: 0.36},
			{Color: ui.RGB(212, 238, 230), At: 0.72},
			{Color: ui.RGB(246, 234, 214), At: 1},
		}
	}
	ui.Box(c.Key("optics-ambient-bg")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		LinearGradient(ui.LinearGradient{Angle: 132, Stops: stops})
	// 再叠加一层低饱和斜向色带，提供温和的内部折射梯度变化
	accentA := ui.RGBA(96, 152, 240, pickAlpha(dark, 0.22, 0.24))
	accentB := ui.RGBA(236, 124, 148, pickAlpha(dark, 0.20, 0.22))
	ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		LinearGradient(ui.LinearGradient{
			Angle: 42,
			Stops: []ui.GradientStop{
				{Color: accentA, At: 0.08},
				{Color: ui.Transparent, At: 0.48},
				{Color: accentB, At: 0.88},
			},
		})
}

func (l *labState) opticsLibraryCoverGrid(c *ui.Context, left float32, covers []*ui.Bitmap) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
	o := &l.optics
	ui.Box(c.Key("optics-cover-grid-wrap")).Absolute().Left(left).Top(edge).Right(edge).Bottom(edge).Clip().Children(func() {
		ui.Scroll(c.Key("optics-cover-scroll")).TrackScroll(&o.sideScroll).Fill().Children(func() {
			ui.Column(c).Padding(0, 6, 16, 0).Gap(12).Children(func() {
				// 顶部书库标题行
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Text(c, m.NavLibrary()).FontSize(fontHead).FontWeight(700).SingleLine()
					kitBadge(c, fmt.Sprintf("%d", len(covers)), toneNeutral)
					ui.Spacer(c)
					ui.Text(c, m.LabOpticsScrollHint()).FontSize(fontSmall).TextColor(tk.InkMuted).SingleLine()
				})
				// 3 行 × 4 列真实封面网格（第一列紧贴侧栏右沿 12 DIP 处！）
				for row := range 3 {
					ui.Row(c).Gap(12).Children(func() {
						for col := range 4 {
							idx := (row*4 + col + o.heroCoverIdx) % len(covers)
							ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
								ui.Box(c).Height(168).Radius(coverR).Clip().Children(func() {
									ui.Image(c, covers[idx]).Fill().Fit(ui.Cover)
								})
								ui.Text(c, m.LabOpticsSampleTitle(fmt.Sprintf("%02d", idx+1))).FontSize(fontSmall).FontWeight(500).SingleLine()
							})
						}
					})
				}
			})
		})
	})
}

func (l *labState) opticsDetailRightPane(c *ui.Context, left float32, hero *ui.Bitmap, covers []*ui.Bitmap) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
	ui.Column(c).Absolute().Left(left).Top(24).Right(20).Bottom(20).Gap(18).Children(func() {
		ui.Row(c).Gap(20).AlignItems(ui.End).Children(func() {
			ui.Box(c).Size(136, 184).Radius(coverR).Clip().Shrink(0).Children(func() {
				ui.Image(c, hero).Fill().Fit(ui.Cover)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
				ui.Text(c, m.LabOpticsDetailTitle()).FontSize(fontHead).FontWeight(700).SingleLine()
				ui.Text(c, m.LabOpticsDetailDesc()).
					FontSize(fontBody).TextColor(tk.InkSecondary).Wrap()
				ui.Row(c).Gap(8).Margin(8, 0, 0, 0).Children(func() {
					kitBadge(c, m.LabOpticsTagOngoing(), toneAccent)
					kitBadge(c, m.LabOpticsTagChapters(), toneGlass)
					kitBadge(c, m.LabOpticsTagFullColor(), toneGlass)
				})
			})
		})
		// 下方一排关联推荐封面
		ui.Row(c).Gap(12).Children(func() {
			for i := range 4 {
				idx := (i + 1) % len(covers)
				ui.Box(c).Grow(1).Height(156).Radius(coverR).Clip().Children(func() {
					ui.Image(c, covers[idx]).Fill().Fit(ui.Cover)
				})
			}
		})
	})
}

func (l *labState) opticsMockSidebarContent(c *ui.Context) {
	t := c.Theme()
	tk := kitTokens(c)
	m := locales.In(c.Locale())
	o := &l.optics

	ui.Row(c).Height(32).Padding(0, 10, 0, 16).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "Sukimi").FontSize(fontTitle).Bold().SingleLine()
		ui.Spacer(c)
		kitBadge(c, "OPTICS", toneNeutral)
	})
	ui.Box(c).Padding(8, navInset-1, 6, navInset-1).Children(func() {
		kitTextInput(c.Key("optics-side-search"), &o.sideSearch, kitInputOpts{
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
	ui.Column(c).Grow(1).Padding(4, navInset-1, 6, navInset-1).Gap(2).Children(func() {
		navGroup(c, t, m.NavReadingGroup())
		for _, it := range entries {
			if it.id == sectionBrowse {
				navGroup(c, t, m.NavDiscoverGroup())
			}
			on := o.sideNav == it.id
			row := ui.ButtonBase(c.Key("optics-snav-"+it.id)).Label(it.label).Height(34).Padding(0, 10).Gap(9).
				Radius(itemR).AlignItems(ui.Center).Justify(ui.Start)
			if on {
				row.Background(navSelected(t))
			} else if row.Hovered() {
				row.Background(tk.SurfaceHover)
			}
			id := it.id
			row.OnClick(func() { o.sideNav = id })
			row.Children(func() {
				ui.Icon(c, it.icon).Size(15, 15).TextColor(tk.Ink).Opacity(pickAlpha(on, 1, 0.72)).Shrink(0)
				weight := 400
				if on {
					weight = 600
				}
				ui.Text(c, it.label).FontSize(fontBody).FontWeight(weight).SingleLine().Grow(1).MinWidth(0)
				if it.badge != "" {
					ui.Badge(c, it.badge).Label(it.badge)
				}
			})
		}
		ui.Spacer(c)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(6, 4, 2, 4).Children(func() {
			kitStatusDot(c, m.NavLiveOnline(), toneSuccess)
			ui.Spacer(c)
			ui.Text(c, "127.0.0.1").FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine()
		})
	})
}

// opticsFiveModeStrip 同屏并排呈现 5 种光学模式在相同封面边界上的直观对比（各元素自带独立 optics 覆写）。
func (l *labState) opticsFiveModeStrip(c *ui.Context, dark bool) {
	m := locales.In(c.Locale())
	t := c.Theme()
	tk := kitTokens(c)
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

	ui.Row(c).Wrap().Gap(10).Children(func() {
		for _, item := range modes {
			opt := glassOpticsPreset(item.mode, dark)
			optCopy := opt
			ui.Column(c).Grow(1).Basis(158).MinWidth(148).Gap(6).Children(func() {
				ui.Box(c.Key(fmt.Sprintf("optics-cmp-%d", item.mode))).Height(138).Radius(radiusMD).Background(t.Background).Border(1, tk.Border).Clip().Children(func() {
					// 左半纯画布（模拟侧栏区），右半紧贴两张高饱和真实封面（模拟书库相邻封面）
					ui.Column(c).Absolute().Left(92).Top(6).Right(6).Bottom(6).Gap(6).Children(func() {
						ui.Box(c).Grow(1).Radius(8).Clip().Children(func() {
							ui.Image(c, coverA).Fill().Fit(ui.Cover)
						})
						ui.Box(c).Grow(1).Radius(8).Clip().Children(func() {
							ui.Image(c, coverB).Fill().Fit(ui.Cover)
						})
					})
					// 左侧玻璃条，距右侧封面仅 10 DIP
					ui.Column(c).Absolute().Left(8).Top(8).Bottom(8).Width(74).Padding(10, 8).Gap(6).Radius(14).
						Background(ui.Transparent).Material(liquid{optics: &optCopy}).Children(func() {
						ui.Text(c, m.NavLibrary()).FontSize(fontBody).FontWeight(600).SingleLine()
						ui.Text(c, m.NavUpdates()).FontSize(fontSmall).TextColor(tk.InkSecondary).SingleLine()
						ui.Text(c, m.NavHistory()).FontSize(fontSmall).TextColor(tk.InkSecondary).SingleLine()
						ui.Spacer(c)
						ui.Text(c, "4.5:1").FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").SingleLine()
					})
				})
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, item.label).FontSize(fontSmall).FontWeight(600).SingleLine()
				})
			})
		}
	})
}

func (l *labState) opticsSmallControlsStage(c *ui.Context) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
	o := &l.optics
	cur := o.current(c.Theme().Dark)
	if len(o.covers) == 0 {
		return
	}
	// 真实封面拼接条做背景，在上面直接操作 Tabs、Slider、Switch，观察小尺寸镜片与玻璃按钮的折射和环境反射。
	ui.Box(c.Key("optics-small-stage")).Height(196).Radius(radiusLG).Border(1, tk.Border).Clip().Children(func() {
		ui.Row(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Gap(4).Children(func() {
			for i := range 6 {
				ui.Box(c).Grow(1).FillHeight().Clip().Children(func() {
					ui.Image(c, o.covers[(i+o.heroCoverIdx)%len(o.covers)]).Fill().Fit(ui.Cover)
				})
			}
		})
		ui.Column(c).Absolute().Left(16).Top(16).Right(16).Bottom(16).Gap(12).Justify(ui.Center).Children(func() {
			// 第一行：玻璃胶囊承载 Tabs + 独立玻璃胶囊按钮
			bar := ui.Row(c).Height(barH).Padding(barPad - 1).Gap(8).Radius(capsR).AlignItems(ui.Center).
				Background(ui.Transparent).Material(liquid{optics: cur})
			bar.Children(func() {
				capsuleTabs(c.Key("optics-small-tabs"), &o.smallTab,
					m.CommonAll(), m.LabOpticsTabFollowing(), m.LabOpticsTabCompleted(), m.LabOpticsTabLater())
				ui.Spacer(c)
				kitButton(c.Key("optics-small-pill"), m.LabOpticsGlassPill(), kitButtonOpts{
					Variant: btnGlass,
					Size:    sizeSM,
					Icon:    iconLabSparkles,
				}).OnClick(func() { l.logEvent("Optics small pill") })
			})

			// 第二行：玻璃承载 Slider + Switch（拖动即可观察镜片抬起时的内外光学）
			ctrlRow := ui.Row(c).Padding(10, 16).Gap(18).Radius(radiusLG).AlignItems(ui.Center).
				Background(ui.Transparent).Material(liquid{optics: cur})
			ctrlRow.Children(func() {
				ui.Row(c).Grow(1).MinWidth(180).Gap(10).AlignItems(ui.Center).Children(func() {
					lensLbl := m.LabOpticsLensSlider()
					ui.Text(c, lensLbl).FontSize(fontSmall).FontWeight(600).SingleLine()
					slider(c.Key("optics-small-slider"), &o.smallSlider, 0, 100).Step(1).Label(lensLbl).Grow(1)
					ui.Text(c, fmt.Sprintf("%.0f", o.smallSlider)).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(28).TextAlign(ui.End)
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
					swA := m.LabOpticsSwitchA()
					ui.Text(c, swA).FontSize(fontSmall).FontWeight(500).SingleLine()
					toggle(c.Key("optics-small-sw-a"), &o.smallSwitchA).Label(swA)
				})
				ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
					swB := m.LabOpticsSwitchB()
					ui.Text(c, swB).FontSize(fontSmall).FontWeight(500).SingleLine()
					toggle(c.Key("optics-small-sw-b"), &o.smallSwitchB).Label(swB)
				})
			})
		})
	})
}

func (l *labState) opticsMediumAndMorphStage(c *ui.Context) {
	m := locales.In(c.Locale())
	tk := kitTokens(c)
	o := &l.optics
	cur := o.current(c.Theme().Dark)
	if len(o.covers) == 0 {
		return
	}

	ui.Box(c.Key("optics-medium-stage")).Height(320).Radius(radiusLG).Border(1, tk.Border).Clip().Children(func() {
		// 背景：真实漫画封面网格，检验中型 Popover、浮动菜单与形变水滴在复杂图像上的表现
		ui.Row(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Gap(6).Padding(6).Children(func() {
			for i := range 5 {
				ui.Box(c).Grow(1).FillHeight().Radius(coverR).Clip().Children(func() {
					ui.Image(c, o.covers[(i+o.heroCoverIdx+3)%len(o.covers)]).Fill().Fit(ui.Cover)
				})
			}
		})

		// 左上：交互式 Popover + 浮动菜单触发按钮（并排多玻璃共存）
		ui.Row(c).Absolute().Left(16).Top(16).Gap(10).AlignItems(ui.Center).Children(func() {
			popBtn := kitButton(c.Key("optics-med-pop-btn"), m.LabOpticsOpenPopover(), kitButtonOpts{
				Variant: btnGlass,
				Size:    sizeMD,
				Icon:    iconFilter,
				On:      o.medPopOpen,
			})
			popBtn.OnClick(func() {
				o.medPopOpen = !o.medPopOpen
				l.logEvent(fmt.Sprintf("Optics Popover → %v", o.medPopOpen))
			})
			popMorph(c, popBtn, &o.medPopOpen, &o.medPopMotion, popSource{glass: true}, menuR, func(p ui.Element) {
				p.AttachTo(popBtn, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(8, 0, 0, 0).Width(280).Label(m.LabOpticsOpenPopover()).AutoFocus()
			}, func() {
				ui.Column(c).Padding(16).Gap(10).Children(func() {
					ui.Text(c, m.LabOpticsPopoverHeading()).FontSize(fontTitle).FontWeight(600)
					capsuleTabs(c.Key("optics-med-pop-tabs"), &o.medPopTab,
						m.CommonAll(), m.LabOpticsTabOngoing(), m.LabOpticsTabDone())
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						unreadLbl := m.LabOpticsUnreadOnly()
						ui.Text(c, unreadLbl).FontSize(fontBody).Grow(1)
						toggle(c.Key("optics-med-pop-sw"), &o.medPopSwitch).Label(unreadLbl)
					})
				})
			})

			menuBtn := kitButton(c.Key("optics-med-menu-btn"), m.LabOpticsOpenFloatMenu(), kitButtonOpts{
				Variant:   btnGlass,
				Size:      sizeMD,
				Icon:      iconMore,
				TrailIcon: iconChevronsUpDown,
			})
			l.host.choiceMenu(c, "optics-med-menu", menuBtn, ui.AnchorTopStart, m.LabOpticsOpenFloatMenu(), popSource{glass: true}, []menuChoice{
				{label: m.LibrarySortUpdated(), on: o.medMenuChoice == "updated", do: func() { o.medMenuChoice = "updated" }},
				{label: m.LibrarySortRead(), on: o.medMenuChoice == "read", do: func() { o.medMenuChoice = "read" }},
				{label: m.LabOpticsMenuSortTitle(), on: o.medMenuChoice == "title", gap: true, do: func() { o.medMenuChoice = "title" }},
			})
		})

		// 右侧常驻中型浮动玻璃菜单卡片（不需点击即能直接对照与截屏，并测试相邻玻璃边界）
		ui.Column(c.Key("optics-static-float-menu")).Absolute().Right(18).Top(18).Width(236).Padding(menuPad).Gap(4).Radius(menuR).
			Background(ui.Transparent).Material(liquid{optics: cur}).Children(func() {
			ui.Text(c, m.LabOpticsFloatMenuHeading()).FontSize(fontSmall).FontWeight(600).TextColor(tk.InkMuted).Padding(4, 10, 4, 10)
			for _, it := range []struct {
				id, text string
				selected bool
			}{
				{"a", m.LabOpticsMenuItemUpdated(), true},
				{"b", m.LabOpticsMenuItemOffline(), false},
				{"c", m.LabOpticsMenuItemCheckAll(), false},
				{"d", m.LabOpticsMenuItemDensity(), false},
			} {
				row := ui.Row(c).Height(34).Padding(0, 10).Radius(menuItemR).AlignItems(ui.Center)
				if it.selected {
					row.Background(navSelected(c.Theme()))
				}
				row.Children(func() {
					ui.Text(c, it.text).FontSize(fontBody).SingleLine()
				})
			}
		})

		// 左下：静止态 ↔ 形变态连续性沙盒（morphSurface 与 liquid 共用同一光学模型）
		t := float32(o.morphScrub)
		ui.Box(c.Key("optics-morph-preview")).Absolute().Left(16).Bottom(16).Size(360, 184).Material(morphSurface{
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
		ui.Box(c).Absolute().Left(24).Bottom(10).Children(func() {
			kitBadge(c, m.LabOpticsMorphBadge(fmt.Sprintf("%.0f", o.morphScrub*100)), toneGlass)
		})
	})

	// 形变连续性微调滑条
	ui.Row(c).Gap(12).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
		ui.Text(c, m.LabOpticsMorphScrub()).FontSize(fontSmall).FontWeight(500).SingleLine()
		slider(c.Key("optics-morph-scrub"), &o.morphScrub, 0, 1).Step(0.01).Label(m.LabOpticsMorphScrub()).Width(260)
		ui.Text(c, fmt.Sprintf("%.0f%%", o.morphScrub*100)).FontSize(fontSmall).TextColor(tk.InkMuted).FontFeatures("tnum").Width(44)
	})
}

// opticsNeonReferenceStage 在深色炭灰画布上用高饱和发光胶囊复刻参考图 3（内折射卡片）与参考图 4（外折射发光胶囊），
// 直观检验拐角平滑度、双模糊主体柔化与外部彩光点亮边缘的效果。
func (l *labState) opticsNeonReferenceStage(c *ui.Context) {
	m := locales.In(c.Locale())
	o := &l.optics
	darkCanvas := ui.RGB(28, 30, 36)
	ui.Themed(c.Key("optics-neon-theme"), darkTheme).Children(func() {
		ui.Row(c).Wrap().Gap(14).Children(func() {
			// 左舞台：内折射卡片（始终读深色参数槽，与深色画布匹配）
			inOpt := *o.current(true)
			if !inOpt.Active {
				inOpt = glassOpticsPreset(glassOpticsInternalOnly, true)
			} else {
				inOpt.DensityScale = min(inOpt.DensityScale, 0.62)
			}
			ui.Box(c.Key("optics-neon-internal")).Grow(1).Basis(420).Height(220).Radius(radiusLG).Background(darkCanvas).Clip().Children(func() {
				// 两排高饱和彩色胶囊横穿卡片背后
				row1 := []struct {
					x, w float32
					col  ui.Color
				}{
					{-24, 96, ui.RGB(56, 238, 128)},
					{86, 120, ui.RGB(244, 62, 108)},
					{220, 118, ui.RGB(178, 86, 246)},
					{352, 122, ui.RGB(52, 134, 250)},
				}
				row2 := []struct {
					x, w float32
					col  ui.Color
				}{
					{-12, 112, ui.RGB(246, 98, 146)},
					{114, 126, ui.RGB(238, 198, 56)},
					{254, 116, ui.RGB(56, 142, 248)},
					{384, 118, ui.RGB(248, 142, 74)},
				}
				for _, p := range row1 {
					ui.Box(c).Absolute().Left(p.x).Top(56).Size(p.w, 46).Radius(23).Background(p.col)
				}
				for _, p := range row2 {
					ui.Box(c).Absolute().Left(p.x).Top(114).Size(p.w, 46).Radius(23).Background(p.col)
				}
				// 两张圆角玻璃卡片覆于彩色胶囊之上
				ui.Column(c.Key("optics-neon-card1")).Absolute().Left(44).Top(30).Size(152, 160).Padding(16).Gap(4).Radius(24).
					Background(ui.Transparent).Material(liquid{optics: &inOpt}).Children(func() {
					ui.Text(c, "Sukimi").FontSize(fontSmall).FontWeight(600).TextColor(ui.RGB(245, 245, 247))
					ui.Text(c, "16°").FontSize(fontPage).Bold().TextColor(ui.RGB(255, 255, 255))
					ui.Spacer(c)
					ui.Text(c, "Dual Blur · Smooth").FontSize(fontSmall).TextColor(ui.RGB(235, 235, 242))
				})
				ui.Column(c.Key("optics-neon-card2")).Absolute().Left(212).Top(30).Size(196, 160).Padding(16).Gap(6).Radius(24).
					Background(ui.Transparent).Material(liquid{optics: &inOpt}).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.LabOpticsNeonDay()).FontSize(fontBody).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
						ui.Spacer(c)
						ui.Text(c, "6").FontSize(fontHead).Bold().TextColor(ui.RGB(255, 255, 255))
					})
					ui.Spacer(c)
					ui.Text(c, m.LabOpticsNeonInTitle()).FontSize(fontBody).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
					ui.Text(c, m.LabOpticsNeonInSub()).FontSize(fontSmall).TextColor(ui.RGB(224, 224, 232))
				})
			})

			// 右舞台：外部环境发光胶囊（始终读深色参数槽，上下留暗缝，仅靠外部采样让绿/珊瑚/青/紫胶囊点亮玻璃边缘）
			extOpt := *o.current(true)
			if !extOpt.Active {
				extOpt = glassOpticsPreset(glassOpticsReflectOnly, true)
			}
			extOpt.EnvReflect = true
			extOpt.Active = true
			ui.Box(c.Key("optics-neon-external")).Grow(1).Basis(360).Height(220).Radius(radiusLG).Background(darkCanvas).Clip().Children(func() {
				// 上排发光胶囊（位于玻璃胶囊上方 12 DIP 外部）
				ui.Box(c).Absolute().Left(14).Top(10).Size(136, 48).Radius(24).Background(ui.RGB(62, 246, 134))
				ui.Box(c).Absolute().Left(166).Top(10).Size(172, 48).Radius(24).Background(ui.RGB(252, 100, 82))
				ui.Box(c).Absolute().Left(352).Top(10).Size(90, 48).Radius(24).Background(ui.RGB(84, 240, 248))
				// 下排发光胶囊（位于玻璃胶囊下方 14 DIP 外部）
				ui.Box(c).Absolute().Left(18).Top(162).Size(148, 48).Radius(24).Background(ui.RGB(44, 238, 244))
				ui.Box(c).Absolute().Left(182).Top(162).Size(176, 48).Radius(24).Background(ui.RGB(142, 132, 252))
				// 中央深色玻璃胶囊：背后纯炭灰，上下边缘仅通过外部宽模糊采样被邻近胶囊点亮
				ui.Column(c.Key("optics-neon-pill")).Absolute().Left(78).Top(70).Size(210, 78).Radius(39).Center().Gap(2).
					Background(ui.Transparent).Material(liquid{optics: &extOpt}).Children(func() {
					ui.Text(c, m.LabOpticsNeonPillTitle()).FontSize(fontTitle).Bold().TextColor(ui.RGB(255, 255, 255))
					ui.Text(c, m.LabOpticsNeonPillSub()).FontSize(fontSmall).TextColor(ui.RGB(220, 224, 234))
				})
			})
		})
	})
}
