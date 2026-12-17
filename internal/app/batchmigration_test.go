package app

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

// 整源迁移：书名对得上且只有一个的自动选上，有几个同名的由用户选；迁的时候已读按话号对得上的
// 移出旧条目，有已读对不上的那一部保留旧条目。
func TestBatchMigrationMatchesAndMoves(t *testing.T) {
	h := isolatedLibraryHarness(t)
	// 书库里 1、3 两部都在图源 2
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	// 目标图源 3：「虚构作品 1」只有一个同名，「虚构作品 3」有两个
	for id, title := range map[int]string{801: "虚构作品 1", 802: "虚构作品 3", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	// 1 读过的第 1 话在 801 上有；3 读过的第 99 话在 803 上没有
	for _, id := range []int{1, 801, 3, 803} {
		for k := 1; k <= 2; k++ {
			migrationChapter(h, apitest.ChapterID(id, k), float64(k), false, false)
		}
	}
	migrationChapter(h, apitest.ChapterID(1, 1), 1, true, false)
	migrationChapter(h, apitest.ChapterID(3, 1), 99, true, false)

	var src librarySource
	for _, s := range h.a.librarySources() {
		if s.id == "2" {
			src = s
		}
	}
	if src.count != 2 {
		t.Fatalf("Library sources: %+v", h.a.librarySources())
	}
	h.a.screen = screenMain
	openSettingsTab(h, "sources")
	h.click(zh.MigrationBatchStart(src.name))
	b := h.a.batchMig
	if b == nil || len(b.items) != 2 {
		t.Fatalf("Whole-source migration sheet: %+v", b)
	}
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	one, other := b.items[0], b.items[1]
	if one.from.id != 1 || one.to == nil || one.to.id != 801 {
		t.Fatalf("The unique exact title match was not selected automatically: %+v", one)
	}
	if other.to != nil || len(other.hits) != 2 {
		t.Fatalf("Two identical title matches should prevent automatic selection: %+v", other)
	}
	if b.chosen() != 1 {
		t.Fatalf("Selected %d titles", b.chosen())
	}
	// 待选的排在前面，选好后回到其余里
	if pick, rest := b.grouped(); !slices.Equal(pick, []*batchItem{other}) || !slices.Equal(rest, []*batchItem{one}) {
		t.Fatalf("Pending selection groups: %v / %v", pick, rest)
	}
	h.a.pickBatchTarget(other, other.hits[1])
	if pick, _ := b.grouped(); len(pick) != 0 {
		t.Fatalf("An item still awaited selection after a choice was made: %v", pick)
	}

	h.a.startBatch()
	if !b.running() || !h.a.migrationActive() {
		t.Fatal("Migration did not start")
	}
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if one.state != batchMigrated || other.state != batchKept {
		t.Fatalf("Unexpected results: %d %d (%v)", one.state, other.state, other.err)
	}
	if h.a.mangaByID(1) != nil || h.a.mangaByID(801) == nil {
		t.Fatal("The matched title was not replaced with the new entry")
	}
	if h.a.mangaByID(3) == nil || h.a.mangaByID(other.to.id) == nil {
		t.Fatal("Unmatched read chapters should leave the old entry in the library and add the new entry")
	}
	if c := h.fake.ChapterState(apitest.ChapterID(801, 1)); !c.Read {
		t.Fatal("Read state was not migrated")
	}
}

// 一部迁失败不挡下一部；失败的留在面板上，可以再迁。
func TestBatchMigrationContinuesAfterFailure(t *testing.T) {
	h := isolatedLibraryHarness(t)
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	// 801 实际是本地漫画：迁过去会被拒绝
	for id, src := range map[int]int{801: 0, 802: 3} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = map[int]string{801: "虚构作品 1", 802: "虚构作品 3"}[id], src, 0
		h.fake.SetManga(id, m)
	}
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	if b.chosen() != 2 {
		t.Fatalf("Selected %d titles: %+v %+v", b.chosen(), b.items[0], b.items[1])
	}
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	failed, moved := b.items[0], b.items[1]
	if failed.state != batchFailed || failed.err == nil || moved.state != batchMigrated {
		t.Fatalf("Unexpected results: %d %d", failed.state, moved.state)
	}
	if h.a.mangaByID(1) == nil || h.a.mangaByID(3) != nil {
		t.Fatal("Failed titles should stay unchanged; successful titles should leave the library at their old source")
	}
	if b.chosen() != 1 {
		t.Fatalf("Failed titles should remain eligible for retry: %d titles still eligible", b.chosen())
	}
}

