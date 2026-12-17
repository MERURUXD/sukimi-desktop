package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// openSources 打开作品来源浮层。走菜单点开要滚到吸顶栏，这里直接调入口，和「更多 › 作品来源」同一条路。
func (u *unifiedHarness) openSources() {
	u.t.Helper()
	act(func() { u.a.openWorkSources(u.a.detail) })()
	u.until("Work Sources overlay", func() bool { return u.a.detail.work.open && !u.a.detail.work.loading })
	u.settle()
}

// 来源行写出这个来源读到哪一话、比合并后少几话：A 有 1–10 话、读到第 3 话，B 有 1–30 话、还没读过。
// 打开浮层不再取任何成员的章节。
func TestWorkSourcesCoverageAndProgress(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10), read: []string{"第3话"}},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	))
	fetched := u.fetches.Load()
	u.openSources()
	behind := joinNonEmpty(" · ", zh.WorkSourceReadTo(zh.DetailChapterNumbered("3")), zh.WorkSourceLacks(20))
	if !u.tt.HasExactText(behind) {
		t.Fatalf("Row A should say %q: %q", behind, u.tt.Texts())
	}
	if !u.tt.HasExactText(zh.WorkSourceNotStarted()) {
		t.Fatalf("Row B with all chapters and no progress should say only %s: %q", zh.WorkSourceNotStarted(), u.tt.Texts())
	}
	if got := u.fetches.Load(); got != fetched {
		t.Errorf("Opening the sources overlay fetched member chapters %d extra times", got-fetched)
	}
}

// 有成员的章节没载入时不说谁少几话（没载入的来源可能也有），那一行自己也不写进度；
// 补齐之后两边都说得出。
func TestWorkSourcesSilentWhileMembersMissing(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10), read: []string{"第4话"}},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
		unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: numbered("第%d话", 1, 12)},
	), 2)
	u.until("partial load", func() bool { return u.tt.HasText(zh.DetailSourcesLoaded(2, 3)) })
	u.openSources()
	readTo4 := zh.WorkSourceReadTo(zh.DetailChapterNumbered("4"))
	if got := u.a.workSourceMeta(u.a.detail, u.ids[0], zh); got != readTo4 {
		t.Errorf("With partial data, row A shows %q; it should show only the last chapter read", got)
	}
	if got := u.a.workSourceMeta(u.a.detail, u.ids[2], zh); got != "" {
		t.Errorf("A source without loaded chapters shows %q; it should show no status", got)
	}
	if !u.tt.HasExactText(readTo4) {
		t.Fatalf("Row A should say %q: %q", readTo4, u.tt.Texts())
	}
	u.unblock()
	act(func() { u.a.reloadMembers(u.a.detail) })()
	u.until("Missing-chapter count visible after all members load", func() bool {
		return u.a.workSourceMeta(u.a.detail, u.ids[0], zh) == joinNonEmpty(" · ", readTo4, zh.WorkSourceLacks(20)) &&
			u.a.workSourceMeta(u.a.detail, u.ids[2], zh) == joinNonEmpty(" · ", zh.WorkSourceNotStarted(), zh.WorkSourceLacks(18))
	})
}

// 冲突区里认不准是不是同一话：那几话两边都不算，所以不说缺几话。
func TestWorkSourcesSilentOnConflict(t *testing.T) {
	parts := append(numbered("第%d话", 1, 4), "第5话上", "第5话下")
	parts = append(parts, numbered("第%d话", 6, 6)...)
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 6)},
		unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts},
	))
	if !slices.ContainsFunc(u.view().all[0], func(l chapterLine) bool { return l.conflict != 0 }) {
		t.Fatal("Chapter 5 should be listed under conflicts")
	}
	u.openSources()
	for _, id := range u.ids {
		if got := u.a.workSourceMeta(u.a.detail, id, zh); got != zh.WorkSourceNotStarted() {
			t.Errorf("Source %d shows %q; missing-chapter counts should be omitted when matches are uncertain", id, got)
		}
	}
}

// 单来源作品的来源行只说读到哪一话：没有合并后的章节可比，不说缺几话。
func TestWorkSourcesSingleSourceProgressOnly(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 8), read: []string{"第2话"}},
	))
	u.openSources()
	want := zh.WorkSourceReadTo(zh.DetailChapterNumbered("2"))
	if got := u.a.workSourceMeta(u.a.detail, u.a.detail.m.id, zh); got != want {
		t.Errorf("Single-source row = %q, want %q", got, want)
	}
	if !u.tt.HasExactText(want) || !u.tt.HasText(zh.WorkSearchOtherSources()) {
		t.Fatalf("Unexpected single-source overlay: %q", u.tt.Texts())
	}
}

