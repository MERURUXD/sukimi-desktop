package main

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
)

// detailSnapHarness 连上、打开作品 1 的详情并把第 3 话标为已读，等详情快照存好后关掉详情。
func detailSnapHarness(t *testing.T) (*harness, *manga) {
	t.Helper()
	h := snapHarness(t, "NONE")
	h.fake.Chapters = 3
	h.connect()
	h.until("书库", func() bool { return h.a.mangaByID(1) != nil })
	m := h.a.mangaByID(1)
	d := h.a.openDetail(m)
	h.until("详情", func() bool { return !d.loading && !d.refreshing })
	h.a.markChapters(d, []int{2}, true)
	h.until("标已读后存下", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
		return ok && len(s.Chapters) == 3 && s.Chapters[2].Read
	})
	act(h.a.closeDetail)()
	h.fake.Chapters = 5
	return h, m
}

func TestDetailSnapShownUntilFreshArrives(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	d := h.a.openDetail(m)
	h.until("先显示快照", func() bool { return !d.loading })
	if !d.refreshing || len(d.chapters) != 3 || !d.chapters[2].read {
		t.Fatalf("快照里应是上次的 3 话、第 3 话已读：refreshing=%t %d 话", d.refreshing, len(d.chapters))
	}
	h.settle()
	if !h.tt.HasText("第 3 话") {
		t.Fatal("快照的章节没列出来")
	}
	release()
	h.until("换成最新的", func() bool { return !d.refreshing && len(d.chapters) == 5 })
	h.until("最新的也存下", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
		return ok && len(s.Chapters) == 5
	})
}

// 「继续阅读」按快照里的进度直接开；阅读器开着时最新的详情先不换，关掉阅读器再取。
func TestDetailSnapResumesAndWaitsForReader(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	d := h.a.openDetail(m)
	d.resume = true
	h.until("按快照进阅读器", func() bool { return h.a.reader != nil })
	if r := h.a.reader; d.chapters[r.pages[r.index].ch].id != apitest.ChapterID(1, 2) {
		t.Fatalf("应接着读第 2 话，打开的是 %d", d.chapters[r.pages[r.index].ch].id)
	}
	release()
	h.until("最新的到了", func() bool { return d.refetch })
	if len(d.chapters) != 3 {
		t.Fatal("阅读器开着时换了章节列表")
	}
	act(h.a.leaveReader)()
	h.until("关掉阅读器后换上最新的", func() bool { return !d.refreshing && !d.refetch && len(d.chapters) == 5 })
}

// 等最新详情期间写了进度：取回来的可能是写之前的，再取一次，不把刚标的已读盖回去。
func TestDetailSnapRefetchesAfterWriteDuringRefresh(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	d := h.a.openDetail(m)
	h.until("先显示快照", func() bool { return !d.loading })
	before := h.fake.Requests("MangaDetail")
	h.a.markChapters(d, []int{2}, false)
	h.until("标未读写完", func() bool { return !d.chapters[2].read && !h.a.libraryWriting })
	release()
	h.until("再取一次", func() bool { return !d.refreshing && len(d.chapters) == 5 })
	if got := h.fake.Requests("MangaDetail") - before; got < 2 {
		t.Fatalf("写过进度后只取了 %d 次最新详情", got)
	}
	if d.chapters[2].read {
		t.Fatal("取回来的旧详情把刚标的未读盖了回去")
	}
}

func TestDetailSnapKeptWhenRefreshFails(t *testing.T) {
	h, m := detailSnapHarness(t)
	h.fake.SetFailOperation("MangaDetail", true)
	d := h.a.openDetail(m)
	h.until("刷新失败且显示快照", func() bool { return d.err != nil && !d.loading && !d.refreshing })
	h.settle()
	if len(d.chapters) != 3 || !h.tt.HasText("第 3 话") || !h.tt.HasText(d.err(zh)) {
		t.Fatalf("刷新失败时应留着快照并说明：%d 话", len(d.chapters))
	}
	h.fake.SetFailOperation("MangaDetail", false)
	h.click(zh.CommonRetry())
	h.until("重试成功", func() bool { return d.err == nil && !d.refreshing && len(d.chapters) == 5 })
}

