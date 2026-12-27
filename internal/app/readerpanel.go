package app

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	readerPanelW = 320
	readerPanelH = 590 // Fits the Reading tab with two-page options; longer tabs scroll.
	// What the smallest window leaves above the dock.
	readerPanelMinH = 390
	swatchD         = 34
)

// The reader's settings popup uses the same preferences as Reader Settings. Separate Reading, Image, and Controls into tabs instead of one long scroll.
// Keep the header and tabs fixed. On short windows, scroll the tab body without pushing the footer out.
func (a *app) readerSettingsBody() { a.readerSettingsBodyWithFocus(nil) }

func (a *app) readerSettingsBodyWithFocus(focusEnd *func(last bool) ui.Element) {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	var (
		firstEl  ui.Element
		tabLast  func() ui.Element
		footLast func() ui.Element
	)
	ui.Column().Style(
		style.Padding(panelPad-1), style.Gap(8),
		// The panel stands on the dock, so a changing height would move the tabs and the pressed control away from the pointer.
		// Keep one height, short of the window's top edge; the tab body takes what the footer leaves.
		style.Height(live(func() float32 { return min(readerPanelH, max(readerPanelMinH, r.viewH-dockFloor-8-edge)) })),
	).Children(func() {
		firstEl = a.readerPanelHead()
		a.readerScopeBar()
		capsuleTabsWith(&a.readerTab, capsuleTabsOpts{Size: sizeSM, Fill: true}, m.ReaderTabReading(), m.ReaderTabPicture(), m.ReaderTabControls()).
			Label(m.ReaderSettingsTabs()).Style(style.Margin(0, 0, 2, 0))
		ui.ScrollView().Style(
			style.Grow(1), style.MinHeight(0), barLane(0, panelPad-1),
		).Children(func() {
			ui.DynamicOn(live(func() int { return a.readerTab }), func(tab int) {
				ui.Column().Style(style.Gap(10)).Children(func() {
					switch tab {
					case 1:
						tabLast = a.readerPictureTab()
					case 2:
						tabLast = a.readerControlsTab()
					default:
						tabLast = a.readerReadingTab()
					}
				})
			})
		})
		footLast = a.readerScopeFoot()
	})
	if focusEnd != nil {
		*focusEnd = func(last bool) ui.Element {
			if !last {
				return firstEl
			}
			if footLast != nil {
				if el := footLast(); el.Valid() {
					return el
				}
			}
			if tabLast != nil {
				if el := tabLast(); el.Valid() {
					return el
				}
			}
			return firstEl
		}
	}
}

// readerPanelHead draws the title and the actions outside the tabs: hold to view the page, reload, save this page, and fullscreen.
func (a *app) readerPanelHead() ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	var peekBtn ui.Element
	ui.Row().Style(style.Height(32), style.Gap(2), style.Align(style.Center)).Children(func() {
		ui.Text(m.ReaderSettings()).Style(style.FontSize(fontTitle), style.FontWeight(700), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		// Holding (pointer or Space) only hides the panel. The press stays captured by this button, so releasing over the page never turns it.
		peek := m.ReaderPeekPage()
		peekBtn = kitIconButton(peek, iconEye, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Tooltip: joinDot(peek, m.ReaderPeekPageHint())}).
			// Space only holds a button that takes clicks, so give it a click that does nothing.
			Key("peek").OnPress(act1(func(down bool) { r.peek = down })).OnClick(func() {})
		ui.OnCleanup(func() { r.peek = false })
		ui.DynamicOn(live(func() bool { return r.reloading }), func(reloading bool) {
			label := m.ReaderReloadChapter()
			if reloading {
				label = m.ReaderReloading()
			}
			kitIconButton(label, iconRefresh, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Disabled: reloading, Tooltip: joinDot(label, m.ReaderReloadChapterHint())}).
				Key("reload").OnClick(act(a.reloadChapter))
		})
		ui.DynamicOn(live(func() bool { return len(r.spread()) > 1 }), func(isSpread bool) {
			label := m.ReaderSavePage()
			if isSpread {
				label = m.ReaderSaveSpread()
			}
			kitIconButton(label, iconDownloads, kitButtonOpts{Variant: btnGhost, Size: sizeSM}).Key("save").OnClick(act(a.savePage))
		})
		if a.shell.setFullScreen != nil {
			ui.DynamicOn(live(a.isFullScreen), func(fullOn bool) {
				label, shortcut, icon := m.ReaderFullScreen(), m.ReaderFullScreenShortcut(), iconZoom
				if fullOn {
					label, shortcut, icon = m.ReaderExitFullScreen(), m.ReaderExitFullScreenShortcut(), iconRestore
				}
				kitIconButton(label, icon, kitButtonOpts{Variant: btnGhost, Size: sizeSM, Tooltip: shortcut}).Key("full").OnClick(act(a.toggleFullScreen))
			})
		}
	})
	return peekBtn
}

