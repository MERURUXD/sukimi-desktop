package app

import (
	"io"
	"reflect"
	"slices"

	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// touchBarHost 是主窗口上的 Touch Bar 控制台；没有 Touch Bar 的电脑上 shell.touchBar 为 nil。
// attach 挂上并返回推状态的函数和撤下用的 Closer，onIntent 已在界面线程上、包好了 act。
type touchBarHost func(onIntent func(touchbar.Intent)) (show func(touchbar.State), sub io.Closer)

// 阅读时 Touch Bar 的三种用法，空值是默认的占用整条。
var readerTouchBars = []option{{value: "full"}, {value: "shared"}, {value: "off"}}

func readerTouchBarOptions(m locales.Messages) []option {
	return []option{
		{"full", m.TouchBarFull()},
		{"shared", m.TouchBarShared()},
		{"off", m.TouchBarOff()},
	}
}

func (c *config) readerTouchBar() string {
	return readerTouchBars[pick(readerTouchBars, c.ReaderTouchBar)].value
}

func (a *app) setReaderTouchBar(v string) {
	if v == "full" {
		v = ""
	}
	a.cfg.ReaderTouchBar = v
	a.saveConfig()
	a.syncTouchBar()
}

// touchBarLink 是挂着的控制台；show 每帧按需推一次完整状态。
type touchBarLink struct {
	show     func(touchbar.State)
	sub      io.Closer
	last     touchbar.State
	sent     bool
	browsing bool
	browse   *browseBar
	path     []barPanel
	revision int
}

// 浏览与阅读独立设置。切换时撤销旧订阅，已经排队的回调不能操作新控制台。
func (a *app) syncTouchBar() {
	browsing := a.screen == screenMain
	want := a.shell.touchBar != nil && (browsing && a.cfg.BrowseTouchBar != "off" || a.screen == screenReader && a.reader != nil && a.cfg.readerTouchBar() != "off")
	if old := a.touchBar; old != nil && (!want || old.browsing != browsing) {
		a.touchBar = nil
		old.sub.Close()
		if a.barPreview != nil {
			a.barPreview.Set("")
		}
		a.barChapterID = 0
		if r := a.reader; r != nil && r.previewing {
			a.syncLook()
		}
	}
	if !want {
		return
	}
	if a.touchBar == nil {
		l := &touchBarLink{browsing: browsing}
		l.show, l.sub = a.shell.touchBar(func(in touchbar.Intent) {
			if a.touchBar != l {
				return
			}
			if l.browsing {
				a.browseIntent(l, in)
			} else {
				a.touchBarIntent(in)
			}
		})
		a.touchBar = l
	}
	if browsing {
		a.pushBrowseBar(a.touchBar)
	} else {
		a.pushTouchBar()
	}
}

// pushTouchBar 推送阅读器当前的状态，与上次一样时不推。
func (a *app) pushTouchBar() {
	l, r := a.touchBar, a.reader
	if l == nil || l.browsing || r == nil || len(r.pages) == 0 {
		return
	}
	s := a.touchBarState(r)
	if l.sent && reflect.DeepEqual(s, l.last) {
		return
	}
	l.last, l.sent = s, true
	l.show(s)
}

func (a *app) touchBarState(r *reader) touchbar.State {
	m := a.messages()
	cf := a.cfg
	sp := r.spread()
	first, last := r.pages[sp[0]], r.pages[sp[len(sp)-1]]
	here := r.stepOf(first)
	lo := slices.IndexFunc(r.pages, func(q page) bool { return q.step == first.step })
	loaded := make([]bool, first.total)
	for n := range loaded {
		if k := lo + n; k < len(r.pages) && r.pages[k].step == first.step {
			loaded[n] = r.pages[k].data != nil
		}
	}
	s := touchbar.State{
		Placement: touchbar.Full,
		// 换话菜单的搜索框一开就聚焦，让输入法候选显示；候选面板、完成界面开着时不能在它背后换页换话
		Suspended: r.pop == popChapters || r.ask != nil || r.end != nil,
		Chapter:   here.chapter().name,
		First:     first.num + 1,
		Last:      last.num + 1,
		Total:     first.total,
		Loaded:    loaded,
		CanPrev:   func() bool { _, ok := r.before(here); return ok }(),
		CanNext: func() bool {
			k := r.onward(here).kind
			return k == onGo || r.rt != nil && k != onEnd
		}(),
		Strip:      r.mode == "strip",
		RTL:        r.mode == "rtl",
		TwoUp:      r.twoUp,
		Offset:     cf.offsetFirst(),
		Fit:        r.fit,
		Gap:        r.gap,
		StripWidth: int(r.stripWidth),
		Bright:     int(r.bright),
		Warm:       int(r.warm),
		Gray:       cf.ReaderGray,
		Invert:     cf.ReaderInvert,
		Enhance:    cf.readerEnhance(),
		Background: cf.readerBg(),
		Fits:       touchBarFits(m),
		Enhances:   touchBarEnhances(m, readerEnhanceOptionsFor(m, a.upscaleInstalled(), cf.readerEnhance())),
		Text:       touchBarLabels(m),
	}
	s.Text.MarkedThis = m.TouchBarMarkedThis(s.First)
	if cf.readerTouchBar() == "shared" {
		s.Placement = touchbar.Shared
	}
	s.Accent, s.OnAccent = touchBarAccent(r.d.m)
	for _, o := range readerBgOptions(m) {
		s.Backgrounds = append(s.Backgrounds, touchBarSwatch(o))
	}
	if a.conn != nil && a.pageMarksWritable(here.d) {
		s.CanMark = true
		for _, n := range here.chapter().pageMarks {
			if n < first.total {
				s.Marks = append(s.Marks, touchbar.Mark{Page: n + 1, Label: m.ReaderPage(n + 1)})
			}
		}
	}
	return s
}

// touchBarAccent 是封面取色在深色外观下的那一支（Touch Bar 总是深色），黑白封面用近白，同阅读器进度条。
func touchBarAccent(md *manga) (accent, on uint32) {
	if !md.tinted {
		return 0xECECEE, 0x111111
	}
	return hexOf(hsl(md.hue, min(md.sat+0.25, 0.9), 0.76)), 0x111111
}

func hexOf(c style.Color) uint32 { return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B) }

