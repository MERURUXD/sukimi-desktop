package app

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
	h.until("library", func() bool { return h.a.mangaByID(1) != nil })
	m := h.a.mangaByID(1)
	d := h.a.openDetail(m)
	h.until("manga details", func() bool { return !d.loading && !d.refreshing })
	h.a.markChapters(d, []int{2}, true)
	h.until("mark-as-read saved", func() bool {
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
	h.until("snapshot displayed first", func() bool { return !d.loading })
	if !d.refreshing || len(d.chapters) != 3 || !d.chapters[2].read {
		t.Fatalf("Snapshot should contain the previous three chapters with chapter 3 read: refreshing=%t, %d chapters", d.refreshing, len(d.chapters))
	}
	h.settle()
	if !h.tt.HasText("第 3 话") {
		t.Fatal("Chapters from the snapshot were not listed")
	}
	release()
	h.until("latest version shown", func() bool { return !d.refreshing && len(d.chapters) == 5 })
	h.until("latest version saved too", func() bool {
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
	h.until("reader opened from snapshot", func() bool { return h.a.reader != nil })
	if r := h.a.reader; r.here().id != apitest.ChapterID(1, 2) {
		t.Fatalf("Expected to resume chapter 2, opened %d", r.here().id)
	}
	release()
	h.until("latest version received", func() bool { return d.refetch })
	if len(d.chapters) != 3 {
		t.Fatal("Chapter list changed while the reader was open")
	}
	act(h.a.leaveReader)()
	h.until("updated details after closing the reader", func() bool { return !d.refreshing && !d.refetch && len(d.chapters) == 5 })
}

// 等最新详情期间写了进度：取回来的可能是写之前的，再取一次，不把刚标的已读盖回去。
func TestDetailSnapRefetchesAfterWriteDuringRefresh(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	d := h.a.openDetail(m)
	h.until("snapshot displayed first", func() bool { return !d.loading })
	before := h.fake.Requests("MangaDetail")
	h.a.markChapters(d, []int{2}, false)
	h.until("mark-as-unread completed", func() bool { return !d.chapters[2].read && !h.a.libraryWriting })
	release()
	h.until("repeat fetch", func() bool { return !d.refreshing && len(d.chapters) == 5 })
	if got := h.fake.Requests("MangaDetail") - before; got < 2 {
		t.Fatalf("Only fetched fresh details %d times after writing progress", got)
	}
	if d.chapters[2].read {
		t.Fatal("A stale details response overwrote the chapter just marked unread")
	}
}

func TestDetailSnapKeptWhenRefreshFails(t *testing.T) {
	h, m := detailSnapHarness(t)
	h.fake.SetFailOperation("MangaDetail", true)
	d := h.a.openDetail(m)
	h.until("failed refresh with snapshot still visible", func() bool { return d.err != nil && !d.loading && !d.refreshing })
	h.settle()
	if len(d.chapters) != 3 || !h.tt.HasText("第 3 话") || !h.tt.HasText(d.err(zh)) {
		t.Fatalf("Refresh failure should preserve the snapshot and show a notice: %d chapters", len(d.chapters))
	}
	h.fake.SetFailOperation("MangaDetail", false)
	h.click(zh.CommonRetry())
	h.until("retry success", func() bool { return d.err == nil && !d.refreshing && len(d.chapters) == 5 })
}

// 不在书库的作品不存；退出登录后详情快照一起删掉。
func TestDetailSnapOnlyLibraryAndDroppedOnSignOut(t *testing.T) {
	h, m := detailSnapHarness(t)
	stray := &manga{id: 99, title: "书库外的作品"}
	d := h.a.openDetail(stray)
	h.until("details for manga outside the library", func() bool { return !d.refreshing })
	act(h.a.closeDetail)()
	h.settle()
	if _, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 99); ok {
		t.Fatal("Details snapshot was saved for a title outside the library")
	}
	if _, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, m.id); !ok {
		t.Fatal("Could not create a snapshot for a library title")
	}
	h.a.signOut()
	if _, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, m.id); ok {
		t.Fatal("Details snapshot remained after signing out")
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
	h.until("reader opened from snapshot", func() bool { return h.a.reader != nil })
	r := h.a.reader
	h.a.togglePageBookmark(r.d, r.here().id, 0)
	if h.fake.Requests("SetPageBookmarks") != 0 || r.bookmarkError != zh.DetailBookmarkSyncing() {
		t.Fatalf("A page bookmark was written based on stale snapshot data: %q", r.bookmarkError)
	}
	release()
	h.until("latest data merged", func() bool { return r.d.fresh })
	if len(r.d.chapters) != 3 {
		t.Fatal("Chapter list changed while the reader was open")
	}
	h.a.togglePageBookmark(r.d, r.here().id, 0)
	h.until("page bookmark written", func() bool {
		return h.fake.ChapterState(id).PageBookmarks[apitest.PageBookmarkKey(apitest.UserID)] == "0,4"
	})
}

// 按快照直接进阅读器时章节列表不换；离开后在后台取最新的存成快照，下次进来是新列表。
func TestDetachedReaderRefreshesSnapOnLeave(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.a.readChapterByID(m, apitest.ChapterID(1, 3), entryUpdate, func() {})
	h.until("reader opened from snapshot", func() bool { return h.a.reader != nil })
	release()
	h.until("merge with latest data", func() bool { return h.a.reader.d.fresh })
	if len(h.a.reader.d.chapters) != 3 {
		t.Fatal("Chapter list changed while the reader was open")
	}
	act(h.a.leaveReader)()
	h.until("snapshot replaced with fresh details", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
		return ok && len(s.Chapters) == 5
	})
}