// Reading controls mode and direction, page layout, per-work settings, and chapter bookmarks.
func (a *app) readerReadingTab() func() ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	// Values and the controls they reveal follow the scope being edited.
	shown := func() layout { return a.pc().layout() }
	var gapLast, fitLast func() ui.Element
	modes := []option{{"paged", m.ReaderPaged()}, {"strip", m.ReaderStrip()}}
	a.prefPick([]string{"strip"}, "reader-mode", m.SettingsReadingMode(), func() []option { return modes }, live(func() string {
		if shown().mode == "strip" {
			return "strip"
		}
		return "paged"
	}), func(v string) {
		if v == "strip" {
			a.setMode("strip")
		} else {
			a.setMode(shown().dir)
		}
	})
	ui.Show(live(func() bool { return shown().mode != "strip" }), func() {
		dirs := readerDirectionOptions(m)
		a.prefPick([]string{"dir"}, "reader-direction", m.ReaderPageDirection(), func() []option { return dirs }, live(func() string { return shown().dir }), a.setMode)
	})
	ui.Show(live(func() bool { return shown().mode == "strip" }), func() {
		label := m.ReaderStripWidth()
		panelLine(label, func() {
			ui.Row().Style(style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				slider(&r.stripWidth, stripMin, stripMax, ui.SliderOptions{Step: 5}).Label(label).Style(style.Width(150))
				ui.Text(live(func() string { return m.ReaderWidthPercent(int(math.Round(r.stripWidth))) })).
					Style(style.Width(40), style.TextAlign(style.End), style.FontSize(fontSmall),
						style.TextColor(func() style.Color { return kitTokens().InkSecondary }), style.FontFeatures("tnum"))
			})
		})
		gapLast = a.prefSwitch("gap", m.ReaderGap(), live(func() bool { return shown().gap }), a.setGap)
	}, func() {
		a.prefSwitch("double", m.ReaderDoublePage(), live(func() bool { return shown().twoUp }), a.setDouble)
		ui.Show(live(func() bool { return shown().twoUp }), func() {
			a.prefSwitch("offset", m.ReaderOffsetFirst(), live(func() bool { return a.pc().offsetFirst() }), a.setOffsetFirst)
			a.prefSwitch("stitch", m.ReaderStitchSpreads(), live(func() bool { return a.pc().ReaderStitch }), a.setStitch)
		})
		fits := readerFitOptions(m)
		fitLast = a.prefPick([]string{"fit"}, "reader-fit", m.ReaderFitGroup(), func() []option { return fits }, live(func() string { return shown().fit }), a.setFit)
		panelHint(m.ReaderFitHint(zoomKeyName()))
	})
	bookmarkLast := a.bookmarkChips()
	return func() ui.Element {
		if bookmarkLast != nil {
			if el := bookmarkLast(); el.Valid() {
				return el
			}
		}
		if shown().mode == "strip" {
			if gapLast != nil {
				return gapLast()
			}
		} else if fitLast != nil {
			return fitLast()
		}
		return ui.Element{}
	}
}

