package main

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
	h.until("书库重读", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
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
		t.Fatalf("书库图源 %+v", h.a.librarySources())
	}
	h.a.screen = screenMain
	openSettingsTab(h, "sources")
	h.click(zh.MigrationBatchStart(src.name))
	b := h.a.batchMig
	if b == nil || len(b.items) != 2 {
		t.Fatalf("整源迁移面板 %+v", b)
	}
	h.until("目标图源列表", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("搜完", func() bool { return !b.searching() })
	one, other := b.items[0], b.items[1]
	if one.from.id != 1 || one.to == nil || one.to.id != 801 {
		t.Fatalf("唯一同名的没有自动选上：%+v", one)
	}
	if other.to != nil || len(other.hits) != 2 {
		t.Fatalf("两个同名的不该自动选：%+v", other)
	}
	if b.chosen() != 1 {
		t.Fatalf("选好 %d 部", b.chosen())
	}
	// 待选的排在前面，选好后回到其余里
	if pick, rest := b.grouped(); !slices.Equal(pick, []*batchItem{other}) || !slices.Equal(rest, []*batchItem{one}) {
		t.Fatalf("待选分组 %v / %v", pick, rest)
	}
	h.a.pickBatchTarget(other, other.hits[1])
	if pick, _ := b.grouped(); len(pick) != 0 {
		t.Fatalf("选好后不该还在待选：%v", pick)
	}

	h.a.startBatch()
	if !b.running() || !h.a.migrationActive() {
		t.Fatal("没有开始迁移")
	}
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if one.state != batchMigrated || other.state != batchKept {
		t.Fatalf("结果 %d %d（%v）", one.state, other.state, other.err)
	}
	if h.a.mangaByID(1) != nil || h.a.mangaByID(801) == nil {
		t.Fatal("对得上的没有移出旧条目、换上新条目")
	}
	if h.a.mangaByID(3) == nil || h.a.mangaByID(other.to.id) == nil {
		t.Fatal("有已读对不上的应保留旧条目并加上新条目")
	}
	if c := h.fake.ChapterState(apitest.ChapterID(801, 1)); !c.Read {
		t.Fatal("已读没有带过去")
	}
}

