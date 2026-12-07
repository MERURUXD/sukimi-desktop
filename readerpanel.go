package main

import (
	"math"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	readerPanelW = 320
	swatchD      = 34
)

// 阅读器里「阅读设置」弹层：改动和设置页「阅读」是同一份偏好。
func (a *app) readerSettingsBody() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	strip := r.mode == "strip"
	// 窗口矮时面板里滚动，不顶出底栏
	// TODO(mygo 1.0): .MaxHeight(max(200, r.viewH-160)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.ScrollView().Style(style.MaxHeight(max(200, r.viewH-160))).Children(func() {
		ui.Column().Style(style.Padding(panelPad-1), style.Gap(10)).Children(func() {
			ui.Text(m.ReaderSettings()).Style(style.FontSize(fontTitle), style.FontWeight(700))
			ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
				full, shortcut := m.ReaderFullScreen(), m.ReaderFullScreenShortcut()
				if a.readerFull {
					full, shortcut = m.ReaderExitFullScreen(), m.ReaderExitFullScreenShortcut()
				}
				if a.shell.setFullScreen != nil {
					softButton(full).Tooltip(shortcut).OnClick(a.toggleFullScreen)
				}
				reload := m.ReaderReloadChapter()
				if r.reloading {
					reload = m.ReaderReloading()
				}
				softButton(reload).Disabled(r.reloading).Tooltip(m.ReaderReloadChapterHint()).OnClick(a.reloadChapter)
				save := m.ReaderSavePage()
				if len(r.spread()) > 1 {
					save = m.ReaderSaveSpread()
				}
				softButton(save).OnClick(a.savePage)
			})
			if r.topNarrow {
				// 顶栏收起的切换按钮挪到这里
				modes := []option{{"paged", m.ReaderPaged()}, {"strip", m.ReaderStrip()}}
				mode := "paged"
				if strip {
					mode = "strip"
				}
				a.panelPick("reader-mode", m.SettingsReadingMode(), modes, mode, func(v string) {
					if v == "strip" {
						a.setMode("strip")
					} else {
						a.setMode(r.dir)
					}
				})
				if !strip {
					a.panelPick("reader-direction", m.ReaderPageDirection(), readerDirectionOptions(m), r.dir, a.setMode)
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if strip {
				panelGroup(m.ReaderStrip())
				ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
					slider(&r.stripWidth, stripMin, stripMax).Step(5).Label(m.ReaderStripWidth()).Style(style.Grow(1))
					ui.Text(m.ReaderWidthPercent(int(math.Round(r.stripWidth)))).Style(style.FontSize(fontSmall), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
				})
				panelSwitch(m.ReaderGap(), r.gap, a.setGap)
			} else {
				panelGroup(m.ReaderLayout())
				panelSwitch(m.ReaderDoublePage(), r.twoUp, a.setDouble)
				if r.twoUp {
					panelSwitch(m.ReaderOffsetFirst(), a.cfg.offsetFirst(), a.setOffsetFirst)
				}
				a.panelPick("reader-fit", m.ReaderFitGroup(), readerFitOptions(m), r.fit, a.setFit)
				panelHint(m.ReaderFitHint(zoomKeyName()))
			}

			if a.conn != nil {
				panelGroup(m.ReaderRememberLayoutGroup())
				panelSwitch(m.ReaderRememberLayout(), a.cfg.rememberLayout(), a.setRemember)
				if a.cfg.rememberLayout() {
					panelSwitch(m.ReaderThisDeviceOnly(), a.cfg.ReaderPerDevice, a.setPerDevice)
					if a.cfg.ReaderPerDevice {
						panelHint(m.ReaderRememberLayoutPerDeviceHint())
					} else {
						panelHint(m.ReaderRememberLayoutHint())
					}
				} else {
					panelHint(m.ReaderRememberLayoutOffHint())
				}
			}

			panelGroup(m.ReaderPageProcessing())
			enhanceMode := a.cfg.readerEnhance()
			a.panelPick("reader-enhance", m.ReaderEnhance(), readerEnhanceOptionsFor(m, a.upscaleInstalled(), enhanceMode), enhanceMode, a.setEnhance)
			if enhanceMode != enhanceOff {
				panelSwitch(m.ReaderEnhanceSharpen(), a.cfg.readerSharpen(), a.setSharpen)
				if isAIEnhance(enhanceMode) {
					if status := a.readerUpscaleStatus(m); status != "" {
						panelHint(status)
					}
				}
				panelHint(m.ReaderEnhanceHint())
			}
			panelSwitch(m.ReaderAutoCrop(), a.cfg.ReaderCrop, a.setCrop)
			panelSwitch(m.ReaderSplitWidePages(), a.cfg.ReaderSplit, a.setSplit)
			switch {
			case strip && !r.gap && (a.cfg.ReaderCrop || a.cfg.ReaderSplit):
				panelHint(m.ReaderSeamlessHint())
			case !strip && r.twoUp && a.cfg.ReaderSplit:
				panelHint(m.ReaderTwoPageSplitHint())
			}
			a.filterControls()

			panelGroup(m.ReaderBackground())
			a.bgSwatches()

			panelGroup(m.ReaderPagingAndLoading())
			a.panelPick("reader-tap", m.ReaderTapZones(), readerTapOptions(m), a.cfg.readerTap(), a.setTapZones)
			if a.cfg.readerTap() == "auto" {
				panelHint(m.ReaderTapHintAutomatic())
			}
			preload := m.ReaderPreloadPages()
			if r.double() {
				preload = m.ReaderPreloadScreenCount()
			}
			panelLine(preload, func() { a.preloadStepper(r.double()) })
			panelSwitch(m.ReaderAutoNext(), a.cfg.autoNext(), a.setAutoNext)
			panelSwitch(m.ReaderKeepAwake(), a.cfg.keepAwake(), a.setKeepAwake)

			if a.conn != nil {
				a.bookmarkChips()
			}

		})
	})
}

