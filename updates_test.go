package main

import (
	"slices"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
	"github.com/egoist/mygo/ui"
)

func init() { pollEvery = 20 * time.Millisecond }

// updatesHarness：mangas 部、每部 5 话，进到更新页。假书库里第 1 话是加入书库时抓的，不算更新；
// 第 4、5 话今天抓的，第 2、3 话昨天。
func updatesHarness(t *testing.T, mangas int) *harness {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters, h.fake.Pages = mangas, 5, 3
	h.fake.Now = h.tt.Now()
	h.a.cfg.Reading = "ltr"
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == mangas })
	h.click("更新")
	h.until("更新列表", func() bool { return h.a.updates != nil && !h.a.updates.loading && len(h.a.updates.rows) > 0 })
	return h
}

// shown 把列表行写成「今天」「m4」（作品行，后面是几话）「c4005」（展开的一话）好比较。
func (h *harness) shown() []string {
	u := h.a.updates
	var out []string
	for _, r := range u.build(h.tt.Now()) {
		switch r.kind {
		case rowDay:
			out = append(out, r.day)
		case rowManga:
			out = append(out, "m"+itoa(u.rows[r.idx[0]].manga)+"x"+itoa(len(r.idx)))
		case rowChapter:
			out = append(out, "c"+itoa(u.rows[r.idx[0]].id))
		}
	}
	return out
}

func TestUpdatesGroupedByDayAndManga(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Now = h.tt.Now()
	// 第 3 部今天的两话都读过了，排到今天的最后
	for _, k := range []int{4, 5} {
		c := apitest.FakeChapters(3, 5)[k-1]
		c.Read = true
		h.fake.SetChapter(c.ID, c)
	}
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("更新")
	h.until("更新列表", func() bool { return h.a.updates != nil && len(h.a.updates.rows) > 0 })
	want := []string{"今天", "m2x2", "m1x2", "m3x2", "昨天", "m3x2", "m2x2", "m1x2"}
	if got := h.shown(); !slices.Equal(got, want) {
		t.Errorf("列表 %q，应为 %q", got, want)
	}
	if h.tt.HasText("第 1 话") {
		t.Error("加入书库时一并抓到的第 1 话也列出来了")
	}
	h.click("虚构作品 2，未读")
	h.until("展开", func() bool { return h.tt.HasText("第 5 话") && h.tt.HasText("第 4 话") })
	if got := h.shown()[1:4]; !slices.Equal(got, []string{"m2x2", "c2005", "c2004"}) {
		t.Errorf("展开后 %q", got)
	}
}

func TestUpdatesLoadMoreWithoutDuplicates(t *testing.T) {
	h := updatesHarness(t, 40) // 200 条，加入书库时抓的 40 条不显示
	u := h.a.updates
	h.until("取完", func() bool {
		u.list.ScrollToEnd()
		return !u.more && !u.loading
	})
	seen := map[int]bool{}
	for _, r := range u.rows {
		if seen[r.id] {
			t.Fatalf("第 %d 话出现了两次", r.id)
		}
		seen[r.id] = true
	}
	if len(u.rows) != 160 {
		t.Errorf("取到 %d 话，应为 160", len(u.rows))
	}
	if n := h.fake.Requests("UpdatesFeed"); n != 4 {
		t.Errorf("取了 %d 页，应为 4 页", n)
	}
}

func TestUpdatesStalePageDropped(t *testing.T) {
	h := updatesHarness(t, 40)
	u := h.a.updates
	h.fake.SetMoreDelay(100 * time.Millisecond)
	h.a.loadUpdates(u, u.raw, updatesPage) // 下一页在路上时整个重取
	h.a.loadUpdates(u, 0, updatesPage)
	h.until("重取完", func() bool { return !u.loading })
	time.Sleep(200 * time.Millisecond) // 等旧的下一页回来
	h.until("处理完", func() bool { return true })
	if u.raw != updatesPage {
		t.Errorf("重取后还接上了旧的下一页：服务端给过 %d 条，应为 %d", u.raw, updatesPage)
	}
}

func TestReadFromUpdatesReturnsToUpdates(t *testing.T) {
	h := updatesHarness(t, 3)
	h.click("虚构作品 1，未读")
	h.click("第 5 话，未读")
	h.until("阅读器", func() bool { return h.a.screen == screenReader && h.tt.HasText("虚构作品 1 · 第 5 话") })
	h.tt.Key(0, ui.KeyPageDown)
	h.tt.Key(0, ui.KeyPageDown) // 最后一页，标已读
	h.tt.Key(0, ui.KeyEscape)
	h.until("回到更新页", func() bool { return h.a.screen == screenMain && h.tt.HasText("检查更新") })
	if h.a.detail != nil {
		t.Error("从更新页读完回来，书库里留了一个详情页")
	}
	h.until("标已读", func() bool {
		for _, r := range h.a.updates.rows {
			if r.id == apitest.ChapterID(1, 5) {
				return r.read
			}
		}
		return false
	})
	if m := h.a.mangaByID(1); m.unread != 3 { // 第 1 话读过，第 2～4 话没读
		t.Errorf("书库里第 1 部未读 %d 话，应为 3", m.unread)
	}
}

