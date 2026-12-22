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

// touchBarHost is the main window's Touch Bar console. shell.touchBar is nil on devices without one.
// attach returns a state-push callback and a Closer for teardown. onIntent already runs on the UI thread and is wrapped by act.
type touchBarHost func(onIntent func(touchbar.Intent)) (show func(touchbar.State), sub io.Closer)

// There are three reader Touch Bar modes. An empty value defaults to occupying the whole bar.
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

// touchBarLink represents the mounted console. show can send a full state per frame as needed.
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

// Browse and read modes have separate settings. Switching cancels old subscriptions so queued callbacks cannot act on the new console.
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

// pushTouchBar sends the current state only when it differs from the previous state.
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
		// Focus chapter search on open so IME candidates appear. Do not turn pages or change chapters behind a candidate panel or completion screen.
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

// touchBarAccent uses the cover tint's dark variant because the Touch Bar is always dark. Monochrome art uses near-white, like the reader progress bar.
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

// Use shorter fit and enhancement labels because full Settings text does not fit a single Touch Bar item.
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

// touchBarSetters routes each Touch Bar preference change through the corresponding reader action;
// mode, direction, and fit always target the current work to match the toolbar and D/M/Z shortcuts.
var touchBarSetters = map[touchbar.Setting]func(a *app, in touchbar.Intent){
	touchbar.SetMode: func(a *app, in touchbar.Intent) {
		if in.Text == "strip" {
			a.setWorkMode("strip")
		} else {
			a.setWorkMode(a.reader.dir)
		}
	},
	touchbar.SetDirection: func(a *app, in touchbar.Intent) {
		if in.Text == "rtl" || in.Text == "ltr" {
			a.setWorkMode(in.Text)
		}
	},
	touchbar.SetTwoUp:  func(a *app, in touchbar.Intent) { a.setDouble(in.On) },
	touchbar.SetOffset: func(a *app, in touchbar.Intent) { a.setOffsetFirst(in.On) },
	touchbar.SetFit:    func(a *app, in touchbar.Intent) { a.setWorkFit(in.Text) },
	touchbar.SetGap:    func(a *app, in touchbar.Intent) { a.setGap(in.On) },
	touchbar.SetStripWidth: func(a *app, in touchbar.Intent) {
		a.reader.stripWidth = float64(min(stripMax, max(stripMin, in.Value)))
	},
	touchbar.SetBright: func(a *app, in touchbar.Intent) {
		a.touchBarFilters(in, min(100, max(30, in.Value)), a.rc().ReaderWarm)
	},
	touchbar.SetWarm: func(a *app, in touchbar.Intent) {
		a.touchBarFilters(in, a.rc().bright(), min(60, max(0, in.Value)))
	},
	touchbar.SetGray: func(a *app, in touchbar.Intent) {
		a.setFilters(a.pc().bright(), a.pc().ReaderWarm, in.On, a.pc().ReaderInvert)
	},
	touchbar.SetInvert: func(a *app, in touchbar.Intent) {
		a.setFilters(a.pc().bright(), a.pc().ReaderWarm, a.pc().ReaderGray, in.On)
	},
	touchbar.SetEnhance:    func(a *app, in touchbar.Intent) { a.setEnhance(in.Text) },
	touchbar.SetBackground: func(a *app, in touchbar.Intent) { a.setReaderBg(in.Text) },
}

// touchBarIntent handles one native action. Ignore events received after leaving the reader or before the page table arrives;
// also ignore page actions when the completion screen covers the pages.
func (a *app) touchBarIntent(in touchbar.Intent) {
	r := a.reader
	// Reject queued intents after the bar has yielded; the candidate panel will return to the chapter it recorded.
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

// touchBarScrub shows the target page number in the main window during a drag. Do not load images until release.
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
		a.setFilters(bright, warm, a.pc().ReaderGray, a.pc().ReaderInvert)
		return
	}
	a.previewFilters(bright, warm)
}