// 面板里的控件不缩进，分组标题去掉侧栏用的左右内边距
func panelGroup(title string) {
	c := ui.Current()
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	navGroup(c.Theme(), title).Padding(8, 0, 0)
}

func panelHint(s string) {
	// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary))
}

func panelLine(label string, control func()) {
	ui.Row().Style(style.MinHeight(36), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0))
		control()
	})
}

// 同设置页，几选一用下拉；名称在左，与开关行对齐。
func (a *app) panelPick(key, label string, opts []option, value string, set func(string)) {
	panelLine(label, func() {
		cur := pick(opts, value)
		items := make([]menuChoice, len(opts))
		for i, o := range opts {
			items[i] = menuChoice{label: o.label, on: i == cur, do: func() { set(o.value) }}
		}
		a.pickButton(key, label, opts[cur].label, false, items)
	})
}

func (a *app) bgSwatches() {
	c := ui.Current()
	t, m := c.Theme(), locales.In(c.Locale())
	cur := a.cfg.readerBg()
	ui.Row().Style(style.Gap(10)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, o := range readerBgOptions(m) {
			on := o.value == cur
			// TODO(mygo 1.0): .Background(readerBackground(t, o.value)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			b := ui.ButtonBase().Key("背景-"+o.value).Label(m.ReaderBackgroundSwatch(o.label)).Tooltip(o.label).Checked(on).
				Size(swatchD, swatchD).Style(style.Radius(swatchD/2), style.Background(readerBackground(t, o.value)), style.BorderWidth(2), style.BorderColor(style.Palette.
				Border))
			if on {
				// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
				b.Border(2, style.Palette.Text)
			}
			b.OnClick(func() { a.setReaderBg(o.value) })
		}
	})
}

