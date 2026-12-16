package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/ui"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// workShelf 连上导入了 book 的 Shiki；登录前就把 groups 里每组来源（book 里的下标，第一个为首选）各建成一部作品，
// 书库头一次载入就是作品卡。requests 记下发到服务端的每个请求。
type workShelf struct {
	*harness
	ids      []int
	mu       sync.Mutex
	requests []string
}

// withHistory 给 book 里第 k 部记一条阅读历史：读到第 at 话（下标，同 unifiedBook 的章节地址），时间 ms。
func withHistory(b shikitest.Backup, k, at int, ms int64) shikitest.Backup {
	b.Manga[k].History = append(b.Manga[k].History, shikitest.History{URL: fmt.Sprintf("/u%d/%d", k, at), LastRead: ms})
	return b
}

func newWorkShelf(t *testing.T, book shikitest.Backup, groups ...[]int) *workShelf {
	t.Helper()
	s := shikitest.Start(t)
	admin := s.Admin()
	s.Import(admin, book)
	lib, err := admin.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	w := &workShelf{harness: h}
	for _, m := range book.Manga {
		for _, e := range lib.Entries {
			if e.Manga.Title == m.Title {
				w.ids = append(w.ids, int(e.Manga.ID))
			}
		}
	}
	if len(w.ids) != len(book.Manga) {
		t.Fatalf("书库条目 %+v", lib.Entries)
	}
	for _, group := range groups {
		var members []int64
		for _, k := range group {
			members = append(members, int64(w.ids[k]))
		}
		if _, err := admin.CreateWork(t.Context(), api.SaveWork{PrimaryMangaID: members[0], MangaIDs: members}); err != nil {
			t.Fatal(err)
		}
	}
	inner := s.Shiki.Handler()
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.requests = append(w.requests, r.Method+" "+r.URL.Path)
		w.mu.Unlock()
		inner.ServeHTTP(rw, r)
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("书库里的作品卡", func() bool { return h.tt.HasText(book.Manga[groups[0][0]].Title) && !h.a.busy })
	h.settle()
	return w
}

// shelfStatus 是书库里名为 name 的那一行状态（如「3 话未读」）读屏读到的说明，即悬停提示；没有这一行时 ok 为假。
func (w *workShelf) shelfStatus(name string) (desc string, ok bool) {
	for _, n := range w.tt.AccessAll() {
		if n.Name == name && n.Description != "" {
			return n.Description, true
		}
	}
	_, ok = w.tt.AccessNamed(name)
	return "", ok
}

// sourceMarks 是书库里来源数标记的个数。
func (w *workShelf) sourceMarks() (n int) {
	for _, a := range w.tt.AccessAll() {
		for k := 2; k < 10; k++ {
			if a.Name == zh.LibraryWorkSources(k) {
				n++
			}
		}
	}
	return n
}

// 潮汐之间有三个来源：竹林书屋 1–10 话读到第 9 话，青空漫画 1–12 话读到第 8 话（更晚读的），纸上书店是单行本 3 卷。
// 群星之歌是单来源作品。
func tidesBook() shikitest.Backup {
	b := unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐之间", chapters: numbered("第%d话", 1, 10), read: numbered("第%d话", 1, 9)},
		unifiedSource{source: "青空漫画", title: "潮汐之间 连载版", chapters: numbered("第%d話", 1, 12), read: numbered("第%d話", 1, 8)},
		unifiedSource{source: "纸上书店", title: "潮汐之间 单行本", chapters: numbered("第%d卷", 1, 3)},
		unifiedSource{source: "星火书社", title: "群星之歌", chapters: numbered("第%d话", 1, 6), read: numbered("第%d话", 1, 1)},
	)
	b = withHistory(b, 0, 8, 1_780_000_000_000)
	b = withHistory(b, 1, 7, 1_780_100_000_000)
	return withHistory(b, 3, 0, 1_779_000_000_000)
}