// 不在书库的作品不存；退出登录后详情快照一起删掉。
func TestDetailSnapOnlyLibraryAndDroppedOnSignOut(t *testing.T) {
	h, m := detailSnapHarness(t)
	stray := &manga{id: 99, title: "书库外的作品"}
	d := h.a.openDetail(stray)
	h.until("书库外的详情", func() bool { return !d.refreshing })
	act(h.a.closeDetail)()
	h.settle()
	if _, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 99); ok {
		t.Fatal("书库外的作品存了详情快照")
	}
	if _, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, m.id); !ok {
		t.Fatal("没能造出书库作品的快照")
	}
	h.a.signOut()
	if _, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, m.id); ok {
		t.Fatal("退出登录后详情快照还在")
	}
}

// 按快照进阅读器时页书签还是旧的：最新的到之前不让改（整份覆盖会删掉别处加的），到了按章节 id 合进来再改。
func TestPageBookmarkWaitsForFreshDetail(t *testing.T) {
	h, m := detailSnapHarness(t)
	id := apitest.ChapterID(1, 3)
	other := h.fake.ChapterState(id)
	other.PageBookmarks = map[string]string{apitest.PageBookmarkKey(apitest.UserID): "4"}
	h.fake.SetChapter(id, other) // 别处在快照之后加的
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.a.readChapterByID(m, id, entryUpdate, func() {})
	h.until("按快照进阅读器", func() bool { return h.a.reader != nil })
	r := h.a.reader
	h.a.togglePageBookmark(r.d, r.pages[r.index].ch, 0)
	if h.fake.Requests("SetPageBookmarks") != 0 || r.bookmarkError != zh.DetailBookmarkSyncing() {
		t.Fatalf("按快照里的旧页书签写了：%q", r.bookmarkError)
	}
	release()
	h.until("最新的合进来", func() bool { return r.d.fresh })
	if len(r.d.chapters) != 3 {
		t.Fatal("阅读器开着时换了章节列表")
	}
	h.a.togglePageBookmark(r.d, r.pages[r.index].ch, 0)
	h.until("页书签写好", func() bool {
		return h.fake.ChapterState(id).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] == "0,4"
	})
}

// 按快照直接进阅读器时章节列表不换；离开后在后台取最新的存成快照，下次进来是新列表。
func TestDetachedReaderRefreshesSnapOnLeave(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.a.readChapterByID(m, apitest.ChapterID(1, 3), entryUpdate, func() {})
	h.until("按快照进阅读器", func() bool { return h.a.reader != nil })
	release()
	h.until("合进最新的", func() bool { return h.a.reader.d.fresh })
	if len(h.a.reader.d.chapters) != 3 {
		t.Fatal("阅读器开着时换了章节列表")
	}
	act(h.a.leaveReader)()
	h.until("快照换成最新的", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
		return ok && len(s.Chapters) == 5
	})
}

// 取最新详情失败后，改页书签时重取；取到了才放开。
func TestPageBookmarkRetriesFailedSync(t *testing.T) {
	h, m := detailSnapHarness(t)
	h.fake.SetFailOperation("MangaDetail", true)
	h.a.readChapterByID(m, apitest.ChapterID(1, 3), entryUpdate, func() {})
	h.until("按快照进阅读器，取最新的失败", func() bool {
		return h.a.reader != nil && !h.a.reader.d.refreshing
	})
	r := h.a.reader
	before := h.fake.Requests("MangaDetail")
	h.fake.SetFailOperation("MangaDetail", false)
	h.a.togglePageBookmark(r.d, r.pages[r.index].ch, 0)
	if h.fake.Requests("SetPageBookmarks") != 0 {
		t.Fatal("没同步就写了页书签")
	}
	h.until("重取成功", func() bool { return r.d.fresh })
	if h.fake.Requests("MangaDetail") <= before {
		t.Fatal("改页书签时没有重取")
	}
	h.a.togglePageBookmark(r.d, r.pages[r.index].ch, 0)
	h.until("页书签写好", func() bool { return h.fake.Requests("SetPageBookmarks") == 1 })
}

