package app

import (
	"time"

	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestGlobalSearchGroupsBySource(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavHistory())
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("搜完", func() bool {
		s := h.a.search
		if s == nil || s.pending {
			return false
		}
		_, waiting, _ := s.shown()
		return waiting == 0
	})
	if h.a.section != sectionSearch {
		t.Fatalf("停在 %q", h.a.section)
	}
	groups, _, none := h.a.search.shown()
	var names []string
	for _, g := range groups {
		names = append(names, g.src.name)
	}
	// 本地图源「月見書房」只含书库外作品
	if !slices.Contains(names, "月見書房") || !slices.Contains(none, "Comic Atlas") {
		t.Errorf("分组 %q，没结果 %q", names, none)
	}
	act(func() { h.a.search.list.ScrollToEnd() })()
	h.tt.Frame()
	h.tt.Frame()
	for _, s := range []string{zh.BrowseNoResults(""), zh.CommonRetry()} {
		if !slices.ContainsFunc(h.tt.Texts(), func(x string) bool { return strings.Contains(x, s) }) {
			t.Errorf("没有「%s」；界面文字 %q", s, h.tt.Texts())
		}
	}
	for _, g := range groups {
		if g.src.id == "1" && (len(g.items) == 0 || !g.inLib[1]) {
			t.Errorf("青空漫画的结果 %d 部", len(g.items))
		}
	}
	h.tt.Key(0, ui.KeyEscape) // 焦点还在侧栏的框里
	h.tt.Frame()
	if h.a.section != sectionHistory || h.a.searchInput != "" {
		t.Errorf("清除后停在 %q，框里 %q", h.a.section, h.a.searchInput)
	}
}

func TestGlobalSearchLanguageFilterKeepsWaitingHits(t *testing.T) {
	s := &search{
		lang: langFilter{chosen: true, picked: []string{"ja"}},
		order: []*searchHit{
			{src: source{name: "日文结果", lang: "ja"}, state: searchOK},
			{src: source{name: "英文结果", lang: "en"}, state: searchOK},
			{src: source{name: "日文无结果", lang: "ja"}, state: searchNone},
		},
		hits: []*searchHit{
			{src: source{name: "日文等待", lang: "ja"}, state: searchWait},
			{src: source{name: "韩文等待", lang: "ko"}, state: searchWait},
		},
	}
	groups, waiting, none := s.shown()
	if len(groups) != 2 || groups[0].src.name != "日文结果" || groups[1].src.name != "日文等待" || waiting != 1 || !slices.Equal(none, []string{"日文无结果"}) {
		t.Fatalf("语言筛选后的分组 %v，等待 %d，无结果 %q", groups, waiting, none)
	}
}

func TestSearchViewEnglish(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.a.mangas = []*manga{{id: 1, title: "Library Title", search: "virtual query", unread: 1}}
	h.a.browse = &browse{srcState: loadState{loaded: true}}
	h.a.search = &search{
		q: "virtual query",
		order: []*searchHit{
			{
				src:   source{id: "1", name: "Source Result", lang: "en"},
				state: searchOK,
				items: []*manga{{id: 2, title: "Source Title"}},

				inLib: map[int]bool{},
			},
			{src: source{id: "2", name: "No Result Source", lang: "en"}, state: searchNone},
		},
		hits: []*searchHit{{src: source{id: "3", name: "Waiting Source", lang: "en"}, state: searchWait}},
	}
	h.tt = newTester(h.a.searchView)
	h.tt.SetLocale("en")
	h.tt.Frame()
	for _, want := range []string{
		"Search “virtual query”", "Library", "1 title", "1 unread chapter",
		"Source Result", "Source Title", "Searching…", "No results: No Result Source",
	} {
		if !h.tt.HasText(want) {
			t.Errorf("英文搜索页缺少 %q；界面文字 %q", want, h.tt.Texts())
		}
	}
}