// 取最新详情失败后，改页书签时重取；取到了才放开。
func TestPageBookmarkRetriesFailedSync(t *testing.T) {
	h, m := detailSnapHarness(t)
	h.fake.SetFailOperation("MangaDetail", true)
	h.a.readChapterByID(m, apitest.ChapterID(1, 3), entryUpdate, func() {})
	h.until("reader opened from snapshot and fresh details request failed", func() bool {
		return h.a.reader != nil && !h.a.reader.d.refreshing
	})
	r := h.a.reader
	before := h.fake.Requests("MangaDetail")
	h.fake.SetFailOperation("MangaDetail", false)
	h.a.togglePageBookmark(r.d, r.here().id, 0)
	if h.fake.Requests("SetPageBookmarks") != 0 {
		t.Fatal("Page bookmark was written before syncing")
	}
	h.until("refetch success", func() bool { return r.d.fresh })
	if h.fake.Requests("MangaDetail") <= before {
		t.Fatal("Editing a page bookmark did not trigger a refetch")
	}
	h.a.togglePageBookmark(r.d, r.here().id, 0)
	h.until("page bookmark written", func() bool { return h.fake.Requests("SetPageBookmarks") == 1 })
}

// 详情没打开时写成的进度（从更新、历史读完离开后最后一次写回来）补进快照。
func TestProgressPatchesClosedDetailSnap(t *testing.T) {
	h, _ := detailSnapHarness(t)
	h.a.markChapterIDs([]int{apitest.ChapterID(1, 2)}, true, func(error) {})
	h.until("snapshot updated", func() bool {
		s, ok := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1)
		return ok && s.Chapters[1].Read
	})
	if s, _ := loadDetailSnap(h.a.snaps, h.owner(), backend.Suwayomi, 1); len(s.Chapters) != 3 || !s.Chapters[2].Read {
		t.Fatal("Updating the snapshot lost previously saved reading progress")
	}
}

// 交给后台存的快照不和详情共用 map：之后详情里改页书签不影响正在存的那份。
func TestDetailSnapDoesNotShareMaps(t *testing.T) {
	d := &detail{chapters: []chapter{{id: 1, pageMarks: []int{1}}}, genres: []string{"甲"}}
	s := snapOfDetail(d)
	d.chapters[0].pageMarks[0] = 2
	d.genres[0] = "乙"
	if s.Chapters[0].PageMarks[0] != 1 || s.Genres[0] != "甲" {
		t.Fatal("The snapshot and live details shared a map or slice")
	}
}

// 从更新、历史进阅读器：快照里有这一话就不等服务端。
func TestReadChapterByIDUsesSnap(t *testing.T) {
	h, m := detailSnapHarness(t)
	release := h.fake.Hold("MangaDetail")
	defer release()
	h.a.readChapterByID(m, apitest.ChapterID(1, 3), entryUpdate, func() {})
	h.until("reader opened from snapshot", func() bool { return h.a.reader != nil })
	if r := h.a.reader; r.here().id != apitest.ChapterID(1, 3) {
		t.Fatal("Opened the wrong chapter")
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
			t.Fatalf("Suwayomi chapter numbers should be unknown (-1); chapter %d has number %v", c.order, c.number)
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
		t.Fatal("Could not load snapshot")
	}
	got := &detail{}
	s.fill(got)
	for i, want := range []float64{0, 10.5, -1} {
		if got.chapters[i].number != want {
			t.Fatalf("Chapter %d number = %v, want %v", i+1, got.chapters[i].number, want)
		}
	}

	if err := snaps.Save(snaps.Ticket(), detailSnapName(8), owner, snapVersion(backend.Shiki, "3"), snapOfDetail(d)); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadDetailSnap(snaps, owner, backend.Shiki, 8); ok {
		t.Fatal("Legacy snapshots without chapter numbers should not be used")
	}
}
