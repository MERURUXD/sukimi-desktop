package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/shikitest"
	"github.com/egoist/mygo/style"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/workch"
)

// unifiedSource 是虚构作品的一个来源：图源名、条目名与从旧到新的各话名，read 里的话名标成已读。
type unifiedSource struct {
	source, title string
	chapters      []string
	read          []string
}

func numbered(format string, from, to int) []string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf(format, n))
	}
	return out
}

func unifiedBook(srcs ...unifiedSource) shikitest.Backup {
	var b shikitest.Backup
	for k, s := range srcs {
		id := int64(5100 + k)
		b.Sources = append(b.Sources, shikitest.Source{Name: s.source, SourceID: id})
		var chs []shikitest.Chapter
		for i := len(s.chapters) - 1; i >= 0; i-- {
			name := s.chapters[i]
			read := false
			for _, r := range s.read {
				read = read || r == name
			}
			chs = append(chs, shikitest.Chapter{
				URL: fmt.Sprintf("/u%d/%d", k, i), Name: name, Read: read,
				DateUpload: int64(1_780_000_000_000 + i*86_400_000), SourceOrder: int64(len(s.chapters) - 1 - i),
			})
		}
		b.Manga = append(b.Manga, shikitest.Manga{Source: id, URL: fmt.Sprintf("/u%d", k), Title: s.title, Favorite: true, Chapters: chs})
	}
	return b
}

// unifiedHarness 连上导入了 book 的 Shiki，把各来源建成一部作品（第一个为首选），打开首选来源的详情。
// blocked 里的成员取详情时服务端回错，模拟某个来源的章节没载入。
type unifiedHarness struct {
	*harness
	s       *shikitest.Server
	ids     []int
	mu      sync.Mutex
	blocked map[int]bool
	slow    map[int]time.Duration // 取这几部的章节时先等一会：让它比别的成员晚到
	// slowPlugins 是列插件前先等的，slowLists 是这样等了几次。只有核对图源装没装（backend.Conn.Sources）列插件，
	// 取作品摘要配图源名不列：核对读得了时，读者有空在这之间动别的
	slowPlugins time.Duration
	slowLists   atomic.Int32
	// holdWorks 非空时查作品归属（GET /api/v1/works?mangaId=）等它关上再回；failWorks 为真时回错
	holdWorks chan struct{}
	failWorks bool
	// holdMembers 非空时取成员的章节等它关上再回，fetches 照样在到达时就记上
	holdMembers chan struct{}
	pages       atomic.Bool  // 替真 Shiki 给虚构的页（servePages），阅读器才打得开
	fetches     atomic.Int64 // 取过几次成员的章节（GET /api/v1/manga/<id>）
}

func newUnifiedHarness(t *testing.T, book shikitest.Backup, blocked ...int) *unifiedHarness {
	t.Helper()
	s := shikitest.Start(t)
	s.Import(s.Admin(), book)
	h := newHarness(t, "NONE", nil, "")
	u := &unifiedHarness{harness: h, s: s, blocked: map[int]bool{}}
	lib, err := s.Admin().Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range book.Manga {
		for _, e := range lib.Entries {
			if e.Manga.Title == m.Title {
				u.ids = append(u.ids, int(e.Manga.ID))
			}
		}
	}
	if len(u.ids) != len(book.Manga) {
		t.Fatalf("unexpected library entry: %+v", lib.Entries)
	}
	for _, k := range blocked {
		u.blocked[u.ids[k]] = true
	}
	inner := s.Shiki.Handler()
	front := httptest.NewServer(h.downable(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.mu.Lock()
		stop, member := false, false
		var wait time.Duration
		for _, id := range u.ids {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/manga/"+strconv.Itoa(id) {
				u.fetches.Add(1)
				member = true
				stop = stop || u.blocked[id]
				wait = max(wait, u.slow[id])
			}
		}
		lookup := r.Method == http.MethodGet && r.URL.Path == "/api/v1/works" && r.URL.Query().Has("mangaId")
		var hold chan struct{}
		switch {
		case lookup:
			hold = u.holdWorks
		case member:
			hold = u.holdMembers
		}
		u.mu.Unlock()
		time.Sleep(wait)
		if hold != nil {
			select {
			case <-hold:
			case <-r.Context().Done():
			}
		}
		if lookup {
			u.mu.Lock()
			stop = u.failWorks
			u.mu.Unlock()
		}
		if stop {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":"internal","message":"fixture"}`))
			return
		}
		if u.pages.Load() && servePages(w, r) {
			return
		}
		if u.pages.Load() && r.Method == http.MethodGet && r.URL.Path == "/api/v1/sources" {
			serveSourcesAvailable(w, r, inner)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins" {
			u.mu.Lock()
			wait := u.slowPlugins
			u.mu.Unlock()
			if wait > 0 {
				u.slowLists.Add(1)
				time.Sleep(wait)
			}
		}
		inner.ServeHTTP(w, r)
	})))
	t.Cleanup(func() {
		s.Shiki.CloseStreams()
		front.Close()
	})
	h.url = front.URL
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	if len(u.ids) > 1 {
		if _, err := h.a.conn.(backend.Works).CreateWork(t.Context(), backend.WorkEdit{PrimaryMangaID: u.ids[0], MangaIDs: u.ids}); err != nil {
			t.Fatal(err)
		}
	}
	h.until("library", func() bool { return h.tt.HasText(book.Manga[0].Title) })
	h.click(book.Manga[0].Title)
	h.until("details and chapters for each source", func() bool {
		d := h.a.detail
		if d == nil || d.loading && d.err == nil || d.work == nil || d.work.loading || !d.work.checked {
			return false
		}
		if len(u.ids) == 1 {
			return true
		}
		missing, failed := d.membersMissing()
		done := len(failed)
		if d.loading {
			done++ // 当前这部没取到的不在 failed 里
		}
		return d.work.multi() && len(missing) == done
	})
	h.settle()
	return u
}

