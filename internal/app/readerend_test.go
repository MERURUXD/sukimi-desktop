package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"log"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/client"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// 完成界面的标题按作品状态说；已完结但中间有没读的，说还有几话、去第一话没读的。刚读完的这一话算读过，
// 图源上已经没有的不算没读。
func TestEndTitleByStatus(t *testing.T) {
	d := func(status backend.MangaStatus, read ...bool) *detail {
		d := &detail{status: status}
		for i, r := range read {
			d.chapters = append(d.chapters, chapter{id: i + 1, read: r})
		}
		return d
	}
	for _, c := range []struct {
		what   string
		d      *detail
		want   endTitle
		unread int
		first  int
	}{
		{"连载中，中间没读也是追平", d(backend.StatusOngoing, true, false, false), endCaughtUp, 1, 2},
		{"休载", d(backend.StatusOnHiatus, true, true, false), endCaughtUp, 0, 0},
		{"已完结每话都读过", d(backend.StatusCompleted, true, true, false), endSeries, 0, 0},
		{"出版完结每话都读过", d(backend.StatusPublishingFinished, true, false), endSeries, 0, 0},
		{"已完结中间有没读的", d(backend.StatusCompleted, true, false, false, false), endFinal, 2, 2},
		{"停更", d(backend.StatusCancelled, false, false), endLast, 1, 1},
		{"状态未知", d(backend.StatusUnknown, true), endLast, 0, 0},
	} {
		last := step{c.d, len(c.d.chapters)}
		e := (&reader{}).endOf(last)
		if e.title != c.want || e.unread != c.unread || e.first.id != c.first || e.read != len(c.d.chapters)-c.unread {
			t.Errorf("%s: heading %d, %d unread chapters, first unread %d, %d read chapters", c.what, e.title, e.unread, e.first.id, e.read)
		}
	}
	gone := d(backend.StatusCompleted, true, false, false)
	gone.chapters[1].missing = true
	if e := (&reader{}).endOf(step{gone, 3}); e.title != endSeries || e.unread != 0 {
		t.Errorf("a chapter no longer on the source should not count as unread: heading %d, %d unread chapters", e.title, e.unread)
	}
}

// 第一话没读的那一话，首选来源的版本在图源上已经没有了：「读第 N 话」去别的来源还在的版本。
func TestEndFirstUnreadReadable(t *testing.T) {
	a := &detail{m: labManga(9301, "虚构作品"), status: backend.StatusCompleted, chapters: labChapters(9301, labNumbered("第%d话", 1, 3), 0, func(n int, c *chapter) {
		c.read, c.missing = n != 2, n == 2
	})}
	b := &detail{m: labManga(9302, "虚构作品 连载版"), chapters: labChapters(9302, labNumbered("第 %d 话", 1, 3), 0, nil)}
	d := labWork([]*detail{a, b}, []string{"竹林书屋", "纸上书店"})
	r := &reader{home: d, rt: &route{home: d}}
	e := r.endOf(step{a, a.chapters[2].id})
	if e.title != endFinal || e.unread != 1 || e.first.d != b || e.first.chapter().name != "第 2 话" {
		t.Fatalf("heading %d, %d unread chapters, first unread chapter is %d of %q", e.title, e.unread, e.first.d.m.id, e.first.chapter().name)
	}
}

// 多来源作品按统一结果数：别的来源读过的那几话算读过，没读的只剩两边都没读的那一话。
func TestFinishCountsUnifiedWork(t *testing.T) {
	a := bamboo(numbered("第%d话", 1, 10)...)
	a.read = a.chapters
	book := unifiedBook(a, paper(numbered("第 %d 话", 1, 12)...))
	book.Manga[1].Status = 2 // Mihon 的「已完结」
	u := newUnifiedHarness(t, book)
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	u.readAt(1, "第 12 话")
	u.readThrough()
	u.until("last chapter finished with 1 unread chapter remaining", func() bool {
		return u.tt.HasText(zh.ReaderEndFinal()) && u.tt.HasText(zh.ReaderEndUnread(1)) && u.tt.HasText(zh.ReaderEndRead("第 11 话"))
	})
	e := u.a.reader.end
	u.until("11 chapters read", func() bool { return e.timed && u.tt.HasText(zh.ReaderEndStats(11, rsDuration(zh, e.spent))) })
}

// 在 Shiki 上读完最后一话：完成界面的阅读时长算上刚读的这一次，不是只有以前报过的。
func TestFinishCountsThisVisit(t *testing.T) {
	s := shikitest.Start(t)
	s.Import(s.Admin(), shikiBook())
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(withPages(t, s.Shiki.Handler(), 3)))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.tt.SetLocale("zh-Hans")
	h.openReader("星海", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	h.tt.Advance(time.Minute)
	h.pageDown(3)
	h.until("reading time on the completion screen", func() bool { e := h.a.reader.end; return e != nil && e.timed })
	if e := h.a.reader.end; e.spent < time.Minute {
		t.Fatalf("reading time %v excludes the minute just spent reading", e.spent)
	}
}

