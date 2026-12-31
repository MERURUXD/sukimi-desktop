package app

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

// labOpticsState holds interactive state for the lab's glass optics page.
// params and customized have separate light [0] and dark [1] slots so switching themes does not overwrite them.
type labOpticsState struct {
	sceneIdx    int // 0 for the base external-sampling layout, 1 for a low-contrast backdrop, 2 for detail artwork, and 3 for combined optics.
	params      [2]glassReflectParams
	paramsInit  bool
	customized  [2]bool
	showTuner   bool
	covers      []*ui.Bitmap
	realCovers  bool
	coversReady bool

	// Library sidebar stage interactions.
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
		o.params[0] = glassReflectPreset(false)
		o.params[1] = glassReflectPreset(true)
		o.paramsInit = true
	}
	_ = dark
}

func (o *labOpticsState) current(dark bool) *glassReflectParams {
	return &o.params[b2i(dark)]
}

func (o *labOpticsState) resetTheme(dark bool) {
	idx := b2i(dark)
	o.params[idx] = glassReflectPreset(dark)
	o.customized[idx] = false
}

// loadLabOpticsCovers prefers local fixture artwork from SUKIMI_DEMO_DATA or demo-data/covers.
// Use bundled high-detail fixtures when those assets are absent so test environments still render consistently.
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
	field    func(*glassReflectParams) *float32
}

var opticsReflectSliders = []opticsSliderSpec{
	{"outside", locales.Messages.LabOpticsParamOutside, 8, 120, 2, "%.0f", func(p *glassReflectParams) *float32 { return &p.OutsideDist }},
	{"envblur", locales.Messages.LabOpticsParamEnvBlur, 0.0, 32.0, 0.5, "%.1f", func(p *glassReflectParams) *float32 { return &p.EnvBlur }},
	{"band", locales.Messages.LabOpticsParamBand, 8, 88, 2, "%.0f", func(p *glassReflectParams) *float32 { return &p.Band }},
	{"falloff", locales.Messages.LabOpticsParamFalloff, 0.5, 4.0, 0.1, "%.1f", func(p *glassReflectParams) *float32 { return &p.Falloff }},
}