// 详情没打开时写成的进度（从更新、历史读完离开后最后一次写回来）补进快照。
func TestProgressPatchesClosedDetailSnap(t *testing.T) {
	h, _ := detailSnapHarness(t)
	h.a.markChapterIDs([]int{apitest.ChapterID(1, 2)}, true, func(error) {})
	h.until("补进快照", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
		return ok && s.Chapters[1].Read
	})
	if s, _ := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1); len(s.Chapters) != 3 || !s.Chapters[2].Read {
		t.Fatal("补的时候丢了快照里原有的进度")
	}
}

// 交给后台存的快照不和详情共用 map：之后详情里改页书签不影响正在存的那份。
func TestDetailSnapDoesNotShareMaps(t *testing.T) {
	d := &detail{chapters: []chapter{{id: 1, pageMarks: []int{1}}}, genres: []string{"甲"}}
	s := snapOfDetail(d)
	d.chapters[0].pageMarks[0] = 2
	d.genres[0] = "乙"
	if s.Chapters[0].PageMarks[0] != 1 || s.Genres[0] != "甲" {
		t.Fatal("快照和详情共用了 map 或切片")
	}
}

// 从更新、历史进阅读器：快照里有这一话就不等服务端。
func TestReadChapterByIDUsesSnap(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.a.readChapterByID(m, apitest.ChapterID(1, 3), entryUpdate, func() {})
	h.until("按快照进阅读器", func() bool { return h.a.reader != nil })
	if r := h.a.reader; r.d.chapters[r.pages[r.index].ch].id != apitest.ChapterID(1, 3) {
		t.Fatal("开的不是要读的那一话")
	}
}

// 话号随快照原样存取：0 是真有的第 0 话，-1 是不知道（Suwayomi 的详情不带话号）。
// 没有话号的旧格式快照不用，否则各话都会读成第 0 话。
func TestDetailSnapKeepsChapterNumbers(t *testing.T) {
	h, _ := detailSnapHarness(t)
	s, _ := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
	suwayomi := &detail{}
	s.fill(suwayomi)
	for _, c := range suwayomi.chapters {
		if c.number != -1 {
			t.Fatalf("Suwayomi 的话号应为不知道（-1），第 %d 话是 %v", c.order, c.number)
		}
	}

	d := &detail{}
	d.fill(backend.MangaDetail{Chapters: []backend.Chapter{{ID: 1, Number: 0}, {ID: 2, Number: 10.5}, {ID: 3, Number: -1}}})
	snaps, owner := h.a.snaps, h.owner()
	if err := snaps.Save(snaps.Ticket(), detailSnapName(7), owner, detailSnapVersion(backend.Shiki), snapOfDetail(d)); err != nil {
		t.Fatal(err)
	}
	s, ok := loadDetailSnap(snaps, owner, backend.Shiki, 7)
	if !ok {
		t.Fatal("快照没读出来")
	}
	got := &detail{}
	s.fill(got)
	for i, want := range []float64{0, 10.5, -1} {
		if got.chapters[i].number != want {
			t.Fatalf("第 %d 话的话号 = %v，应为 %v", i+1, got.chapters[i].number, want)
		}
	}

	if err := snaps.Save(snaps.Ticket(), detailSnapName(8), owner, snapVersion(backend.Shiki, "3"), snapOfDetail(d)); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadDetailSnap(snaps, owner, backend.Shiki, 8); ok {
		t.Fatal("不带话号的旧格式快照不该再用")
	}
}