// scrollTo 把列表滚到 key 那一行，让它建出来、点得到。
func (u *unifiedHarness) scrollTo(key lineKey) {
	u.t.Helper()
	k, ok := u.view().index[key]
	if !ok {
		u.t.Fatalf("missing row for %+v", key)
	}
	act(func() { u.a.detail.list.jump(k+2, style.Center) })()
	u.tt.Frame()
	u.settle()
}

func (u *unifiedHarness) scrollTop() {
	act(func() { u.a.detail.list.jump(0, style.Start) })()
	u.tt.Frame()
	u.settle()
}

func (u *unifiedHarness) unblock() {
	u.mu.Lock()
	u.blocked = map[int]bool{}
	u.mu.Unlock()
}

func (u *unifiedHarness) view() *chapterView { return u.a.chapterView(u.a.detail) }

// line 是统一视图主序列里号为 num 的章节行。
func (u *unifiedHarness) line(num string) *chapterLine {
	u.t.Helper()
	m := zh
	for _, l := range u.view().chapterLines() {
		if text, _ := chapterNumText(m, l.head); text == num {
			return l
		}
	}
	u.t.Fatalf("missing row for chapter %s", num)
	return nil
}

func (u *unifiedHarness) read(manga int, name string) bool {
	u.t.Helper()
	d, err := u.s.Admin().Manga(u.t.Context(), int64(manga))
	if err != nil {
		u.t.Fatal(err)
	}
	for _, ch := range d.Chapters {
		if ch.Name == name {
			return ch.State.Read
		}
	}
	u.t.Fatalf("source %d does not have %s", manga, name)
	return false
}

