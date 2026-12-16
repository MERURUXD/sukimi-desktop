package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func init() { progressDelay = 30 * time.Millisecond }

// 假书库第 2 部：第 1、2 话读完，第 3 话没读；第 6 部一话都没读。
func progressHarness(t *testing.T, manga int) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = 6, 3, 3
	h.a.cfg.Reading = "ltr"
	h.connect()
	title := "虚构作品 " + string(rune('0'+manga))
	h.until("书库", func() bool { return h.tt.HasText(title) })
	// 先滚到视野中间再点击，避免格子在边缘被裁切
	for i, m := range h.a.visible {
		if m.title == title {
			h.a.shelfScrollTo(i, style.Center)
		}
	}
	h.tt.Frame()
	h.click(title)
	h.until("详情", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.settle()
	return h
}

func (h *harness) read(row string) {
	h.t.Helper()
	h.click(row)
	h.until("阅读器", func() bool { return h.a.screen == screenReader })
}

func (h *harness) saves() []string {
	var out []string
	for _, w := range h.fake.Writes() {
		if w.Op != "SaveProgress" {
			continue
		}
		s := itoa(w.IDs[0]) + ":" + itoa(*w.LastPage)
		if w.Read != nil {
			s += ":read"
		}
		out = append(out, s)
	}
	return out
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

func (h *harness) hasSave(want string) bool {
	for _, s := range h.saves() {
		if s == want {
			return true
		}
	}
	return false
}

func TestProgressSavedAfterTurningAndMarkedReadAtEnd(t *testing.T) {
	h := progressHarness(t, 2)
	ch3 := apitest.ChapterID(2, 3)
	h.read("第 3 话")
	h.tt.Key(0, ui.KeyPageDown)
	h.until("写第 2 页", func() bool { return h.hasSave(itoa(ch3) + ":1") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("最后一页标已读", func() bool { return h.hasSave(itoa(ch3) + ":2:read") })
	if c := h.fake.ChapterState(ch3); !c.Read || c.LastPage != 2 {
		t.Errorf("服务端第 3 话：%+v", c)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.until("详情页更新", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 3 话", zh.DetailRead())) && h.tt.HasText(zh.DetailChapterSummary(3, 0))
	})
	if h.a.detail.m.unread != 0 {
		t.Errorf("书库里的未读数还是 %d", h.a.detail.m.unread)
	}
}

func TestOpeningReadChapterWritesNothingUntilTurned(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	// 读完的话服务端记着最后一页；重看时从第 1 页开始，不能把记着的页码改成第 1 页
	c := apitest.FakeChapters(2, 3)[0]
	c.LastPage = 2
	h.fake.SetChapter(c.ID, c)
	h.connect()
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("1 / 3") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain })
	h.until("处理完", func() bool { return !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("没翻页也写了进度：%q", s)
	}
}

func TestTurningBackBeforeDelayWritesNothing(t *testing.T) {
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	defer func() { progressDelay = 30 * time.Millisecond }()
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageUp)
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain && !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("翻回原页还写了：%q", s)
	}
}

func TestLeavingReaderWritesAtOnce(t *testing.T) {
	h := progressHarness(t, 6)
	progressDelay = time.Hour
	defer func() { progressDelay = 30 * time.Millisecond }()
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape)
	h.until("离开时马上写", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":1") })
}

func TestMovingToNextChapterMarksCurrentRead(t *testing.T) {
	h := progressHarness(t, 6)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.click(zh.ReaderNextChapter())
	h.until("第 1 话标已读", func() bool { return h.hasSave(itoa(apitest.ChapterID(6, 1)) + ":2:read") })
	if h.hasSave(itoa(apitest.ChapterID(6, 2)) + ":0") {
		t.Error("刚打开第 2 话、停在第 1 页也写了")
	}
}

// 末页的进度（带已读）没写成，往回翻一页：这一页的进度带上已读，同末页写成了再往回翻的结果一样。
func TestUnsavedReadCarriesIntoLaterWrite(t *testing.T) {
	h, ch3 := readLastChapter(t)
	h.fake.SetFailWrites(true)
	h.pageDown(2)
	h.until("末页的进度没写成", func() bool { return h.tt.HasText(zh.ReaderProgressSaveFailed("")) })
	h.fake.SetFailWrites(false)
	h.tt.Key(0, ui.KeyPageUp)
	h.until("第 2 页写成了，带上已读", func() bool { c := h.fake.ChapterState(ch3); return c.Read && c.LastPage == 1 })
}

