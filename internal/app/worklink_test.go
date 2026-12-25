package app

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/suwayomi/apitest"
	"github.com/egoist/mygo/ui"
)

// memWorks adds grouping in front of the fake server. Groups live only in memory, and the library projection still exposes ungrouped entries.
type memWorks struct {
	backend.Conn
	mu     sync.Mutex
	works  map[int64]backend.Work
	nextID int64
	// If gate is non-nil, wait for it to close before creating a work. createErr makes creation fail.
	gate      chan struct{}
	createErr error
}

func newMemWorks(conn backend.Conn) *memWorks {
	return &memWorks{Conn: conn, works: map[int64]backend.Work{}}
}

func (s *memWorks) WorksSupported(context.Context) (bool, error) { return true, nil }

func (s *memWorks) LibraryWorks(ctx context.Context) (backend.WorkLibrary, error) {
	lib, err := s.Library(ctx)
	if err != nil {
		return backend.WorkLibrary{}, err
	}
	out := backend.WorkLibrary{Categories: lib.Categories}
	for _, m := range lib.Manga {
		out.Entries = append(out.Entries, backend.WorkLibraryEntry{Manga: m})
	}
	return out, nil
}

func (s *memWorks) Work(_ context.Context, id int64) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.works[id]; ok {
		return w, nil
	}
	return backend.Work{}, backend.ErrNotFound
}

func (s *memWorks) WorkForManga(_ context.Context, mangaID int) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.works {
		if slices.Contains(w.MangaIDs, mangaID) {
			return w, nil
		}
	}
	return backend.Work{}, backend.ErrNotFound
}

func (s *memWorks) LatestWorkChapter(context.Context, backend.Work) (backend.WorkChapter, error) {
	return backend.WorkChapter{}, nil
}