// 两个来源，A 有 1–10 话、B 有 1–30 话：统一成 30 行而不是 40 行；只有 B 有的标「仅 B」；
// 展开看各版本、收起；来源菜单可以只看 B 的原始列表。
func TestDetailUnifiedCountsVersionsAndSources(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话 潮声", 1, 10), read: []string{"第3话 潮声"}},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	))
	v := u.view()
	if v.mode != listUnified || len(v.chapterLines()) != 30 || v.units != 30 || v.partial {
		t.Fatalf("unified view: mode %d, %d rows, %d chapters, partial load %v", v.mode, len(v.chapterLines()), v.units, v.partial)
	}
	u.until("count and source menu next to the title", func() bool {
		return u.tt.HasText(zh.DetailUnifiedChapters(30)) && u.tt.HasText(zh.DetailSourcePicker(zh.DetailAllSources()))
	})
	if !u.tt.HasText(zh.DetailOnlyIn("纸上书店")) || u.tt.HasText(zh.DetailOnlyIn("竹林书屋")) {
		t.Fatal("Expected the chapter exclusive to source B to show the \"仅 纸上书店\" badge and source A's chapter not to show it")
	}
	if l := u.line("3"); len(l.versions) != 2 || !u.a.lineState(v, l).read {
		t.Fatalf("Chapter 3 should have two versions and count as read if either version was read; got %d versions", len(l.versions))
	}
	if l := u.line("12"); len(l.versions) != 1 || l.only != u.ids[1] {
		t.Fatalf("Chapter 12 should appear only in source B: %+v", l)
	}

	show := zh.DetailVersionsShow(zh.DetailChapterNumbered("3"), 2)
	u.scrollTo(u.line("3").key)
	u.a.entry = ""
	u.click(show)
	if u.a.entry != "" {
		t.Fatalf("The versions button is separate from the row and should not open the reader: %q", u.a.entry)
	}
	u.until("two versions of chapter 3", func() bool {
		n := 0
		for _, l := range u.view().lines {
			if l.key.kind == lineVersion {
				n++
			}
		}
		return n == 2 && u.tt.HasText(zh.DetailVersionsHide(zh.DetailChapterNumbered("3"), 2))
	})
	other := d3(u, 1)
	u.click(joinNonEmpty(" · ", "纸上书店", other.name))
	if u.a.entry != entryKey(entryChapter, other.id) {
		t.Fatalf("Clicking a version row should open that version: %q", u.a.entry)
	}
	u.click(zh.DetailVersionsHide(zh.DetailChapterNumbered("3"), 2))
	u.until("collapse", func() bool { return u.tt.HasText(show) && len(u.view().lines) == 30 })
	u.click(zh.DetailChapterRowProgress("第3话 潮声", zh.DetailRead()))
	if want := d3(u, 0); u.a.entry != entryKey(entryChapter, want.id) {
		t.Fatalf("Clicking the main row should open the representative version from the preferred source: %q", u.a.entry)
	}

	u.scrollTop()
	u.click(zh.DetailSourcePicker(zh.DetailAllSources()))
	u.until("source menu", func() bool {
		return u.tt.HasText(zh.DetailManageSources()) && u.tt.HasText(zh.DetailSourcePrimary("竹林书屋"))
	})
	u.click("纸上书店")
	u.until("source B's original list only", func() bool {
		v := u.view()
		return v.mode == listSource && len(v.lines) == 30 && u.tt.HasText(zh.DetailSourcePicker("纸上书店")) &&
			u.tt.HasText(zh.DetailChapterSummary(30, 30)) && !u.tt.HasText(zh.DetailOnlyIn("纸上书店"))
	})
	u.click(zh.DetailChapterFilterBookmarked(0))
	u.until("no-bookmarks message without a spinner when the filter matches nothing", func() bool {
		return u.tt.HasText(zh.DetailNoChapterBookmarks()) && !u.tt.HasText(zh.CommonLoading())
	})
	u.click(zh.DetailChapterFilterAll(30))
	u.click(zh.DetailSourcePicker("纸上书店"))
	u.until("source menu", func() bool { return u.tt.HasText(zh.DetailAllSources()) })
	u.click(zh.DetailAllSources())
	u.until("return to All sources", func() bool { return u.view().mode == listUnified })
}

// d3 是第 k 个来源的第 3 话。
func d3(u *unifiedHarness, k int) *chapter {
	u.t.Helper()
	d := u.a.detail.member(u.ids[k])
	if d == nil || len(d.chapters) < 3 {
		u.t.Fatalf("source %d has no chapters", k)
	}
	return &d.chapters[2]
}