// Image adjusts rendering only: enhancement, crop and split, filters, and background.
func (a *app) readerPictureTab() func() ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	a.prefPick([]string{"enhance"}, "reader-enhance", m.ReaderEnhance(), func() []option {
		return readerEnhanceOptionsFor(m, a.upscaleInstalled(), a.pc().readerEnhance())
	}, live(func() string { return a.pc().readerEnhance() }), a.setEnhance)
	ui.Show(live(func() bool { return a.pc().readerEnhance() != enhanceOff }), func() {
		a.prefSwitch("sharpen", m.ReaderEnhanceSharpen(), live(func() bool { return a.pc().readerSharpen() }), a.setSharpen)
		ui.DynamicOn(live(func() string {
			if !isAIEnhance(a.pc().readerEnhance()) {
				return ""
			}
			return a.readerUpscaleStatus(m)
		}), func(status string) {
			if status != "" {
				panelHint(status)
			}
		})
		panelHint(m.ReaderEnhanceHint())
	})
	a.prefSwitch("crop", m.ReaderAutoCrop(), live(func() bool { return a.pc().ReaderCrop }), a.setCrop)
	a.prefSwitch("split", m.ReaderSplitWidePages(), live(func() bool { return a.pc().ReaderSplit }), a.setSplit)
	ui.DynamicOn(live(func() int {
		switch {
		case a.pc().layout().mode == "strip" && !a.pc().layout().gap && (a.pc().ReaderCrop || a.pc().ReaderSplit):
			return 1
		case a.pc().layout().mode != "strip" && a.pc().layout().twoUp && a.pc().ReaderSplit:
			return 2
		}
		return 0
	}), func(kind int) {
		switch kind {
		case 1:
			panelHint(m.ReaderSeamlessHint())
		case 2:
			panelHint(m.ReaderTwoPageSplitHint())
		}
	})
	panelGroup(m.ReaderFilters())
	a.filterControls()
	panelGroup(m.ReaderBackground())
	var lastSwatch ui.Element
	bgLast := a.prefLine([]string{"bg"}, "", func() func() ui.Element {
		active, last := a.bgSwatchesWithLast()
		lastSwatch = last
		return active
	})
	return func() ui.Element {
		if el := bgLast(); el.Valid() {
			// If the per-row restore button is mounted, bgLast returns it; otherwise prefer the rightmost swatch.
			if lastSwatch.Valid() && el != lastSwatch && a.readerScope != scopeWork {
				return lastSwatch
			}
			if a.readerScope == scopeWork && a.canPerWork() && a.prefsOverridden("bg") {
				return el
			}
			if lastSwatch.Valid() {
				return lastSwatch
			}
			return el
		}
		return lastSwatch
	}
}

// Controls covers click-to-turn areas, preload, auto-advance, keep-awake, and vertical touchpad turns in paged mode.
func (a *app) readerControlsTab() func() ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	if a.canPerWork() {
		panelHint(m.ReaderControlsGlobal())
	}
	taps := readerTapOptions(m)
	a.panelPick("reader-tap", m.ReaderTapZones(), func() []option { return taps }, live(func() string { return a.cfg.readerTap() }), a.setTapZones)
	ui.Show(live(func() bool { return a.cfg.readerTap() == "auto" }), func() {
		panelHint(m.ReaderTapHintAutomatic())
	})
	ui.Row().Style(style.MinHeight(36), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(live(func() string {
			if r.double() {
				return m.ReaderPreloadScreenCount()
			}
			return m.ReaderPreloadPages()
		})).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0))
		a.preloadStepper(live(func() bool { return r.double() }))
	})
	panelSwitch(m.ReaderAutoNext(), live(func() bool { return a.cfg.autoNext() }), a.setAutoNext)
	keepAwake := panelSwitch(m.ReaderKeepAwake(), live(func() bool { return a.cfg.keepAwake() }), a.setKeepAwake)
	var swipeEl, touchBarEl ui.Element
	ui.Show(live(func() bool { return r.mode != "strip" }), func() {
		swipeEl = panelSwitch(m.ReaderSwipeVertical(), live(func() bool { return a.cfg.swipeVertical() }), a.setSwipeVertical)
	})
	if a.shell.touchBar != nil {
		bars := readerTouchBarOptions(m)
		touchBarEl = a.panelPick("reader-touchbar", m.TouchBarSetting(), func() []option { return bars }, live(func() string { return a.cfg.readerTouchBar() }), a.setReaderTouchBar)
		ui.Show(live(func() bool { return a.cfg.readerTouchBar() == "shared" }), func() {
			panelHint(m.TouchBarSharedHint())
		})
	}
	return func() ui.Element {
		if touchBarEl.Valid() {
			return touchBarEl
		}
		if swipeEl.Valid() {
			return swipeEl
		}
		return keepAwake
	}
}

// Keep controls flush in the popup and remove the sidebar insets from group headings.
func panelGroup(title string) {
	navGroup(ui.Untrack(ui.Current().Theme), title).Style(style.Padding(8, 0, 0))
}

func panelHint(s string) {
	ui.Text(s).Style(style.FontSize(fontSmall), style.TextColor(func() style.Color { return kitTokens().InkSecondary }))
}

func panelLine(label string, control func()) {
	ui.Row().Style(style.MinHeight(36), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(fontBody), style.Grow(1), style.MinWidth(0))
		control()
	})
}

