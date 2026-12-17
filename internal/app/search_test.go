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
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavHistory())
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("search completion", func() bool {
		s := h.a.search
		if s == nil || s.pending {
			return false
		}
		_, waiting, _ := s.shown()
		return waiting == 0
	})
	if h.a.section != sectionSearch {
		t.Fatalf("Unexpected search state: %q", h.a.section)
	}
	groups, _, none := h.a.search.shown()
	var names []string
	for _, g := range groups {
		names = append(names, g.src.name)
	}
	// 本地图源「月見書房」只含书库外作品
	if !slices.Contains(names, "月見書房") || !slices.Contains(none, "Comic Atlas") {
		t.Errorf("Unexpected search groups %q, no-result sources %q", names, none)
	}
	act(func() { h.a.search.list.ScrollToEnd() })()
	h.tt.Frame()
	h.tt.Frame()
	for _, s := range []string{zh.BrowseNoResults(""), zh.CommonRetry()} {
		if !slices.ContainsFunc(h.tt.Texts(), func(x string) bool { return strings.Contains(x, s) }) {
			t.Errorf("Missing %s; UI text: %q", s, h.tt.Texts())
		}
	}
	for _, g := range groups {
		if g.src.id == "1" && (len(g.items) == 0 || !g.inLib[1]) {
			t.Errorf("Unexpected result count for 青空漫画: %d titles", len(g.items))
		}
	}
	h.tt.Key(0, ui.KeyEscape) // 焦点还在侧栏的框里
	h.tt.Frame()
	if h.a.section != sectionHistory || h.a.searchInput != "" {
		t.Errorf("After clearing, state=%q, input=%q", h.a.section, h.a.searchInput)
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
		t.Fatalf("After filtering languages: groups %v, waiting %d, no-result sources %q", groups, waiting, none)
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
			t.Errorf("English search page is missing %q; UI text: %q", want, h.tt.Texts())
		}
	}
}

// 图源列表载入失败时，搜索页不能一直转圈：给出重试，重试成功后接着搜这一次。
func TestGlobalSearchRetriesFailedSources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.fake.FailDownload("Sources", 1)
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("Source load failure", func() bool { return h.a.search != nil && h.a.sourcesFailed(h.a.search) })
	act(func() { h.a.search.list.ScrollToEnd() })()
	h.tt.Frame()
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseSearchSourcesFailed()) || h.tt.HasText(zh.BrowseSearchProgress(0, 0)) {
		t.Fatalf("Unexpected state on failure; UI text: %q", h.tt.Texts())
	}
	h.click(zh.CommonRetry())
	h.until("search completed on retry", func() bool {
		s := h.a.search
		if s.pending || len(s.hits) == 0 {
			return false
		}
		_, waiting, _ := s.shown()
		return waiting == 0
	})
	if n := h.fake.Requests("FetchSourceManga"); n == 0 {
		t.Error("Search did not resume after a successful retry")
	}
}

// 新一轮搜索取消上一轮：在路上的作废、排队的不再发，服务端只收到这一轮的请求。
func TestGlobalSearchCancelsPreviousRound(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	release := h.fake.Hold("FetchSourceManga")
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("first request sent", func() bool { return h.a.search != nil && !h.a.search.pending && len(h.a.search.hits) > searchParallel })
	h.until("First search round reached the server", func() bool { n, _ := h.fake.Held("FetchSourceManga"); return n == searchParallel })
	h.post(func() {
		act(func() { h.a.searchInput = "作品 2" })()
		act(func() { h.a.startSearch() })()
	})
	h.until("second request sent", func() bool { return h.a.search.q == "作品 2" && !h.a.search.pending })
	h.until("first request canceled", func() bool { _, n := h.fake.Held("FetchSourceManga"); return n == searchParallel })
	release()
	h.until("second search completed", func() bool {
		_, waiting, _ := h.a.search.shown()
		return waiting == 0
	})
	h.runFor(100 * time.Millisecond)
	if n, want := h.fake.Requests("FetchSourceManga"), len(h.a.search.hits); n != want {
		t.Errorf("The server received %d searches; want only the %d from the current round", n, want)
	}
}

// 失败的源排在页尾，重试后它挪到等待中的末尾，结果就出在原处上方。
func TestSearchRetryMovesToWaiting(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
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
	h.until("search completion", done)
	s := h.a.search
	i := slices.IndexFunc(s.order, func(g *searchHit) bool { return g.state == searchFail })
	if i < 0 {
		t.Fatal("The fake server has no failing source")
	}
	failed := s.order[i]
	release := h.fake.Hold("FetchSourceManga")
	defer release()
	act(func() { h.a.retrySearch(s, failed) })()
	groups, waiting, _ := s.shown()
	if waiting != 1 || len(groups) == 0 || groups[len(groups)-1] != failed {
		t.Fatalf("Sources being retried should be at the end: groups=%d waiting=%d", len(groups), waiting)
	}
	release()
	h.until("search retry completion", done)
}