// 完成界面不是页：进去不写进度、不动页表与当前页；往回翻回到最后一页。
func TestFinishIsNotAPage(t *testing.T) {
	h := progressHarness(t, 2)
	h.read("第 3 话")
	r := h.a.reader
	h.pageDown(2)
	h.until("last page marks the chapter read", func() bool { return h.reading("第 3 话", 3) && h.fake.ChapterState(apitest.ChapterID(2, 3)).Read })
	h.settle()
	saves, pages := h.saves(), len(r.pages)
	h.pageDown(1)
	h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.settle()
	h.pageDown(2)
	h.settle()
	if got := h.saves(); !slices.Equal(got, saves) || len(r.pages) != pages || r.index != pages-1 {
		t.Fatalf("completion screen counted as a page: progress %v → %v, page list %d → %d pages, current page %d", saves, got, pages, len(r.pages), r.index+1)
	}
	h.tt.Key(0, ui.KeyLeft)
	h.until("Left arrow to return to the last page", func() bool { return r.end == nil && h.reading("第 3 话", 3) })
}

// 完成界面里 Enter 是主按钮：从详情页打开的回到详情；Esc 关掉阅读器。
func TestFinishKeys(t *testing.T) {
	for _, key := range []ui.Key{ui.KeyEnter, ui.KeyEscape} {
		h := readerHarness(t, "ltr", 2, "第 3 话")
		h.pageDown(3)
		h.until("completion screen", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
		if h.tt.HasText(zh.DetailBackTo(zh.NavLibrary())) {
			t.Fatal("when opened from Details, both destinations are the same; only Return to Details should remain")
		}
		h.tt.Key(0, key)
		h.until("back to Details after leaving the reader", func() bool { return h.a.screen != screenReader && h.a.shownDetail() != nil })
	}
}

// 完成界面开着时底下的页面不接键：[ 不换话、B 不加页书签、M 不换阅读方式；往回翻照样回到最后一页。
func TestFinishOwnsKeys(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(3)
	h.until("completion screen", func() bool { return r.end != nil })
	for _, k := range []struct {
		mods ui.Modifiers
		key  ui.Key
	}{{0, ui.KeyBracketLeft}, {0, ui.KeyB}, {ui.Shift, ui.KeyB}, {0, ui.KeyM}} {
		h.tt.Key(k.mods, k.key)
		h.until("all background results to arrive", func() bool { return h.a.inflight.Load() == 0 })
		if r.end == nil || !h.reading("第 3 话", 3) || r.mode != "ltr" || len(r.here().chapter().pageMarks) > 0 {
			t.Fatalf("pressing %v on the completion screen acted on the page beneath: completion screen %v, %s page %d, reading mode %s, page bookmarks %v", k.key,
				r.end != nil, r.here().chapter().name, r.pages[r.index].num+1, r.mode, r.here().chapter().pageMarks)
		}
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("Return to the last page by turning back", func() bool { return r.end == nil && h.reading("第 3 话", 3) })
}

// 完成界面与顶栏共用一份窗口按钮和拖动条：顶栏收起时它们留着，进出完成界面时不会同一个键建出两份。
func TestFinishSharesWindowChrome(t *testing.T) {
	var logged syncBuffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(3)
	h.until("completion screen", func() bool { return r.end != nil })
	h.settle()
	if h.tt.HasText(zh.ReaderNextChapter()) || !h.tt.HasText(zh.ChromeMinimize()) {
		t.Fatalf("completion screen should hide top and bottom bars but keep window controls: %q", h.tt.Texts())
	}
	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to the last page", func() bool { return r.end == nil })
	h.settle()
	if s := logged.String(); strings.Contains(s, "given twice") {
		t.Fatalf("entering or leaving the completion screen created duplicate window controls: %s", s)
	}
}

// 前一话的已读还在写时读完最后一话：完成界面先按手上的数，写成了跟着变，不一直把那一话算成没读。
func TestFinishFollowsProgressWrites(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch2 := apitest.ChapterID(2, 2)
	c := h.fake.ChapterState(ch2)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch2, c)
	h.connect()
	h.openReader("虚构作品 2", "第 2 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 2 话", 1) })
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.pageDown(3)
	h.until("chapter 3", func() bool { return h.reading("第 3 话", 1) })
	h.pageDown(3)
	h.until("one unread chapter reported before chapter 2's read mark is saved", func() bool {
		return h.tt.HasText(zh.ReaderEndFinal()) && h.tt.HasText(zh.ReaderEndUnread(1))
	})
	release()
	h.until("work marked complete after the write succeeds", func() bool {
		return h.tt.HasText(zh.ReaderEndSeries()) && !h.tt.HasText(zh.ReaderEndUnread(1))
	})
}

// readLastChapter 打开虚构作品 2 没读的第 3 话：共 3 话、每话 3 页，前两话读过。
func readLastChapter(t *testing.T) (*harness, int) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch3 := apitest.ChapterID(2, 3)
	c := h.fake.ChapterState(ch3)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch3, c)
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	return h, ch3
}