// Follow Settings: use a dropdown for a single choice, with its label aligned with switch rows.
func (a *app) panelPick(key, label string, getOpts func() []option, value func() string, set func(string)) ui.Element {
	var el ui.Element
	panelLine(label, func() {
		el = a.pickButtonAtLive(key, label, func() string {
			opts := getOpts()
			return opts[pick(opts, value())].label
		}, nil, style.AnchorTopEnd, func() []menuChoice {
			opts := getOpts()
			cur := pick(opts, value())
			items := make([]menuChoice, len(opts))
			for i, o := range opts {
				o := o
				items[i] = menuChoice{label: o.label, checkable: true, on: i == cur, do: func() { set(o.value) }}
			}
			return items
		})
	})
	return el
}

func (a *app) bgSwatchesWithLast() (func() ui.Element, ui.Element) {
	c := ui.Current()
	m := locales.In(c.Locale())
	type swatch struct {
		value string
		el    ui.Element
	}
	var swatches []swatch
	row := ui.Row().Style(style.Gap(10)).Children(func() {
		for _, o := range readerBgOptions(m) {
			o := o
			on := live(func() bool { return a.pc().readerBg() == o.value })
			b := ui.ButtonBase().Key("背景-"+o.value).Label(m.ReaderBackgroundSwatch(o.label)).Tooltip(o.label).Checked(on).
				Style(
					style.Width(swatchD), style.Height(swatchD), style.Radius(swatchD/2),
					style.Background(func() style.Color { return readerBackground(c.Theme(), o.value) }),
					style.BorderWidth(2),
					style.BorderColor(func() style.Color {
						if on() {
							return c.Theme().Text
						}
						return c.Theme().Border
					}),
				).OnClick(act(func() { a.setReaderBg(o.value) }))
			swatches = append(swatches, swatch{value: o.value, el: b})
		}
	})
	var last ui.Element
	if len(swatches) > 0 {
		last = swatches[len(swatches)-1].el
	}
	return func() ui.Element {
		cur := a.pc().readerBg()
		for _, sw := range swatches {
			if sw.value == cur && sw.el.Valid() {
				return sw.el
			}
		}
		if len(swatches) > 0 && swatches[0].el.Valid() {
			return swatches[0].el
		}
		return row
	}, last
}

// Preload uses the same 1–10 stepper in both surfaces. With double pages, count spreads and adjust the accessible labels.
func (a *app) preloadStepper(double func() bool) {
	c := ui.Current()
	m := locales.In(c.Locale())
	ui.Row().Style(
		style.Height(32), style.Padding(2), style.Radius(16), style.Gap(2), style.Align(style.Center),
		style.Background(func() style.Color { return fillColor(c.Theme()) }),
	).Children(func() {
		step := func(key string, label func() string, glyph string, delta int, can func() bool) {
			ui.ButtonBase().Key(key).Label(label).Disabled(func() bool { return !can() }).Style(
				style.Width(28), style.Height(28), style.Radius(14),
				style.Align(style.Center), style.Justify(style.Center),
				style.Hover(style.Background(rowHover)),
				style.Disabled(style.Opacity(0.4)),
			).OnClick(act(func() { a.setPreload(a.cfg.readerPreload() + delta) })).Children(func() {
				ui.Text(glyph).Style(style.FontSize(fontBody), style.FontWeight(600))
			})
		}
		step("preload-dec", live(func() string {
			if double() {
				return m.ReaderDecreasePreloadScreen()
			}
			return m.ReaderDecreasePreload()
		}), "−", -1, live(func() bool { return a.cfg.readerPreload() > preloadMin }))
		var roll digitRoll
		ui.DynamicOn(live(a.cfg.readerPreload), func(n int) {
			rollingText(&roll, strconv.Itoa(n), style.Of(style.FontSize(fontBody), style.FontWeight(700)), rollOpts{Centered: true, Fixed: true}).
				Style(style.Width(24), style.TextAlign(style.Center))
		})
		step("preload-inc", live(func() string {
			if double() {
				return m.ReaderIncreasePreloadScreen()
			}
			return m.ReaderIncreasePreload()
		}), "+", 1, live(func() bool { return a.cfg.readerPreload() < preloadMax }))
	})
}