// 预加载是 1 到 10 的整数，阅读面板和设置页都用步进器调；double 时按屏计，按钮读法跟着换。
func (a *app) preloadStepper(double bool) {
	c := ui.Current()
	n, m := a.cfg.readerPreload(), locales.In(c.Locale())
	// TODO(mygo 1.0): .Background(fillColor(c.Theme())) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Height(32), style.Padding(2), style.Radius(16), style.Gap(2), style.Align(style.Center), style.Background(fillColor(c.Theme()))).Children(func() {
		step := func(label, glyph string, to int, ok bool) {
			b := ui.ButtonBase().Key(label).Label(label).Size(28, 28).Style(style.Radius(14), style.Align(style.Center), style.Justify(style.Center)).Disabled(!ok)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case !ok:
				// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
				b.Style(ui.LiveOpacity(0.4))
			case b.Hovered():
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(rowHover)
			}
			b.OnClick(func() { a.setPreload(to) }).Children(func() {
				ui.Text(glyph).Style(style.FontSize(fontBody), style.FontWeight(600))
			})
		}
		less, more := m.ReaderDecreasePreload(), m.ReaderIncreasePreload()
		if double {
			less, more = m.ReaderDecreasePreloadScreen(), m.ReaderIncreasePreloadScreen()
		}
		step(less, "−", n-1, n > preloadMin)
		ui.Textf("%d", n).Style(style.Width(24), style.TextAlign(style.Center), style.FontSize(fontBody), style.FontWeight(700), style.FontFeatures("tnum"))
		step(more, "+", n+1, n < preloadMax)
	})
}

func (a *app) bookmarkChips() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	p := r.pages[r.index]
	marks := r.d.chapters[p.ch].pageMarks
	panelGroup(m.ReaderBookmarks())
	if len(marks) == 0 {
		if r.d.pageMarksTrusted() {
			panelHint(m.ReaderBookmarkHint())
		} else {
			panelHint(untrustedPageMarks(m, r.d))
		}
		return
	}
	lo := slices.IndexFunc(r.pages, func(q page) bool { return q.ch == p.ch })
	ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, n := range marks {
			if n >= p.total {
				continue
			}
			label := m.ReaderPage(n + 1)
			glassButton(ui.ButtonBase().Key(label).Label(m.ReaderJumpToBookmark(n+1)).Style(style.Height(32), style.Padding(0, 14), style.Radius(16)), c.Theme(), n == p.num).
				OnClick(func() { a.show(lo + n) }).
				Children(func() { ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true)) })
		}
	})
}

func panelSwitch(label string, on bool, set func(bool)) {
	panelLine(label, func() {
		v := on
		// TODO(mygo 1.0): toggle no longer takes a context: give the key to the element it makes with .Key
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if toggle(&v).Label(label).Changed() {
			set(v)
		}
	})
}

// 滤镜滑条绑在阅读器上，松手前每一档都存一次、重做一遍窗口里的几页。
// 滤镜的百分比滑块，阅读器面板和设置页共用。
func percentSlider(label string, v *float64, lo, hi float64, changed func()) {
	ui.Row().Key(label).Style(style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		// TODO(mygo 1.0): slider no longer takes a context: give the key to the element it makes with .Key
		slider(v, lo, hi).Step(5).Label(label).Style(style.Width(150)).OnChange(changed)
		// TODO(mygo 1.0): .TextColor(kitTokens().InkSecondary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("%d%%", int(*v)).Style(style.Width(40), style.TextAlign(style.End), style.FontSize(fontSmall), style.TextColor(kitTokens().InkSecondary), style.FontFeatures("tnum"))
	})
}

func (a *app) filterControls() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	cf := a.cfg
	set := func() { a.setFilters(int(r.bright), int(r.warm), cf.ReaderGray, cf.ReaderInvert) }
	slider := func(label string, v *float64, lo, hi float64) {
		panelLine(label, func() { percentSlider(label, v, lo, hi, set) })
	}
	slider(m.ReaderBrightness(), &r.bright, 30, 100)
	slider(m.ReaderWarmth(), &r.warm, 0, 60)
	panelSwitch(m.ReaderGrayscale(), cf.ReaderGray, func(v bool) { a.setFilters(cf.bright(), cf.ReaderWarm, v, cf.ReaderInvert) })
	panelSwitch(m.ReaderInvert(), cf.ReaderInvert, func(v bool) { a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, v) })
	if cf.look(false).filtered() {
		softButton(m.ReaderResetFilters()).OnClick(func() {
			r.bright, r.warm = 100, 0
			a.setFilters(100, 0, false, false)
		})
	}
}