// 搜索结果行横向滚动，翻过去的位置在进详情再回来后还在。
func TestSearchRowScrollsSideways(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 30
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 30 })
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	h.until("library row", func() bool {
		return h.a.search != nil && h.a.search.lib.scroll != nil && h.a.search.lib.scroll.MaxX() > 0
	})
	h.settle()
	scroll := h.a.search.lib.scroll
	first := zh.BrowseCardOpenLabel(h.a.libraryHits("作品", 1)[0].title)
	card, ok := h.tt.AccessNamed(first)
	if !ok {
		t.Fatalf("Missing %q in the library row", first)
	}
	h.tt.Scroll(card.Bounds.Center(), 300, 0)
	h.settle()
	if scroll.X() < 299 {
		t.Fatalf("Horizontal scroll did not move the results row: x=%v", scroll.X())
	}
	if card, _ = h.tt.AccessNamed(first); card.Bounds.X >= sideRoom {
		t.Fatalf("after scrolling, the first card should be under the sidebar; x=%v", card.Bounds.X)
	}
	at := scroll.X()
	act(func() { h.a.openDetail(h.a.mangas[0]) })()
	h.settle()
	act(func() { h.a.dropDetail() })()
	h.settle()
	if got := h.a.search.lib.scroll.X(); got != at {
		t.Errorf("After returning, horizontal position = %v, want it to remain %v", got, at)
	}

	// 换了关键词从头排起
	act(func() { h.a.searchInput = "虚构" })()
	act(func() { h.a.startSearch() })()
	h.settle()
	if card, ok := h.tt.AccessNamed(first); !ok || card.Bounds.X < sideRoom {
		t.Errorf("The library row did not reset to the start with the new search: %+v", card.Bounds)
	}
}

func TestEmptyLibraryAndZeroSourceSearchHaveAction(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	act(func() { h.a.screen, h.a.section = screenMain, sectionLib })()
	act(func() { h.a.libraryLoaded = true })()
	h.tt.Frame()
	if !h.tt.HasText(zh.LibraryEmptyAction()) {
		t.Fatalf("The empty library has no Browse action: %q", h.tt.Texts())
	}
	h.click(zh.LibraryEmptyAction())
	h.tt.Frame()
	if h.a.section != sectionBrowse {
		t.Fatalf("Clicking the empty-library action did not open Browse: %q", h.a.section)
	}

	act(func() { h.a.browse = &browse{srcState: loadState{loaded: true}} })()
	act(func() { h.a.search = &search{q: "空图源测试"} })()
	act(func() { h.a.section = sectionSearch })()
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseSearchNoSources()) || !h.tt.HasText(zh.BrowseSearchOpenExtensions()) {
		t.Fatalf("An admin with no sources should be able to manage extensions: %q", h.tt.Texts())
	}
	act(func() { h.a.conn = shelfNonAdmin{h.a.conn} })()
	h.tt.Frame()
	if !h.tt.HasText(zh.BrowseNoSourcesBodyUser()) || h.tt.HasText(zh.BrowseSearchOpenExtensions()) || h.tt.HasText(zh.LibraryEmptyAction()) {
		t.Fatalf("A user without install permission should not be sent to a page with no sources: %q", h.tt.Texts())
	}
}

// 别的图源回来或后台出提示都不该重建这一组：Tab 停在「查看全部」上的焦点留着，Enter 仍能打开。
func TestGlobalSearchKeepsFocusAcrossUnrelatedUpdates(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.typeInto(zh.NavSearchAll(), "作品")
	h.tt.Key(0, ui.KeyEnter)
	var target, other *searchHit
	h.until("search completion", func() bool {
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
	h.until("notice displayed", func() bool { return h.tt.HasText("虚构提示") })
	if !h.tt.Focused(label) {
		t.Fatalf("%s lost focus after an unrelated update", label)
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("open the source page", func() bool { return h.a.section == sectionBrowse })
}

// 图源还没取到就从书库搜索：图源到了以后语言筛选里要有选项，不等重开搜索页。
func TestGlobalSearchLanguagesArriveAfterSources(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	release := h.fake.Hold("Sources")
	defer release()
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })
	h.click(zh.NavHistory())
	h.typeInto(zh.NavSearchAll(), "作品 1")
	h.tt.Key(0, ui.KeyEnter)
	h.until("search page", func() bool { return h.a.section == sectionSearch })
	release()
	h.until("source data received", func() bool { return h.a.browse != nil && len(h.a.browse.sourceLangs()) > 0 })
	h.settle()
	h.click(zh.BrowseLanguageFilter(zh.BrowseAllLanguages()))
	h.settle()
	for _, lc := range h.a.browse.sourceLangs() {
		if !h.hasTextLike(languageName(zh, lc.lang), "") {
			t.Errorf("Language filter is missing %q; UI text: %q", languageName(zh, lc.lang), h.tt.Texts())
		}
	}
}
