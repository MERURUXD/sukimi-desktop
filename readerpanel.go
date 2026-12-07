package main

import (
	"math"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

const (
	readerPanelW = 320
	swatchD      = 34
)

// 阅读器里「阅读设置」弹层：改动和设置页「阅读」是同一份偏好。
func (a *app) readerSettingsBody(c *ui.Context) {
	r, m := a.reader, locales.In(c.Locale())
	strip := r.mode == "strip"
	// 窗口矮时面板里滚动，不顶出底栏
	ui.Scroll(c).MaxHeight(max(200, r.viewH-160)).Children(func() {
		ui.Column(c).Padding(panelPad - 1).Gap(10).Children(func() {
			ui.Text(c, m.ReaderSettings()).FontSize(fontTitle).FontWeight(700)
			ui.Row(c).Wrap().Gap(8).Children(func() {
				full, shortcut := m.ReaderFullScreen(), m.ReaderFullScreenShortcut()
				if a.readerFull {
					full, shortcut = m.ReaderExitFullScreen(), m.ReaderExitFullScreenShortcut()
				}
				if a.shell.setFullScreen != nil {
					softButton(c, full).Tooltip(shortcut).OnClick(a.toggleFullScreen)
				}
				reload := m.ReaderReloadChapter()
				if r.reloading {
					reload = m.ReaderReloading()
				}
				softButton(c, reload).Disabled(r.reloading).Tooltip(m.ReaderReloadChapterHint()).OnClick(a.reloadChapter)
				save := m.ReaderSavePage()
				if len(r.spread()) > 1 {
					save = m.ReaderSaveSpread()
				}
				softButton(c, save).OnClick(a.savePage)
			})
			if r.topNarrow {
				// 顶栏收起的切换按钮挪到这里
				modes := []option{{"paged", m.ReaderPaged()}, {"strip", m.ReaderStrip()}}
				mode := "paged"
				if strip {
					mode = "strip"
				}
				a.panelPick(c, "reader-mode", m.SettingsReadingMode(), modes, mode, func(v string) {
					if v == "strip" {
						a.setMode("strip")
					} else {
						a.setMode(r.dir)
					}
				})
				if !strip {
					a.panelPick(c, "reader-direction", m.ReaderPageDirection(), readerDirectionOptions(m), r.dir, a.setMode)
				}
			}
			if strip {
				panelGroup(c, m.ReaderStrip())
				ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
					slider(c.Key("长条宽度"), &r.stripWidth, stripMin, stripMax).Step(5).Label(m.ReaderStripWidth()).Grow(1)
					ui.Text(c, m.ReaderWidthPercent(int(math.Round(r.stripWidth)))).FontSize(fontSmall).TextColor(c.Theme().TextMuted).FontFeatures("tnum")
				})
				panelSwitch(c, m.ReaderGap(), r.gap, a.setGap)
			} else {
				panelGroup(c, m.ReaderLayout())
				panelSwitch(c, m.ReaderDoublePage(), r.twoUp, a.setDouble)
				if r.twoUp {
					panelSwitch(c, m.ReaderOffsetFirst(), a.cfg.offsetFirst(), a.setOffsetFirst)
				}
				a.panelPick(c, "reader-fit", m.ReaderFitGroup(), readerFitOptions(m), r.fit, a.setFit)
				panelHint(c, m.ReaderFitHint(zoomKeyName()))
			}

			if a.conn != nil {
				panelGroup(c, m.ReaderRememberLayoutGroup())
				panelSwitch(c, m.ReaderRememberLayout(), a.cfg.rememberLayout(), a.setRemember)
				if a.cfg.rememberLayout() {
					panelSwitch(c, m.ReaderThisDeviceOnly(), a.cfg.ReaderPerDevice, a.setPerDevice)
					if a.cfg.ReaderPerDevice {
						panelHint(c, m.ReaderRememberLayoutPerDeviceHint())
					} else {
						panelHint(c, m.ReaderRememberLayoutHint())
					}
				} else {
					panelHint(c, m.ReaderRememberLayoutOffHint())
				}
			}

			panelGroup(c, m.ReaderPageProcessing())
			enhanceMode := a.cfg.readerEnhance()
			a.panelPick(c, "reader-enhance", m.ReaderEnhance(), readerEnhanceOptionsFor(m, a.upscaleInstalled(), enhanceMode), enhanceMode, a.setEnhance)
			if enhanceMode != enhanceOff {
				panelSwitch(c, m.ReaderEnhanceSharpen(), a.cfg.readerSharpen(), a.setSharpen)
				if isAIEnhance(enhanceMode) {
					if status := a.readerUpscaleStatus(m); status != "" {
						panelHint(c, status)
					}
				}
				panelHint(c, m.ReaderEnhanceHint())
			}
			panelSwitch(c, m.ReaderAutoCrop(), a.cfg.ReaderCrop, a.setCrop)
			panelSwitch(c, m.ReaderSplitWidePages(), a.cfg.ReaderSplit, a.setSplit)
			switch {
			case strip && !r.gap && (a.cfg.ReaderCrop || a.cfg.ReaderSplit):
				panelHint(c, m.ReaderSeamlessHint())
			case !strip && r.twoUp && a.cfg.ReaderSplit:
				panelHint(c, m.ReaderTwoPageSplitHint())
			}
			a.filterControls(c)

			panelGroup(c, m.ReaderBackground())
			a.bgSwatches(c)

			panelGroup(c, m.ReaderPagingAndLoading())
			a.panelPick(c, "reader-tap", m.ReaderTapZones(), readerTapOptions(m), a.cfg.readerTap(), a.setTapZones)
			if a.cfg.readerTap() == "auto" {
				panelHint(c, m.ReaderTapHintAutomatic())
			}
			preload := m.ReaderPreloadPages()
			if r.double() {
				preload = m.ReaderPreloadScreenCount()
			}
			panelLine(c, preload, func() { a.preloadStepper(c, r.double()) })
			panelSwitch(c, m.ReaderAutoNext(), a.cfg.autoNext(), a.setAutoNext)
			panelSwitch(c, m.ReaderKeepAwake(), a.cfg.keepAwake(), a.setKeepAwake)

			if a.conn != nil {
				a.bookmarkChips(c)
			}

		})
	})
}