func TestWorkSourceTitleTooltipOnlyWhenTruncated(t *testing.T) {
	const title = "虚构测试漫画：跨过长河之后故事才真正开始的那个清晨"
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(36, 20)).Children(func() {
			workSourceButton(1, title, "", false, func() {})
		})
	}, 640, 240)
	t.Cleanup(tt.Close)
	for _, tc := range []struct {
		w    float32
		want int
	}{{640, 1}, {190, 2}, {640, 1}} {
		tt.MoveTo(ui.Point{X: 1, Y: 1})
		tt.Advance(time.Second)
		tt.Resize(tc.w, 240)
		if err := tt.Hover(title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
		n := 0
		for _, s := range tt.Texts() {
			if s == title {
				n++
			}
		}
		if n != tc.want {
			t.Errorf("At width %v, title and tooltip appear %d times, want %d; UI text: %q", tc.w, n, tc.want, tt.Texts())
		}
	}
}

// 浏览结果里属于书库作品、自己没收藏的条目标「已关联」并说出那部作品；已收藏的仍标「在书库」。
func TestBrowseCardLinkedToLibraryWork(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	))
	// 另一个来源移出书库后仍是这部作品的成员
	member := u.ids[1]
	if err := u.a.conn.RemoveFromLibrary(t.Context(), []int{member}); err != nil {
		t.Fatal(err)
	}
	act(func() { u.a.loadLibrary() })()
	u.until("Non-library member included in the work projection", func() bool {
		card := u.a.shelfWorks[member]
		return card != nil && card.work.multi() && u.a.mangaByID(member) == nil
	})
	if got := u.a.cardMarkOf(u.a.mangaRef(member, "潮汐 重制", ""), false); got != (cardMark{work: "潮汐"}) {
		t.Fatalf("Non-library member %+v should identify its linked work", got)
	}
	if got := u.a.cardMarkOf(u.a.mangaRef(u.ids[0], "潮汐", ""), false); got != (cardMark{inLib: true}) {
		t.Fatalf("Unexpected state for an in-library member: %+v", got)
	}

	u.click(zh.NavBrowse())
	items := []*manga{
		u.a.strayFrom(u.a.mangaRef(member, "潮汐 重制", ""), "5101"),
		u.a.strayFrom(u.a.mangaRef(u.ids[0], "潮汐", ""), "5100"),
	}
	act(func() {
		u.a.openBrowse().open = &sourcePage{src: source{id: "5101", name: "纸上书店"}, page: 1, items: items, inLib: map[int]bool{}}
	})()
	u.until("Both title cards on the source page", func() bool { return u.tt.HasText("潮汐 重制") && u.tt.HasText(zh.BrowseInLibrary()) })
	if !u.tt.HasText(zh.WorkLinked()) {
		t.Fatalf("The non-library member's card should show %s: %q", zh.WorkLinked(), u.tt.Texts())
	}
	if _, ok := u.tt.Find(zh.BrowseCardLinkedLabel("潮汐 重制", "潮汐")); !ok {
		t.Fatalf("The screen reader label should identify the linked work: %q", u.tt.Texts())
	}
}

// 不支持作品分组的服务端（Suwayomi）上浏览卡同以前：只有「在书库」，没有「已关联」。
func TestBrowseCardMarksUnchangedWithoutWorks(t *testing.T) {
	h := browseHarness(t)
	if len(h.a.shelfWorks) != 0 {
		t.Fatalf("A server without work grouping should not produce a work projection: %d", len(h.a.shelfWorks))
	}
	in := h.a.mangas[0]
	out := h.a.strayFrom(h.a.mangaRef(90001, "潮汐 重制", ""), "1")
	act(func() {
		h.a.openBrowse().open = &sourcePage{src: source{id: "1", name: "青空漫画"}, page: 1,
			items: []*manga{in, out}, inLib: map[int]bool{in.id: true}}
	})()
	h.until("Both title cards on the source page", func() bool { return h.tt.HasText(out.title) && h.tt.HasText(zh.BrowseInLibrary()) })
	if h.tt.HasText(zh.WorkLinked()) {
		t.Fatalf("%s should not appear without work grouping: %q", zh.WorkLinked(), h.tt.Texts())
	}
}