// 读完最后一话进了完成界面，那一话的进度没写成（服务端回错、本机也没存）：顶栏收着，完成界面上说进度保存失败、
// 给重试，没写成的那一话不算读过；重试写成了就不再说，算上它。
func TestFinishSaysProgressNotSaved(t *testing.T) {
	h, ch3 := readLastChapter(t)
	r := h.a.reader
	h.fake.SetFailWrites(true)
	h.pageDown(3)
	failed := zh.ReaderProgressSaveFailed("")
	h.until("unsaved progress notice on the completion screen, with chapter 3 still unread", func() bool {
		return r.end != nil && h.tt.HasText(failed) && h.tt.HasText(zh.ReaderEndFinal()) && h.tt.HasText(zh.ReaderEndUnread(1))
	})
	h.fake.SetFailWrites(false)
	h.click(zh.CommonRetry())
	h.until("chapter 3 counted after a successful retry", func() bool {
		return !h.tt.HasText(failed) && h.tt.HasText(zh.ReaderEndSeries()) && h.fake.ChapterState(ch3).Read
	})
}

// 第 2 页的进度没写成，接着读到末页进了完成界面：末页的进度还在写，它才是这一话最新的。完成界面不拿第 2 页那次
// 说没保存、给重试（重试会把页码写回第 2 页，或盖掉在等的末页连同已读），第 3 话算读过；写成后服务端记在末页、已读。
func TestFinishDropsProgressSupersededByLastPage(t *testing.T) {
	h, ch3 := readLastChapter(t)
	r := h.a.reader
	failed := zh.ReaderProgressSaveFailed("")
	h.fake.SetFailWrites(true)
	h.pageDown(1)
	h.until("page 2 progress write to fail", func() bool { return h.tt.HasText(failed) })
	h.fake.SetFailWrites(false)
	release := h.fake.Hold("SaveProgress")
	defer release()
	h.pageDown(2)
	h.until("completion screen with a last-page progress write pending", func() bool {
		waiting, _ := h.fake.Held("SaveProgress")
		return r.end != nil && waiting == 1
	})
	h.settle()
	if h.tt.HasText(failed) || !h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatalf("completion screen reported page 2's failure while the last-page write was pending: %q", h.tt.Texts())
	}
	release()
	h.until("progress saved on the last page", func() bool { c := h.fake.ChapterState(ch3); return c.Read && c.LastPage == 2 })
	if h.tt.HasText(failed) {
		t.Fatalf("completion screen still reported unsaved progress after the last-page write succeeded: %q", h.tt.Texts())
	}
}

// 第 2 页的进度还在写时读到末页进了完成界面，第 2 页的随后没写成：末页的排在它后面，才是这一话最新的，完成界面不拿
// 第 2 页那次说事；末页的写成了，服务端记在末页、已读。
func TestFinishIgnoresStaleProgressFailingLate(t *testing.T) {
	h, ch3 := readLastChapter(t)
	r := h.a.reader
	failed := zh.ReaderProgressSaveFailed("")
	h.fake.SetFailWrites(true)
	first := h.fake.Hold("SaveProgress")
	defer first()
	h.pageDown(1)
	h.until("page 2 progress write in flight", func() bool { waiting, _ := h.fake.Held("SaveProgress"); return waiting == 1 })
	h.pageDown(2)
	h.until("completion screen", func() bool { return r.end != nil })
	last := h.fake.Hold("SaveProgress")
	defer last()
	first()
	// 计数在放行后先减再记请求：记到 1 次时第 2 页那次已经回了错，再扣着 1 个就是末页的
	h.until("page 2 write failed while the last-page write is pending", func() bool {
		waiting, _ := h.fake.Held("SaveProgress")
		return h.fake.Requests("SaveProgress") == 1 && waiting == 1
	})
	h.fake.SetFailWrites(false)
	h.settle()
	if h.tt.HasText(failed) || !h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatalf("completion screen reported page 2's failure while the last-page write was pending: %q", h.tt.Texts())
	}
	last()
	h.until("progress saved on the last page", func() bool { c := h.fake.ChapterState(ch3); return c.Read && c.LastPage == 2 })
}

// 已完结但中间有没读的：说还有几话没读，「读第 N 话」去第一话没读的。
func TestFinishReadsFirstUnread(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages = 3, 3
	h.a.cfg.Reading = "ltr"
	ch1 := apitest.ChapterID(2, 1)
	c := h.fake.ChapterState(ch1)
	c.Read, c.LastPage = false, 0
	h.fake.SetChapter(ch1, c)
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	h.pageDown(3)
	h.until("last chapter finished with 1 unread chapter remaining", func() bool { return h.tt.HasText(zh.ReaderEndFinal()) && h.tt.HasText(zh.ReaderEndUnread(1)) })
	h.click(zh.ReaderEndRead("第 1 话"))
	h.until("chapter 1 to open", func() bool { return h.a.reader.end == nil && h.reading("第 1 话", 1) })
}

