package app

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/touchbar"
	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// fakeTouchBar 代替原生控制台：记下推来的状态，测试替栏发动作。
type fakeTouchBar struct {
	h        *harness
	attached int
	closed   int
	shown    []touchbar.State
	intent   func(touchbar.Intent)
}

func (f *fakeTouchBar) host(onIntent func(touchbar.Intent)) (func(touchbar.State), io.Closer) {
	f.attached++
	f.intent = onIntent
	return func(s touchbar.State) { f.shown = append(f.shown, s) }, closerFunc(func() { f.closed++ })
}

type closerFunc func()

func (c closerFunc) Close() error { c(); return nil }

func (f *fakeTouchBar) on() bool { return f.attached > f.closed }

func (f *fakeTouchBar) last() touchbar.State { return f.shown[len(f.shown)-1] }

func (f *fakeTouchBar) send(in touchbar.Intent) { f.h.post(act(func() { f.intent(in) })) }

func touchBarHarness(t *testing.T, mode string) (*harness, *fakeTouchBar) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = mode
	f := &fakeTouchBar{h: h}
	h.a.shell.touchBar = func(on func(touchbar.Intent)) (func(touchbar.State), io.Closer) {
		show, sub := f.host(on)
		return show, sub
	}
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
	h.until("控制台挂上并收到这一话", func() bool { return f.on() && len(f.shown) > 0 && f.last().Total == 3 })
	return h, f
}

func TestTouchBarFollowsReader(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	s := f.last()
	if s.Placement != touchbar.Full || !s.RTL || s.Strip || s.First != 1 || s.Last != 1 || len(s.Loaded) != 3 {
		t.Fatalf("进阅读器时的状态不对：%+v", s)
	}
	if s.Text.NextChapter != locales.In("").ReaderNextChapter() {
		t.Fatalf("栏上文字没按界面语言给：%q", s.Text.NextChapter)
	}
	f.send(touchbar.Intent{Kind: touchbar.Jump, Value: 3})
	h.until("松手跳到第 3 页", func() bool { return h.at("第 1 话", "3 / 3") && f.last().First == 3 })
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	h.until("换到下一话", func() bool { return h.at("第 2 话", "1 / 3") && f.last().First == 1 })

	h.tt.Key(0, ui.KeyEscape)
	h.until("离开阅读器后恢复浏览控制台", func() bool { return h.a.screen == screenMain && f.on() && f.last().BrowseID != "" })
}

func TestTouchBarScrubShowsOnlyPageNumber(t *testing.T) {
	h, f := touchBarHarness(t, "ltr")
	label := locales.In("").TouchBarScrubPage(2, 3)
	f.send(touchbar.Intent{Kind: touchbar.Scrub, Value: 2})
	h.until("按住页轨时主窗口显示页码", func() bool { return h.tt.HasText(label) && h.at("第 1 话", "1 / 3") })
	f.send(touchbar.Intent{Kind: touchbar.Scrub, Value: 0})
	h.until("松手后页码收起，没有跳页", func() bool { return !h.tt.HasText(label) && h.at("第 1 话", "1 / 3") })
}

func TestTouchBarSettingsUseReaderActions(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetDirection, Text: "ltr"})
	h.until("改成左到右", func() bool { return h.a.reader.mode == "ltr" && !f.last().RTL })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 70})
	h.until("亮度同阅读设置", func() bool { return h.a.cfg.ReaderBright == 70 && f.last().Bright == 70 })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetMode, Text: "strip"})
	h.until("切到长条", func() bool { return h.a.reader.mode == "strip" && f.last().Strip })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetStripWidth, Value: 999})
	h.until("条宽夹在范围内", func() bool { return f.last().StripWidth == stripMax })
}

func TestTouchBarPlacementSetting(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(func() { h.a.setReaderTouchBar("shared") }))
	h.until("并存版", func() bool { return f.on() && f.last().Placement == touchbar.Shared })
	if h.a.cfg.ReaderTouchBar != "shared" {
		t.Fatalf("设置没存：%q", h.a.cfg.ReaderTouchBar)
	}
	h.post(act(func() { h.a.setReaderTouchBar("off") }))
	h.until("关闭后立刻撤下", func() bool { return !f.on() })
	h.post(act(func() { h.a.setReaderTouchBar("full") }))
	h.until("再打开就挂回整条", func() bool { return f.on() && f.last().Placement == touchbar.Full && h.a.cfg.ReaderTouchBar == "" })
}