// 图源列表载入失败时，搜索页不能一直转圈：给出重试，重试成功后接着搜这一次。
func TestGlobalSearchRetriesFailedSources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.fake.FailDownload("Sources", 1)
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("图源载入失败", func() bool { return h.a.search != nil && h.a.sourcesFailed(h.a.search) })
	act(func() { h.a.search.list.ScrollToEnd() })()
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseSearchSourcesFailed()) || h.tt.HasText(zh.BrowseSearchProgress(0, 0)) {
		t.Fatalf("失败时状态不对；界面文字 %q", h.tt.Texts())
	}
	h.click(zh.CommonRetry())
	h.until("重试后搜完", func() bool {
		s := h.a.search
		if s.pending || len(s.hits) == 0 {
			return false
		}
		_, waiting, _ := s.shown()
		return waiting == 0
	})
	if n := h.fake.Requests("FetchSourceManga"); n == 0 {
		t.Error("重试成功后没有接着搜")
	}
}

// 新一轮搜索取消上一轮：在路上的作废、排队的不再发，服务端只收到这一轮的请求。
func TestGlobalSearchCancelsPreviousRound(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	release := h.fake.Hold("FetchSourceManga")
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("第一轮发出", func() bool { return h.a.search != nil && !h.a.search.pending && len(h.a.search.hits) > searchParallel })
	h.until("第一轮到达服务端", func() bool { n, _ := h.fake.Held("FetchSourceManga"); return n == searchParallel })
	h.post(func() {
		act(func() { h.a.searchInput = "作品 2" })()
		act(func() { h.a.startSearch() })()
	})
	h.until("第二轮发出", func() bool { return h.a.search.q == "作品 2" && !h.a.search.pending })
	h.until("第一轮断开", func() bool { _, n := h.fake.Held("FetchSourceManga"); return n == searchParallel })
	release()
	h.until("第二轮搜完", func() bool {
		_, waiting, _ := h.a.search.shown()
		return waiting == 0
	})
	h.runFor(100 * time.Millisecond)
	if n, want := h.fake.Requests("FetchSourceManga"), len(h.a.search.hits); n != want {
		t.Errorf("服务端收到 %d 次搜索，应只有这一轮的 %d 次", n, want)
	}
}

// 失败的源排在页尾，重试后它挪到等待中的末尾，结果就出在原处上方。
func TestSearchRetryMovesToWaiting(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	done := func() bool {
		s := h.a.search
		if s == nil || s.pending {
			return false
		}
		_, waiting, _ := s.shown()
		return waiting == 0
	}
	h.until("搜完", done)
	s := h.a.search
	i := slices.IndexFunc(s.order, func(g *searchHit) bool { return g.state == searchFail })
	if i < 0 {
		t.Fatal("假服务端没有出错的图源")
	}
	failed := s.order[i]
	release := h.fake.Hold("FetchSourceManga")
	defer release()
	act(func() { h.a.retrySearch(s, failed) })()
	groups, waiting, _ := s.shown()
	if waiting != 1 || len(groups) == 0 || groups[len(groups)-1] != failed {
		t.Fatalf("重试中的源应排在末尾：groups=%d waiting=%d", len(groups), waiting)
	}
	release()
	h.until("重试搜完", done)
}

// 搜索结果行横向滚动，翻过去的位置在进详情再回来后还在。
func TestSearchRowScrollsSideways(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 30 })
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	h.until("书库行", func() bool {
		return h.a.search != nil && h.a.search.lib.scroll != nil && h.a.search.lib.scroll.MaxX() > 0
	})
	h.settle()
	scroll := h.a.search.lib.scroll
	first := zh.BrowseCardOpenLabel(h.a.libraryHits("作品", 1)[0].title)
	card, ok := h.tt.AccessNamed(first)
	if !ok {
		t.Fatalf("书库行里没有 %q", first)
	}
	h.tt.Scroll(card.Bounds.Center(), 300, 0)
	h.settle()
	if scroll.X() < 299 {
		t.Fatalf("横向滚动没滚动结果行：x=%v", scroll.X())
	}
	if card, _ = h.tt.AccessNamed(first); card.Bounds.X >= sideRoom {
		t.Fatalf("滚过后第一张应在侧栏下面，x=%v", card.Bounds.X)
	}
	at := scroll.X()
	act(func() { h.a.openDetail(h.a.mangas[0]) })()
	h.settle()
	act(func() { h.a.dropDetail() })()
	h.settle()
	if got := h.a.search.lib.scroll.X(); got != at {
		t.Errorf("回来后横向位置 %v，应仍是 %v", got, at)
	}

	// 换了关键词从头排起
	act(func() { h.a.searchInput = "虚构" })()
	act(func() { h.a.startSearch() })()
	h.settle()
	if card, ok := h.tt.AccessNamed(first); !ok || card.Bounds.X < sideRoom {
		t.Errorf("新一轮搜索的书库行没回到开头：%+v", card.Bounds)
	}
}