// 在最后一话的末页换去别的一话、还在取时又往后翻进了完成界面：换上那一话时完成界面收起，看到的是换去的那一话，
// 不盖在它上面。
func TestFinishClosesWhenSwitchLands(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 3 话")
	r := h.a.reader
	h.pageDown(2)
	h.until("the last page of the last chapter", func() bool { return h.reading("第 3 话", 3) })
	h.settle()
	release := h.fake.Hold("ChapterPages")
	defer release()
	h.tt.Key(0, ui.KeyBracketLeft)
	h.pageDown(1)
	h.until("completion screen while chapter 2 is loading", func() bool { return r.end != nil })
	release()
	h.until("chapter 2 to appear", func() bool { return r.here().chapter().name == "第 2 话" && len(r.fetching) == 0 })
	h.settle()
	if r.end != nil || h.tt.HasText(zh.ReaderEndSeries()) {
		t.Fatal("completion screen still covered chapter 2 after switching to it")
	}
}

// 从更新、历史直接打开多来源作品里一个来源的最后一话，作品有几个来源还没查清就读过了末页：先等，不说读到了最后一话；
// 没查成说无法确认、给重试，查清了照规划接着读另一个来源的下一话。
func TestFinishWaitsForWorkMembership(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 5)...))
	act(func() { u.a.closeDetail() })()
	hold := make(chan struct{})
	u.mu.Lock()
	u.holdWorks, u.failWorks = hold, true
	u.mu.Unlock()
	defer func() {
		select {
		case <-hold:
		default:
			close(hold)
		}
	}()
	md, err := u.s.Admin().Manga(t.Context(), int64(u.ids[0]))
	if err != nil {
		t.Fatal(err)
	}
	var last int
	for _, c := range md.Chapters {
		if c.Name == "第3话" {
			last = int(c.ID)
		}
	}
	act(func() { u.a.readChapterByID(u.a.mangaRef(u.ids[0], "潮汐", ""), last, "", func() {}) })()
	u.until("chapter 3 from source A", func() bool { return u.reading(0, "第3话", 1) })
	u.readThrough()
	u.until("turn past the last page", func() bool { return u.a.reader.end != nil || u.tt.HasText(zh.ReaderRouteLoading()) })
	if u.a.reader.end != nil {
		t.Fatal("completion screen opened before work membership was confirmed")
	}
	close(hold)
	u.until("confirmation failure notice with retry", func() bool { return u.tt.HasText(zh.ReaderRouteUnsure()) && u.tt.HasText(zh.CommonRetry()) })
	if u.a.reader.end != nil {
		t.Fatal("completion screen opened after work membership lookup failed")
	}
	u.mu.Lock()
	u.failWorks = false
	u.mu.Unlock()
	u.click(zh.CommonRetry())
	u.until("reading to continue at chapter 4 from source B after the check", func() bool { return u.reading(1, "第 4 话", 1) && u.a.reader.end == nil })
}

// endHarness 打开最后一话（第 3 话）的第 1 页，每话 crossPages 页、只预载一屏：读到末页附近才向服务端核对章节列表，
// 打开后再改服务端，碰到的就是读到最后时的那一次核对。
func endHarness(t *testing.T, mode string) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, crossPages, 400, 600
	h.a.cfg.Reading, h.a.cfg.ReaderPreload = mode, preloadMin
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	return h
}

// 读到最后时向服务端核对章节列表没成：不进完成界面，只说无法确认；重试取到了就照翻过末页进完成界面。
func TestFinishWaitsForListCheck(t *testing.T) {
	h := endHarness(t, "ltr")
	r := h.a.reader
	h.fake.SetFailOperation("MangaDetail", true)
	h.pageDown(crossPages)
	h.until("notice that the chapter list may be stale", func() bool { return h.tt.HasText(zh.ReaderEndUnsure()) })
	if r.end != nil {
		t.Fatal("completion screen should not open after a failed check")
	}
	asked := h.fake.Requests("MangaDetail")
	h.tt.Advance(time.Second)
	h.settle()
	if got := h.fake.Requests("MangaDetail"); got != asked {
		t.Fatalf("a failed check caused repeated automatic reloads: %d → %d", asked, got)
	}
	h.fake.SetFailOperation("MangaDetail", false)
	h.click(zh.CommonRetry())
	h.until("completion screen after a successful reload", func() bool { return r.end != nil && !h.tt.HasText(zh.ReaderEndUnsure()) })
}

// 多来源作品里另一个来源的章节来自快照、读到最后时核对又没成：重试照样重取它，取到了进完成界面，
// 不因它已有章节就跳过、一直停在无法确认。
func TestFinishRetryRechecksMember(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(bamboo(numbered("第%d话", 1, 12)...), paper(numbered("第 %d 话", 1, 10)...)))
	u.pages.Store(true)
	u.a.cfg.Reading = "ltr"
	other := u.a.detail.member(u.ids[1])
	act(func() { other.fresh = false })()
	u.mu.Lock()
	u.blocked[u.ids[1]] = true
	u.mu.Unlock()
	u.readAt(0, "第12话")
	u.readThrough()
	u.until("confirmation failure notice with retry", func() bool { return u.tt.HasText(zh.ReaderEndUnsure()) && u.tt.HasText(zh.CommonRetry()) })
	u.unblock()
	u.click(zh.CommonRetry())
	u.until("completion screen after fetching the other source", func() bool { return u.a.reader.end != nil })
}