func (s *memWorks) CreateWork(ctx context.Context, req backend.WorkEdit) (backend.Work, error) {
	if s.gate != nil {
		<-s.gate
	}
	if err := ctx.Err(); err != nil {
		return backend.Work{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return backend.Work{}, s.createErr
	}
	s.nextID++
	w := backend.Work{ID: s.nextID, Revision: 1, PrimaryMangaID: req.PrimaryMangaID, MangaIDs: slices.Clone(req.MangaIDs)}
	s.works[w.ID] = w
	return w, nil
}

func (s *memWorks) ReplaceWork(_ context.Context, id int64, req backend.WorkEdit) (backend.Work, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.works[id]
	if !ok || w.Revision != req.Revision {
		return backend.Work{}, backend.ErrRejected
	}
	w = backend.Work{ID: id, Revision: w.Revision + 1, PrimaryMangaID: req.PrimaryMangaID, MangaIDs: slices.Clone(req.MangaIDs)}
	s.works[id] = w
	return w, nil
}

func (s *memWorks) DeleteWork(ctx context.Context, id, revision int64) error {
	if s.gate != nil {
		<-s.gate
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.works[id]; !ok || w.Revision != revision {
		return backend.ErrRejected
	}
	delete(s.works, id)
	return nil
}

func (s *memWorks) only() (backend.Work, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.works {
		return w, len(s.works)
	}
	return backend.Work{}, 0
}

// maybeShot saves only when screenshots are enabled and does not skip later checks.
func maybeShot(t *testing.T, h *harness, name string) {
	t.Helper()
	if os.Getenv("SUKIMI_UI_ARTIFACTS") != "" {
		saveShot(t, h, name)
	}
}

func TestWorkLinkResultsRanksSameTitleFirst(t *testing.T) {
	src := func(id string) source { return source{id: id, name: "图源" + id} }
	hit := func(id string, items ...*manga) *searchHit {
		return &searchHit{src: src(id), items: items, inLib: map[int]bool{}}
	}
	member := &manga{id: 3, title: "今朝摇曳依旧"}
	variant := &manga{id: 4, title: "今朝搖曳依舊"}
	same := &manga{id: 5, title: "今朝摇曳依旧！"}
	other := &manga{id: 6, title: "今朝摇曳依旧 画集"}
	here := &manga{id: 7, title: "今朝摇曳依旧 单行本"}
	hits := []*searchHit{hit("1", member, variant, other), hit("2", same), hit("9", here)}
	cur := &manga{id: 1, title: "今朝摇曳依旧"}
	best, _, groups := workLinkResults(hits, "9", cur, []int{3}, nil, "")
	if len(best) != 2 || best[0].m != variant || !best[0].variant || best[1].m != same || best[1].variant {
		t.Fatalf("the simplified/traditional title match and the punctuation-only match should rank first; got %+v", best)
	}
	if len(groups) != 2 || groups[0].src.id != "1" || len(groups[0].rows) != 2 || groups[0].rows[0].m != member ||
		groups[1].src.id != "9" || !groups[1].current {
		t.Fatalf("group other results by source, keep linked results in their group and put the current source last; got %+v", groups)
	}
	many := hit("3")
	for i := range workLinkGroupSize + 3 {
		many.items = append(many.items, &manga{id: 100 + i, title: "别的书"})
	}
	if _, _, groups := workLinkResults([]*searchHit{many}, "", cur, nil, nil, ""); len(groups[0].rows) != workLinkGroupSize {
		t.Fatalf("each source should show at most %d results; got %d", workLinkGroupSize, len(groups[0].rows))
	}
}

// Library entries absent from source search, such as local comics or differently titled works, can still be linked. Exact names sort first; other matching library works appear under In Library and are deduplicated from source results.
func TestWorkLinkEmptyInAllLanguagesDoesNotOfferSameSearch(t *testing.T) {
	const q = "没有结果的测试书名"
	s := &workLinkSearch{
		q: q, spellings: []string{q}, all: true, lang: "zh",
		srcState: loadState{loaded: true},
		hits:     []*searchHit{{src: source{id: "2", name: "竹林书屋"}, state: searchNone}},
	}
	d := &detail{m: &manga{id: 1}, work: &workDetail{search: q, link: s, linkAll: true}}
	a := &app{}
	tt := ui.NewTester(func() { a.workLinkView(d, zh) }, 640, 320)
	t.Cleanup(tt.Close)
	if !tt.HasText(zh.WorkSearchEmpty(1, q)) || !tt.HasText(zh.BrowseAllLanguages()) {
		t.Fatalf("no-match state and language filter should remain visible: %q", tt.Texts())
	}
	if tt.HasText("或者搜全部语言") {
		t.Errorf("search already covered all languages and should not offer the same action again: %q", tt.Texts())
	}
}

func TestWorkLinkResultsListsLibrary(t *testing.T) {
	cur := &manga{id: 1, title: "今朝摇曳依旧"}
	member := &manga{id: 3, title: "今朝摇曳依旧"}
	local := &manga{id: 20, title: "今朝搖曳依舊", source: "0"}
	renamed := &manga{id: 21, title: "今朝摇曳 合订本", source: "0"}
	byName := &manga{id: 22, title: "别的书", sourceName: "今朝的书架"}
	unrelated := &manga{id: 23, title: "雨夜邮差"}
	shared := &manga{id: 24, title: "今朝摇曳 画集"}
	remote := &manga{id: 25, title: "今朝摇曳 外传"}
	hits := []*searchHit{{src: source{id: "2", name: "竹林书屋"}, items: []*manga{shared, remote}, inLib: map[int]bool{shared.id: true}}}
	library := []*manga{cur, member, local, renamed, byName, unrelated, shared}
	best, lib, groups := workLinkResults(hits, "2", cur, []int{1, 3}, library, "今朝搖曳")
	if len(best) != 1 || best[0].m != local || !best[0].inLib || !best[0].variant {
		t.Fatalf("local library entry with the matching simplified/traditional title should rank first; got %+v", best)
	}
	if len(lib) != 2 || lib[0].m != renamed || lib[1].m != shared || !lib[0].inLib {
		t.Fatalf("library should list titles matching the query, excluding the current, linked and unrelated titles; got %+v", lib)
	}
	if len(groups) != 1 || len(groups[0].rows) != 1 || groups[0].rows[0].m != remote {
		t.Fatalf("titles already shown from the library should not also appear in the source results; got %+v", groups)
	}
	if _, lib, _ := workLinkResults(nil, "", cur, nil, library, "今朝的书架"); len(lib) != 1 || lib[0].m != byName {
		t.Fatalf("matching source names should also be listed; got %+v", lib)
	}
}

// If linking fails after the matching-title panel was closed, reopen it with Retry. After dismissing, the user can add something else.
func TestSameTitleSheetReopensWhenLinkFailsAfterDismiss(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	fresh := apitest.FakeManga(602)
	fresh.Title = "虛構作品 1"
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	works.gate, works.createErr = make(chan struct{}), backend.ErrRejected
	h.a.conn = works
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool { return h.tt.HasText(zh.LibrarySameTitleQuestion()) })
	h.click(zh.LibrarySameTitleLink())
	op := h.a.libraryAdd
	if op == nil || op.phase != libraryAddSaving {
		t.Fatal("clicking Link should start a write")
	}
	act(func() { op.sheet = false })() // Press Esc to close the panel while the write is in flight.
	h.tt.Frame()
	if h.a.libraryAdd != op {
		t.Fatal("dismissing the sheet during the write should not cancel the addition")
	}
	close(works.gate)
	h.until("sheet to reopen after a linking failure", func() bool {
		return op.phase == libraryAddLinkFailed && op.sheet && h.tt.HasText(zh.LibrarySameTitleRetryLink())
	})
	h.click(zh.LibrarySameTitleLater())
	h.until("unblock after canceling", func() bool { return h.a.libraryAdd == nil })
	if !h.a.inLibrary(m) {
		t.Fatal("title was successfully added and should stay in the library even if linking fails")
	}
}

// The add already happened before the link failed, so retrying the link must not bring the add pill back with a result.
func TestRetriedWorkLinkDoesNotShowAddResult(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	fresh := apitest.FakeManga(602)
	fresh.Title = "虛構作品 1"
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	works.gate, works.createErr = make(chan struct{}), backend.ErrRejected
	h.a.conn = works
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool { return h.tt.HasText(zh.LibrarySameTitleQuestion()) })
	h.click(zh.LibrarySameTitleLink())
	op := h.a.libraryAdd
	if op == nil || op.phase != libraryAddSaving {
		t.Fatal("clicking Link should start a write")
	}
	act(func() { op.sheet = false })() // Press Esc to close the panel while the write is in flight.
	h.tt.Frame()
	if h.a.libraryAdd != op {
		t.Fatal("dismissing the sheet during the write should not cancel the addition")
	}
	close(works.gate)
	h.until("sheet to reopen after a linking failure", func() bool {
		return op.phase == libraryAddLinkFailed && op.sheet && h.tt.HasText(zh.LibrarySameTitleRetryLink())
	})
	act(func() {
		works.mu.Lock()
		works.createErr = nil
		works.mu.Unlock()
	})()
	h.click(zh.LibrarySameTitleRetryLink())
	h.until("link retried", func() bool { return h.a.libraryAdd == nil })
	h.settle()
	if h.a.detail.shelve.stage != shelveNone || h.tt.HasExactText(zh.LibraryAdded()) {
		t.Fatal("retrying the link brought back the add pill")
	}
}