// 多选在统一视图里只动代表版本：标为已读不碰另一个来源的同一话；标为未读要连带别的读过的版本时先说明、再点才改。
func TestDetailUnifiedPickScope(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 6), read: []string{"第5话"}},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 8), read: []string{"第 5 话"}},
	))
	a, b := u.ids[0], u.ids[1]
	d := u.a.detail
	u.click(zh.DetailSelect())
	act(func() { d.picked[u.line("5").key.id] = true })()
	u.until("bulk selection scope explained in the unified view", func() bool { return u.tt.HasText(zh.DetailPickRepresentatives(1)) })
	u.click(zh.DetailMarkUnread())
	u.until("number of versions to change shown before confirmation", func() bool {
		return u.tt.HasText(zh.DetailMarkUnreadVersionsConfirmation(2)) && u.tt.HasText(zh.DetailConfirmMarkUnread())
	})
	if !u.read(a, "第5话") || !u.read(b, "第 5 话") {
		t.Fatal("Changes were applied without confirmation")
	}
	u.click(zh.DetailConfirmMarkUnread())
	u.until("both versions marked unread", func() bool { return !d.picking && !d.work.others[b].chapters[4].read && !d.chapters[4].read })
	if u.read(a, "第5话") || u.read(b, "第 5 话") {
		t.Fatal("The server still has versions marked as read")
	}

	u.click(zh.DetailSelect())
	u.click(zh.DetailSelectAll())
	u.until("all eight chapters selected", func() bool { return u.tt.HasText(zh.DetailPickRepresentatives(8)) })
	u.click(zh.DetailMarkRead())
	u.until("all visible rows marked read", func() bool {
		v := u.view()
		for _, l := range v.chapterLines() {
			if !u.a.lineState(v, l).read {
				return false
			}
		}
		return !d.picking
	})
	for n := 1; n <= 6; n++ {
		if !u.read(a, fmt.Sprintf("第%d话", n)) || u.read(b, fmt.Sprintf("第 %d 话", n)) {
			t.Fatalf("chapter %d: marking as read should update only the representative version from the preferred source", n)
		}
	}
	for n := 7; n <= 8; n++ {
		if !u.read(b, fmt.Sprintf("第 %d 话", n)) {
			t.Fatalf("chapter %d, exclusive to source B, was not marked read", n)
		}
	}
}

// 整话对上拆开的上 / 下进冲突区，摊开列出、上面带一句说明；按卷的来源结构对不上，另起一段。
func TestDetailUnifiedConflictAndSection(t *testing.T) {
	parts := append(numbered("第%d话", 1, 26), "第27话上", "第27话下")
	parts = append(parts, numbered("第%d话", 28, 30)...)
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 30)},
		unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: parts},
		unifiedSource{source: "纸上书店", title: "潮汐 单行本", chapters: numbered("第%d卷", 1, 6)},
	))
	v := u.view()
	if len(v.all) != 2 || v.units != 30 || v.all[1][0].versions[0].d.m.id != u.ids[2] {
		t.Fatalf("Expected a main sequence and a volume-based section; got %d sections and %d chapters", len(v.all), v.units)
	}
	conflicted := 0
	for _, l := range v.all[0] {
		if l.conflict != 0 {
			conflicted++
			if len(l.versions) != 1 || l.match != workch.Ambiguous {
				t.Fatalf("Rows in the conflict section should not be merged: %+v", l)
			}
		}
	}
	if conflicted != 3 {
		t.Fatalf("Expected three rows in the conflict section, one full chapter and two halves; got %d", conflicted)
	}
	note := joinNonEmpty(" · ", zh.DetailSchemeVolumes(), zh.DetailUnifiedVolumes(6), zh.DetailSequenceApart())
	if !u.tt.HasText(zh.DetailUnifiedChapters(30)) {
		t.Fatalf("unexpected count: %q", u.tt.Texts())
	}
	for _, l := range u.view().lines {
		if l.key.kind == lineConflict {
			u.scrollTo(l.key)
			break
		}
	}
	u.until("conflict explanation", func() bool { return u.tt.HasText(zh.DetailConflictSources("27")) })
	u.scrollTo(lineKey{kind: lineSection, seq: 1})
	u.until("section with a different chapter structure", func() bool { return u.tt.HasText(note) && u.tt.HasExactText("纸上书店") })
}