// readyBatch 让书库里图源 2 有「虚构作品 1」「虚构作品 3」两部，目标图源 3 上各有唯一同名的 801、803，
// 话号都对得上；返回搜完、两部都选好了的整源迁移。
func readyBatch(t *testing.T, h *harness) *batchMigration {
	t.Helper()
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	for id, title := range map[int]string{801: "虚构作品 1", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	for _, id := range []int{1, 801, 3, 803} {
		for k := 1; k <= 2; k++ {
			migrationChapter(h, apitest.ChapterID(id, k), float64(k), false, false)
		}
	}
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	if b.chosen() != 2 {
		t.Fatalf("Selected %d titles", b.chosen())
	}
	return b
}

func TestBatchMigrationLinkedMangaNotice(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.screen = screenMain
	b := readyBatch(t, h)
	if len(b.items) != 2 {
		t.Fatalf("Expected two batch rows; got %d", len(b.items))
	}

	works := newMemWorks(h.a.conn)
	h.a.conn = works
	companion := apitest.FakeManga(804)
	companion.Title, companion.Source, companion.InLibraryAt = "Another source entry", 2, 0
	h.fake.SetManga(804, companion)
	var groups []backend.Work
	for _, ids := range [][]int{{1, 2}, {803, 804}} {
		w, err := works.CreateWork(t.Context(), backend.WorkEdit{PrimaryMangaID: ids[0], MangaIDs: ids})
		if err != nil {
			t.Fatal(err)
		}
		groups = append(groups, w)
	}

	before := migrationWrites(h)
	h.click(zh.MigrationBatchRun(2))
	h.until("whole-source migration to finish", func() bool {
		return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending()
	})
	for i, it := range b.items {
		wantTarget := []int{801, 803}[i]
		if it.state != batchFailed || it.err == nil || it.to == nil || it.to.id != wantTarget {
			t.Fatalf("Item %d should fail and retain target %d: %+v", i, wantTarget, it)
		}
		if _, err := readMigrationMarks(t.Context(), works, migrationPair{it.from.id, it.to.id}); !errors.Is(err, backend.ErrRejected) {
			t.Errorf("Linked manga guard returned %v; want ErrRejected", err)
		}
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Errorf("Linked titles triggered migration writes: %v -> %v", before, after)
	}
	for _, w := range groups {
		got, err := works.Work(t.Context(), w.ID)
		if err != nil || got.Revision != w.Revision || got.PrimaryMangaID != w.PrimaryMangaID || !slices.Equal(got.MangaIDs, w.MangaIDs) {
			t.Errorf("Linked work %d changed: %+v, %v; want %+v", w.ID, got, err, w)
		}
	}

	for _, tc := range []struct {
		lang string
		want []string
	}{
		{"en", []string{"Original manga belongs to a work group. See Work sources.", "Target manga belongs to a work group. See Work sources."}},
		{"zh-Hans", []string{"原漫画已属于作品分组，可在「作品来源」查看。", "目标漫画已属于作品分组，可在「作品来源」查看。"}},
	} {
		h.a.shell.locale = func() string { return tc.lang }
		h.tt.SetLocale(tc.lang)
		h.tt.Frame()
		m := locales.In(tc.lang)
		for i, want := range tc.want {
			if got := b.items[i].err(m); got != want || !h.tt.HasExactText(want) {
				t.Errorf("%s result for item %d = %q (visible: %t); want visible %q", tc.lang, i, got, h.tt.HasExactText(got), want)
			}
		}
	}
}

// 排着队的也锁住；迁移中关掉面板，迁完结果还在，从设置里能再打开。
func TestBatchMigrationHoldsQueuedAndReopens(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.screen = screenMain
	b := readyBatch(t, h)
	h.a.startBatch()
	if !h.a.migrationOwns(1) || !h.a.migrationOwns(3) || !h.a.migrationOwns(803) {
		t.Fatal("The queued title was not locked")
	}
	h.a.closeBatchMigration()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	openSettingsTab(h, "sources")
	h.tt.Frame()
	if h.a.batchMig != b || b.open {
		t.Fatal("Closing the sheet during migration discarded the finished results")
	}
	h.click(zh.MigrationBatchShowFull("虚构图源"))
	if !b.open || b.items[0].state != batchMigrated {
		t.Fatalf("Reopened: %v; results: %d", b.open, b.items[0].state)
	}
}

// 开始退出时整批迁完当前这部就停。
func TestBatchMigrationStopsOnQuit(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := readyBatch(t, h)
	h.a.startBatch()
	h.a.stopBatchForQuit()
	h.until("operation stopped", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if b.items[1].state != batchReady {
		t.Fatalf("Migration continued with queued titles during quit: %d", b.items[1].state)
	}
}

// 旧条目移出后清理标记失败：再迁只做清理，不重发迁移。
func TestBatchMigrationRetriesCleanupOnly(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	var mu sync.Mutex
	failDelete, failRead := true, false
	trackingResponses(t, h, func(op string, body []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case op == "DeleteGlobalMetas" && failDelete:
			failDelete = false
			return []byte(`{"errors":[{"message":"清理回包丢失"}]}`)
		case op == "GlobalMetasByKeys" && failRead:
			failRead = false
			return []byte(`{"errors":[{"message":"读标记失败"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.sourceRemoved || h.a.mangaByID(1) != nil {
		t.Fatalf("After cleanup failed: %d removed=%v", it.state, it.mig.sourceRemoved)
	}
	// 没收尾的这一部目标定死：换不了目标，换目标图源重搜也不动它
	pinned := it.to
	h.a.pickBatchTarget(it, nil)
	h.a.matchBatch("3")
	h.until("repeat search completion", func() bool { return !b.searching() })
	if it.to != pinned || it.state != batchFailed || !it.mig.sourceRemoved {
		t.Fatalf("The title with unfinished cleanup changed targets: %+v %d", it.to, it.state)
	}
	b.items[1].to, b.items[1].state = nil, batchSkipped
	before := migrationWrites(h)
	// 只做清理的重试读标记就失败了：不该丢掉还要删的键
	mu.Lock()
	failRead = true
	mu.Unlock()
	h.a.startBatch()
	h.until("cleanup retry failure", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchFailed || !it.mig.sourceRemoved || len(it.mig.cleanupKeys) == 0 {
		t.Fatalf("After rereading for the cleanup retry failed: %d removed=%v list=%v", it.state, it.mig.sourceRemoved, it.mig.cleanupKeys)
	}
	h.a.startBatch()
	h.until("repeat migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.mig.sourceRemoved {
		t.Fatalf("After retrying migration: %d removed=%v (%v)", it.state, it.mig.sourceRemoved, it.err)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.later.1.1"); ok {
		t.Fatal("The old title's marks were not cleared")
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("Retrying cleanup repeated the migration writes: %v -> %v", before, after)
	}
}

// 搜索结果还有下一页时唯一同名的不自动选：后面几页可能还有同名的。
func TestBatchMigrationLeavesPagedMatchToUser(t *testing.T) {
	h := isolatedLibraryHarness(t)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "FetchSourceManga" {
			return bytes.Replace(body, []byte(`"hasNextPage":false`), []byte(`"hasNextPage":true`), 1)
		}
		return body
	})
	m := apitest.FakeManga(801)
	m.Title, m.Source, m.InLibraryAt = "虚构作品 1", 3, 0
	h.fake.SetManga(801, m)
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 1})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("search completion", func() bool { return !b.searching() })
	it := b.items[0]
	if it.to != nil || !slices.ContainsFunc(it.hits, func(x *manga) bool { return x.id == 801 }) {
		t.Fatalf("A match was selected automatically even though more results were available: %+v", it.to)
	}
}

// 移出旧条目的回包丢了、随后的重读也失败：再迁先读一次，确认已移出后只做清理，不重发迁移。
func TestBatchMigrationReconcilesUnconfirmedRemoval(t *testing.T) {
	h := isolatedLibraryHarness(t)
	const oldKey = "sukimi.later.1.1"
	h.fake.SetGlobalMeta(oldKey, "1000")
	var offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch op {
		case "RemoveLibraryMangas":
			offline.Store(true)
		case "MigrationManga", "Library":
			if !offline.Load() {
				return body
			}
		default:
			return body
		}
		return []byte(`{"errors":[{"message":"虚构断线"}]}`)
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.removeAttempted || len(it.mig.cleanupKeys) == 0 {
		t.Fatalf("After unconfirmed removal: %d %+v", it.state, it.mig.migrationRecovery)
	}
	if _, ok := h.fake.GlobalMeta(oldKey); !ok {
		t.Fatal("Unconfirmed removal should not clear marks on the old entry")
	}
	before := migrationWrites(h)
	offline.Store(false)
	h.a.startBatch()
	h.until("repeat migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.mig.removeAttempted || it.mig.sourceRemoved {
		t.Fatalf("After retrying migration: %d %+v (%v)", it.state, it.mig.migrationRecovery, it.err)
	}
	after := migrationWrites(h)
	// 各种写入的次数：只有最后一项（删标记）多了一次
	last := len(before) - 1
	if !slices.Equal(after[:last], before[:last]) || after[last] != before[last]+1 {
		t.Fatalf("Retrying migration should only clear marks on the old entry: %v -> %v", before, after)
	}
	if _, ok := h.fake.GlobalMeta(oldKey); ok {
		t.Fatal("The old title's marks were not cleared")
	}
}

// 迁移写完了但结果没读全：这一部算没读全、可以再迁；再迁只重读，不重发迁移。
func TestBatchMigrationRereadsUnconfirmedResult(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	var offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch op {
		case "DeleteGlobalMetas":
			offline.Store(true)
		case "MigrationManga", "Library":
			if offline.Load() {
				return []byte(`{"errors":[{"message":"虚构断线"}]}`)
			}
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchUnconfirmed || it.mig.refreshError == nil || !it.pinned() || b.chosen() != 1 {
		t.Fatalf("Incomplete results should be flagged and allow a migration retry: %d %+v", it.state, it.mig)
	}
	if status, problem := batchStatus(zh, b, it); !problem || status == "" {
		t.Fatalf("Incomplete result status: %q problem=%v", status, problem)
	}
	before := migrationWrites(h)
	offline.Store(false)
	h.a.startBatch()
	h.until("reload completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.pinned() {
		t.Fatalf("After rereading the result: %d %+v (%v)", it.state, it.mig, it.err)
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("Rereading the result should not write again: %v -> %v", before, after)
	}
}

// 迁好一部就重读作品标记：整批还在迁后面的时，这一部的新条目已经按搬过去的 NSFW 标记判断。
func TestBatchMigrationMarksEachTargetBeforeTheNext(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.m.1", "1")
	h.a.loadMarks(marks.NSFW)
	h.until("updated reading progress", func() bool { return h.a.nsfwKnown() && h.a.isNSFW(h.a.mangaByID(1)) })
	var adds atomic.Int32
	release := make(chan struct{})
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "AddLibraryManga" && adds.Add(1) == 2 {
			<-release // 卡住第二部
		}
		return body
	})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	b := readyBatch(t, h)
	h.a.startBatch()
	h.until("First title migrated and marks reloaded", func() bool {
		m := h.a.mangaByID(801)
		return b.items[0].state == batchMigrated && m != nil && h.a.isNSFW(m)
	})
	if !b.running() {
		t.Fatal("The second title should still be migrating")
	}
	close(release)
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
}

// 迁失败了、随后重读也失败：再迁要整部重做失败的那一步并移出旧条目，不能读全了就算迁好。
func TestBatchMigrationRedoesFailedMigrationAfterRereadFailure(t *testing.T) {
	h := isolatedLibraryHarness(t)
	var failed, offline atomic.Bool
	trackingResponses(t, h, func(op string, body []byte) []byte {
		switch {
		case op == "SetBookmarks" && !failed.Load():
			failed.Store(true)
			offline.Store(true)
			return []byte(`{"errors":[{"message":"虚构断线"}]}`)
		case (op == "MigrationManga" || op == "Library") && offline.Load():
			return []byte(`{"errors":[{"message":"虚构断线"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	migrationChapter(h, apitest.ChapterID(1, 1), 1, false, true)
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || it.mig.refreshError == nil {
		t.Fatalf("After a bookmark write and result reread failed: %d refreshError=%v", it.state, it.mig.refreshError != nil)
	}
	offline.Store(false)
	h.a.startBatch()
	h.until("repeat migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || h.a.mangaByID(1) != nil {
		t.Fatalf("After retrying migration: %d (%v), old entry still present=%v", it.state, it.err, h.a.mangaByID(1) != nil)
	}
	if !h.fake.ChapterState(apitest.ChapterID(801, 1)).Bookmarked {
		t.Fatal("The failed bookmark write was not retried")
	}
}

// 两部选了同一个目标：不开始，提示改选。
func TestBatchMigrationRefusesSharedTarget(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := readyBatch(t, h)
	h.a.pickBatchTarget(b.items[1], b.items[0].to)
	before := migrationWrites(h)
	h.a.startBatch()
	if b.running() || b.problem == nil || b.problem(zh) != zh.MigrationBatchSameTarget(b.items[0].to.title) {
		t.Fatalf("Two titles with the same target should not start migrating: running=%v", b.running())
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("No writes should have been issued: %v -> %v", before, after)
	}
}

// throttledConn 让前 limit 次搜索回图源限流。
type throttledConn struct {
	backend.Conn
	calls atomic.Int32
	limit int32
}

func (c *throttledConn) Browse(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
	if q.Listing == backend.Search && c.calls.Add(1) <= c.limit {
		return backend.Page[backend.Manga]{}, &backend.ServerError{Kind: backend.ErrUpstream,
			Detail: "plugin x: Request was throttled.", Err: errors.New("upstream")}
	}
	return c.Conn.Browse(ctx, q)
}

// throttledBatch 让图源 2 的两部在目标图源 3 上各有唯一同名，搜索前 limit 次被限流，开始搜索。
func throttledBatch(t *testing.T, h *harness, limit int32) (*batchMigration, *throttledConn) {
	t.Helper()
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("library reload", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	for id, title := range map[int]string{801: "虚构作品 1", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	conn := &throttledConn{Conn: h.a.conn, limit: limit}
	h.a.conn = conn
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("target sources list", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	return b, conn
}

// 被限流的那部等一阵自动重搜，整批跟着等；搜索中关掉面板在后台搜完，搜完提示。
func TestBatchMigrationWaitsOutThrottle(t *testing.T) {
	h := isolatedLibraryHarness(t)
	defer func(w time.Duration) { batchThrottleWait = w }(batchThrottleWait)
	batchThrottleWait = 30 * time.Millisecond
	b, conn := throttledBatch(t, h, 2)
	h.until("rate-limit wait", func() bool {
		return slices.ContainsFunc(b.items, func(it *batchItem) bool { return !it.retryAt.IsZero() })
	})
	h.a.closeBatchMigration()
	if h.a.batchMig != b || b.open || !b.keep {
		t.Fatal("Closing the sheet while searching should let the search continue in the background")
	}
	h.until("search completion", func() bool { return !b.searching() })
	for _, it := range b.items {
		if it.state != batchReady || it.to == nil || !it.retryAt.IsZero() {
			t.Fatalf("Search should retry and select a match automatically after rate limiting: %+v", it)
		}
	}
	if n := conn.calls.Load(); n != 4 {
		t.Fatalf("Got %d searches, want one per title plus two rate-limited attempts", n)
	}
	if h.shownText(zh.MigrationBatchSearchDone("虚构图源")) == "" {
		t.Fatal("Background search did not report completion")
	}
}

// 限流等待中可停止搜索，没搜完的留作失败，可逐部重试。
func TestBatchMigrationStopsThrottledSearch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b, conn := throttledBatch(t, h, 1)
	h.until("rate-limit wait", func() bool {
		return slices.ContainsFunc(b.items, func(it *batchItem) bool { return !it.retryAt.IsZero() })
	})
	h.a.stopBatchSearch()
	for _, it := range b.items {
		if it.state != batchSearchFailed || it.err(zh) != zh.MigrationBatchSearchStopped() {
			t.Fatalf("Stopping the search should mark it failed: %+v", it)
		}
	}
	h.a.searchBatchItem(b, b.items[0])
	h.until("search retry completion", func() bool { return b.items[0].state != batchSearching })
	if it := b.items[0]; it.state != batchReady || it.to == nil {
		t.Fatalf("The retry should find a match: %+v", it)
	}
	if n := conn.calls.Load(); n != 2 {
		t.Fatalf("Got %d searches, want one rate-limited attempt and one retry", n)
	}
}

func TestCarryNSFWSourceRespectsOverrides(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.3", "0")
	if err := carryNSFWSource(t.Context(), h.a.conn, "2", []string{"3", "4"}); err != nil {
		t.Fatal(err)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "0" {
		t.Fatalf("The target source's explicit off override was overwritten: %q", v)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.4"); v != "1" {
		t.Fatalf("The target source without an override did not inherit the mark: %q", v)
	}
	if err := carryNSFWSource(t.Context(), h.a.conn, "3", []string{"5"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := h.fake.GlobalMeta("sukimi.nsfw.1.s.5"); ok {
		t.Fatalf("The old source's explicit off override should not change other sources' defaults: %q", v)
	}
}

// 旧图源整个标了 NSFW：迁完新图源也标上，迁过去的作品照样按图源模糊；旧图源的标记留着。
func TestBatchMigrationCarriesSourceNSFW(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	b := readyBatch(t, h)
	h.a.startBatch()
	h.until("Migration complete and marks reloaded", func() bool {
		m := h.a.mangaByID(801)
		return b.phase == batchDone && !h.a.migrationActive() && m != nil && h.a.nsfwKnown() && h.a.isNSFW(m)
	})
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("The new source was not marked NSFW: %q", v)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.2"); v != "1" {
		t.Fatal("The old source's mark should be unchanged")
	}
	if b.problem != nil {
		t.Fatalf("Unexpected error: %s", b.problem(zh))
	}
}

// 没收尾的一部目标定死：整批改选了别的图源后重试，NSFW 只标到它实际迁去的图源。
// 收尾失败时新作品已入库，那次就标上。
func TestBatchMigrationCarriesNSFWToPinnedTarget(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	h.fake.SetGlobalMeta("sukimi.later.1.1", "1000")
	var mu sync.Mutex
	failDelete := true
	trackingResponses(t, h, func(op string, body []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		if op == "DeleteGlobalMetas" && failDelete {
			failDelete = false
			return []byte(`{"errors":[{"message":"清理回包丢失"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.sourceRemoved {
		t.Fatalf("After cleanup failed: %d removed=%v", it.state, it.mig.sourceRemoved)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("The new title is in the library, so the target source should be marked: %q", v)
	}
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.3", "") // 恢复默认，看重试会不会补上
	h.a.matchBatch("4")
	h.until("repeat search completion", func() bool { return !b.searching() })
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("cleanup retry completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated {
		t.Fatalf("After retrying cleanup: %d (%v)", it.state, it.err)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("The source actually used as the migration target was not marked: %q", v)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.nsfw.1.s.4"); ok {
		t.Fatal("The source currently selected for the batch received no titles and should not be marked")
	}
}

// 入库在服务端做成了、回包丢了：迁移后的重读确认目标在书库，目标图源照样标上。
func TestBatchMigrationCarriesNSFWWhenAddResponseLost(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	var mu sync.Mutex
	lose := true
	trackingResponses(t, h, func(op string, body []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		if op == "AddLibraryManga" && lose {
			lose = false
			return []byte(`{"errors":[{"message":"入库回包丢失"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("migration completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it := b.items[0]; it.state != batchFailed {
		t.Fatalf("A lost response from adding the title to the library should count as a failure: %d", it.state)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("Rereading confirmed the title is in the library, so the target source should be marked: %q", v)
	}
}

func TestBatchMigrationSingleRowRetryLeavesOthersUntouched(t *testing.T) {
	h := isolatedLibraryHarness(t)
	var failFirst atomic.Bool
	failFirst.Store(true)
	trackingResponses(t, h, func(op string, body []byte) []byte {
		if op == "AddLibraryManga" && failFirst.Swap(false) {
			return []byte(`{"errors":[{"message":"首次入库失败"}]}`)
		}
		return body
	})
	b := readyBatch(t, h)
	// 先只试迁第一部让其失败，再保留第二部为待迁，点第一部行内「重试」只重迁第一部。
	b.items[1].state = batchSkipped
	act(func() { h.a.startBatch() })()
	h.until("first item failure", func() bool { return b.phase == batchDone && !h.a.migrationActive() })
	if b.items[0].state != batchFailed {
		t.Fatalf("The first title should fail: %d", b.items[0].state)
	}
	b.items[1].state = batchReady
	act(func() { h.a.screen = screenMain })()
	h.tt.Frame()
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("The failed row has no inline retry button: %q", h.tt.Texts())
	}
	h.click(zh.CommonRetry())
	h.until("single-row retry completion", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if b.items[0].state != batchMigrated {
		t.Fatalf("The first title did not migrate after its row was retried: %d", b.items[0].state)
	}
	if b.items[1].state != batchReady {
		t.Fatalf("Retrying one row started another pending title: %d", b.items[1].state)
	}
}