// 面板里的控件不缩进，分组标题去掉侧栏用的左右内边距
func panelGroup(c *ui.Context, title string) {
	navGroup(c, c.Theme(), title).Padding(8, 0, 0)
}

func panelHint(c *ui.Context, s string) {
	ui.Text(c, s).FontSize(fontSmall).TextColor(kitTokens(c).InkSecondary).Wrap()
}

func panelLine(c *ui.Context, label string, control func()) {
	ui.Row(c).MinHeight(36).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(fontBody).Grow(1).MinWidth(0)
		control()
	})
}

// 同设置页，几选一用下拉；名称在左，与开关行对齐。
func (a *app) panelPick(c *ui.Context, key, label string, opts []option, value string, set func(string)) {
	panelLine(c, label, func() {
		cur := pick(opts, value)
		items := make([]menuChoice, len(opts))
		for i, o := range opts {
			items[i] = menuChoice{label: o.label, on: i == cur, do: func() { set(o.value) }}
		}
		a.pickButton(c, key, label, opts[cur].label, false, items)
	})
}

func (a *app) bgSwatches(c *ui.Context) {
	t, m := c.Theme(), locales.In(c.Locale())
	cur := a.cfg.readerBg()
	ui.Row(c).Gap(10).Children(func() {
		for _, o := range readerBgOptions(m) {
			on := o.value == cur
			b := ui.ButtonBase(c.Key("背景-"+o.value)).Label(m.ReaderBackgroundSwatch(o.label)).Tooltip(o.label).Checked(on).
				Size(swatchD, swatchD).Radius(swatchD/2).Background(readerBackground(t, o.value)).
				Border(2, t.Border)
			if on {
				b.Border(2, t.Text)
			}
			b.OnClick(func() { a.setReaderBg(o.value) })
		}
	})
}

