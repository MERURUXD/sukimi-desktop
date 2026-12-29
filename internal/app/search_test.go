package app

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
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
	var names, noneNames []string
	for _, g := range groups {
		names = append(names, g.src.name)
	}
	for _, hit := range none {
		noneNames = append(noneNames, hit.src.name)
	}
	// The local source 「月見書房」 contains only works outside Library.
	if !slices.Contains(names, "月見書房") || !slices.Contains(noneNames, "Comic Atlas") {
		t.Errorf("Unexpected search groups %q, no-result sources %q", names, noneNames)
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
	h.tt.Key(0, ui.KeyEscape) // Focus is still in the sidebar field.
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
	if len(groups) != 2 || groups[0].src.name != "日文结果" || groups[1].src.name != "日文等待" || waiting != 1 || len(none) != 1 || none[0].src.name != "日文无结果" {
		t.Fatalf("After filtering languages: groups %v, waiting %d, no-result sources %v", groups, waiting, none)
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

// If loading sources fails, Search must not spin forever. Offer Retry and resume this search once the sources load.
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

// A new search cancels the previous one: invalidate in-flight work and do not send queued requests. The server receives only the new search's requests once it starts.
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

// A failed source is at the end of the page. Retry moves it to the end of pending sources, so its result appears above its previous position.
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

// Horizontal scroll in a result row survives opening details and returning.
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

	// A new keyword resets layout to the start.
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

// Other source results and background notices must not rebuild this group. Tab focus stays on View All, and Enter still opens it.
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
	var requests atomic.Int32
	conn := h.a.conn
	h.a.conn = &pinBrowseFuncConn{Conn: conn, browse: func(ctx context.Context, q backend.BrowseQuery) (backend.Page[backend.Manga], error) {
		requests.Add(1)
		if q.Listing != backend.Search || q.Query != "作品" {
			t.Errorf("unexpected listing %v, query %q", q.Listing, q.Query)
		}
		return conn.Browse(ctx, q)
	}}
	h.tt.Key(0, ui.KeyEnter)
	h.until("open the source page", func() bool { return h.a.section == sectionBrowse && h.a.browse.open != nil && !h.a.browse.open.loading })
	if requests.Load() != 1 {
		t.Fatalf("View All issued %d requests", requests.Load())
	}
}

// If search starts from Library before sources arrive, add language filter options when they do without reopening Search.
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

func TestSearchLongNamesAndErrorsKeepActionsInViewport(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Mangas = 3
	h.connect()
	h.until("library", func() bool { return len(h.a.mangas) == 3 })

	longOKName := "星尘连载虚构超长图源名称测试分组-Archive-Catalog-Mirror-Endpoint-Alpha-Beta-Gamma-Delta-Epsilon"
	longFailName := "云端虚构超长失败图源名称测试分组-Archive-Catalog-Mirror-Node-Primary-Cluster-North-East-01-Alpha-Beta"
	shortFailName := "短源名"
	longErr := func(m locales.Messages) string {
		return m.BrowseSourceNoResponse("https://mirror.example.invalid/api/v2/catalog/search/very-long-unbroken-endpoint-path-timeout-error-detail-504")
	}

	okHit := &searchHit{
		src:   source{id: "1", name: longOKName, lang: "zh"},
		state: searchOK,
		items: []*manga{
			{id: 101, title: "虚构作品一"},
			{id: 102, title: "虚构作品二"},
		},
		inLib: map[int]bool{},
		more:  true,
	}
	longFailHit := &searchHit{
		src:   source{id: "901", name: longFailName, lang: "zh"},
		state: searchFail,
		err:   longErr,
	}
	shortFailHit := &searchHit{
		src:   source{id: "902", name: shortFailName, lang: "zh"},
		state: searchFail,
		err:   longErr,
	}

	act(func() {
		h.a.browse = &browse{srcState: loadState{loaded: true}}
		h.a.search = &search{
			q:     "虚构检索",
			ctx:   h.a.sessionCtx,
			slots: make(chan struct{}, searchParallel),
			order: []*searchHit{okHit, longFailHit, shortFailHit},
			hits:  []*searchHit{okHit, longFailHit, shortFailHit},
		}
		h.a.section = sectionSearch
	})()
	h.settle()

	for _, tc := range []struct {
		w, h   float32
		locale string
		dark   bool
	}{
		{860, 720, "zh-Hans", false},
		{860, 720, "zh-Hans", true},
		{860, 720, "en", false},
		{1100, 720, "zh-Hans", false},
		{1100, 720, "en", true},
	} {
		h.tt.Resize(tc.w, tc.h)
		h.tt.SetLocale(tc.locale)
		h.tt.SetDark(tc.dark)
		act(func() { h.a.search.list.state().ScrollTo(0, 0) })()
		h.settle()

		m := locales.In(tc.locale)
		viewAll, ok := h.tt.AccessNamed(m.BrowseViewAllIn(longOKName))
		if !ok {
			t.Fatalf("%gx%g %s dark=%v: missing View All button", tc.w, tc.h, tc.locale, tc.dark)
		}
		if viewAll.Bounds.X < 0 || viewAll.Bounds.W <= 0 || viewAll.Bounds.X+viewAll.Bounds.W > tc.w {
			t.Errorf("%gx%g %s dark=%v: View All overflows viewport: bounds=%+v winW=%v", tc.w, tc.h, tc.locale, tc.dark, viewAll.Bounds, tc.w)
		}

		act(func() { h.a.search.list.ScrollToEnd() })()
		h.settle()
		for _, name := range []string{longFailName, shortFailName} {
			retry, ok := h.tt.AccessNamed(m.BrowseRetrySource(name))
			if !ok {
				t.Fatalf("%gx%g %s dark=%v: missing Retry button for %q", tc.w, tc.h, tc.locale, tc.dark, name)
			}
			if retry.Bounds.X < 0 || retry.Bounds.W <= 0 || retry.Bounds.X+retry.Bounds.W > tc.w {
				t.Errorf("%gx%g %s dark=%v: Retry for %q overflows viewport: bounds=%+v winW=%v", tc.w, tc.h, tc.locale, tc.dark, name, retry.Bounds, tc.w)
			}
		}
	}

	// Verify clicks hit both Retry and View All at 860x720.
	h.tt.Resize(860, 720)
	h.tt.SetLocale("zh-Hans")
	h.tt.SetDark(false)
	act(func() { h.a.search.list.ScrollToEnd() })()
	h.settle()

	release := h.fake.Hold("FetchSourceManga")
	defer release()
	retry, ok := h.tt.AccessNamed(zh.BrowseRetrySource(longFailName))
	if !ok {
		t.Fatal("missing Retry button before click")
	}
	h.tt.ClickAt(retry.Bounds.Center())
	h.settle()
	if longFailHit.state != searchWait {
		t.Errorf("clicking Retry did not restart failed search hit; state=%d", longFailHit.state)
	}

	act(func() { h.a.search.list.state().ScrollTo(0, 0) })()
	h.settle()
	viewAll, ok := h.tt.AccessNamed(zh.BrowseViewAllIn(longOKName))
	if !ok {
		t.Fatal("missing View All button before click")
	}
	h.tt.ClickAt(viewAll.Bounds.Center())
	h.until("open source from View All", func() bool {
		return h.a.section == sectionBrowse && h.a.browse != nil && h.a.browse.open != nil
	})
}

func TestSearchGroupReflow(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		h := newHarness(t, "NONE", nil, "")
		a := &searchHit{src: source{id: "1", name: "竹林书屋", lang: "zh"}}
		b := &searchHit{src: source{id: "2", name: "星河漫画", lang: "zh"}}
		s := &search{q: "星空", hits: []*searchHit{a, b}}
		h.a.search = s
		h.a.browse = &browse{srcState: loadState{loaded: true}}
		h.tt = newTester(h.a.searchView)
		h.tt.Resize(1200, 900)
		setPrefs(h.tt, ui.Preferences{TextScale: 1, ReduceMotion: reduce})
		h.tt.Frame()
		h.settle()
		y := func() float32 {
			el, ok := h.tt.Find(b.src.name)
			if !ok {
				t.Fatal("missing second source")
			}
			return el.Y
		}
		before := y()
		act(func() {
			b.state = searchOK
			b.items = []*manga{{id: 1, title: "星空纪事"}}
			s.order = append(s.order, b)
		})()
		h.tt.Frame()
		h.tt.Advance(60 * time.Millisecond)
		h.tt.Frame()
		mid := y()
		h.tt.Advance(245 * time.Millisecond)
		h.tt.Frame()
		landed := y()
		h.settle()
		end := y()
		if landed != end {
			t.Fatalf("source still moving after 305ms: %v -> %v", landed, end)
		}
		if before <= end || reduce && mid != end || !reduce && !(before > mid && mid > end) {
			t.Fatalf("reduce=%t source moved %v -> %v -> %v", reduce, before, mid, end)
		}
		// Reusing source IDs across queries must not carry over their old positions.
		act(func() {
			s.gen++
			s.q = "云海"
			s.order = nil
			s.hits = []*searchHit{{src: a.src}, {src: b.src}}
		})()
		h.tt.Frame()
		if got := y(); got != before {
			t.Fatalf("new search started at %v, want %v", got, before)
		}
	}
}