// 完成界面开着时让出整条；还在路上的跳页、换话也不在它背后动页面。
func TestTouchBarSuspendsForFinish(t *testing.T) {
	h, f := touchBarHarness(t, "ltr")
	r := h.a.reader
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	h.until("第 2 话", func() bool { return h.reading("第 2 话", 1) })
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	h.until("第 3 话", func() bool { return h.reading("第 3 话", 1) })
	h.pageDown(3)
	h.until("完成界面开着时让出整条", func() bool { return r.end != nil && f.last().Suspended })
	f.send(touchbar.Intent{Kind: touchbar.Jump, Value: 1})
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: -1})
	h.settle()
	if r.end == nil || !h.reading("第 3 话", 3) {
		t.Fatalf("完成界面背后换了页：完成界面 %v，第 %s 第 %d 页", r.end != nil, r.here().chapter().name, r.pages[r.index].num+1)
	}
}

func TestTouchBarSuspendsForChapterSearch(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(h.a.reader.openChapterMenu))
	h.until("换话菜单开着时让出整条", func() bool { return f.last().Suspended })
	h.post(act(func() { h.a.reader.pop = popNone }))
	h.until("关掉后占回", func() bool { return !f.last().Suspended })
}

func TestTouchBarSettingOnlyWithTouchBar(t *testing.T) {
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.post(act(func() { h.a.reader.pop, h.a.readerTab = popSettings, 2 }))
	m := locales.In("")
	h.until("操作栏", func() bool { return h.tt.HasText(m.ReaderKeepAwake()) })
	if h.tt.HasText(m.TouchBarSetting()) {
		t.Fatal("没有 Touch Bar 的电脑上不该出现这一项")
	}
}

func TestTouchBarEscapeClosesOverlayFirst(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(func() { h.a.reader.pop = popSettings }))
	h.until("设置面板开着", func() bool { return h.a.reader.pop == popSettings })
	f.send(touchbar.Intent{Kind: touchbar.Escape})
	h.until("先关面板，留在阅读器", func() bool { return h.a.reader != nil && h.a.reader.pop == popNone && h.a.screen == screenReader })
	f.send(touchbar.Intent{Kind: touchbar.Escape})
	h.until("再按才关阅读器", func() bool { return h.a.screen != screenReader })
}

func TestTouchBarLabelsMarkedPage(t *testing.T) {
	_, f := touchBarHarness(t, "rtl")
	if got, want := f.last().Text.MarkedThis, locales.In("").TouchBarMarkedThis(1); got != want {
		t.Fatalf("本页已加书签的说法 = %q，要 %q", got, want)
	}
}

func TestTouchBarRulerPreviewDoesNotSave(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	dir := t.TempDir()
	h.post(func() { h.a.cfg.path = filepath.Join(dir, "config.json") })
	f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: 60})
	h.until("拖动中亮度跟着变", func() bool { return h.a.reader != nil && h.a.reader.bright == 60 })
	if loadConfig(dir).ReaderBright == 60 {
		t.Fatal("拖动中不该存配置")
	}
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 60})
	h.until("松手后存下", func() bool { return loadConfig(dir).ReaderBright == 60 })
}

func TestTouchBarYieldsWhileRouteAskOpen(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.post(act(func() { h.a.reader.ask = &routeAsk{open: true} }))
	h.until("候选面板开着时让出", func() bool { return f.last().Suspended })
	at := h.a.reader.index
	f.send(touchbar.Intent{Kind: touchbar.Chapter, Value: 1})
	f.send(touchbar.Intent{Kind: touchbar.Escape})
	h.post(func() {})
	if h.a.reader.index != at || h.a.reader.ask == nil {
		t.Fatal("候选面板开着时不该收栏上的意图")
	}
}