var opticsSpillSliders = []opticsSliderSpec{
	{"strength", locales.Messages.LabOpticsParamStrength, 0.0, 0.2, 0.005, "%.3f", func(p *glassReflectParams) *float32 { return &p.Strength }},
	{"chroma", locales.Messages.LabOpticsParamChroma, 0.0, 3.0, 0.1, "%.1f×", func(p *glassReflectParams) *float32 { return &p.Chroma }},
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

		// 1. Optics mode, independent toggles, and live parameter panel.
		l.labSpecimen(m.LabOpticsControlsTitle(), "SDF · Snell · Seen/Under · GPU Backdrop", func() {
			// Independent toggles, diagnostics, and panel disclosure.
			ui.Row().Style(style.Wrap(true), style.Gap(12), style.Align(style.Center)).Children(func() {
				l.opticsFlagToggle(dark, "reflect", m.LabOpticsToggleReflect(), &cur.On)
				l.opticsFlagToggle(dark, "edgefade", m.LabOpticsToggleEdgeFade(), &cur.WindowEdgeFade)
				ui.Spacer()
				tunerLbl := m.LabOpticsTunerOpen()
				if o.showTuner {
					tunerLbl = m.LabOpticsTunerClose()
				}
				kitButton(tunerLbl, kitButtonOpts{
					Variant: btnSecondary,
					Size:    sizeSM,
					Icon:    iconLabTune,
				}).OnClick(act(func() { o.showTuner = !o.showTuner }))
				kitButton(m.LabOpticsResetPreset(), kitButtonOpts{
					Variant: btnGhost,
					Size:    sizeSM,
				}).OnClick(act(func() {
					o.resetTheme(dark)
					setGlassReflectLab(new(*o.current(dark)))
					l.logEvent(m.LabOpticsResetPreset())
				}))
			})

			// Live optics diagnostics show the active theme slot, capture overscan, estimated sidebar texture size, and asset source.
			look := glassLookFor(dark, glassLiquid)
			resSide := resolveReflect(*cur, sideW, false)
			sideRect := ui.Rect{X: edge, Y: edge, W: sideW, H: 760}
			scale := o.lastScale
			if scale <= 0 {
				scale = 1.25
			}
			fw, fh := int(1280*scale), int(820*scale)
			baseFP := estimateGlassBackdropFootprint(sideRect, look.Blur, scale, 0, fw, fh)
			curFP := estimateGlassBackdropFootprint(sideRect, look.Blur, scale, resSide.captureMargin, fw, fh)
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
				kitBadge(fmt.Sprintf("Blur %.0f · Env %.0f DIP", look.Blur, resSide.gain[3]), toneNeutral)
				dOut := resSide.geom[0]
				kitBadge(fmt.Sprintf("Rings %.0f/%.0f · In %.0f · Band %.0f DIP", dOut*0.6, dOut*1.3, resSide.geom[1], resSide.geom[2]), toneGlass)
				kitBadge(coverTag, toneNeutral)
			})

			// Adjust sampling geometry and glow for the current theme slot only. Refraction still follows the normal glass settings.
			ui.Show(live(func() bool { return o.showTuner }), func() {
				ui.Row().Style(style.Wrap(true), style.Gap(18), style.Align(style.Start), style.Margin(4, 0, 0, 0)).Children(func() {
					l.opticsSliderGroup(dark, m.LabOpticsGroupReflect(), opticsReflectSliders)
					l.opticsSliderGroup(dark, m.LabOpticsGroupSpill(), opticsSpillSliders)
				})
			})
		})

		// 2. Four library-sidebar scenes for large glass surfaces.
		l.labSpecimen(m.LabOpticsSidebarTitle(), "220×460 DIP · Real Covers · 4.5:1 Nav Text", func() {
			sceneLabels := []string{
				m.LabOpticsScene1(),
				m.LabOpticsScene2(),
				m.LabOpticsScene3(),
				m.LabOpticsScene4(),
			}
			ui.Row().Style(style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Padding(focusRoom), style.Margin(-focusRoom)).Key("optics-scene-scroll").Scrollbars(false).Children(func() {
					capsuleTabs(&o.sceneIdx, sceneLabels...).Style(style.NoShrink(true)).OnChange(act(func() {
						l.logEvent("Scene → " + sceneLabels[o.sceneIdx])
					}))
				})
				kitButton(m.LabOpticsNextCover(), kitButtonOpts{
					Variant: btnSecondary,
					Size:    sizeSM,
				}).OnClick(act(func() {
					o.heroCoverIdx = (o.heroCoverIdx + 1) % max(len(o.covers), 1)
				}))
			})

			l.opticsSidebarStage(o.sceneIdx, cur)

			// Compare reflection off and on along the same cover boundary.
			ui.Column().Style(style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
				ui.Text(m.LabOpticsCompareStrip()).Style(style.FontSize(fontBody), style.FontWeight(600), style.TextColor(tk.Ink))
				l.opticsCompareStrip(dark)
			})
		})

		// 2b. Saturated glow comparison for the internal-refraction card and external-light capsule.
		l.labSpecimen(m.LabOpticsNeonTitle(), "Dual Blur · Smooth Corner · Luminous Rim", func() {
			l.opticsNeonReferenceStage()
		})

		// 3. Small glass controls: tabs, slider, and switch.
		l.labSpecimen(m.LabOpticsSmallTitle(), "SliderLens · Lift & Drag · Cross-Boundary", func() {
			l.opticsSmallControlsStage()
		})

		// 4. Medium glass components: popover, floating menu, and morph continuity sandbox.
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
		toggle(live(func() bool { return *field }), act1(func(v bool) {
			*field = v
			o.customized[b2i(dark)] = true
			setGlassReflectLab(new(*cur))
		})).Label(label)
	})
}