func TestEmptyLibraryAndZeroSourceSearchHaveAction(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	act(func() { h.a.screen, h.a.section = screenMain, sectionLib })()
	act(func() { h.a.libraryLoaded = true })()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryEmptyAction()) {
		t.Fatalf("空书库缺少前往浏览引导：%q", h.tt.Texts())
	}
	h.click(zh.LibraryEmptyAction())
	h.tt.Frame()
	if h.a.section != sectionBrowse {
		t.Fatalf("点击空书库引导后未切到浏览页：%q", h.a.section)
	}

	act(func() { h.a.browse = &browse{srcState: loadState{loaded: true}} })()
	act(func() { h.a.search = &search{q: "空图源测试"} })()
	act(func() { h.a.section = sectionSearch })()
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseSearchNoSources()) || !h.tt.HasText(zh.BrowseSearchOpenExtensions()) {
		t.Fatalf("管理员零图源时应能管理扩展：%q", h.tt.Texts())
	}
	act(func() { h.a.conn = shelfNonAdmin{h.a.conn} })()
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseNoSourcesBodyUser()) || h.tt.HasText(zh.BrowseSearchOpenExtensions()) || h.tt.HasText(zh.LibraryEmptyAction()) {
		t.Fatalf("普通用户无安装权限，不应跳到无图源的页面：%q", h.tt.Texts())
	}
}

// 别的图源回来或后台出提示都不该重建这一组：Tab 停在「查看全部」上的焦点留着，Enter 仍能打开。
func TestGlobalSearchKeepsFocusAcrossUnrelatedUpdates(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	var target, other *searchHit
	h.until("搜完", func() bool {
		s := h.a.search
		if s == nil || s.pending {
			return false
		}
		groups, waiting, _ := s.shown()
		if waiting > 0 {
			return false
		}
		target, other = nil, nil
		for _, g := range groups {
			switch {
			case target == nil && g.state == searchOK:
				target = g
			case other == nil:
				other = g
			}
		}
		return target != nil && other != nil
	})
	label := zh.BrowseViewAllIn(target.src.name)
	if err := h.tt.Focus(label); err != nil {
		t.Fatal(err)
	}
	h.post(func() {
		act(func() { other.more = !other.more })()
		act(func() { h.a.say("虚构提示") })()
	})
	h.until("提示出来", func() bool { return h.tt.HasText("虚构提示") })
	if !h.tt.Focused(label) {
		t.Fatalf("无关更新后「%s」丢了焦点", label)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("打开图源", func() bool { return h.a.section == sectionBrowse })
}

// 图源还没取到就从书库搜索：图源到了以后语言筛选里要有选项，不等重开搜索页。
func TestGlobalSearchLanguagesArriveAfterSources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	release := h.fake.Hold("Sources")
	defer release()
	h.connect()
	h.until("书库", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavHistory())
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("搜索页", func() bool { return h.a.section == sectionSearch })
	release()
	h.until("图源到了", func() bool { return h.a.browse != nil && len(h.a.browse.sourceLangs()) > 0 })
	h.settle()
	h.click(zh.BrowseLanguageFilter(zh.BrowseAllLanguages()))
	h.settle()
	for _, lc := range h.a.browse.sourceLangs() {
		if !h.hasTextLike(languageName(zh, lc.lang), "") {
			t.Errorf("语言筛选里没有 %q；界面文字 %q", languageName(zh, lc.lang), h.tt.Texts())
		}
	}
}