func touchBarSwatch(o option) touchbar.Option {
	dark, light := &ui.Theme{Dark: true}, &ui.Theme{}
	sw := touchbar.Option{Value: o.value, Label: o.label, Swatch: hexOf(readerBackground(dark, o.value))}
	if o.value == "auto" {
		sw.SwatchAlt, sw.Split = hexOf(readerBackground(light, o.value)), true
	}
	return sw
}

// Touch Bar 上一格放不下设置页的全称，适应方式与画面增强换短的说法。
func touchBarFits(m locales.Messages) []touchbar.Option {
	short := map[string]string{"screen": m.TouchBarFitScreen(), "width": m.TouchBarFitWidth(), "height": m.TouchBarFitHeight(), "original": m.TouchBarFitOriginal()}
	var out []touchbar.Option
	for _, o := range readerFitOptions(m) {
		out = append(out, touchbar.Option{Value: o.value, Label: short[o.value]})
	}
	return out
}

func touchBarEnhances(m locales.Messages, opts []option) []touchbar.Option {
	short := map[string]string{enhanceLanczos: m.TouchBarEnhanceLanczos(), enhanceAI: m.TouchBarEnhanceAI()}
	var out []touchbar.Option
	for _, o := range opts {
		label := o.label
		if s, ok := short[o.value]; ok {
			label = s
		}
		out = append(out, touchbar.Option{Value: o.value, Label: label})
	}
	return out
}

func touchBarLabels(m locales.Messages) touchbar.Labels {
	return touchbar.Labels{
		PrevChapter: m.ReaderPreviousChapter(), NextChapter: m.ReaderNextChapter(),
		Track: m.TouchBarTrack(), StayHere: m.TouchBarStayHere(),
		PageRead: m.TouchBarPageRead(), PageLoaded: m.TouchBarPageLoaded(),
		PagePending: m.TouchBarPagePending(), PageMarked: m.TouchBarPageMarked(),
		MarkAdd: m.TouchBarMarkAdd(), MarkRemove: m.TouchBarMarkRemove(),
		MarkThis: m.TouchBarMarkThis(),
		Layout:   m.TouchBarLayout(), Picture: m.ReaderTabPicture(), Bookmarks: m.TouchBarBookmarks(),
		Settings: m.ReaderSettings(), ShowControlStrip: m.TouchBarShowControlStrip(), BackToConsole: m.TouchBarBackToConsole(),
		Back: m.ReaderBack(), Done: m.CommonDone(), Reset: m.TouchBarReset(),
		ReadingMode: m.SettingsReadingMode(), Paged: m.ReaderPaged(), StripMode: m.ReaderStrip(),
		Direction: m.ReaderPageDirection(), RTL: m.TouchBarRTL(), LTR: m.TouchBarLTR(),
		Pages: m.TouchBarPages(), Single: m.TouchBarSingle(), Double: m.TouchBarDouble(),
		Fit: m.TouchBarFit(), Offset: m.TouchBarOffset(),
		StripWidth: m.TouchBarStripWidth(), Gap: m.TouchBarGap(),
		Bright: m.ReaderBrightness(), Warm: m.TouchBarWarm(),
		Gray: m.ReaderGrayscale(), Invert: m.ReaderInvert(),
		Enhance: m.ReaderEnhance(), Background: m.ReaderBackground(),
	}
}