func (l *labState) opticsSliderGroup(dark bool, heading string, specs []opticsSliderSpec) {
	c := ui.Current()
	m := locales.In(c.Locale())
	tk := kitTokens()
	o := &l.optics
	cur := o.current(dark)
	ui.Column().Style(style.Grow(1), style.Basis(276), style.MinWidth(256), style.Gap(4), style.Padding(12), style.Radius(radiusMD), style.Background(tk.SurfaceSubtle)).Children(func() {
		ui.Text(heading).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted), style.Margin(0, 0, 4, 0))
		for _, sp := range specs {
			val := float64(*sp.field(cur))
			lbl := sp.label(m)
			ui.Row().Style(style.Height(30), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(lbl).Style(style.FontSize(fontSmall), style.Width(128), style.SingleLine(true), style.NoShrink(true))
				slider(&val, sp.min, sp.max, ui.SliderOptions{Step: sp.step}).Label(lbl).Style(style.Grow(1), style.MinWidth(80)).OnChange(act(func() {
					*sp.field(cur) = float32(val)
					o.customized[b2i(dark)] = true
					setGlassReflectLab(new(*cur))
				}))
				ui.Textf(sp.format, val).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(44), style.TextAlign(style.End), style.NoShrink(true))
			})
		}
	})
}

// opticsSidebarStage builds four comparison scenes for the library sidebar:
//
// 0: Keep the canvas under the sidebar, with covers beside it so only external sampling supplies detail.
// 1: Extend a low-contrast backdrop beneath the sidebar, with covers beside it, to test internal refraction.
// 2: Extend large artwork below the sidebar to simulate a detail view's strong backdrop.
// 3: Combine the backdrop extension and dense covers beside the sidebar to compare both optical inputs.
func (l *labState) opticsSidebarStage(sceneIdx int, opt *glassReflectParams) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	tk := kitTokens()
	o := &l.optics
	covers := o.covers
	if len(covers) == 0 {
		return
	}

	// Render the sidebar with the active parameters. Change the backdrop independently through sceneIdx.
	ui.Box().Key("optics-sidebar-stage").Style(style.Height(472), style.Radius(chromeR), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
		// Base scene backdrop.
		switch sceneIdx {
		case 1:
			// Scene 2 extends a soft, low-contrast backdrop under the sidebar.
			l.paintLowContrastAmbientBackdrop(t.Dark)
		case 2:
			// Scene 3 extends the detail-style artwork directly under the sidebar.
			hero := covers[o.heroCoverIdx%len(covers)]
			ui.Image(hero).Fit(ui.Cover).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0))
			// Add a slight vertical readability gradient without removing the texture and color needed to assess refraction.
			wash := style.Palette.Background
			ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.24, 0.14)), At: 0},
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.56, 0.42)), At: 0.72},
					{Color: wash.Alpha(pickAlpha(t.Dark, 0.82, 0.74)), At: 1},
				},
			}))
		case 3:
			// Scene 4 extends the backdrop and packs covers against the sidebar's right edge.
			l.paintLowContrastAmbientBackdrop(t.Dark)
		}

		// Match production spacing: sidebar x=12, width=220, and gap=12 put the content at x=244.
		contentLeft := float32(edge + sideW + edge)
		if sceneIdx == 2 {
			// The right side of scene 3 uses a detail-page layout over extended artwork.
			l.opticsDetailRightPane(contentLeft, covers[o.heroCoverIdx%len(covers)], covers)
		} else {
			l.opticsLibraryCoverGrid(contentLeft, covers)
		}

		// Use the real 220-DIP sidebar with full navigation labels to check readability.
		side := ui.Column().Key("optics-mock-sidebar").Style(style.Position(style.Absolute), style.Top(edge), style.Left(edge), style.Bottom(edge), style.Width(sideW), style.Padding(12, 0, 10, 0), style.Radius(chromeR), style.Background(style.Transparent)).Material(liquid{reflect: opt})
		side.Children(func() {
			l.opticsMockSidebarContent()
		})
	})
}

