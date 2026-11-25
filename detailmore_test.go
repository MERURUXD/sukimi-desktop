package main

import (
	"slices"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/egoist/mygo"

	"github.com/egoist/mygo/ui"
)

func detailHarness(t *testing.T, chapters int) *harness {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = chapters
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h
}

func TestDetailPickRangeAndEscapeLayers(t *testing.T) {
	heavyTest(t)
	h := detailHarness(t, 6)
	d := h.a.detail
	h.click(zh.DetailSelect())
	h.until("操作栏", func() bool { return h.tt.HasText(zh.DetailPickEmpty()) })
	h.click(zh.DetailChapterRowUnread("第 5 话"))
	if err := h.tt.ClickWith(ui.Shift, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())); err != nil {
		t.Fatal(err)
	}
	h.until("区间", func() bool { return h.tt.HasText(zh.DetailPickSelected(5)) })
	if h.a.screen != screenMain {
		t.Fatal("多选时点一话打开了阅读器")
	}
	h.click(zh.DetailZoomCover())
	h.until("放大", func() bool { return d.zoom })
	h.a.shell.saveCover = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	h.click(zh.DetailSaveImage())
	h.tt.Frame()
	if !d.zoom {
		t.Fatal("点放大层里的按钮把放大关了")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("关放大", func() bool { return !d.zoom && d.picking })
	h.tt.Key(0, ui.KeyEscape)
	h.until("退多选", func() bool { return !d.picking && h.a.detail != nil })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回书库", func() bool { return h.a.detail == nil })
}

func TestPickBarFitsNarrowWindow(t *testing.T) {
	h := detailHarness(t, 3)
	h.tt.SetSize(860, 700)
	h.click(zh.DetailSelect())
	h.tt.Frame()
	bar, ok := h.tt.Find(zh.DetailPickActions())
	if !ok || bar.X < sideRoom || bar.X+bar.W > 860 {
		t.Errorf("操作栏 %+v 超出了内容区", bar)
	}
}

func TestDetailEnglishSelectionAndZoom(t *testing.T) {
	h := detailHarness(t, 3)
	h.tt.SetLocale("en")
	h.tt.SetSize(860, 700)
	h.click("Select")
	h.until("英文多选栏", func() bool { return h.tt.HasText("Select a chapter") })
	for _, want := range []string{"Chapter selection actions", "Select all", "Exit selection"} {
		if !h.tt.HasText(want) {
			t.Errorf("英文多选栏缺少 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
	h.click("第 3 话 · Unread")
	h.until("英文选择计数", func() bool { return h.tt.HasText("1 chapter selected") })
	h.click("Exit selection")
	h.until("退出英文多选", func() bool { return !h.a.detail.picking })

	h.click("Enlarge cover")
	h.until("英文封面放大", func() bool { return h.a.detail.zoom })
	for _, want := range []string{"Enlarged cover", "Save image", "Copy image", "Close (Esc)"} {
		if !h.tt.HasText(want) {
			t.Errorf("英文放大层缺少 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
}

func TestDetailTagSearchesEverywhere(t *testing.T) {
	h := detailHarness(t, 2)
	h.click(zh.DetailTagSearch("奇幻"))
	h.until("全局搜索", func() bool { return h.a.section == sectionSearch && h.a.search != nil && h.a.search.q == "奇幻" })
}

func TestDetailMoreMenuHoldsSecondaryActions(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") && h.a.marksReady(marks.Later) })
	h.click("虚构作品 1")
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	for _, gone := range []string{zh.DetailMigrate(), zh.DetailOpenInBrowser(), zh.LibraryReadLater()} {
		if h.tt.HasText(gone) {
			t.Fatalf("%s 还露在按钮行上", gone)
		}
	}
	h.click(zh.DetailMoreActions())
	labels := func() []string {
		var out []string
		for _, it := range h.a.menu.items {
			out = append(out, it.label)
		}
		return out
	}
	if got := labels(); !slices.Equal(got, []string{zh.LibraryReadLater(), zh.DetailMigrate(), zh.LibraryShelve(), zh.LibraryMarkNSFW(), "", zh.DetailOpenInBrowser()}) {
		t.Fatalf("书库里的作品「更多」是 %q", got)
	}
	h.a.menu = nil
	h.a.detail = nil
	h.tt.Frame()
	m := h.a.mangaRef(601, "虚构作品 601", "")
	h.a.openDetail(m)
	h.until("不在书库的详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	h.click(zh.DetailMoreActions())
	if got := labels(); !slices.Equal(got, []string{zh.LibraryReadLater(), zh.LibraryMarkNSFW(), "", zh.DetailOpenInBrowser()}) {
		t.Fatalf("不在书库的作品「更多」是 %q", got)
	}
}