func (a *app) bookmarkChips() func() ui.Element {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	panelGroup(m.ReaderBookmarks())
	type chipState struct {
		ch       step
		num      int
		rev      uint64
		trusted  bool
		unknown  bool
		markCnt  int
		total    int
		pagesLen int
	}
	var lastChip ui.Element
	ui.DynamicOn(live(func() chipState {
		p := r.pages[r.index]
		s := r.stepOf(p)
		return chipState{
			ch:       s,
			num:      p.num,
			rev:      a.bookmarks.revision,
			trusted:  a.pageMarksWritable(s.d),
			unknown:  s.d.pageMarksUnknown,
			markCnt:  len(s.chapter().pageMarks),
			total:    p.total,
			pagesLen: len(r.pages),
		}
	}), func(st chipState) {
		lastChip = ui.Element{}
		marks := st.ch.chapter().pageMarks
		if len(marks) == 0 {
			if st.trusted {
				panelHint(m.ReaderBookmarkHint())
			} else {
				panelHint(a.untrustedPageMarks(m, st.ch.d))
			}
			return
		}
		lo := slices.IndexFunc(r.pages, func(q page) bool { return r.stepOf(q) == st.ch })
		ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
			for _, n := range marks {
				if n >= st.total {
					continue
				}
				n := n
				label := m.ReaderPage(n + 1)
				lastChip = glassButton(ui.ButtonBase().Key(label).Label(m.ReaderJumpToBookmark(n+1)).Style(style.Height(32), style.Padding(0, 14), style.Radius(16)), ui.Untrack(c.Theme), n == st.num).
					OnClick(act(func() { a.show(lo + n) })).
					Children(func() { ui.Text(label).Style(style.FontSize(fontBody), style.SingleLine(true)) })
			}
		})
	})
	return func() ui.Element { return lastChip }
}

func panelSwitch(label string, on func() bool, set func(bool)) ui.Element {
	var el ui.Element
	panelLine(label, func() {
		el = toggle(on, set).Label(label)
	})
	return el
}

func commitSlider(label string, v *float64, lo, hi float64, preview, commit func()) ui.Element {
	dragging, dirty := false, false
	sl := slider(v, lo, hi, ui.SliderOptions{Step: 5}).Label(label)
	finish := func() {
		dragging = false
		if dirty {
			dirty = false
			act(commit)()
		}
	}
	ui.OnCleanup(finish)
	sl.OnPointer(func(e ui.PointerEvent) {
		switch e.Kind {
		case ui.PointerPress:
			dragging = e.Button == 0
		case ui.PointerRelease, ui.PointerCancel:
			finish()
		}
	})
	sl.OnChange(act(func() {
		if !dragging {
			commit() // Keyboard and accessibility actions have no pointer-release event.
			return
		}
		dirty = true
		if preview != nil {
			preview()
		}
	}))
	return sl
}

func percentReadout(v *float64) ui.Element {
	return ui.Text(live(func() string { return fmt.Sprintf("%d%%", int(*v)) })).
		Style(style.Width(40), style.TextAlign(style.End), style.FontSize(fontSmall), style.NoShrink(true),
			style.TextColor(func() style.Color { return kitTokens().InkSecondary }), style.FontFeatures("tnum"))
}

// Filter percentage slider used in Settings.
func percentSlider(label string, v *float64, lo, hi float64, preview, commit func()) ui.Element {
	var sl ui.Element
	ui.Row().Key(label).Style(style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		sl = commitSlider(label, v, lo, hi, preview, commit).Style(style.Width(150))
		percentReadout(v)
	})
	return sl
}

func (a *app) filterControls() {
	c := ui.Current()
	r, m := a.reader, locales.In(c.Locale())
	preview := func() { a.previewFilters(int(r.bright), int(r.warm)) }
	set := func() {
		if a.reader == r {
			cf := a.pc()
			a.setFilters(int(r.bright), int(r.warm), cf.ReaderGray, cf.ReaderInvert)
		}
	}
	row := func(name, label string, v *float64, lo, hi float64) {
		a.prefSliderLine([]string{name}, label, func() {
			percentReadout(v)
		}, func() ui.Element {
			return commitSlider(label, v, lo, hi, preview, set).Key(label).Style(style.Grow(1), style.MinWidth(0))
		})
	}
	row("bright", m.ReaderBrightness(), &r.bright, 30, 100)
	row("warm", m.ReaderWarmth(), &r.warm, 0, 60)
	a.prefSwitch("gray", m.ReaderGrayscale(), live(func() bool { return a.pc().ReaderGray }), func(v bool) {
		cf := a.pc()
		a.setFilters(cf.bright(), cf.ReaderWarm, v, cf.ReaderInvert)
	})
	a.prefSwitch("invert", m.ReaderInvert(), live(func() bool { return a.pc().ReaderInvert }), func(v bool) {
		cf := a.pc()
		a.setFilters(cf.bright(), cf.ReaderWarm, cf.ReaderGray, v)
	})
	ui.Show(live(func() bool { return a.pc().look(false).filtered() }), func() {
		softButton(m.ReaderResetFilters()).OnClick(act(func() {
			r.bright, r.warm = 100, 0
			a.setFilters(100, 0, false, false)
		}))
	})
}