func TestProgressFailureIsShown(t *testing.T) {
	h := progressHarness(t, 6)
	h.fake.SetFailWrites(true)
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	h.tt.Key(0, ui.KeyPageDown)
	h.until("提示没存上", func() bool { return h.a.reader.notice != "" && h.tt.HasText(h.a.reader.notice) })
}

func TestMarkChaptersFromDetail(t *testing.T) {
	h := progressHarness(t, 2)
	if err := h.tt.RightClick(zh.DetailChapterRowUnread("第 3 话")); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(zh.DetailMarkRead()); err != nil {
		t.Fatal(err)
	}
	h.until("标已读", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 3 话", zh.DetailRead())) && h.fake.ChapterState(apitest.ChapterID(2, 3)).Read
	})

	if err := h.tt.RightClick(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead())); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(zh.DetailMarkUnread()); err != nil {
		t.Fatal(err)
	}
	h.until("标未读", func() bool { return h.tt.HasText("第 1 话") && h.tt.HasText(zh.DetailChapterSummary(3, 1)) })
	ws := h.fake.Writes()
	last := ws[len(ws)-1]
	if last.Op != "MarkChapters" || *last.Read || last.LastPage == nil || *last.LastPage != 0 {
		t.Errorf("标未读应同时把页码清零：%+v", last)
	}

	h.click(zh.DetailSelect())
	h.click(zh.DetailSelectAll())
	h.click(zh.DetailMarkRead())
	h.until("全部已读", func() bool { return h.tt.HasText(zh.DetailChapterSummary(3, 0)) })
	ws = h.fake.Writes()
	if got := ws[len(ws)-1].IDs; len(got) != 1 || got[0] != apitest.ChapterID(2, 1) {
		t.Errorf("全选标为已读只该发还没读的：%v", got)
	}
	if h.a.detail.m.unread != 0 {
		t.Errorf("书库里的未读数还是 %d", h.a.detail.m.unread)
	}
}