// 多来源作品读到最后时向各来源核对章节列表：同时在取的成员同样不超过 memberLoads，排着的也算在核对；
// 翻过末页时等它们，都核对完了才进完成界面。
func TestFinishChecksMembersWithinLimit(t *testing.T) {
	n := memberLoads + 2
	names, titles := numbered("书源 %d", 1, n), numbered("潮汐 %d", 1, n)
	var srcs []unifiedSource
	for k := range n {
		srcs = append(srcs, unifiedSource{source: names[k], title: titles[k], chapters: numbered("第%d话", 1, 3)})
	}
	u := routeHarness(t, srcs...)
	hold := make(chan struct{})
	defer func() {
		if hold != nil {
			close(hold)
		}
	}()
	u.mu.Lock()
	u.holdMembers = hold
	u.mu.Unlock()
	before := u.fetches.Load()
	u.readAt(0, "第3话")
	// 读着的这部自己一份，其余成员在上限内
	most := int64(1 + memberLoads)
	u.until("chapter list check after reading to the last chapter", func() bool { return u.fetches.Load()-before >= most })
	time.Sleep(100 * time.Millisecond) // 超出上限的那几份要是一起发了，这时也到了
	if got := u.fetches.Load() - before; got > most {
		t.Fatalf("fetched %d chapter lists concurrently; limit is %d", got, most)
	}
	u.readThrough()
	u.until("turn past the final page while waiting for verification", func() bool { return u.tt.HasText(zh.ReaderEndChecking()) && u.a.reader.end == nil })
	close(hold)
	hold = nil
	u.until("completion screen after all checks finish", func() bool { return u.a.reader.end != nil })
	if got := u.fetches.Load() - before; got != int64(n) {
		t.Fatalf("checked %d chapter lists; want one per source (%d)", got, n)
	}
}

// 读的途中服务端多出了新话：阅读器开着时变更通知压着不处理、章节列表也不换，读到最后核对时才知道，
// 不说读到了最后一话。重取也换不了阅读器手上的列表，所以不给重试，给「返回作品详情」，回去就看到新的那一话。
func TestFinishNotWhenServerHasMore(t *testing.T) {
	for _, mode := range []string{"ltr", "strip"} {
		t.Run(mode, func(t *testing.T) {
			h := endHarness(t, mode)
			r := h.a.reader
			h.fake.Chapters = 4
			if mode == "strip" {
				h.stripToEnd()
			} else {
				h.pageDown(crossPages)
			}
			h.until("unconfirmed result notice", func() bool { return h.tt.HasText(zh.ReaderEndUnsure()) })
			if mode == "strip" {
				h.stripToEnd() // 核对完末尾块换了样子、变高了
			}
			if r.end != nil || h.tt.HasText(zh.CommonRetry()) {
				t.Fatalf("new chapter appeared on the server: completion screen %v, visible text %q", r.end != nil, h.tt.Texts())
			}
			h.click(zh.ReaderBackToDetail())
			h.until("chapter 4 visible after returning to Details", func() bool { return h.a.screen != screenReader && h.tt.HasText("第 4 话") })
		})
	}
}

// 长条到了最后一话的底上，按住缩放键滚动照样调宽窄，不当成往下拉打开完成界面。
func TestStripZoomAtEndNotPull(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd()
	width := r.stripWidth
	at := ui.Point{X: 500, Y: 400}
	for range 20 {
		h.tt.SendScroll(at, ui.ScrollEvent{DY: 60, Mods: zoomMods()})
		h.tt.Frame()
	}
	if r.end != nil || r.pull.Peek() > 0 || r.stripWidth >= width {
		t.Fatalf("scrolling with the zoom modifier: completion screen %v, pull %v, width %v → %v", r.end != nil, r.pull.Peek(), width, r.stripWidth)
	}
}

// 长条用滚轮滚到了底，最上面一行还在上一话，短短的最后一话整个露在它下面：不往下拉、直接关掉阅读器，末尾露在屏上的
// 两话都照读到末页记成读过。最后一格滚到底时可见的行没变，到底这一下也要算；最上面一行是上一话的末页时它本来就记了，
// 窗口高些、上一话的末页也整个露在下面时同样要记。
func TestStripCloseRecordsShortLastChapter(t *testing.T) {
	for _, c := range []struct {
		what string
		high float32
		top  int // 到了底，最上面一行是第 2 话的第几页（从 0 起）
	}{
		{"最上面一行是第 2 话的末页", 700, 2},
		{"第 2 话的末页也露在下面", 800, 1},
	} {
		t.Run(c.what, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 100
			h.a.cfg.Reading = "strip"
			ch2, ch3 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 3)
			s := h.fake.ChapterState(ch2)
			s.Read, s.LastPage = false, 0
			h.fake.SetChapter(ch2, s)
			h.connect()
			h.tt.Resize(float32(testerW), c.high)
			h.openReader("虚构作品 2", "第 2 话")
			h.until("reader to continue at chapter 3", func() bool { r := h.a.reader; return r != nil && len(r.path) == 2 })
			r := h.a.reader
			h.until("all page images loaded and the pull-down hint visible", func() bool {
				return !slices.ContainsFunc(r.pages, func(p page) bool { return p.aspect == 0 }) && h.tt.HasText(zh.ReaderEndPull())
			})
			h.until("mouse wheel reaches the bottom", func() bool {
				if !r.atBottom() {
					h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, 30)
				}
				h.tt.Frame()
				return r.atBottom()
			})
			if first, _ := r.list.Visible(); r.stepOf(r.pages[first]).id != ch2 || r.pages[first].num != c.top {
				t.Fatalf("top row at the bottom should be chapter 2 page %d; row %d of %d", c.top+1, first, len(r.pages))
			}
			h.tt.Key(0, ui.KeyEscape)
			h.until("reader closed", func() bool { return h.a.screen != screenReader })
			h.until("write completion", func() bool { return !h.a.progress().Pending() })
			if !h.fake.ChapterState(ch2).Read || !h.fake.ChapterState(ch3).Read {
				t.Fatalf("chapter 2 read %v, chapter 3 read %v, writes %v", h.fake.ChapterState(ch2).Read, h.fake.ChapterState(ch3).Read, h.saves())
			}
		})
	}
}