// 一个来源的章节没取到：列出载入了的，标出部分载入，不给「仅 X」（没载入的来源可能也有），重试后补齐。
func TestDetailUnifiedPartialLoadAndRetry(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
		unifiedSource{source: "灯塔文库", title: "潮汐 连载", chapters: numbered("第%d话", 1, 12)},
	), 2)
	u.until("partial load", func() bool {
		return u.tt.HasText(zh.DetailMembersFailed(1)) && u.tt.HasText(zh.DetailSourcesLoaded(2, 3))
	})
	v := u.view()
	if !v.partial || len(v.chapterLines()) != 30 || u.tt.HasText(zh.DetailOnlyIn("纸上书店")) {
		t.Fatalf("partial load: partial=%v, %d rows, visible text=%q", v.partial, len(v.chapterLines()), u.tt.Texts())
	}
	u.click(zh.DetailSourcePicker(zh.DetailAllSources()))
	u.until("sources that failed to load marked in the source menu", func() bool { return u.tt.HasText(zh.DetailSourceNotLoaded()) })
	u.click("灯塔文库")
	u.until("retry available when viewing only a source that failed to load", func() bool {
		v := u.view()
		return v.mode == listSource && v.waiting != nil && !v.loading && u.tt.HasText(zh.CommonRetry())
	})
	u.click(zh.DetailSourcePicker("灯塔文库"))
	u.until("source menu", func() bool { return u.tt.HasText(zh.DetailAllSources()) })
	u.click(zh.DetailAllSources())
	u.until("return to All sources", func() bool { return u.view().mode == listUnified })
	u.unblock()
	u.click(zh.CommonRetry())
	u.until("missing entries filled in", func() bool {
		v := u.view()
		return !v.partial && len(v.failed) == 0 && u.tt.HasText(zh.DetailUnifiedChapters(30)) && u.tt.HasText(zh.DetailOnlyIn("纸上书店"))
	})
	if l := u.line("11"); len(l.versions) != 2 {
		t.Fatalf("Chapter 11 should have versions from sources B and C after loading completes; got %d versions", len(l.versions))
	}
}

// 单来源的作品照旧：没有来源菜单和版本按钮，标题旁是「共 N 话 · 未读 M」，号栏写话号。
func TestDetailSingleSourceListUnchanged(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: append(numbered("第%d话 潮声", 1, 3), "番外 夏日祭")},
	))
	v := u.view()
	if v.mode != listSingle || len(v.lines) != 4 {
		t.Fatalf("single source: mode %d, %d rows", v.mode, len(v.lines))
	}
	u.until("single-source header", func() bool { return u.tt.HasText(zh.DetailChapterSummary(4, 4)) })
	if u.tt.HasText(zh.DetailSourcePicker(zh.DetailAllSources())) || u.tt.HasText(zh.DetailVersionsShow(zh.DetailChapterNumbered("1"), 2)) {
		t.Fatal("A single source should not have a source menu or versions button")
	}
	if !u.tt.HasExactText("潮声") || !u.tt.HasExactText(zh.DetailExtraMark()) || !u.tt.HasExactText("夏日祭") {
		t.Fatalf("unexpected chapter number and name columns: %q", u.tt.Texts())
	}
	u.click(zh.DetailChapterRowUnread("第2话 潮声"))
	if want := u.a.detail.chapters[1]; want.name != "第2话 潮声" || u.a.entry != entryKey(entryChapter, want.id) {
		t.Fatalf("Clicking the row should open chapter 2: %q", u.a.entry)
	}
}

// 别处改了某个已载入成员（这里直接在服务端把 B 的第 12 话标为已读）：收到变更通知后重取那个成员，
// 统一列表跟着变，不必手动刷新。
func TestDetailUnifiedMemberChangeRefreshes(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	))
	b := u.a.detail.member(u.ids[1])
	i := slices.IndexFunc(b.chapters, func(c chapter) bool { return c.name == "第 12 话" })
	if i < 0 || b.chapters[i].read {
		t.Fatalf("unexpected ID for chapter 12 from source B: %d", i)
	}
	if _, err := u.a.conn.MarkChapters(t.Context(), []int{b.chapters[i].id}, true); err != nil {
		t.Fatal(err)
	}
	u.a.changes.Change = backend.Change{Manga: []int{u.ids[1]}}
	u.a.applyChanges()
	u.until("chapter 12 marked as read", func() bool { return u.a.lineState(u.view(), u.line("12")).read })
}

// 打开的这部自己没取到（没有快照）：简介处报错，统一列表照样列出其他已载入的来源。
func TestDetailUnifiedOpenedMemberFails(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "竹林书屋", title: "潮汐", chapters: numbered("第%d话", 1, 10)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第 %d 话", 1, 30)},
	), 0)
	if d := u.a.detail; !d.loading || d.err == nil {
		t.Fatal("The opened title should have failed to load")
	}
	u.until("chapters from source B listed", func() bool {
		v := u.view()
		return v.mode == listUnified && len(v.chapterLines()) == 30 && v.partial && u.tt.HasText(zh.DetailSourcesLoaded(1, 2))
	})
}