// 预加载是 1 到 10 的整数，阅读面板和设置页都用步进器调；double 时按屏计，按钮读法跟着换。
func (a *app) preloadStepper(c *ui.Context, double bool) {
	n, m := a.cfg.readerPreload(), locales.In(c.Locale())
	ui.Row(c).Height(32).Padding(2).Radius(16).Gap(2).AlignItems(ui.Center).Background(fillColor(c.Theme())).Children(func() {
		step := func(label, glyph string, to int, ok bool) {
			b := ui.ButtonBase(c.Key(label)).Label(label).Size(28, 28).Radius(14).Center().Disabled(!ok)
			switch {
			case !ok:
				b.Opacity(0.4)
			case b.Hovered():
				b.Background(rowHover)
			}
			b.OnClick(func() { a.setPreload(to) }).Children(func() {
				ui.Text(c, glyph).FontSize(fontBody).FontWeight(600)
			})
		}
		less, more := m.ReaderDecreasePreload(), m.ReaderIncreasePreload()
		if double {
			less, more = m.ReaderDecreasePreloadScreen(), m.ReaderIncreasePreloadScreen()
		}
		step(less, "−", n-1, n > preloadMin)
		ui.Textf(c, "%d", n).Width(24).TextAlign(ui.Center).FontSize(fontBody).FontWeight(700).FontFeatures("tnum")
		step(more, "+", n+1, n < preloadMax)
	})
}

func (a *app) bookmarkChips(c *ui.Context) {
	r, m := a.reader, locales.In(c.Locale())
	p := r.pages[r.index]
	marks := r.d.chapters[p.ch].pageMarks
	panelGroup(c, m.ReaderBookmarks())
	if len(marks) == 0 {
		if r.d.pageMarksTrusted() {
			panelHint(c, m.ReaderBookmarkHint())
		} else {
			panelHint(c, untrustedPageMarks(m, r.d))
		}
		return
	}
	lo := slices.IndexFunc(r.pages, func(q page) bool { return q.ch == p.ch })
	ui.Row(c).Wrap().Gap(6).Children(func() {
		for _, n := range marks {
			if n >= p.total {
				continue
			}
			label := m.ReaderPage(n + 1)
			glassButton(ui.ButtonBase(c.Key(label)).Label(m.ReaderJumpToBookmark(n+1)).Height(32).Padding(0, 14).Radius(16), c.Theme(), n == p.num).
				OnClick(func() { a.show(lo + n) }).
				Children(func() { ui.Text(c, label).FontSize(fontBody).SingleLine() })
		}
	})
}

func panelSwitch(c *ui.Context, label string, on bool, set func(bool)) {
	panelLine(c, label, func() {
		v := on
		if toggle(c.Key(label), &v).Label(label).Changed() {
			set(v)
		}
	})
}

// 滤镜滑条绑在阅读器上，松手前每一档都存一次、重做一遍窗口里的几页。
// 滤镜的百分比滑块，阅读器面板和设置页共用。
func percentSlider(c *ui.Context, label string, v *float64, lo, hi float64, changed func()) {
	ui.Row(c.Key(label)).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		slider(c.Key("slider"), v, lo, hi).Step(5).Label(label).Width(150).OnChange(changed)
		ui.Textf(c, "%d%%", int(*v)).Width(40).TextAlign(ui.End).FontSize(fontSmall).TextColor(kitTokens(c).InkSecondary).FontFeatures("tnum")
	})
}

func (a *app) filterControls(c *ui.Context) {
	r, m := a.reader, locales.In(c.Locale())
	cf := a.cfg
	set := func() { a.setFilters(int(r.bright), int(r.warm), cf.ReaderGray, cf.ReaderInvert) }
	slider := func(label string, v *float64, lo, hi float64) {
		panelLine(c, label, func() { percentSlider(c, label, v, lo, hi, set) })
	}
	slider(m.ReaderBrightness(), &r.bright, 30, 100)
	slider(m.ReaderWarmth(), &r.warm, 0, 60)
	panelSwitch(c, m.ReaderGrayscale(), cf.ReaderGray, func(v bool) { a.setFilters(cf.bright(), cf.ReaderWarm, v, cf.ReaderInvert) })
	panelSwitch(c, m.ReaderInvert(), cf.ReaderInvert, func(v bool) { a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, v) })
	if cf.look(false).filtered() {
		softButton(c, m.ReaderResetFilters()).OnClick(func() {
			r.bright, r.warm = 100, 0
			a.setFilters(100, 0, false, false)
		})
	}
}