func TestTouchBarFilterDragOnlyProcessesVisiblePages(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	r := h.a.reader
	h.until("当前页与下一页已载入", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	rev, looks, next := r.upscaleRev, r.lookRev, r.pages[1].image
	for _, v := range []int{10, 15, 25} {
		f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetWarm, Value: v})
	}
	h.until("预览追上最后一档", func() bool { return r.pages[0].look.warm == 25 })
	if r.upscaleRev != rev || r.lookRev != looks || r.pages[1].loading || r.pages[1].image != next || h.a.cfg.ReaderWarm != 0 {
		t.Fatal("拖动中重置了超分、重做了邻页或写入了配置")
	}
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetWarm, Value: 25})
	h.until("松手后邻页应用滤镜", func() bool { return r.pages[1].look.warm == 25 })
	// 改观感不重置超分（输出与滤镜无关，见 relookReaderUpscale），提交只改设置与 look，且只提交一次
	if r.lookRev != looks+1 || r.upscaleRev != rev || r.look.warm != 25 || h.a.cfg.ReaderWarm != 25 {
		t.Fatal("松手后应提交一次")
	}
	f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: 60})
	h.until("亮度预览", func() bool { return r.pages[0].look.bright == 60 })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 100})
	h.until("拖回原值", func() bool { return r.pages[0].look == r.look })
}

func TestTouchBarClosingCancelsFilterPreview(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	r := h.a.reader
	f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: 60})
	h.until("预览生效", func() bool { return r.pages[0].look.bright == 60 })
	h.post(func() { h.a.setReaderTouchBar("off") })
	f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 60})
	h.until("撤下后恢复原值", func() bool { return !f.on() && r.bright == 100 && r.pages[0].look.bright == 100 })
}

func TestTouchBarGPUPreviewReusesBitmap(t *testing.T) {
	fullEnhance(t)
	h, f := touchBarHarness(t, "rtl")
	r := h.a.reader
	h.until("页面就绪", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil })
	for _, warm := range []int{0, 25} {
		if warm != 0 {
			f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetWarm, Value: warm})
			h.until("暖色已应用", func() bool { return r.pages[0].look.warm == warm && r.pages[1].look.warm == warm })
		}
		rev, current, next := r.upscaleRev, r.pages[0].image, r.pages[1].image
		for _, v := range []int{90, 60, 75} {
			f.send(touchbar.Intent{Kind: touchbar.Preview, Setting: touchbar.SetBright, Value: v})
			h.until("预览使用未调色底图", func() bool {
				return r.bright == float64(v) && !r.pages[0].loading && r.pages[0].look.warm == 0
			})
			if warm != 0 && v == 90 {
				current = r.pages[0].image
			}
			if r.pages[0].image != current || r.pages[1].image != next || r.upscaleRev != rev || r.pages[0].look.bright != 100 {
				t.Fatal("调节亮度时重复处理了页面")
			}
		}
		f.send(touchbar.Intent{Kind: touchbar.Set, Setting: touchbar.SetBright, Value: 100})
		h.until("拖回原值", func() bool { return !r.previewing && r.pages[0].look == r.look })
	}
}

// tap 像用户一样点 label，直到这一下送达。书库等页面的触控栏键里带着数据修订号，后台重载书库时
// 会重新下发一条看起来一样的栏，按设计作废旧编号上的点按；用户这时会再点一次，这里也照新编号再点。
// 是否作废按 browseIntent 的判断：先 pushBrowseBar（它本来也先做这一步），再比编号。
func (f *fakeTouchBar) tap(label string) {
	f.h.t.Helper()
	for range 5 {
		in := f.browseTap(label)
		handled, dropped := false, false
		f.h.post(act(func() {
			if l := f.h.a.touchBar; f.h.a.screen == screenMain && l != nil && l.browse != nil {
				f.h.a.pushBrowseBar(l)
				dropped = in.Text != l.last.BrowseID
			}
			f.intent(in)
			handled = true
		}))
		f.h.until("点按送达", func() bool { return handled })
		if !dropped {
			return
		}
	}
	f.h.t.Fatalf("触控栏一直在重新下发，点不到 %q", label)
}