// 一部迁失败不挡下一部；失败的留在面板上，可以再迁。
func TestBatchMigrationContinuesAfterFailure(t *testing.T) {
	h := isolatedLibraryHarness(t)
	three := apitest.FakeManga(3)
	three.Source = 2
	h.fake.SetManga(3, three)
	h.a.loadLibrary()
	h.until("书库重读", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	// 801 实际是本地漫画：迁过去会被拒绝
	for id, src := range map[int]int{801: 0, 802: 3} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = map[int]string{801: "虚构作品 1", 802: "虚构作品 3"}[id], src, 0
		h.fake.SetManga(id, m)
	}
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("目标图源列表", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("搜完", func() bool { return !b.searching() })
	if b.chosen() != 2 {
		t.Fatalf("选好 %d 部：%+v %+v", b.chosen(), b.items[0], b.items[1])
	}
	h.a.startBatch()
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	failed, moved := b.items[0], b.items[1]
	if failed.state != batchFailed || failed.err == nil || moved.state != batchMigrated {
		t.Fatalf("结果 %d %d", failed.state, moved.state)
	}
	if h.a.mangaByID(1) == nil || h.a.mangaByID(3) != nil {
		t.Fatal("失败的不该动，成功的应移出旧条目")
	}
	if b.chosen() != 1 {
		t.Fatalf("失败的应能再迁：还剩 %d 部可迁", b.chosen())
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
	h.until("书库重读", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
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
	h.until("目标图源列表", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("搜完", func() bool { return !b.searching() })
	if b.chosen() != 2 {
		t.Fatalf("选好 %d 部", b.chosen())
	}
	return b
}

// 排着队的也锁住；迁移中关掉面板，迁完结果还在，从设置里能再打开。
func TestBatchMigrationHoldsQueuedAndReopens(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.a.screen = screenMain
	b := readyBatch(t, h)
	h.a.startBatch()
	if !h.a.migrationOwns(1) || !h.a.migrationOwns(3) || !h.a.migrationOwns(803) {
		t.Fatal("排着队的漫画没有锁住")
	}
	h.a.closeBatchMigration()
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	openSettingsTab(h, "sources")
	h.tt.Frame()
	if h.a.batchMig != b || b.open {
		t.Fatal("迁移中关掉面板后，迁完的结果被丢掉了")
	}
	h.click(zh.MigrationBatchShowFull("虚构图源"))
	if !b.open || b.items[0].state != batchMigrated {
		t.Fatalf("再打开 %v，结果 %d", b.open, b.items[0].state)
	}
}

// 开始退出时整批迁完当前这部就停。
func TestBatchMigrationStopsOnQuit(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b := readyBatch(t, h)
	h.a.startBatch()
	h.a.stopBatchForQuit()
	h.until("停下", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if b.items[1].state != batchReady {
		t.Fatalf("退出时还迁了后面的：%d", b.items[1].state)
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
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.sourceRemoved || h.a.mangaByID(1) != nil {
		t.Fatalf("清理失败后 %d removed=%v", it.state, it.mig.sourceRemoved)
	}
	// 没收尾的这一部目标定死：换不了目标，换目标图源重搜也不动它
	pinned := it.to
	h.a.pickBatchTarget(it, nil)
	h.a.matchBatch("3")
	h.until("重搜完", func() bool { return !b.searching() })
	if it.to != pinned || it.state != batchFailed || !it.mig.sourceRemoved {
		t.Fatalf("没收尾的一部被改了目标：%+v %d", it.to, it.state)
	}
	b.items[1].to, b.items[1].state = nil, batchSkipped
	before := migrationWrites(h)
	// 只做清理的重试读标记就失败了：不该丢掉还要删的键
	mu.Lock()
	failRead = true
	mu.Unlock()
	h.a.startBatch()
	h.until("清理重试失败", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchFailed || !it.mig.sourceRemoved || len(it.mig.cleanupKeys) == 0 {
		t.Fatalf("清理重试读失败后 %d removed=%v 清单 %v", it.state, it.mig.sourceRemoved, it.mig.cleanupKeys)
	}
	h.a.startBatch()
	h.until("再迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.mig.sourceRemoved {
		t.Fatalf("再迁后 %d removed=%v（%v）", it.state, it.mig.sourceRemoved, it.err)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.later.1.1"); ok {
		t.Fatal("旧作品的标记没有清掉")
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("清理重试重发了迁移写入：%v → %v", before, after)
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
	h.until("目标图源列表", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	h.until("搜完", func() bool { return !b.searching() })
	it := b.items[0]
	if it.to != nil || !slices.ContainsFunc(it.hits, func(x *manga) bool { return x.id == 801 }) {
		t.Fatalf("有下一页时自动选了 %+v", it.to)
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
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.removeAttempted || len(it.mig.cleanupKeys) == 0 {
		t.Fatalf("移出未确认后 %d %+v", it.state, it.mig.migrationRecovery)
	}
	if _, ok := h.fake.GlobalMeta(oldKey); !ok {
		t.Fatal("移出未确认时不该清理旧标记")
	}
	before := migrationWrites(h)
	offline.Store(false)
	h.a.startBatch()
	h.until("再迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.mig.removeAttempted || it.mig.sourceRemoved {
		t.Fatalf("再迁后 %d %+v（%v）", it.state, it.mig.migrationRecovery, it.err)
	}
	after := migrationWrites(h)
	// 各种写入的次数：只有最后一项（删标记）多了一次
	last := len(before) - 1
	if !slices.Equal(after[:last], before[:last]) || after[last] != before[last]+1 {
		t.Fatalf("再迁应只清理旧标记：%v → %v", before, after)
	}
	if _, ok := h.fake.GlobalMeta(oldKey); ok {
		t.Fatal("旧作品的标记没有清掉")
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
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchUnconfirmed || it.mig.refreshError == nil || !it.pinned() || b.chosen() != 1 {
		t.Fatalf("结果没读全应标出来并可再迁：%d %+v", it.state, it.mig)
	}
	if status, problem := batchStatus(zh, b, it); !problem || status == "" {
		t.Fatalf("没读全的状态 %q problem=%v", status, problem)
	}
	before := migrationWrites(h)
	offline.Store(false)
	h.a.startBatch()
	h.until("重读完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || it.pinned() {
		t.Fatalf("重读后 %d %+v（%v）", it.state, it.mig, it.err)
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("重读不该再写：%v → %v", before, after)
	}
}

// 迁好一部就重读作品标记：整批还在迁后面的时，这一部的新条目已经按搬过去的 NSFW 标记判断。
func TestBatchMigrationMarksEachTargetBeforeTheNext(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.m.1", "1")
	h.a.loadMarks(marks.NSFW)
	h.until("标记读到", func() bool { return h.a.nsfwKnown() && h.a.isNSFW(h.a.mangaByID(1)) })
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
	h.until("第一部迁完、标记重读", func() bool {
		m := h.a.mangaByID(801)
		return b.items[0].state == batchMigrated && m != nil && h.a.isNSFW(m)
	})
	if !b.running() {
		t.Fatal("第二部应还在迁")
	}
	close(release)
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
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
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || it.mig.refreshError == nil {
		t.Fatalf("书签写失败又读不全：%d refreshError=%v", it.state, it.mig.refreshError != nil)
	}
	offline.Store(false)
	h.a.startBatch()
	h.until("再迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated || h.a.mangaByID(1) != nil {
		t.Fatalf("再迁后 %d（%v），旧条目还在=%v", it.state, it.err, h.a.mangaByID(1) != nil)
	}
	if !h.fake.ChapterState(apitest.ChapterID(801, 1)).Bookmarked {
		t.Fatal("失败的书签没有重做")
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
		t.Fatalf("同一目标的两部不该开始：running=%v", b.running())
	}
	if after := migrationWrites(h); !slices.Equal(before, after) {
		t.Fatalf("不该发出写入：%v → %v", before, after)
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
	h.until("书库重读", func() bool { m := h.a.mangaByID(3); return !h.a.busy && m != nil && m.source == "2" })
	for id, title := range map[int]string{801: "虚构作品 1", 803: "虚构作品 3"} {
		m := apitest.FakeManga(id)
		m.Title, m.Source, m.InLibraryAt = title, 3, 0
		h.fake.SetManga(id, m)
	}
	conn := &throttledConn{Conn: h.a.conn, limit: limit}
	h.a.conn = conn
	h.a.openBatchMigration(librarySource{id: "2", name: "虚构图源", count: 2})
	b := h.a.batchMig
	h.until("目标图源列表", func() bool { return b.srcState.loaded })
	h.a.matchBatch("3")
	return b, conn
}

// 被限流的那部等一阵自动重搜，整批跟着等；搜索中关掉面板在后台搜完，搜完提示。
func TestBatchMigrationWaitsOutThrottle(t *testing.T) {
	h := isolatedLibraryHarness(t)
	defer func(w time.Duration) { batchThrottleWait = w }(batchThrottleWait)
	batchThrottleWait = 30 * time.Millisecond
	b, conn := throttledBatch(t, h, 2)
	h.until("限流等待", func() bool {
		return slices.ContainsFunc(b.items, func(it *batchItem) bool { return !it.retryAt.IsZero() })
	})
	h.a.closeBatchMigration()
	if h.a.batchMig != b || b.open || !b.keep {
		t.Fatal("搜索中关掉面板应在后台继续")
	}
	h.until("搜完", func() bool { return !b.searching() })
	for _, it := range b.items {
		if it.state != batchReady || it.to == nil || !it.retryAt.IsZero() {
			t.Fatalf("限流后应自动重搜并选上：%+v", it)
		}
	}
	if n := conn.calls.Load(); n != 4 {
		t.Fatalf("搜索 %d 次，应为两部各一次加两次限流", n)
	}
	if h.shownText(zh.MigrationBatchSearchDone("虚构图源")) == "" {
		t.Fatal("后台搜完应提示")
	}
}

// 限流等待中可停止搜索，没搜完的留作失败，可逐部重试。
func TestBatchMigrationStopsThrottledSearch(t *testing.T) {
	h := isolatedLibraryHarness(t)
	b, conn := throttledBatch(t, h, 1)
	h.until("限流等待", func() bool {
		return slices.ContainsFunc(b.items, func(it *batchItem) bool { return !it.retryAt.IsZero() })
	})
	h.a.stopBatchSearch()
	for _, it := range b.items {
		if it.state != batchSearchFailed || it.err(zh) != zh.MigrationBatchSearchStopped() {
			t.Fatalf("停止后应为搜索失败：%+v", it)
		}
	}
	h.a.searchBatchItem(b, b.items[0])
	h.until("重试搜完", func() bool { return b.items[0].state != batchSearching })
	if it := b.items[0]; it.state != batchReady || it.to == nil {
		t.Fatalf("重试应能搜到：%+v", it)
	}
	if n := conn.calls.Load(); n != 2 {
		t.Fatalf("搜索 %d 次，应为限流一次加重试一次", n)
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
		t.Fatalf("目标图源的显式关闭被覆盖：%q", v)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.4"); v != "1" {
		t.Fatalf("未设置的目标图源未继承标记：%q", v)
	}
	if err := carryNSFWSource(t.Context(), h.a.conn, "3", []string{"5"}); err != nil {
		t.Fatal(err)
	}
	if v, ok := h.fake.GlobalMeta("sukimi.nsfw.1.s.5"); ok {
		t.Fatalf("旧图源显式关闭不应改变其他图源的默认设置：%q", v)
	}
}

// 旧图源整个标了 NSFW：迁完新图源也标上，迁过去的作品照样按图源模糊；旧图源的标记留着。
func TestBatchMigrationCarriesSourceNSFW(t *testing.T) {
	h := isolatedLibraryHarness(t)
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.2", "1")
	b := readyBatch(t, h)
	h.a.startBatch()
	h.until("迁完、标记重读", func() bool {
		m := h.a.mangaByID(801)
		return b.phase == batchDone && !h.a.migrationActive() && m != nil && h.a.nsfwKnown() && h.a.isNSFW(m)
	})
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("新图源没标上 NSFW：%q", v)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.2"); v != "1" {
		t.Fatal("旧图源的标记不该动")
	}
	if b.problem != nil {
		t.Fatalf("不该报错：%s", b.problem(zh))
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
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	it := b.items[0]
	if it.state != batchFailed || !it.mig.sourceRemoved {
		t.Fatalf("清理失败后 %d removed=%v", it.state, it.mig.sourceRemoved)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("新作品已入库，目标图源该标上：%q", v)
	}
	h.fake.SetGlobalMeta("sukimi.nsfw.1.s.3", "") // 恢复默认，看重试会不会补上
	h.a.matchBatch("4")
	h.until("重搜完", func() bool { return !b.searching() })
	b.items[1].to, b.items[1].state = nil, batchSkipped
	h.a.startBatch()
	h.until("清理重试完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it.state != batchMigrated {
		t.Fatalf("清理重试后 %d（%v）", it.state, it.err)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("实际迁去的图源没标上：%q", v)
	}
	if _, ok := h.fake.GlobalMeta("sukimi.nsfw.1.s.4"); ok {
		t.Fatal("整批现在选的图源没迁去任何作品，不该标")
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
	h.until("迁完", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if it := b.items[0]; it.state != batchFailed {
		t.Fatalf("入库回包丢了该报失败：%d", it.state)
	}
	if v, _ := h.fake.GlobalMeta("sukimi.nsfw.1.s.3"); v != "1" {
		t.Fatalf("重读确认已入库，目标图源该标上：%q", v)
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
	h.until("首部失败", func() bool { return b.phase == batchDone && !h.a.migrationActive() })
	if b.items[0].state != batchFailed {
		t.Fatalf("首部应失败：%d", b.items[0].state)
	}
	b.items[1].state = batchReady
	act(func() { h.a.screen = screenMain })()
	h.tt.Frame()
	if !h.tt.HasText(zh.CommonRetry()) {
		t.Fatalf("失败行缺少就地重试按钮：%q", h.tt.Texts())
	}
	h.click(zh.CommonRetry())
	h.until("单行重试完成", func() bool { return b.phase == batchDone && !h.a.migrationActive() && !h.a.trackingPending() })
	if b.items[0].state != batchMigrated {
		t.Fatalf("单行重试后首部未迁成：%d", b.items[0].state)
	}
	if b.items[1].state != batchReady {
		t.Fatalf("单行重试误跑了另一部待迁项：%d", b.items[1].state)
	}
}