func TestWorkLinkTargetsSameLanguageCurrentLast(t *testing.T) {
	sources := []source{
		{id: "1", name: "青空漫画", lang: "zh"}, {id: "2", name: "竹林书屋", lang: "zh-Hant"},
		{id: "3", name: "MangaHarbor", lang: "en"}, {id: "4", name: "Multi Mirror", lang: "all"},
		{id: "0", name: "本地漫画", lang: "localsourcelang"},
	}
	ids := func(hits []*searchHit) []string {
		var out []string
		for _, h := range hits {
			out = append(out, h.src.id)
		}
		return out
	}
	if got := ids(workLinkTargets(sources, "1", false)); !slices.Equal(got, []string{"2", "4", "1"}) {
		t.Fatalf("unexpected same-language sources: %v", got)
	}
	if got := ids(workLinkTargets(sources, "1", true)); !slices.Equal(got, []string{"2", "3", "4", "1"}) {
		t.Fatalf("unexpected all-language sources: %v", got)
	}
	if got := ids(workLinkTargets(sources, "0", false)); !slices.Equal(got, []string{"1", "2", "3", "4"}) {
		t.Fatalf("local manga has no known language, so search all sources except itself: %v", got)
	}
}

func TestUnlinkWorkMemberRestoresGroup(t *testing.T) {
	const current, candidate, third = 7, 8, 9
	for _, tc := range []struct {
		name    string
		work    backend.Work
		change  workLinkChange
		gone    bool
		primary int
		members []int
	}{
		{"新建的分组整个删掉", backend.Work{PrimaryMangaID: candidate, MangaIDs: []int{candidate, current}}, workLinkChange{joined: candidate, created: true}, true, 0, nil},
		{"已有分组只去掉这一个", backend.Work{PrimaryMangaID: third, MangaIDs: []int{third, current, candidate}}, workLinkChange{joined: candidate}, false, third, []int{third, current}},
		{"它成了首选就把首选还给正在看的", backend.Work{PrimaryMangaID: candidate, MangaIDs: []int{third, current, candidate}}, workLinkChange{joined: candidate}, false, current, []int{third, current}},
		{"候选原本就在分组里，只去掉并进去的正在看的", backend.Work{PrimaryMangaID: third, MangaIDs: []int{third, candidate, current}}, workLinkChange{joined: current}, false, third, []int{third, candidate}},
		{"本来就在同一组，什么都不改", backend.Work{PrimaryMangaID: third, MangaIDs: []int{third, candidate, current}}, workLinkChange{}, false, third, []int{third, candidate, current}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newMemWorks(nil)
			w, _ := s.CreateWork(t.Context(), backend.WorkEdit{PrimaryMangaID: tc.work.PrimaryMangaID, MangaIDs: tc.work.MangaIDs})
			if err := unlinkWorkMember(t.Context(), s, workLinkUndo{current: current, candidate: candidate, workLinkChange: tc.change}); err != nil {
				t.Fatal(err)
			}
			got, err := s.Work(t.Context(), w.ID)
			if tc.gone {
				if err == nil {
					t.Fatalf("group still exists: %+v", got)
				}
				return
			}
			if err != nil || got.PrimaryMangaID != tc.primary || !slices.Equal(got.MangaIDs, tc.members) {
				t.Fatalf("unexpected restored group after Undo: %+v, %v", got, err)
			}
		})
	}
}