// 长条最后一话的图还在载、按占位的比例排：它整个露在下面、到了底也不算看到了它的末尾，不记读过；图载完、末尾真的
// 露在屏上了才记。
func TestStripPlaceholderEndWaitsForImages(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 100
	h.a.cfg.Reading = "strip"
	ch2, ch3 := apitest.ChapterID(2, 2), apitest.ChapterID(2, 3)
	s := h.fake.ChapterState(ch2)
	s.Read, s.LastPage = false, 0
	h.fake.SetChapter(ch2, s)
	open := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(open) }) }
	t.Cleanup(release)
	h.fake.PageImage = func(ch, _ int) []byte {
		if ch == ch3 {
			<-open
		}
		return nil
	}
	h.connect()
	h.tt.Resize(float32(testerW), 1600)
	h.openReader("虚构作品 2", "第 2 话")
	h.until("reader to continue at chapter 3", func() bool { r := h.a.reader; return r != nil && len(r.path) == 2 })
	r := h.a.reader
	act(func() { r.stripWidth = stripMin })()
	h.until("bottom reached using placeholder sizes, with the pull-down hint", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		return h.tt.HasText(zh.ReaderEndPull()) && r.atBottom() && r.lastVisible == len(r.pages)-1
	})
	h.settle()
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if first, _ := r.list.Visible(); r.stepOf(r.pages[first]).id != ch2 || r.pages[len(r.pages)-1].aspect != 0 {
		t.Fatalf("top row should still be in chapter 2 while chapter 3 images load; row %d", first)
	}
	if slices.ContainsFunc(h.saves(), func(s string) bool { return strings.HasPrefix(s, itoa(ch3)+":") }) {
		t.Fatalf("chapter 3 used placeholder sizes and should not be recorded; writes %v", h.saves())
	}
	release()
	h.until("chapter 3 recorded as read after its images load", func() bool { return !h.a.progress().Pending() && h.fake.ChapterState(ch3).Read })
}

// 长条到底后往下拉：拉够约三分之一屏打开完成界面，没拉够就回弹；往上滚回到最后一页。
func TestStripPullOpensFinish(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd() // 核对完末尾块换了样子、变高了
	at := ui.Point{X: 500, Y: 400}
	h.tt.Scroll(at, 0, 40)
	h.tt.Frame()
	if r.pull.Peek() <= 0 || r.end != nil {
		t.Fatalf("a short pull at the bottom should move the page without opening completion; pull %v", r.pull.Peek())
	}
	h.tt.Advance(swipeQuiet + 100*time.Millisecond)
	h.until("snapback after releasing below the pull threshold", func() bool { return r.pull.Peek() == 0 })
	// 第二次拉也跟着转、照样回弹：圆圈按帧重画，回弹也是它做的
	h.tt.Scroll(at, 0, 40)
	h.tt.Frame()
	if r.pull.Peek() <= 0 {
		t.Fatal("page did not follow the second pull")
	}
	h.until("snapback after the second pull stops below the threshold", func() bool { return r.pull.Peek() == 0 })
	for range 20 {
		if r.end != nil {
			break
		}
		h.tt.Scroll(at, 0, 60)
		h.tt.Frame()
	}
	h.until("completion screen after crossing the pull threshold", func() bool { return h.tt.HasText(zh.ReaderEndSeries()) })
	h.tt.Scroll(at, 0, -40)
	h.until("scroll back to the last page", func() bool { return r.end == nil && !h.tt.HasText(zh.ReaderEndSeries()) })
}