func (f *fakeTouchBar) browseTap(label string) touchbar.Intent {
	f.h.t.Helper()
	s := f.last()
	for i, c := range s.Controls {
		if c.Label == label && c.Enabled {
			return touchbar.Intent{Kind: touchbar.Browse, Text: s.BrowseID, Value: i}
		}
	}
	f.h.t.Fatalf("缺少可用控件 %q，当前为 %+v", label, s.Controls)
	return touchbar.Intent{}
}

func TestTouchBarBrowseNavigationAndFocus(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	f := &fakeTouchBar{h: h}
	h.a.shell.touchBar = f.host
	h.connect()
	h.until("书库控制台", func() bool { return len(f.shown) > 0 && h.tt.HasText("虚构作品 2") && len(f.last().Controls) > 1 })
	f.tap(zh.NavNavigation())
	h.until("导航面板", func() bool { return len(h.a.touchBar.path) > 0 })
	old := f.browseTap(zh.NavHistory())
	h.post(func() { h.a.libraryRev++ })
	f.send(f.browseTap(zh.NavSettings()))
	h.until("浏览设置", func() bool { return h.tt.HasText(zh.TouchBarBrowseSetting()) && len(h.a.touchBar.path) == 0 })
	f.send(old)
	f.tap(zh.TouchBarBrowseSetting())
	h.until("设置面板", func() bool { return len(h.a.touchBar.path) > 0 })
	before := f.last()
	f.tap(zh.TouchBarShared())
	h.until("独立并存", func() bool { return f.last().Placement == touchbar.Shared && h.a.cfg.ReaderTouchBar == "" })
	if after := f.last(); after.BrowseGroup != before.BrowseGroup || after.BrowseID == before.BrowseID {
		t.Fatal("改选后应保留面板并撤销旧操作")
	}
	f.tap(zh.ReaderBack())
	h.until("收起面板", func() bool { return len(h.a.touchBar.path) == 0 })
	if f.last().BrowseGroup == before.BrowseGroup {
		t.Fatal("离开面板应重置分页")
	}
	f.tap(zh.ReaderBack())
	h.until("返回书库", func() bool { return h.a.section == sectionLib && h.tt.HasText("虚构作品 2") })
	f.tap(zh.LibrarySearch())
	h.until("搜索输入让出触控栏", func() bool { return f.last().Suspended })
	h.click("虚构作品 2")
	h.until("详情接回触控栏", func() bool { return h.a.shownDetail() != nil && !f.last().Suspended })
	h.post(act(func() { h.a.closeAsk = &closeAsk{open: true, pick: "tray"} }))
	h.until("对话框让出触控栏", func() bool { return f.last().Suspended && h.tt.HasText(zh.CloseWindowPrompt()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("关闭对话框后恢复", func() bool { return !f.last().Suspended && h.a.closeAsk == nil })
	h.post(act(func() { h.a.setBrowseTouchBar("off") }))
	h.until("浏览关闭", func() bool { return !f.on() })
}

func TestTouchBarChapterPreviewAndCommit(t *testing.T) {
	h, f := touchBarHarness(t, "rtl")
	h.tt.Key(0, ui.KeyEscape)
	h.until("回详情", func() bool { return h.a.screen == screenMain && f.last().BrowseID != "" && len(f.last().Controls) > 2 })
	s := f.last()
	for i, c := range s.Controls {
		if c.Kind != "track" {
			continue
		}
		pos := (c.Current + 1) % c.Total
		in := touchbar.Intent{Kind: touchbar.BrowsePreview, Text: s.BrowseID, Value: i, Position: pos}
		f.send(in)
		h.until("预览章节", func() bool { return h.a.barPreview.Get() == c.Labels[pos] && h.a.barChapterID == 0 })
		in.Kind = touchbar.Browse
		f.send(in)
		h.until("定位后仍在详情", func() bool { return h.a.barPreview.Get() == "" && h.a.barChapterID != 0 && h.a.screen == screenMain })
		return
	}
	t.Fatal("未显示章节轨道")
}

func barControlIndex(t *testing.T, b *browseBar, label string) int {
	t.Helper()
	for i, c := range b.controls {
		if c.Label == label {
			return i
		}
	}
	t.Fatalf("未找到 %q，当前控件 %+v", label, b.controls)
	return -1
}