// Search same-language sources with both Simplified and Traditional queries. Add an out-of-library entry to Library before linking it and remove it on undo.
func TestWorkLinkSearchAddsToLibraryAndUndoes(t *testing.T) {
	const current, found = 602, 701 // 701 is a result from 「竹林书屋」 (source 2).
	h := newHarness(t, "NONE", nil, "")
	here := apitest.FakeManga(current)
	here.Title, here.Source = "今朝摇曳依旧", 1
	h.fake.SetManga(current, here)
	there := apitest.FakeManga(found)
	there.Title, there.Source = "今朝搖曳依舊", 2
	h.fake.SetManga(found, there)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	h.a.conn = works
	h.a.openDetailFrom(h.a.mangaRef(current, here.Title, "/api/v1/manga/602/thumbnail"), sectionLib)
	h.until("details with work grouping available", func() bool {
		d := h.a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	h.click(zh.DetailMoreActions())
	h.until("Work Sources in the More menu", func() bool { return h.tt.HasText(zh.WorkSources()) })
	shown := h.a.detail.m
	cover := shown.path
	h.click(zh.WorkSources())
	h.until("Work Sources for a single-source work", func() bool { return h.tt.HasText(zh.WorkSearchOtherSources()) })
	if h.a.detail.m != shown || shown.path != cover || cover == "" {
		t.Fatalf("opening Work Sources replaced the current title or lost its cover: %q → %q", cover, shown.path)
	}
	h.click(zh.WorkSearchOtherSources())
	h.until("same-language source search to finish", func() bool { return h.tt.HasText(zh.WorkSearchProgress(2, 2)) })
	if !h.tt.HasText(zh.WorkAlsoSearching(there.Title)) || !h.tt.HasText(zh.WorkBestMatches()) || !h.tt.HasText(zh.WorkVariantTitle()) {
		t.Fatalf("search should include the traditional spelling and rank the matching title variants first; visible text: %q", h.tt.Texts())
	}
	maybeShot(t, h, "work-link-search.png")
	h.click(zh.WorkLinkNamed(joinNonEmpty(" · ", there.Title, "竹林书屋")))
	h.until("title added to the library and linked", func() bool {
		w, n := works.only()
		return n == 1 && h.a.inLibrary(h.a.mangaRef(found, "", "")) && h.tt.HasText(zh.WorkLinked()) &&
			h.tt.HasText(zh.WorkLinkedToast("竹林书屋")) && slices.Contains(w.MangaIDs, current)
	})
	if w, _ := works.only(); w.PrimaryMangaID != found || h.fake.Requests("AddLibraryManga") != 1 {
		t.Fatalf("current title is not in the library, so the newly added title should be preferred: %+v, added %d times", w, h.fake.Requests("AddLibraryManga"))
	}
	h.until("server membership to arrive and clear the optimistic flag", func() bool {
		w := h.a.detail.work
		return len(w.linked) == 0 && slices.Contains(w.work.MangaIDs, found) && h.tt.HasText(zh.WorkLinked())
	})
	h.click(zh.WorkUndo())
	h.until("link undone and title removed from the library", func() bool {
		_, n := works.only()
		return n == 0 && !h.a.inLibrary(h.a.mangaRef(found, "", "")) && h.fake.Requests("RemoveLibraryMangas") == 1
	})
}

// Leaving the detail page must neither stop a grouping change already confirmed
// nor hide its outcome.
func TestWorkWritesOutliveDetail(t *testing.T) {
	const current, other = 1, 2
	open := func(t *testing.T, group bool) (*harness, *memWorks) {
		h := newHarness(t, "NONE", nil, "")
		h.connect()
		h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
		works := newMemWorks(h.a.conn)
		if group {
			works.nextID = 1
			works.works[1] = backend.Work{ID: 1, Revision: 1, PrimaryMangaID: current, MangaIDs: []int{current, other}}
		}
		works.gate = make(chan struct{})
		h.a.conn = works
		act(func() { h.a.openDetailFrom(h.a.mangaByID(current), sectionLib) })()
		h.until("work membership", func() bool {
			d := h.a.detail
			return d != nil && !d.loading && d.work != nil && d.work.checked && !d.work.loading
		})
		return h, works
	}
	link := func(h *harness) {
		h.a.linkWorkCandidate(h.a.detail, h.a.mangaByID(other), true)
	}
	t.Run("link", func(t *testing.T) {
		h, works := open(t, false)
		act(func() { link(h); h.a.closeDetail() })()
		close(works.gate)
		h.until("link reported with an undo", func() bool { return h.tt.HasText(zh.WorkUndo()) })
		if w, n := works.only(); n != 1 || !slices.Contains(w.MangaIDs, other) {
			t.Fatalf("leaving the detail dropped the link: %+v", w)
		}
	})
	t.Run("link failure", func(t *testing.T) {
		h, works := open(t, false)
		works.createErr = backend.ErrRejected
		act(func() { link(h); h.a.closeDetail() })()
		close(works.gate)
		h.until("failure reported", func() bool { return h.tt.HasText(zh.WorkSaveFailed(zh.WorkChanged())) })
	})
	t.Run("dissolve", func(t *testing.T) {
		h, works := open(t, true)
		act(func() { h.a.dissolveWork(h.a.detail); h.a.closeDetail() })()
		close(works.gate)
		h.until("group dissolved", func() bool { _, n := works.only(); return n == 0 })
	})
}

// If adding a work finds a matching title in Simplified or Traditional Chinese, the primary action links the new entry to the existing library work.
func TestSameTitleSheetLinksVariantTitle(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.fake.Chapters = 3
	fresh := apitest.FakeManga(602)
	fresh.Title = "虛構作品 1"
	h.fake.SetManga(602, fresh)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	works := newMemWorks(h.a.conn)
	h.a.conn = works
	m := h.a.mangaRef(602, fresh.Title, "")
	h.a.openDetailFrom(m, sectionLib)
	h.until("manga details", func() bool { return h.a.detail != nil && !h.a.detail.loading })
	// If a work was just added elsewhere and the local library has not refreshed, use the refetched library for the matching-title panel and still allow linking.
	act(func() { h.a.mangas = slices.DeleteFunc(h.a.mangas, func(m *manga) bool { return m.id == 1 }) })()
	h.click(zh.LibraryAddToLibrary())
	h.until("duplicate title panel", func() bool {
		return h.tt.HasText(zh.LibrarySameTitleQuestion()) && h.tt.HasText(zh.LibrarySameTitleVariant())
	})
	if h.fake.Requests("AddLibraryManga") != 0 {
		t.Fatal("the server was written before the duplicate-title sheet opened")
	}
	maybeShot(t, h, "same-title-link.png")
	h.click(zh.LibrarySameTitleLink())
	h.until("title added to the library and linked", func() bool {
		w, n := works.only()
		return n == 1 && h.a.inLibrary(m) && h.a.libraryAdd == nil && w.PrimaryMangaID == 1 && slices.Equal(w.MangaIDs, []int{1, 602})
	})
	if !h.tt.HasText(zh.LibrarySameTitleLinked("虚构作品 1")) {
		t.Fatalf("linking should display a confirmation; visible text: %q", h.tt.Texts())
	}
}

// If a result was just favorited elsewhere and local Library has not refreshed, respect the server: do not add it again or remove it on undo.
func TestWorkLinkKeepsEntryCollectedElsewhere(t *testing.T) {
	const current, found = 602, 701
	h := newHarness(t, "NONE", nil, "")
	here := apitest.FakeManga(current)
	here.Title, here.Source = "今朝摇曳依旧", 1
	h.fake.SetManga(current, here)
	there := apitest.FakeManga(found)
	there.Title, there.Source = "今朝搖曳依舊", 2
	h.fake.SetManga(found, there)
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	if _, err := h.a.conn.AddToLibrary(t.Context(), found); err != nil {
		t.Fatal(err)
	}
	works := newMemWorks(h.a.conn)
	h.a.conn = works
	h.a.openDetailFrom(h.a.mangaRef(current, here.Title, ""), sectionLib)
	h.until("details with work grouping available", func() bool {
		d := h.a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	act(func() { h.a.detail.work.open = true; h.a.startWorkLink(h.a.detail) })()
	h.until("title added to the library elsewhere to appear in search", func() bool { return h.tt.HasText(zh.WorkSearchProgress(2, 2)) && h.tt.HasText(zh.WorkBestMatches()) })
	if h.a.inLibrary(h.a.mangaRef(found, "", "")) {
		t.Fatal("local library already contains the title, so an addition elsewhere cannot be tested")
	}
	h.click(zh.WorkLinkNamed(joinNonEmpty(" · ", there.Title, "竹林书屋")))
	h.until("link", func() bool { _, n := works.only(); return n == 1 && h.tt.HasText(zh.WorkLinkedToast("竹林书屋")) })
	h.click(zh.WorkUndo())
	h.until("undo link", func() bool { _, n := works.only(); return n == 0 && h.tt.HasText(zh.WorkUndone()) })
	if add, rm := h.fake.Requests("AddLibraryManga"), h.fake.Requests("RemoveLibraryMangas"); add != 1 || rm != 0 {
		t.Fatalf("only the addition from elsewhere should remain, with no removal: %d additions, %d removals", add, rm)
	}
}

func TestWorkLinkAlternatePreservesLibrary(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga, shikitest.Manga{Source: 4242, URL: "/alternate", Title: "备用版", Favorite: true})
	s.Import(admin, seed)
	ctx := t.Context()
	lib, err := admin.Library(ctx)
	if err != nil || len(lib.Entries) != 2 {
		t.Fatal(lib, err)
	}
	current, alternate := lib.Entries[0].Manga.ID, lib.Entries[1].Manga.ID
	if err := admin.RemoveFromLibrary(ctx, alternate); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	a := h.a
	h.until("work-level library", func() bool { return a.workEditor != nil && a.mangaByID(int(current)) != nil })
	a.openDetailFrom(a.mangaByID(int(current)), sectionLib)
	h.until("source details", func() bool {
		d := a.detail
		return d != nil && !d.loading && d.work != nil && d.work.supported && !d.work.loading
	})
	a.linkWorkCandidate(a.detail, a.mangaRef(int(alternate), "备用", ""), false)
	h.until("alternate source linked", func() bool { return a.shelfWorks[int(alternate)] != nil })
	check := func() {
		t.Helper()
		if got, err := admin.Library(ctx); err != nil || len(got.Entries) != 1 || got.Entries[0].Manga.ID != current {
			t.Fatalf("linking should not add the alternate source to the library: %+v %v", got, err)
		}
	}
	check()
	h.click(zh.WorkUndo())
	h.until("undo link", func() bool { return a.shelfWorks[int(alternate)] == nil })
	check()
}