// 双页的最后一屏里末页还在载：宽窄未定，这一屏不一定是最后一屏，翻过去不算读到了头；载完是跨页大图就独占一屏，
// 翻到它再往后才进完成界面。宽页拆两半时同样：末页还在载时翻过去不算，载完先看前一半、后一半。
func TestFinishWaitsForLastPageSize(t *testing.T) {
	for _, layout := range []string{"double", "split"} {
		t.Run(layout, func(t *testing.T) {
			h := newHarness(t, "NONE", nil, "")
			h.fake.Chapters, h.fake.Pages = 3, 4
			wide, open := twoTonePNG(t), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(open) }) }
			t.Cleanup(release)
			h.fake.PageImage = func(_, n int) []byte {
				if n != 3 {
					return nil
				}
				<-open
				return wide
			}
			h.a.cfg.Reading, h.a.cfg.ReaderOffset, h.a.cfg.ReaderSplit = "ltr", "off", layout == "split"
			h.connect()
			h.openReader("虚构作品 2", "第 3 话")
			h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
			r := h.a.reader
			if layout == "double" {
				act(func() { h.a.setDouble(true) })()
				h.until("two-page display", func() bool { return r.double() })
				h.pageDown(1)
				h.until("last screen with the final page still loading", func() bool { return h.reading("第 3 话", 3) && slices.Contains(r.spread(), 3) })
			} else {
				h.pageDown(3)
				h.until("last page still loading", func() bool { return h.reading("第 3 话", 4) })
			}
			h.until("chapter list check to finish", func() bool { return h.a.endState(r.path[0]) == endKnown })
			h.pageDown(1)
			h.settle()
			if r.end != nil {
				t.Fatal("turning past the last page opened completion while the image dimensions were still unknown")
			}
			release()
			h.until("last page loaded", func() bool { return r.pages[3].orig != 0 })
			h.pageDown(1)
			if layout == "double" {
				h.until("wide spread to occupy a screen by itself", func() bool { return h.reading("第 3 话", 4) && len(r.spread()) == 1 && r.end == nil })
			} else {
				h.until("second half of the split final page", func() bool { return h.reading("第 3 话", 4) && r.half == 1 && r.end == nil })
			}
			h.pageDown(1)
			h.until("completion screen after advancing past the last page", func() bool { return r.end != nil })
		})
	}
}

// 长条到了最后一话的底上、章节列表还在核对时按了翻页键，又在比一屏高的末页里往上滚了一点：那一下作废，
// 核对完不把人拽回底上、也不进完成界面；滚回底上再核对完也一样，要再往后翻一次。
func TestStripPendingTurnDropsWhenLeavingBottom(t *testing.T) {
	for _, back := range []bool{false, true} {
		name := "stay"
		if back {
			name = "back"
		}
		t.Run(name, func(t *testing.T) {
			h := endHarness(t, "strip")
			r := h.a.reader
			release := h.fake.Hold("MangaDetail")
			defer release()
			h.stripToEnd()
			h.until("chapter list check in progress", func() bool { return h.tt.HasText(zh.ReaderEndChecking()) })
			h.tt.Key(0, ui.KeyPageDown)
			h.tt.Frame()
			h.tt.Scroll(ui.Point{X: 500, Y: 400}, 0, -120)
			h.until("a slight scroll upward while still on the last page", func() bool { return !r.atBottom() && r.lastVisible == len(r.pages)-1 })
			if back {
				h.stripToEnd()
			}
			release()
			h.until("verification completed", func() bool { return !r.d.refreshing && h.a.inflight.Load() == 0 })
			h.settle()
			// 核对完末尾块换了样子、变高了：滚回底上的那一次之后也不在底上，只看没被拽回去
			if r.end != nil || !back && r.atBottom() {
				t.Fatalf("leaving the bottom did not clear the pending turn: completion screen %v, at bottom %v", r.end != nil, r.atBottom())
			}
		})
	}
}

// 在 Shiki 上读完最后一话、在完成界面停了两分钟又回到最后一页：完成界面不是页，那两分钟不算阅读时长，回到页上接着记。
func TestFinishPausesReading(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, shikiBook())
	_, chapters := shikiChapters(t, admin)
	h := newHarness(t, "NONE", nil, "")
	front := httptest.NewServer(h.downable(withPages(t, s.Shiki.Handler(), 3)))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.tt.SetLocale("zh-Hans")
	h.openReader("星海", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	h.tt.Advance(time.Minute)
	h.pageDown(3)
	h.until("completion screen", func() bool { return h.a.reader.end != nil })
	// 测试钟跟着真实时间走，拨快的总量不能超过服务端容许的五分钟
	h.tt.Advance(2 * time.Minute)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyPageUp)
	h.until("back to the last page", func() bool { return h.a.reader.end == nil && h.reading("第 3 话", 3) })
	h.tt.Advance(30 * time.Second)
	h.tt.Key(0, ui.KeyEscape)
	h.until("reader closed", func() bool { return h.a.screen != screenReader })

	var got api.ReadingEntry
	h.until("reading session reported to the server", func() bool {
		page, err := admin.ReadingSessions(context.Background(), client.ReadingQuery{ChapterID: int64(chapters[2])})
		if err != nil || len(page.Entries) != 1 || page.Entries[0].EndedAt == nil {
			return false
		}
		got = page.Entries[0]
		return !h.a.reading.sending && len(h.a.reading.outbox) == 0
	})
	if got.DurationMs < 90_000 || got.DurationMs > 95_000 {
		t.Errorf("reading time was %d ms; want only the minute and a half on the pages, excluding two minutes on completion", got.DurationMs)
	}
}