func TestMarkUpToChapter(t *testing.T) {
	h := progressHarness(t, 6)
	if err := h.tt.RightClick("第 2 话"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.Click(zh.DetailMarkThroughRead()); err != nil {
		t.Fatal(err)
	}
	h.until("前两话已读", func() bool {
		return h.tt.HasText(zh.DetailChapterRowProgress("第 2 话", zh.DetailRead())) && h.tt.HasText(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	})
	if h.fake.ChapterState(apitest.ChapterID(6, 3)).Read {
		t.Error("第 3 话也被标了")
	}
}

// 假书库第 1 部：第 1 话读完，第 2 话读到第 3 页（lastPage 2），第 3 话没读。
func TestJumpingToChapterKeepsItsProgress(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.read(zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.click(zh.ReaderNextChapter())
	h.until("从上次那页接着看", func() bool { return h.tt.HasText("虚构作品 1 · 第 2 话") && h.tt.HasText("3 / 5") })
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	if c := h.fake.ChapterState(apitest.ChapterID(1, 2)); c.LastPage != 2 {
		t.Errorf("跳过去把第 2 话的进度改成了第 %d 页", c.LastPage+1)
	}
}

func TestTurningBackIntoPreviousChapterDoesNotMarkItRead(t *testing.T) {
	h := progressHarness(t, 6)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageUp)
	h.until("退到第 1 话末页", func() bool { return h.tt.HasText("虚构作品 6 · 第 1 话") && h.tt.HasText("3 / 3") })
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	if h.fake.ChapterState(apitest.ChapterID(6, 1)).Read {
		t.Error("只是往回翻到上一话的末页，就把上一话标成了已读")
	}
}

func TestStripOpensAtSavedPageWithoutWriting(t *testing.T) {
	h := progressHarness(t, 1)
	h.fake.Pages = 5
	h.a.cfg.Reading = "strip"
	h.read(zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话"))
	h.until("停在第 3 页", func() bool { return h.tt.HasText("3 / 5") })
	h.tt.Frame()
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	if s := h.saves(); len(s) != 0 {
		t.Errorf("长条从上次那页打开，没滚动也写了：%q", s)
	}
}

func TestUnreadCountUpdatesAfterDetailClosed(t *testing.T) {
	h := progressHarness(t, 2)
	h.fake.SetWriteDelay(100 * time.Millisecond)
	m := h.a.detail.m
	h.read("第 3 话")
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyEscape) // 趁写入尚未完成先关闭阅读器和详情页
	h.click(zh.DetailBackToLibrary())
	h.until("书库未读数", func() bool { return m.unread == 0 && h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
}

func TestSinglePageChapterMarkedReadOnClose(t *testing.T) {
	h := progressHarness(t, 6)
	h.fake.Pages = 1
	h.read("第 3 话")
	h.until("打开", func() bool { return h.tt.HasText("1 / 1") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("标已读", func() bool { return h.fake.ChapterState(apitest.ChapterID(6, 3)).Read })
}

func TestPeekingBackDoesNotMarkPreviousRead(t *testing.T) {
	h := progressHarness(t, 6)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageUp)
	h.until("退到第 1 话末页", func() bool { return h.tt.HasText("虚构作品 6 · 第 1 话") && h.tt.HasText("3 / 3") })
	h.tt.Key(0, ui.KeyPageDown)
	h.until("回到第 2 话", func() bool { return h.tt.HasText("虚构作品 6 · 第 2 话") && h.tt.HasText("1 / 3") })
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	if h.fake.ChapterState(apitest.ChapterID(6, 1)).Read {
		t.Error("往回看了一眼上一话又翻回来，就把上一话标成了已读")
	}
}

func TestSameProgressWrittenOnce(t *testing.T) {
	h := progressHarness(t, 6)
	h.fake.Pages = 6
	h.read(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话"))
	// 第 2 话的页面正好在第 4 页的进度写在路上时到
	h.fake.SetWriteDelay(80 * time.Millisecond)
	h.fake.SetPagesDelay(40 * time.Millisecond)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown)
	h.until("接上第 2 话", func() bool { return len(h.a.reader.pages) == 12 })
	h.until("写完", func() bool { return !h.a.progress().Pending() })
	n := 0
	for _, s := range h.saves() {
		if s == itoa(apitest.ChapterID(6, 1))+":3" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("第 4 页的进度写了 %d 次：%q", n, h.saves())
	}
}

// 详情的章节快照比界面请求的编号短时丢掉越界的，不能 panic。
func TestMarkChaptersIgnoresStaleIndex(t *testing.T) {
	h := isolatedLibraryHarness(t)
	d := h.a.openDetail(h.a.mangas[0])
	h.until("详情载入", func() bool { return !d.loading })
	if len(d.chapters) != 2 {
		t.Fatalf("假数据应有 2 话，实际 %d", len(d.chapters))
	}
	d.chapters = d.chapters[:1] // 快照比界面请求的编号短
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("陈旧的详情索引没有防护，界面线程 panic：%v", r)
		}
	}()
	h.a.markChapters(d, []int{0, 1}, true)
}

// 从章节列表跳着读一话再回到同一张详情页：主按钮要接着刚读的这一话，而不是服务端打开详情时记的那一话。
func TestDetailFollowsChapterJustRead(t *testing.T) {
	h := progressHarness(t, 6)
	ch2 := apitest.ChapterID(6, 2)
	h.read("第 2 话")
	h.tt.Key(0, ui.KeyPageDown)
	h.until("写第 2 页", func() bool { return h.hasSave(itoa(ch2) + ":1") })
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到详情", func() bool { return h.a.screen == screenMain && h.a.detail != nil })
	h.settle()
	want := zh.DetailReadWithChapter(zh.CommonContinueReading(), "第 2 话")
	h.until("主按钮接着第 2 话", func() bool { return h.tt.HasText(want) })
	if h.tt.HasText(zh.DetailReadWithChapter(zh.DetailReadStart(), "第 1 话")) {
		t.Error("主按钮还停在「开始阅读 · 第 1 话」")
	}
}
