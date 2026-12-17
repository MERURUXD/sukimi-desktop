package app

import (
	"github.com/egoist/mygo/ui"
	"testing"
	"time"
)

// 顶栏放不全标题时，切阅读方式和翻页方向的按钮收进「阅读设置」，在面板里照样能切；放得下时回到顶栏。
func TestReaderTopCollapsesModeButtonsWhenNarrow(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "rtl", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	showBar := func() {
		h.tt.MoveTo(ui.Point{X: 400, Y: 300})
		h.tt.Advance(time.Second)
		h.tt.MoveTo(ui.Point{X: 300, Y: 20})
		h.tt.Advance(time.Second)
	}
	h.tt.Resize(float32(1200), float32(700))
	showBar()
	if r.topNarrow || !h.tt.HasText(zh.ReaderPageDirection()) {
		t.Fatalf("宽窗口里顶栏不该收起；界面 %q", h.tt.Texts())
	}

	h.tt.Resize(float32(620), float32(700))
	showBar()
	if !r.topNarrow || h.tt.HasText(zh.ReaderPageDirection()) {
		t.Fatalf("窄窗口里切翻页方向的按钮还在顶栏；界面 %q", h.tt.Texts())
	}
	h.click(zh.ReaderSettings())
	h.tt.Advance(time.Second)
	if !h.tt.HasText(zh.SettingsPickerAria(zh.ReaderPageDirection(), zh.ReaderDirectionRTL())) {
		t.Fatalf("阅读设置里没有翻页方向；界面 %q", h.tt.Texts())
	}
	pickMenu(h, zh.SettingsPickerAria(zh.SettingsReadingMode(), zh.ReaderPaged()), zh.ReaderStrip())
	h.until("换成长条", func() bool { return r.mode == "strip" })

	h.tt.Resize(float32(1200), float32(700))
	showBar()
	if r.topNarrow {
		t.Fatal("窗口放宽后顶栏没恢复")
	}
}