// pagePNG 是 w×h 的一张页图。
func pagePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pullDown 在长条上往下拉，拉够了（完成界面打开）就停。
func (h *harness) pullDown() {
	r := h.a.reader
	at := ui.Point{X: 500, Y: 400}
	for range 20 {
		if r.end != nil {
			return
		}
		h.tt.Scroll(at, 0, 60)
		h.tt.Frame()
	}
}

// 长条最后一话的末页还在载：按占位的比例排，到了占位的底不算看到了末尾，往下拉、按翻页键都不进完成界面；
// 载完比占位高，底挪到了下面，滚到真的底再拉才打开。
func TestStripFinishWaitsForLastImage(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters, h.fake.Pages, h.fake.PageWidth, h.fake.PageHeight = 3, 3, 400, 600
	tall, open := pagePNG(t, 100, 600), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(open) }) }
	t.Cleanup(release)
	h.fake.PageImage = func(_, n int) []byte {
		if n != 2 {
			return nil
		}
		<-open
		return tall
	}
	h.a.cfg.Reading = "strip"
	h.connect()
	h.openReader("虚构作品 2", "第 3 话")
	h.until("reader", func() bool { return h.a.screen == screenReader && h.reading("第 3 话", 1) })
	r := h.a.reader
	h.until("chapter list check to finish", func() bool { return h.a.endState(r.path[0]) == endKnown })
	h.until("bottom of the placeholder", func() bool {
		r.list.ScrollToEnd()
		h.tt.Frame()
		return h.tt.HasText(zh.ReaderEndPull()) && r.atBottom() && r.lastVisible == len(r.pages)-1
	})
	if r.pages[2].aspect != 0 {
		t.Fatal("final page already loaded; cannot test pending-image behavior")
	}
	h.pullDown()
	h.tt.Key(0, ui.KeyPageDown)
	h.settle()
	if r.end != nil {
		t.Fatal("completion screen opened before the final page loaded and its bottom was visible")
	}
	release()
	h.until("final page loaded taller than its placeholder", func() bool { return r.pages[2].aspect > 0 && !r.atBottom() })
	h.stripToEnd()
	h.pullDown()
	h.until("completion screen after pulling at the actual bottom", func() bool { return r.end != nil })
}

// 多来源作品用长条读，窗口高、长条窄：最上面一行还在第 1 话，预取接上的第 2 话整个露在下面、到了底。第 2 话还没
// 进路径，也照规划接着取第 3 话，不说到头、不拉开完成界面；拉到第 3 话的底进完成界面，往回的「上一话」是第 2 话，
// 路径里没漏掉它。
func TestStripRouteTailNotEnd(t *testing.T) {
	u := routeHarness(t, bamboo(numbered("第%d话", 1, 3)...), paper(numbered("第 %d 话", 1, 3)...))
	u.a.cfg.Reading = "strip"
	u.tt.Resize(float32(testerW), 2400)
	u.readAt(0, "第1话")
	r := u.a.reader
	act(func() { r.stripWidth = stripMin })()
	u.until("chapter 3 to load into the strip", func() bool { return len(r.path) == 3 })
	if first, _ := r.list.Visible(); r.stepOf(r.pages[first]).chapter().name != "第1话" {
		t.Fatalf("top row must still be in chapter 1 to exercise this case; row %d", first)
	}
	u.stripToEnd()
	u.until("pull-down hint at the end", func() bool { return u.tt.HasText(zh.ReaderEndPull()) })
	u.stripToEnd()
	u.pullDown()
	u.until("completion screen referring to chapter 3", func() bool { return r.end != nil && u.tt.HasText("潮汐 · 第3话") })
	u.tt.Key(0, ui.KeyPageUp)
	u.until("back to the last page", func() bool { return r.end == nil })
	// 窗口改矮、滚到底，最上面一行才进第 3 话
	u.tt.Resize(float32(testerW), 700)
	u.stripToEnd()
	u.until("top row in chapter 3", func() bool { return r.here().chapter().name == "第3话" })
	u.tt.Key(0, ui.KeyBracketLeft)
	u.until("chapter 2 as the previous chapter", func() bool {
		s := r.here()
		return s.d.m.id == u.ids[0] && s.chapter().name == "第2话" && len(r.fetching) == 0
	})
}

// 长条往下拉进了完成界面，又把窗口拉高：底下的长条跟着重排，最上面一行往前挪了，可完成界面盖着页面，不记进度。
func TestStripFinishKeepsProgressOnResize(t *testing.T) {
	h := readerHarness(t, "strip", 2, "第 3 话")
	r := h.a.reader
	h.stripToEnd()
	h.until("pull-down hint at the end", func() bool { return h.tt.HasText(zh.ReaderEndPull()) })
	h.stripToEnd()
	h.pullDown()
	h.until("completion screen", func() bool { return r.end != nil })
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	saves, first := h.saves(), r.index
	h.tt.Resize(float32(testerW), 1400)
	h.until("strip layout beneath the completion screen to move its top row earlier", func() bool { return r.index < first })
	h.settle()
	h.until("write completion", func() bool { return !h.a.progress().Pending() })
	if got := h.saves(); !slices.Equal(got, saves) {
		t.Fatalf("progress was recorded while the completion screen was open: %v → %v", saves, got)
	}
}