// 多来源作品卡在封面右下标出来源数，单来源卡不变。卡上的未读数先按最近读过的来源（青空漫画，12 话读了 8 话），
// 悬停写明来自哪里；打开详情算过统一视图后改用合并的数（1–9 话在某个来源读过，余 10–12 话；单行本是另一种分法，不算），
// 悬停写明合并了几个来源。单来源卡没有说明。
func TestLibraryWorkCardMarkAndUnread(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	if n := w.sourceMarks(); n != 1 {
		t.Fatalf("来源数标记 %d 个，应只在作品卡上有 1 个；读屏 %+v", n, w.tt.AccessAll())
	}
	if _, ok := w.tt.AccessNamed(zh.LibraryWorkSources(3)); !ok {
		t.Fatalf("作品卡上没有「%s」", zh.LibraryWorkSources(3))
	}
	if _, ok := w.tt.AccessNamed("3"); ok {
		t.Error("来源数标记里的数字被读屏单独读了一遍")
	}
	if desc, ok := w.shelfStatus(zh.LibraryUnreadChapters(4)); desc != zh.LibraryUnreadFromSource("青空漫画") {
		t.Fatalf("作品卡的未读（有这一行 %v）说明 %q，应为 %q", ok, desc, zh.LibraryUnreadFromSource("青空漫画"))
	}
	if desc, ok := w.shelfStatus(zh.LibraryUnreadChapters(5)); !ok || desc != "" {
		t.Fatalf("单来源卡的未读（有这一行 %v）带了说明 %q", ok, desc)
	}

	w.click("潮汐之间")
	w.until("详情载入各来源的章节", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	w.tt.Key(0, ui.KeyEscape)
	w.until("回到书库", func() bool { return w.a.detail == nil && w.tt.HasText(zh.LibraryUnreadChapters(3)) })
	if desc, _ := w.shelfStatus(zh.LibraryUnreadChapters(3)); desc != zh.LibraryUnreadUnified(3) {
		t.Fatalf("算过统一视图后作品卡的未读说明 %q，应为 %q", desc, zh.LibraryUnreadUnified(3))
	}
}

// 书库载入的请求数与作品有几个成员无关：卡上的数只用书库已有的数据算，不为成员另取详情。两种情形书库里都只有这一张卡。
func TestLibraryWorkCardRequestsIndependentOfMembers(t *testing.T) {
	load := func(t *testing.T, members int) []string {
		var srcs []unifiedSource
		for k := range members {
			srcs = append(srcs, unifiedSource{source: fmt.Sprintf("图源%d", k+1), title: fmt.Sprintf("长夜行 %d", k+1), chapters: numbered("第%d话", 1, 5)})
		}
		group := make([]int, members)
		for k := range group {
			group[k] = k
		}
		w := newWorkShelf(t, unifiedBook(srcs...), group)
		if _, ok := w.tt.AccessNamed(zh.LibraryWorkSources(members)); !ok {
			t.Fatalf("作品卡上没有「%s」", zh.LibraryWorkSources(members))
		}
		// 进主界面时还派出侧栏角标要的更新列表（Updates 连带取图源）等后台任务：
		// 不等 later 派出的都回来，它们可能落进下面量的窗口，把与成员数无关的请求算进去
		idle := func() bool {
			if w.a.busy || w.a.marks.asking || w.a.inflight.Load() > 0 {
				return false
			}
			for _, l := range w.a.marks.loads {
				if l.busy {
					return false
				}
			}
			return true
		}
		w.until("登录后的载入都结束", idle)
		w.settle()
		w.mu.Lock()
		w.requests = nil
		w.mu.Unlock()
		act(w.a.loadLibrary)()
		w.until("书库重新载入", idle)
		w.settle()
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.requests
	}
	var two, four []string
	t.Run("2 members", func(t *testing.T) { two = load(t, 2) })
	t.Run("4 members", func(t *testing.T) { four = load(t, 4) })
	if len(two) == 0 || len(two) != len(four) {
		t.Fatalf("2 个成员时书库载入发了 %d 个请求，4 个成员时 %d 个：\n%q\n%q", len(two), len(four), two, four)
	}
	for _, r := range four {
		if strings.Contains(r, "/manga/") {
			t.Errorf("书库载入时取了单部作品的数据：%s", r)
		}
	}
}

// 合并数只按这次从服务端取到的章节记：有成员还是快照（fresh 为假）或正在重取时不记，作品卡仍用单个来源的数。
func TestLibraryWorkTallyNeedsFreshMembers(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.click("潮汐之间")
	w.until("详情载入各来源的章节", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	d := w.a.detail
	id := d.work.work.ID
	if _, ok := w.a.tallies[id]; !ok {
		t.Fatal("各成员都取到后应记下合并数")
	}
	act(func() {
		delete(w.a.tallies, id)
		d.member(d.work.work.MangaIDs[1]).fresh = false // 这个成员此刻显示的是快照
		touch()
	})()
	act(func() { w.a.chapterView(d) })()
	if _, ok := w.a.tallies[id]; ok {
		t.Fatal("有成员还是快照时记下了合并数")
	}
}

// 服务端说某个成员变了（可能是没收藏的成员在别处读过，书库摘要里看不出）：回到书库后含它的合并数作废，
// 作品卡退回单个来源的数。
func TestLibraryWorkTallyDroppedOnMemberChange(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.click("潮汐之间")
	w.until("详情载入各来源的章节", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	work := w.a.detail.work.work
	w.tt.Key(0, ui.KeyEscape)
	w.until("回到书库", func() bool { return w.a.detail == nil })
	if _, ok := w.a.tallies[work.ID]; !ok {
		t.Fatal("各成员都取到后应记下合并数")
	}
	w.a.changes.Change = backend.Change{Manga: []int{work.MangaIDs[2]}}
	act(w.a.applyChanges)()
	if _, ok := w.a.tallies[work.ID]; ok {
		t.Fatal("成员变了以后合并数应作废")
	}
}

// 详情开着时服务端说某个成员变了：那个成员重新取到之前（排队、途中、失败都一样）不按它记合并数，
// 取到后照常再记。
func TestLibraryWorkTallyWaitsForChangedMember(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.click("潮汐之间")
	w.until("详情载入各来源的章节", func() bool {
		d := w.a.detail
		if d == nil || d.loading || d.work == nil || !d.work.multi() {
			return false
		}
		missing, _ := d.membersMissing()
		return len(missing) == 0
	})
	w.settle()
	d := w.a.detail
	id, member := d.work.work.ID, d.member(d.work.work.MangaIDs[2])
	act(func() {
		w.a.changes.Change = backend.Change{Manga: []int{member.m.id}}
		w.a.applyChanges()
		touch()
		w.a.chapterView(d)
	})()
	if !member.stale {
		t.Fatal("服务端说变了的成员应标成旧的")
	}
	if _, ok := w.a.tallies[id]; ok {
		t.Fatal("变了的成员还没重新取到就记下了合并数")
	}
	w.until("重新取到后再记合并数", func() bool {
		act(func() { touch(); w.a.chapterView(d) })()
		_, ok := w.a.tallies[id]
		return !member.stale && ok
	})
}

// 多来源作品卡和它打开的详情是同一条目的不同对象：封面照样飞进详情、飞回格子。
func TestLibraryWorkCardCoverFlies(t *testing.T) {
	w := newWorkShelf(t, tidesBook(), []int{0, 1, 2})
	w.motionOn()
	w.click("潮汐之间")
	w.tt.Frame()
	w.tt.Advance(detailFocusHalf + testerRefresh)
	if f := w.a.flight; f == nil || !f.toDetail {
		t.Fatal("点作品卡没有飞进详情")
	}
	w.tt.Advance(time.Second)
	w.tt.Key(0, ui.KeyEscape)
	w.tt.Frame()
	w.tt.Advance(detailFocusHalf + testerRefresh)
	f := w.a.flight
	if f == nil || f.toDetail {
		t.Fatal("返回书库没有起飞")
	}
	w.tt.Advance(16 * time.Millisecond)
	if f.to.W == 0 {
		t.Fatal("飞回时没找到作品卡的封面")
	}
}