// touchBarSetters 把栏上改的每一项接到阅读面板用的同一个动作上。
var touchBarSetters = map[touchbar.Setting]func(a *app, in touchbar.Intent){
	touchbar.SetMode: func(a *app, in touchbar.Intent) {
		if in.Text == "strip" {
			a.setMode("strip")
		} else {
			a.setMode(a.reader.dir)
		}
	},
	touchbar.SetDirection: func(a *app, in touchbar.Intent) {
		if in.Text == "rtl" || in.Text == "ltr" {
			a.setMode(in.Text)
		}
	},
	touchbar.SetTwoUp:  func(a *app, in touchbar.Intent) { a.setDouble(in.On) },
	touchbar.SetOffset: func(a *app, in touchbar.Intent) { a.setOffsetFirst(in.On) },
	touchbar.SetFit:    func(a *app, in touchbar.Intent) { a.setFit(in.Text) },
	touchbar.SetGap:    func(a *app, in touchbar.Intent) { a.setGap(in.On) },
	touchbar.SetStripWidth: func(a *app, in touchbar.Intent) {
		a.reader.stripWidth = float64(min(stripMax, max(stripMin, in.Value)))
	},
	touchbar.SetBright: func(a *app, in touchbar.Intent) {
		a.touchBarFilters(in, min(100, max(30, in.Value)), a.cfg.ReaderWarm)
	},
	touchbar.SetWarm: func(a *app, in touchbar.Intent) {
		a.touchBarFilters(in, a.cfg.bright(), min(60, max(0, in.Value)))
	},
	touchbar.SetGray: func(a *app, in touchbar.Intent) {
		a.setFilters(a.cfg.bright(), a.cfg.ReaderWarm, in.On, a.cfg.ReaderInvert)
	},
	touchbar.SetInvert: func(a *app, in touchbar.Intent) {
		a.setFilters(a.cfg.bright(), a.cfg.ReaderWarm, a.cfg.ReaderGray, in.On)
	},
	touchbar.SetEnhance:    func(a *app, in touchbar.Intent) { a.setEnhance(in.Text) },
	touchbar.SetBackground: func(a *app, in touchbar.Intent) { a.setReaderBg(in.Text) },
}

// touchBarIntent 执行栏上的一件事。栏可能比阅读器晚一拍：离开阅读器后到的、页表还没到时的都不理；
// 完成界面开着时页面在它底下，也不理。
func (a *app) touchBarIntent(in touchbar.Intent) {
	r := a.reader
	// 栏已让出时还在路上的意图也不收：候选面板选完会回到它记下的那一话
	if r == nil || a.screen != screenReader || len(r.pages) == 0 || r.end != nil {
		return
	}
	if r.ask != nil {
		if r.previewing {
			a.syncLook()
		}
		return
	}
	switch in.Kind {
	case touchbar.Scrub:
		r.scrub = max(0, in.Value)
	case touchbar.Jump:
		r.scrub = 0
		p := r.pages[r.spread()[0]]
		lo := slices.IndexFunc(r.pages, func(q page) bool { return q.step == p.step })
		if n := in.Value - 1; lo >= 0 && n >= 0 && n < p.total && lo+n < len(r.pages) {
			a.show(lo + n)
		}
	case touchbar.Chapter:
		a.stepChapter(in.Value)
	case touchbar.ToggleMark:
		a.toggleCurrentBookmark(false)
	case touchbar.Set, touchbar.Preview:
		if set := touchBarSetters[in.Setting]; set != nil {
			set(a, in)
		}
	case touchbar.Escape:
		a.readerEscape(r)
	}
}

// touchBarScrub 是按住 Touch Bar 页轨时主窗口中间的页码：拖动中不载入任何图片，只说松手会到哪一页。
func (a *app) touchBarScrub(r *reader) {
	c := ui.Current()
	barScrubOverlay(func() bool { return r.scrub > 0 }, func() string {
		p := r.pages[r.index]
		return locales.In(c.Locale()).TouchBarScrubPage(r.scrub, p.total)
	})
}

func barScrubOverlay(show func() bool, label func() string) {
	ui.Show(live(show), func() {
		ui.Column().Key("touchbar-scrub").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Align(style.Center), style.Justify(style.Center)).IgnoreInput(true).Children(func() {
			navGlass(ui.Row().Style(style.Padding(10, 22), style.Radius(capsR))).Children(func() {
				ui.Text(live(label)).Label(live(label)).Style(style.FontSize(fontTitle), style.FontWeight(700), style.FontFeatures("tnum"))
			})
		})
	})
}

func (a *app) touchBarFilters(in touchbar.Intent, bright, warm int) {
	if in.Kind == touchbar.Set {
		a.setFilters(bright, warm, a.cfg.ReaderGray, a.cfg.ReaderInvert)
		return
	}
	a.previewFilters(bright, warm)
}