func (l *labState) paintLowContrastAmbientBackdrop(dark bool) {
	// A soft, low-contrast multicolor gradient gives a consistent backdrop on CPU and GPU.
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
	ui.Box().Key("optics-ambient-bg").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), ui.GradientFill(ui.LinearGradient{Angle: 132, Stops: stops}))
	// Add a muted diagonal color band to vary the internal refraction gradient gently.
	accentA := style.RGBA(96, 152, 240, pickAlpha(dark, 0.22, 0.24))
	accentB := style.RGBA(236, 124, 148, pickAlpha(dark, 0.20, 0.22))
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
				// Library title row.
				ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Text(m.NavLibrary()).Style(style.FontSize(fontHead), style.FontWeight(700), style.SingleLine(true))
					kitBadge(fmt.Sprintf("%d", len(covers)), toneNeutral)
					ui.Spacer()
					ui.Text(m.LabOpticsScrollHint()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.SingleLine(true))
				})
				// Three-by-four cover grid, beginning 12 DIP from the sidebar's right edge.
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
				ui.Text(m.LabOpticsDetailDesc()).
					Style(style.FontSize(fontBody), style.TextColor(tk.InkSecondary))
				ui.Row().Style(style.Gap(8), style.Margin(8, 0, 0, 0)).Children(func() {
					kitBadge(m.LabOpticsTagOngoing(), toneAccent)
					kitBadge(m.LabOpticsTagChapters(), toneGlass)
					kitBadge(m.LabOpticsTagFullColor(), toneGlass)
				})
			})
		})
		// Related recommendations below the grid.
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
				animIcon(it.icon, 15, iconAnimOpts{
					Hovered: rowHov.Get, Color: tk.Ink, Opacity: pickAlpha(on, 1, 0.72),
					Active: func() bool { return on }, PlayOnMount: true,
				})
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
			ui.Text("127.0.0.1").Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.SingleLine(true))
		})
	})
}