func TestCheckUpdatesRefreshesWithoutRefetchingCovers(t *testing.T) {
	h := updatesHarness(t, 3)
	h.until("封面", func() bool {
		for _, m := range h.a.mangas {
			if m.image == nil {
				return false
			}
		}
		return true
	})
	images, feeds, libs := h.fake.ImageRequests(), h.fake.Requests("UpdatesFeed"), h.fake.Requests("Library")
	revision := h.a.libraryRev
	h.click("检查更新")
	h.until("开始检查", func() bool { return h.tt.HasText("正在检查：0 / 3") })
	// 假服务端没有推送，靠轮询知道检查完了
	h.until("检查完", func() bool {
		return h.a.job != nil && !h.a.job.running && h.fake.Requests("UpdatesFeed") > feeds &&
			h.fake.Requests("Library") > libs && h.a.libraryRev > revision && !h.a.updates.loading
	})
	h.until("检查时间", func() bool { return h.tt.HasText("上次检查：刚刚") && h.tt.HasText("实时推送未连接") })
	time.Sleep(50 * time.Millisecond)
	h.until("界面", func() bool { return true })
	if n := h.fake.ImageRequests(); n != images {
		t.Errorf("书库重新载入后又下了 %d 张封面", n-images)
	}
	for _, m := range h.a.mangas {
		if m.image == nil {
			t.Errorf("%s 的封面没沿用过来", m.title)
		}
	}
}

// 刚加进书库一部长的，加入时抓到的几十话排在最上面、都不算更新；第一页全被它占了也要接着往下取
func TestUpdatesSkipPastNewlyAddedSeries(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas, h.fake.Chapters = 3, 5
	h.fake.Added, h.fake.AddedChapters = 3, 70
	h.fake.Now = h.tt.Now()
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click("更新")
	h.until("后面的更新", func() bool { return h.tt.HasText("虚构作品 1，未读") })
	for _, r := range h.a.updates.rows {
		if r.manga == 3 {
			t.Fatalf("刚加入时抓的第 %d 话也列出来了", r.id)
		}
	}
}

// 列表滚过标题后控件吸顶，吸住的「检查更新」在窗口顶上、拖动条那一带也点得到
func TestUpdatesBarSticksAndStaysClickable(t *testing.T) {
	h := updatesHarness(t, 10)
	h.tt.SetSize(1280, 800)
	feeds := h.fake.Requests("UpdateLibrary")
	h.tt.Wheel(700, 400, 0, 600)
	h.tt.Advance(time.Second)
	u := h.a.updates
	h.until("吸顶", func() bool { return barStuck(&u.list, u.ctrlY) })
	if r, ok := h.tt.Find("检查更新"); !ok || r.Y > dragH {
		t.Fatalf("吸住后「检查更新」在 %+v，应在顶上 %d 以内", r, dragH)
	}
	h.click("检查更新")
	h.until("开始检查", func() bool { return h.fake.Requests("UpdateLibrary") > feeds && h.tt.HasText("检查中…") })
}

// 更新页里右键一部作品，「查看作品详情」打开它在书库里的详情页
func TestUpdatesContextMenuOpensDetail(t *testing.T) {
	h := updatesHarness(t, 3)
	if err := h.tt.RightClick("虚构作品 2，未读"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("查看作品详情"); err != nil {
		t.Fatalf("%v；菜单 %q", err, h.tt.Menu())
	}
	h.until("详情页", func() bool {
		return h.a.section == sectionLib && h.a.detail != nil && h.a.detail.m.id == 2 && h.tt.HasText("返回更新")
	})
}

// 接着取的那页失败时，失败提示和重试在滚到的底部看得见，不是只在已经滚出去的顶上
func TestUpdatesLoadMoreFailureShownAtBottom(t *testing.T) {
	h := updatesHarness(t, 40)
	u := h.a.updates
	u.err = "更新载入失败：虚构的错误" // 假服务端不会让更新列表失败，直接设成失败后的状态
	h.until("滚到底", func() bool {
		u.list.ScrollToEnd()
		r, ok := h.tt.Find("重试")
		return ok && r.Y > 0 && r.Y+r.H < 700
	})
	if !h.tt.HasText("更新载入失败：虚构的错误") {
		t.Error("底部没有失败原因")
	}
}
