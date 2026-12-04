package main

import (
	"testing"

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
	h.a.pickBatchTarget(other, other.hits[1])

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