// opticsCompareStrip compares the same cover boundary with reflection off and on, using per-element overrides. Off is the baseline glass.
func (l *labState) opticsCompareStrip(dark bool) {
	c := ui.Current()
	m := locales.In(c.Locale())

	tk := kitTokens()
	o := &l.optics
	if len(o.covers) == 0 {
		return
	}
	modes := []struct {
		opt   glassReflectParams
		label string
	}{
		{glassReflectParams{}, m.LabOpticsModeOriginal()},
		{*o.current(dark), m.LabOpticsToggleReflect()},
	}
	coverA := o.covers[o.heroCoverIdx%len(o.covers)]
	coverB := o.covers[(o.heroCoverIdx+2)%len(o.covers)]

	ui.Row().Style(style.Wrap(true), style.Gap(10)).Children(func() {
		for i, item := range modes {
			optCopy := item.opt
			optCopy.On = i > 0
			ui.Column().Style(style.Grow(1), style.Basis(158), style.MinWidth(148), style.Gap(6)).Children(func() {
				ui.Box().Key(fmt.Sprintf("optics-cmp-%d", i)).Style(style.Height(138), style.Radius(radiusMD), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
					// Use a plain canvas on the left and two saturated covers directly to its right to mimic the library boundary.
					ui.Column().Style(style.Position(style.Absolute), style.Left(92), style.Top(6), style.Right(6), style.Bottom(6), style.Gap(6)).Children(func() {
						ui.Box().Style(style.Grow(1), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
							ui.Image(coverA).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
						})
						ui.Box().Style(style.Grow(1), style.Radius(8), style.Overflow(style.Clip)).Children(func() {
							ui.Image(coverB).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
						})
					})
					// Place the glass strip just 10 DIP from the adjacent covers.
					ui.Column().Style(style.Position(style.Absolute), style.Left(8), style.Top(8), style.Bottom(8), style.Width(74), style.Padding(10, 8), style.Gap(6), style.Radius(14), style.Background(style.Transparent)).Material(liquid{reflect: &optCopy}).Children(func() {
						ui.Text(m.NavLibrary()).Style(style.FontSize(fontBody), style.FontWeight(600), style.SingleLine(true))
						ui.Text(m.NavUpdates()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkSecondary), style.SingleLine(true))
						ui.Text(m.NavHistory()).Style(style.FontSize(fontSmall), style.TextColor(tk.InkSecondary), style.SingleLine(true))
						ui.Spacer()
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
	// Use a strip of covers behind tabs, sliders, and switches to inspect refraction and ambient reflection on small lenses and buttons.
	ui.Box().Key("optics-small-stage").Style(style.Height(196), style.Radius(radiusLG), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Gap(4)).Children(func() {
			for i := range 6 {
				ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
					ui.Image(o.covers[(i+o.heroCoverIdx)%len(o.covers)]).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
		})
		ui.Column().Style(style.Position(style.Absolute), style.Left(16), style.Top(16), style.Right(16), style.Bottom(16), style.Gap(12), style.Justify(style.Center)).Children(func() {
			// First row: tabs in a glass capsule and an independent glass capsule button.
			bar := ui.Row().Style(style.Height(barH), style.Padding(barPad-1), style.Gap(8), style.Radius(capsR), style.Align(style.Center), style.Background(style.Transparent)).Material(liquid{reflect: cur})
			bar.Children(func() {
				capsuleTabs(&o.smallTab,
					m.CommonAll(), m.LabOpticsTabFollowing(), m.LabOpticsTabCompleted(), m.LabOpticsTabLater())
				ui.Spacer()
				kitButton(m.LabOpticsGlassPill(), kitButtonOpts{
					Variant: btnGlass,
					Size:    sizeSM,
					Icon:    iconLabSparkles,
				}).OnClick(act(func() { l.logEvent("Optics small pill") }))
			})

			// Second row: slider and switch on glass; drag to expose internal and external optics as their lenses lift.
			ctrlRow := ui.Row().Style(style.Padding(10, 16), style.Gap(18), style.Radius(radiusLG), style.Align(style.Center), style.Background(style.Transparent)).Material(liquid{reflect: cur})
			ctrlRow.Children(func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(180), style.Gap(10), style.Align(style.Center)).Children(func() {
					lensLbl := m.LabOpticsLensSlider()
					ui.Text(lensLbl).Style(style.FontSize(fontSmall), style.FontWeight(600), style.SingleLine(true))
					slider(&o.smallSlider, 0, 100, ui.SliderOptions{Step: 1}).Label(lensLbl).Style(style.Grow(1))
					ui.Textf("%.0f", o.smallSlider).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(28), style.TextAlign(style.End))
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					swA := m.LabOpticsSwitchA()
					ui.Text(swA).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
					toggle(live(func() bool { return o.smallSwitchA }), act1(func(v bool) { o.smallSwitchA = v })).Label(swA)
				})
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					swB := m.LabOpticsSwitchB()
					ui.Text(swB).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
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

	ui.Box().Key("optics-medium-stage").Style(style.Height(320), style.Radius(radiusLG), style.BorderWidth(1), style.BorderColor(tk.Border), style.Overflow(style.Clip)).Children(func() {
		// A cover grid tests medium popovers, floating menus, and morphing drops over complex images.
		ui.Row().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Gap(6), style.Padding(6)).Children(func() {
			for i := range 5 {
				ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.Radius(coverR), style.Overflow(style.Clip)).Children(func() {
					ui.Image(o.covers[(i+o.heroCoverIdx+3)%len(o.covers)]).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
		})

		// Place interactive popover and menu triggers together at the top left to compare adjacent glass elements.
		ui.Row().Style(style.Position(style.Absolute), style.Left(16), style.Top(16), style.Gap(10), style.Align(style.Center)).Children(func() {
			popSrc := popSource{glass: true}
			popBtn := kitButton(m.LabOpticsOpenPopover(), kitButtonOpts{
				Pop:     &popSrc,
				Variant: btnGlass,
				Size:    sizeMD,
				Icon:    iconFilter,
				On:      o.medPopOpen,
			})
			popBtn.OnClick(act(func() {
				o.medPopOpen = !o.medPopOpen
				l.logEvent(fmt.Sprintf("Optics Popover → %v", o.medPopOpen))
			}))
			popMorph(popBtn, &o.medPopOpen, &o.medPopMotion, popSrc, menuR,
				func() ui.Placement { return ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8} },
				func(p ui.Element) {
					p.Style(style.Width(280)).Label(m.LabOpticsOpenPopover()).AutoFocus()
				}, func() {
					ui.Column().Style(style.Padding(16), style.Gap(10)).Children(func() {
						ui.Text(m.LabOpticsPopoverHeading()).Style(style.FontSize(fontTitle), style.FontWeight(600))
						capsuleTabs(&o.medPopTab,
							m.CommonAll(), m.LabOpticsTabOngoing(), m.LabOpticsTabDone())
						ui.Row().Style(style.Align(style.Center)).Children(func() {
							unreadLbl := m.LabOpticsUnreadOnly()
							ui.Text(unreadLbl).Style(style.FontSize(fontBody), style.Grow(1))
							toggle(live(func() bool { return o.medPopSwitch }), act1(func(v bool) { o.medPopSwitch = v })).Label(unreadLbl)
						})
					})
				})

			menuSrc := popSource{glass: true}
			menuBtn := kitButton(m.LabOpticsOpenFloatMenu(), kitButtonOpts{
				Pop:       &menuSrc,
				Variant:   btnGlass,
				Size:      sizeMD,
				Icon:      iconMore,
				TrailIcon: iconChevronsUpDown,
			})
			l.host.choiceMenu("optics-med-menu", menuBtn, style.AnchorTopStart, m.LabOpticsOpenFloatMenu(), menuSrc, []menuChoice{
				{label: m.LibrarySortUpdated(), on: o.medMenuChoice == "updated", do: act(func() { o.medMenuChoice = "updated" })},
				{label: m.LibrarySortRead(), on: o.medMenuChoice == "read", do: act(func() { o.medMenuChoice = "read" })},
				{label: m.LabOpticsMenuSortTitle(), on: o.medMenuChoice == "title", gap: true, do: act(func() { o.medMenuChoice = "title" })},
			})
		})

		// Keep a medium floating menu visible on the right for screenshots and comparison of adjacent glass boundaries without a click.
		ui.Column().Key("optics-static-float-menu").Style(style.Position(style.Absolute), style.Right(18), style.Top(18), style.Width(236), style.Padding(menuPad), style.Gap(4), style.Radius(menuR), style.Background(style.Transparent)).Material(liquid{reflect: cur}).Children(func() {
			ui.Text(m.LabOpticsFloatMenuHeading()).Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(tk.InkMuted), style.Padding(4, 10, 4, 10))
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

		// Compare resting and morphing states at bottom left. morphSurface and liquid share the optical model.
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
			Reflect:            cur,
		})
		ui.Box().Style(style.Position(style.Absolute), style.Left(24), style.Bottom(10)).Children(func() {
			kitBadge(m.LabOpticsMorphBadge(fmt.Sprintf("%.0f", o.morphScrub*100)), toneGlass)
		})
	})

	// Morph continuity slider.
	ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Margin(4, 0, 0, 0)).Children(func() {
		ui.Text(m.LabOpticsMorphScrub()).Style(style.FontSize(fontSmall), style.FontWeight(500), style.SingleLine(true))
		slider(&o.morphScrub, 0, 1, ui.SliderOptions{Step: 0.01}).Label(m.LabOpticsMorphScrub()).Style(style.Width(260))
		ui.Textf("%.0f%%", o.morphScrub*100).Style(style.FontSize(fontSmall), style.TextColor(tk.InkMuted), style.FontFeatures("tnum"), style.Width(44))
	})
}

// opticsNeonReferenceStage places baseline refraction-only glass beside a capsule with ambient reflection on a dark charcoal canvas,
// showing how external colors light up the edges.
func (l *labState) opticsNeonReferenceStage() {
	c := ui.Current()
	m := locales.In(c.Locale())
	o := &l.optics
	darkCanvas := style.RGB(28, 30, 36)
	ui.Themed(darkTheme).Key("optics-neon-theme").Children(func() {
		ui.Row().Style(style.Wrap(true), style.Gap(14)).Children(func() {
			// The left stage shows baseline glass with refraction but no ambient reflection overlay.
			inOpt := glassReflectParams{}
			ui.Box().Key("optics-neon-internal").Style(style.Grow(1), style.Basis(420), style.Height(220), style.Radius(radiusLG), style.Background(darkCanvas), style.Overflow(style.Clip)).Children(func() {
				// Two rows of saturated capsules pass beneath the cards.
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
					ui.Box().Style(style.Position(style.Absolute), style.Left(p.x), style.Top(56), style.Radius(23), style.Background(p.col)).Style(style.Width(p.w), style.Height(46))
				}
				for _, p := range row2 {
					ui.Box().Style(style.Position(style.Absolute), style.Left(p.x), style.Top(114), style.Radius(23), style.Background(p.col)).Style(style.Width(p.w), style.Height(46))
				}
				// Two rounded glass cards overlay the colorful capsules.
				ui.Column().Key("optics-neon-card1").Style(style.Position(style.Absolute), style.Left(44), style.Top(30), style.Padding(16), style.Gap(4), style.Radius(24), style.Background(style.Transparent)).Style(style.Width(152), style.Height(160)).
					Material(liquid{reflect: &inOpt}).Children(func() {
					ui.Text("Sukimi").Style(style.FontSize(fontSmall), style.FontWeight(600), style.TextColor(style.RGB(245, 245, 247)))
					ui.Text("16°").Style(style.FontSize(fontPage), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)))
					ui.Spacer()
					ui.Text("Snell · Original").Style(style.FontSize(fontSmall), style.TextColor(style.RGB(235, 235, 242)))
				})
				ui.Column().Key("optics-neon-card2").Style(style.Position(style.Absolute), style.Left(212), style.Top(30), style.Padding(16), style.Gap(6), style.Radius(24), style.Background(style.Transparent)).Style(style.Width(196), style.Height(160)).
					Material(liquid{reflect: &inOpt}).Children(func() {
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

			// The right stage always uses the dark optics slot. Gaps above and below isolate external highlights from the green, coral, cyan, and purple capsule lights.
			extOpt := *o.current(true)
			extOpt.On = true
			ui.Box().Key("optics-neon-external").Style(style.Grow(1), style.Basis(360), style.Height(220), style.Radius(radiusLG), style.Background(darkCanvas), style.Overflow(style.Clip)).Children(func() {
				// Top-row lights sit 12 DIP above and outside the glass capsule.
				ui.Box().Style(style.Position(style.Absolute), style.Left(14), style.Top(10), style.Radius(24), style.Background(style.RGB(62, 246, 134))).Style(style.Width(136), style.Height(48))
				ui.Box().Style(style.Position(style.Absolute), style.Left(166), style.Top(10), style.Radius(24), style.Background(style.RGB(252, 100, 82))).Style(style.Width(172), style.Height(48))
				ui.Box().Style(style.Position(style.Absolute), style.Left(352), style.Top(10), style.Radius(24), style.Background(style.RGB(84, 240, 248))).Style(style.Width(90), style.Height(48))
				// Bottom-row lights sit 14 DIP below and outside the glass capsule.
				ui.Box().Style(style.Position(style.Absolute), style.Left(18), style.Top(162), style.Radius(24), style.Background(style.RGB(44, 238, 244))).Style(style.Width(148), style.Height(48))
				ui.Box().Style(style.Position(style.Absolute), style.Left(182), style.Top(162), style.Radius(24), style.Background(style.RGB(142, 132, 252))).Style(style.Width(176), style.Height(48))
				// The center capsule overlays plain charcoal. Only wide external blur from adjacent lights colors its top and bottom edges.
				ui.Column().Key("optics-neon-pill").Style(style.Position(style.Absolute), style.Left(78), style.Top(70), style.Radius(39), style.Align(style.Center), style.Justify(style.Center), style.Gap(2), style.Background(style.Transparent)).Style(style.Width(210), style.Height(78)).
					Material(liquid{reflect: &extOpt}).Children(func() {
					ui.Text(m.LabOpticsNeonPillTitle()).Style(style.FontSize(fontTitle), style.FontWeight(style.Bold), style.TextColor(style.RGB(255, 255, 255)))
					ui.Text(m.LabOpticsNeonPillSub()).Style(style.FontSize(fontSmall), style.TextColor(style.RGB(220, 224, 234)))
				})
			})
		})
	})
}
