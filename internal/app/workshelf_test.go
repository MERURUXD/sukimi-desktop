package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/shiki/api"
	"github.com/MERURUXD/shiki/shikitest"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/internal/shiki"
)

func TestWorkShelfKeepsSourceMutationTargets(t *testing.T) {
	favorite := &manga{id: 4, title: "收藏版本", categories: []int{12}}
	other := &manga{id: 9, title: "独立作品"}
	a := &app{mangas: []*manga{favorite, other}}
	a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{
		{
			Work:  backend.Work{ID: 9, Revision: 1, PrimaryMangaID: 5, MangaIDs: []int{4, 5}},
			Manga: backend.Manga{ID: 5, Title: "首选版本", Categories: []backend.Category{{ID: 12}}},
		},
	}})

	cards := a.libraryShelfManga()
	if len(cards) != 2 || cards[0].work == nil || cards[0].work.ID != 9 || cards[0].id != 5 || cards[1] != other ||
		!slices.Equal(cards[0].categories, []int{12}) {
		t.Fatalf("Library work card = %+v", cards)
	}
	if member := a.shelfWorkSource(cards[0]); member.id != 5 || member.work != nil || len(member.categories) != 0 {
		t.Fatalf("Preferred entry inherited the work's merged categories: %+v", member)
	}
	a.picking = true
	if got := a.libraryShelfManga(); !slices.Equal(got, []*manga{favorite, other}) {
		t.Fatalf("Multiselect should operate on the entries actually in the library: %+v", got)
	}
	a.picking = false
	a.mangas = []*manga{other}
	if got := a.libraryShelfManga(); !slices.Equal(got, []*manga{other}) {
		t.Fatalf("Work card remained after the last member was removed from the library: %+v", got)
	}
}

type workShelfBackend struct {
	backend.Conn
	backend.Works
	supported    bool
	probeErr     error
	raw, grouped int
	entries      []backend.WorkLibraryEntry
}

func (s *workShelfBackend) WorksSupported(context.Context) (bool, error) {
	return s.supported, s.probeErr
}

func (s *workShelfBackend) Library(context.Context) (backend.Library, error) {
	s.raw++
	return backend.Library{Manga: []backend.Manga{{ID: 1}, {ID: 2}}}, nil
}

func (s *workShelfBackend) LibraryWorks(context.Context) (backend.WorkLibrary, error) {
	s.grouped++
	return backend.WorkLibrary{Entries: s.entries}, nil
}

func TestWorkShelfLoadsSourceRowsOnlyWhenNeeded(t *testing.T) {
	single := backend.WorkLibraryEntry{Manga: backend.Manga{ID: 1}}
	group := backend.WorkLibraryEntry{Manga: backend.Manga{ID: 1}, Work: backend.Work{ID: 8, MangaIDs: []int{1, 2}}}
	for _, tc := range []struct {
		name      string
		supported bool
		probeErr  error
		entry     backend.WorkLibraryEntry
		raw       int
		grouped   int
		manga     int
	}{
		{"older Shiki", false, nil, single, 1, 0, 2},
		{"failed capability probe", false, errors.New("fixture unavailable"), single, 1, 0, 2},
		{"no works", true, nil, single, 0, 1, 1},
		{"grouped favorites", true, nil, group, 1, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &workShelfBackend{supported: tc.supported, probeErr: tc.probeErr, entries: []backend.WorkLibraryEntry{tc.entry}}
			lib, _, err := loadLibraryWithWorks(t.Context(), s)
			if err != nil || s.raw != tc.raw || s.grouped != tc.grouped || len(lib.Manga) != tc.manga {
				t.Fatalf("Raw library queried %d times, works queried %d times, returned %d titles, error %v", s.raw, s.grouped, len(lib.Manga), err)
			}
		})
	}
}

func TestShikiWorkLinksFromDetailAndOpensOtherSource(t *testing.T) {
	const primaryTitle, alternateTitle = "星海旅团", "星海旅團"
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
	seed.Manga[0].Title = primaryTitle
	seed.Sources = append(seed.Sources, shikitest.Source{Name: "虚构单行本图源", SourceID: 4343})
	seed.Manga = append(seed.Manga, shikitest.Manga{
		Source: 4343, URL: "/a/volume", Title: alternateTitle, Favorite: true,
		Chapters: []shikitest.Chapter{{URL: "/a/volume/1", Name: "卷一", ChapterNumber: 1}},
	})
	s.Import(admin, seed)
	ctx := context.Background()
	lib, err := admin.Library(ctx)
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("Unexpected library result: %+v, %v", lib, err)
	}
	ids := make(map[string]int64)
	for _, e := range lib.Entries {
		ids[e.Manga.Title] = e.Manga.ID
	}

	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	h.until("two source cards", func() bool {
		return h.tt.HasExactText(primaryTitle) && h.tt.HasExactText(alternateTitle)
	})
	h.click(primaryTitle)
	h.until("source actions enabled", func() bool {
		return h.a.detail != nil && h.a.detail.work != nil && h.a.detail.work.supported && !h.a.detail.work.loading
	})
	h.click(zh.DetailMoreActions())
	h.until("Work Sources entry point", func() bool { return h.tt.HasText(zh.WorkSources()) })
	h.click(zh.WorkSources())
	h.until("same-title library candidate across traditional and simplified Chinese", func() bool { return h.tt.HasText(zh.WorkMaybeSame()) && h.tt.HasText(zh.WorkVariantTitle()) })
	h.click(zh.WorkLinkNamed(joinNonEmpty(" · ", alternateTitle, "虚构单行本图源")))
	h.until("work card and details both reflect the link", func() bool {
		d := h.a.detail
		return d != nil && d.work.work.ID != 0 && !d.work.loading && len(h.a.libraryShelfManga()) == 1
	})
	work, err := admin.WorkForManga(ctx, ids[alternateTitle])
	if err != nil || work.PrimaryMangaID != ids[primaryTitle] || len(work.MangaIDs) != 2 {
		t.Fatalf("Link result: %+v, %v", work, err)
	}
	h.click(zh.WorkSwitch())
	h.until("volume and its actual chapters opened", func() bool {
		d := h.a.detail
		return d != nil && d.m.id == int(ids[alternateTitle]) && len(d.chapters) == 1 && d.chapters[0].name == "卷一"
	})
}

// Use the merged count only if this run computed a complete unified view and the member set, revision, library summaries, and progress records are unchanged.
// Otherwise use the most recently read favorited member. If none has been read, use the preferred source, taking it from the group projection if it is not favorited.
func TestWorkCardCountSource(t *testing.T) {
	work := backend.Work{ID: 9, Revision: 2, PrimaryMangaID: 1, MangaIDs: []int{1, 2, 3}}
	projection := backend.Manga{ID: 1, Title: "潮汐之间", SourceName: "竹林书屋", Unread: 9, Chapters: 12}
	primary := func() *manga {
		return &manga{id: 1, title: "潮汐之间", sourceName: "竹林书屋", unread: 7, total: 12, read: 100}
	}
	other := func() *manga {
		return &manga{id: 2, title: "潮汐之间 连载版", sourceName: "青空漫画", unread: 4, total: 14, read: 300}
	}
	shelf := func(members ...*manga) *app {
		a := &app{mangas: members}
		a.acceptShelfWorks(backend.WorkLibrary{Entries: []backend.WorkLibraryEntry{{Work: work, Manga: projection}}})
		return a
	}
	check := func(name string, a *app, want shelfCount, from unreadFrom) {
		t.Helper()
		cards := a.libraryShelfManga()
		if len(cards) != 1 || cards[0].work == nil {
			t.Fatalf("%s: library cards %+v", name, cards)
		}
		card := cards[0]
		if got := countOf(card); got != want || card.work.from != from {
			t.Errorf("%s: card has %+v based on %+v, want %+v based on %+v", name, got, card.work.from, want, from)
		}
	}

	check("最近读过的来源", shelf(primary(), other()), shelfCount{unread: 4, total: 14, read: 300, uncertain: true}, unreadFrom{source: "青空漫画"})
	unread := primary()
	unread.read = 0
	fresh := other()
	fresh.read = 0
	check("都没读过用首选", shelf(unread, fresh), shelfCount{unread: 7, total: 12, read: 0, uncertain: true}, unreadFrom{source: "竹林书屋"})
	check("首选没收藏、其他成员没读过用分组投影", shelf(fresh), shelfCount{unread: 9, total: 12, read: 0, uncertain: true}, unreadFrom{source: "竹林书屋"})
	stray := shelf(other())
	check("首选没收藏、其他成员读过", stray, shelfCount{unread: 4, total: 14, read: 300, uncertain: true}, unreadFrom{source: "青空漫画"})
	if got := countOf(stray.shelfWorkSource(stray.libraryShelfManga()[0])); got != (shelfCount{unread: 9, total: 12, read: 0}) {
		t.Errorf("Preferred entry opened from the work card inherited card count %+v; should use its own count", got)
	}

	b := other()
	a := shelf(primary(), b)
	rev := a.libraryRev
	a.noteTally(work, shelfCount{unread: 3, total: 15, read: 200})
	a.noteTally(work, shelfCount{unread: 3, total: 15, read: 200})
	if a.libraryRev != rev+1 {
		t.Errorf("Recording the merged count rearranged the library %d times, want once; recording the same count again should not rearrange it", a.libraryRev-rev)
	}
	check("算过完整统一视图", a, shelfCount{unread: 3, total: 15, read: 300}, unreadFrom{unified: true})

	a.progressChanges.mangas = map[int]progressManga{3: {unread: 2, revision: 1}}
	check("没收藏的成员读过之后", a, shelfCount{unread: 4, total: 14, read: 300, uncertain: true}, unreadFrom{source: "青空漫画"})
	a.noteTally(work, shelfCount{unread: 2, total: 15, read: 400})
	check("再算一遍", a, shelfCount{unread: 2, total: 15, read: 400}, unreadFrom{unified: true})
	b.unread = 3
	check("书库摘要变了之后", a, shelfCount{unread: 3, total: 14, read: 300, uncertain: true}, unreadFrom{source: "青空漫画"})

	changed := work
	changed.Revision, changed.MangaIDs = 3, []int{1, 2}
	a.noteTally(changed, shelfCount{unread: 1, total: 15, read: 400})
	check("统一视图算的是别的成员集", a, shelfCount{unread: 3, total: 14, read: 300, uncertain: true}, unreadFrom{source: "青空漫画"})
}

func TestWorkLibraryActionsFromAlternate(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga, shikitest.Manga{Source: seed.Manga[0].Source, URL: "/second", Title: "备用", Favorite: true})
	s.Import(admin, seed)
	ctx := t.Context()
	lib, err := admin.Library(ctx)
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("Library: %+v %v", lib, err)
	}
	first, second := lib.Entries[0].Manga.ID, lib.Entries[1].Manga.ID
	w, err := admin.CreateWork(ctx, api.SaveWork{PrimaryMangaID: first, MangaIDs: []int64{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	cat, err := admin.CreateCategory(ctx, "连载")
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.RemoveFromLibrary(ctx, first); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	a := h.a
	h.until("merged library", func() bool { return a.shelfWorks[int(second)] != nil })
	a.togglePicking()
	if got := a.libraryShelfManga(); len(got) != 1 || got[0].id != int(first) {
		t.Fatalf("Multiselect should show only one work card; got %d", len(got))
	}
	if got := a.pickedSources([]int{int(first)}); !slices.Equal(got, []int{int(second)}) {
		t.Fatalf("Chapter actions on the selected work should only affect sources in the library; got %v", got)
	}
	ids := []int{int(second)}
	a.askRemoveLibrary(ids)
	if !a.removalConfirmed(ids) {
		t.Fatal("First click did not record the removal target")
	}
	h.setShelf(shelfKey{shelfCategory, cat.ID}, true, int(first), int(second))
	h.until("category can be changed from the preferred source outside the library", func() bool {
		card := a.libraryCard(int(first))
		return card != nil && card.work != nil && card.work.Revision > w.Revision && slices.Contains(card.categories, int(cat.ID))
	})
	if got, err := admin.Library(ctx); err != nil || len(got.Entries) != 1 || got.Entries[0].Manga.ID != second || !slices.Equal(got.Entries[0].Categories, []int64{cat.ID}) {
		t.Fatalf("Changing category should not also add the preferred source to the library: %+v %v", got, err)
	}
	a.removeUntil = a.now.Add(removeArm)
	if a.removalConfirmed(ids) {
		t.Error("Old removal confirmation remained after the work revision changed")
	}
	a.togglePicking()
	act(func() { a.shelf.key = shelfKey{shelfCategory, int64(cat.ID)} })()
	h.tt.Frame()
	h.setShelf(shelfKey{shelfCategory, cat.ID}, false, ids...)
	h.until("work removed from category", func() bool {
		card := a.libraryCard(int(first))
		return !a.shelfWrites.unsent() && !a.busy && card != nil && !slices.Contains(card.categories, int(cat.ID))
	})
	h.tt.Frame()
	if shelf, _ := a.bookshelf(a.shelf.key); shelf.key != (shelfKey{shelfCategory, cat.ID}) || !h.tt.HasText(zh.ShelfEmpty(shelf.name)) {
		t.Fatal("Did not stay on the shelf after removing the last work")
	}
	alt := a.mangaByID(int(second))
	a.removeLibrary([]int{int(second)})
	h.until("whole work removed from the library via an alternate source", func() bool { return !a.libraryWriting && len(a.mangas) == 0 })
	if got, err := admin.Library(ctx); err != nil || len(got.Entries) != 0 {
		t.Fatalf("Some entries are still in the library: %+v %v", got, err)
	}
	if got, err := admin.WorkForManga(ctx, second); err != nil || got.ID != w.ID {
		t.Fatalf("Removing the work from the library lost the source links: %+v %v", got, err)
	}
	// Another device has changed the revision; retry after failure must reread the work.
	a.libraryAdd = &libraryAddition{target: alt, phase: libraryAddConfirm, membership: backend.WorkLibraryTarget{MangaID: alt.id, WorkID: w.ID, Revision: w.Revision}}
	a.confirmLibraryAdd(a.libraryAdd)
	h.until("stale revision rejected", func() bool { return a.libraryAdd != nil && a.libraryAdd.phase == libraryAddFailed })
	a.startLibraryAdd(alt)
	h.until("work added back to the library via an alternate source", func() bool {
		return !a.libraryWriting && a.libraryCard(int(second)) != nil && a.mangaByID(int(first)) != nil
	})
	if got, err := admin.Library(ctx); err != nil || len(got.Entries) != 1 || got.Entries[0].Manga.ID != first {
		t.Fatalf("Adding the work back should only add the preferred source: %+v %v", got, err)
	}
}

func TestWorkLibrarySameTitleDoesNotFavoriteAlternate(t *testing.T) {
	s := shikitest.Start(t)
	admin := s.Admin()
	seed := shikiBook()
	seed.Manga = append(seed.Manga, shikitest.Manga{Source: seed.Manga[0].Source, URL: "/second", Title: seed.Manga[0].Title, Favorite: true})
	s.Import(admin, seed)
	ctx := t.Context()
	lib, err := admin.Library(ctx)
	if err != nil || len(lib.Entries) != 2 {
		t.Fatalf("Library: %+v %v", lib, err)
	}
	alt := lib.Entries[1].Manga
	if err := admin.RemoveFromLibrary(ctx, alt.ID); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, "NONE", nil, "")
	h.onShiki(s)
	h.connect()
	h.shikiLogin(shikitest.AdminName, shikitest.AdminPassword)
	a := h.a
	h.until("library loading", func() bool { return len(a.mangas) == 1 })
	a.startLibraryAdd(&manga{id: int(alt.ID), title: alt.Title})
	h.until("same-title candidates", func() bool { return h.tt.HasText(zh.LibrarySameTitleLink()) })
	h.click(zh.LibrarySameTitleLink())
	h.until("linked status", func() bool { return a.shelfWorks[int(alt.ID)] != nil && !a.libraryWriting })
	if got, err := admin.Library(ctx); err != nil || len(got.Entries) != 1 || got.Entries[0].Manga.ID == alt.ID {
		t.Fatalf("Linking should not also add the alternate source to the library: %+v %v", got, err)
	}
}

func TestWorkLibraryRemovalFromCardMenu(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "青空漫画", title: "潮汐", chapters: numbered("第%d话", 1, 2)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第%d话", 1, 2)},
	))
	act(u.a.closeDetail)()
	act(u.a.loadLibrary)()
	u.until("library work card", func() bool {
		return !u.a.busy && u.a.shelfWorks[u.ids[0]] != nil && u.a.shownDetail() == nil && u.tt.HasExactText("潮汐")
	})
	u.settle()
	u.click(zh.LibraryMultiSelect())
	u.tt.Frame()
	for _, want := range []bool{true, false} {
		u.click("潮汐")
		u.tt.Frame()
		if u.a.shownDetail() != nil || u.a.picked[u.ids[0]] != want {
			t.Fatalf("Clicking in multiselect should toggle the work's selection; want %v, got %v", want, u.a.picked)
		}
	}
	act(u.a.togglePicking)()
	u.settle()
	remove := func(label string) {
		t.Helper()
		if err := u.tt.RightClick("潮汐"); err != nil {
			t.Fatal(err)
		}
		u.tt.Frame()
		if !u.tt.HasText(zh.ShelfPutOn()) {
			t.Fatal("Work context menu is missing the shelf menu")
		}
		u.click(label)
	}
	remove(zh.LibraryRemoveFromLibrary())
	u.settle()
	if !u.a.removalConfirmed(u.ids[:1]) || !u.tt.HasText(zh.LibraryRemoveAllSources()) {
		t.Fatalf("Confirmation target %+v, visible text %q", u.a.removeConfirm, u.tt.Texts())
	}
	if lib, err := u.s.Admin().Library(t.Context()); err != nil || len(lib.Entries) != 2 {
		t.Fatal(lib, err)
	}
	u.tt.Advance(repeatClickTime)
	u.click(zh.LibraryConfirmRemoveFromLibrary())
	u.until("whole work removed from the library", func() bool { return len(u.a.mangas) == 0 && !u.a.libraryWriting })
	if lib, err := u.s.Admin().Library(t.Context()); err != nil || len(lib.Entries) != 0 {
		t.Fatal(lib, err)
	}
}

// A multi-source card shares the single-source context menu and adds Work Sources.
func TestWorkCardMenuMatchesSingleSource(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "青空漫画", title: "潮汐", chapters: numbered("第%d话", 1, 2)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第%d话", 1, 2)},
	))
	act(u.a.closeDetail)()
	act(u.a.loadLibrary)()
	u.until("library work card", func() bool {
		return !u.a.busy && u.a.shelfWorks[u.ids[0]] != nil && u.a.shownDetail() == nil && u.tt.HasExactText("潮汐")
	})
	u.settle()
	if err := u.tt.RightClick("潮汐"); err != nil {
		t.Fatal(err)
	}
	u.tt.Frame()
	for _, label := range []string{zh.LibraryOpenDetails(), zh.WorkSources(), zh.ShelfPutOn(), zh.LibraryOrganize(), zh.LibraryRemoveFromLibrary()} {
		if !u.tt.HasText(label) {
			t.Fatalf("Work card menu is missing %q: %q", label, u.tt.Texts())
		}
	}
	if !slices.ContainsFunc([]string{zh.LibraryContinueReading(), zh.LibraryStartFirstChapter(), zh.LibraryReadAgain()}, u.tt.HasText) {
		t.Fatalf("Work card menu is missing Continue Reading: %q", u.tt.Texts())
	}
	if err := u.tt.Hover(zh.LibraryOrganize()); err != nil {
		t.Fatal(err)
	}
	u.tt.Frame()
	for _, label := range []string{zh.LibraryMarkAllRead(), zh.LibraryMarkAllUnread(), zh.LibraryDownloadUnread(), zh.LibrarySelect()} {
		if !u.tt.HasText(label) {
			t.Fatalf("Organize menu is missing %q: %q", label, u.tt.Texts())
		}
	}
	u.click(zh.WorkSources())
	u.until("Work Sources overlay", func() bool {
		return u.a.shownDetail() != nil && u.a.shownDetail().work != nil && u.a.shownDetail().work.open
	})
}

// Without workEditor, omit Library editing actions on multi-source cards; otherwise they would affect only the preferred source.
func TestWorkCardMenuWithoutEditor(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	var labels []string
	act(func() {
		m := &manga{id: 1, title: "潮汐", work: &shelfWork{Work: backend.Work{ID: 8, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
		h.a.mangas = []*manga{m}
		h.a.shelfWorks = map[int]*manga{1: m, 2: m}
		h.a.workEditor = nil
		for _, it := range h.a.tileMenu(m) {
			labels = append(labels, it.label)
		}
	})()
	for _, banned := range []string{zh.LibraryOrganize(), zh.LibraryRemoveFromLibrary()} {
		if slices.Contains(labels, banned) {
			t.Fatalf("Without workEditor, the menu should not list %q: %q", banned, labels)
		}
	}
	if !slices.Contains(labels, zh.WorkSources()) || !slices.Contains(labels, zh.LibraryOpenDetails()) {
		t.Fatalf("Work Sources and Open Details should still be available: %q", labels)
	}
}

// If only a non-preferred member is favorited, the work card still belongs to Library, offering Work Sources but not Add to Library.
func TestWorkCardMenuUncollectedPrimary(t *testing.T) {
	for _, editor := range []bool{false, true} {
		h := newHarness(t, "NONE", nil, "")
		var labels []string
		act(func() {
			card := &manga{id: 1, title: "潮汐", work: &shelfWork{Work: backend.Work{ID: 8, PrimaryMangaID: 1, MangaIDs: []int{1, 2}}}}
			h.a.mangas = []*manga{{id: 2, title: "潮汐 重制"}}
			h.a.shelfWorks = map[int]*manga{1: card, 2: card}
			h.a.workEditor = nil
			if editor {
				h.a.workEditor = nopWorkEditor{}
			}
			for _, it := range h.a.tileMenu(card) {
				labels = append(labels, it.label)
			}
		})()
		if !slices.Contains(labels, zh.WorkSources()) || slices.Contains(labels, zh.LibraryAddToLibrary()) {
			t.Fatalf("editor=%v: a work card with an unfavorited preferred source should still use the in-library actions: %q", editor, labels)
		}
	}
}

type nopWorkEditor struct{}

func (nopWorkEditor) EditWorkLibrary(context.Context, backend.WorkLibraryEdit) error { return nil }

// Download Unread selects only one version per chapter. Use the preferred source for shared chapters and fall back to secondary sources for missing chapters.
// Mark All Read also acts on non-favorited members.
func TestWorkCardDownloadAndMarkByUnifiedChapters(t *testing.T) {
	u := newUnifiedHarness(t, unifiedBook(
		unifiedSource{source: "青空漫画", title: "潮汐", chapters: numbered("第%d话", 1, 2)},
		unifiedSource{source: "纸上书店", title: "潮汐 重制", chapters: numbered("第%d话", 1, 3)},
	))
	act(u.a.closeDetail)()
	act(u.a.loadLibrary)()
	u.until("library work card", func() bool {
		return !u.a.busy && u.a.shelfWorks[u.ids[0]] != nil && u.a.shownDetail() == nil && u.tt.HasExactText("潮汐")
	})
	u.settle()
	organize := func(label string) {
		t.Helper()
		if err := u.tt.RightClick("潮汐"); err != nil {
			t.Fatal(err)
		}
		u.tt.Frame()
		u.click(zh.LibraryOrganize())
		u.click(label)
	}
	organize(zh.LibraryDownloadUnread())
	waitDownload(u.harness, zh.DownloadsCommandUnreadSuccess())
	q, err := u.a.conn.DownloadQueue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	perManga := map[int]int{}
	for _, d := range q.Items {
		perManga[d.Manga]++
	}
	if len(q.Items) != 3 || perManga[u.ids[0]] != 2 || perManga[u.ids[1]] != 1 {
		t.Fatalf("Expected to download chapters 1 and 2 from the preferred source and chapter 3 from the alternate; got %+v", q.Items)
	}

	organize(zh.LibraryMarkAllRead())
	u.until("all sources marked read", func() bool {
		chs, err := u.a.conn.ChaptersOf(t.Context(), u.ids)
		return err == nil && len(chs) == 5 && !slices.ContainsFunc(chs, func(c backend.ChapterOf) bool { return !c.Read })
	})
}

func syntheticShikiLibraryHandler(mangaCount int, grouped bool, rtt time.Duration) (http.Handler, *struct {
	works, lib, meta, sources, total atomic.Int32
}) {
	counts := &struct {
		works, lib, meta, sources, total atomic.Int32
	}{}
	cats := []api.Category{
		{ID: 1, Name: "收藏", Sort: 0, Preset: backend.PresetFavorite, Icon: "heart", ShowInBar: true, Revision: 1},
		{ID: 2, Name: "追更", Sort: 1, ShowInBar: true, Revision: 1},
	}
	sources := []api.Source{
		{ID: 101, Name: "虚构图源甲"},
		{ID: 102, Name: "虚构图源乙"},
	}
	metaList := api.MetaList{
		Entries: []api.MetaEntry{
			{MetaKey: api.MetaKey{Scope: "category", Target: 2, Key: "sukimi.test"}, Value: "1"},
		},
	}
	now := time.Unix(1_760_000_000, 0).UTC()
	libEntries := make([]api.LibraryEntry, 0, mangaCount)
	workEntries := make([]api.WorkLibraryEntry, 0, mangaCount)
	for i := 1; i <= mangaCount; i++ {
		srcID := int64(101)
		if i%2 == 0 {
			srcID = 102
		}
		entry := api.LibraryEntry{
			MangaSummary: api.MangaSummary{
				Manga: api.Manga{
					ID:       int64(i),
					SourceID: srcID,
					Title:    "虚构作品 " + strconv.Itoa(i),
					Author:   "作者",
					Cover:    "/cover/" + strconv.Itoa(i),
				},
				InLibrary:    true,
				ChapterCount: 10,
				UnreadCount:  3,
			},
			AddedAt:    now,
			Categories: []int64{2},
		}
		libEntries = append(libEntries, entry)
		if grouped && i%2 == 1 && i+1 <= mangaCount {
			workEntries = append(workEntries, api.WorkLibraryEntry{
				Work: api.Work{
					ID:             int64(i),
					Revision:       1,
					PrimaryMangaID: int64(i),
					MangaIDs:       []int64{int64(i), int64(i + 1)},
				},
				LibraryEntry: entry,
			})
		} else if !grouped {
			workEntries = append(workEntries, api.WorkLibraryEntry{
				Work: api.Work{
					PrimaryMangaID: int64(i),
					MangaIDs:       []int64{int64(i)},
				},
				LibraryEntry: entry,
			})
		}
	}
	libPayload, _ := json.Marshal(api.Library{Categories: cats, Entries: libEntries})
	worksPayload, _ := json.Marshal(api.WorkLibrary{Categories: cats, Entries: workEntries})
	metaPayload, _ := json.Marshal(metaList)
	sourcesPayload, _ := json.Marshal(sources)
	infoPayload, _ := json.Marshal(api.ServerInfo{Name: shiki.Name, InstanceID: "fixture-bench", APILevel: 24})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info" {
			w.Write(infoPayload)
			return
		}
		counts.total.Add(1)
		if rtt > 0 {
			timer := time.NewTimer(rtt)
			select {
			case <-timer.C:
			case <-r.Context().Done():
				timer.Stop()
				return
			}
		}
		switch r.URL.Path {
		case "/api/v1/library/works":
			counts.works.Add(1)
			w.Write(worksPayload)
		case "/api/v1/library":
			counts.lib.Add(1)
			w.Write(libPayload)
		case "/api/v1/meta":
			counts.meta.Add(1)
			w.Write(metaPayload)
		case "/api/v1/sources":
			counts.sources.Add(1)
			w.Write(sourcesPayload)
		default:
			http.NotFound(w, r)
		}
	})
	return handler, counts
}

type plainLibraryBackend struct {
	backend.Conn
	raw int
}

func (s *plainLibraryBackend) Library(context.Context) (backend.Library, error) {
	s.raw++
	return backend.Library{Manga: []backend.Manga{{ID: 7}}}, nil
}

func TestLoadLibraryWithWorksShikiRequestCounts(t *testing.T) {
	t.Run("non-works backend fallback", func(t *testing.T) {
		b := &plainLibraryBackend{}
		lib, works, err := loadLibraryWithWorks(t.Context(), b)
		if err != nil || b.raw != 1 || len(lib.Manga) != 1 || lib.Manga[0].ID != 7 || len(works.Entries) != 0 {
			t.Fatalf("plain backend fallback = lib:%+v works:%+v raw:%d err:%v", lib, works, b.raw, err)
		}
	})

	t.Run("empty", func(t *testing.T) {
		handler, counts := syntheticShikiLibraryHandler(0, false, 0)
		se := shiki.NewLocal(handler)
		ctx := t.Context()
		if ok, err := se.WorksSupported(ctx); err != nil || !ok {
			t.Fatalf("WorksSupported = %v, %v", ok, err)
		}
		lib, works, err := loadLibraryWithWorks(ctx, se)
		if err != nil {
			t.Fatalf("loadLibraryWithWorks failed: %v", err)
		}
		if len(lib.Manga) != 0 || len(works.Entries) != 0 {
			t.Fatalf("unexpected sizes: manga=%d entries=%d", len(lib.Manga), len(works.Entries))
		}
		if counts.total.Load() != 3 || counts.works.Load() != 1 || counts.lib.Load() != 0 || counts.meta.Load() != 1 || counts.sources.Load() != 1 {
			t.Fatalf("empty load issued total=%d (works=%d lib=%d meta=%d sources=%d), want total=3 (1,0,1,1)",
				counts.total.Load(), counts.works.Load(), counts.lib.Load(), counts.meta.Load(), counts.sources.Load())
		}
	})

	t.Run("grouped", func(t *testing.T) {
		handler, counts := syntheticShikiLibraryHandler(4, true, 0)
		se := shiki.NewLocal(handler)
		ctx := t.Context()
		if ok, err := se.WorksSupported(ctx); err != nil || !ok {
			t.Fatalf("WorksSupported = %v, %v", ok, err)
		}
		lib, works, err := loadLibraryWithWorks(ctx, se)
		if err != nil {
			t.Fatalf("loadLibraryWithWorks failed: %v", err)
		}
		if len(lib.Manga) != 4 || len(works.Entries) != 2 {
			t.Fatalf("unexpected sizes: manga=%d entries=%d", len(lib.Manga), len(works.Entries))
		}
		if counts.total.Load() != 4 || counts.works.Load() != 1 || counts.lib.Load() != 1 || counts.meta.Load() != 1 || counts.sources.Load() != 1 {
			t.Fatalf("grouped load issued total=%d (works=%d lib=%d meta=%d sources=%d), want total=4 (1,1,1,1)",
				counts.total.Load(), counts.works.Load(), counts.lib.Load(), counts.meta.Load(), counts.sources.Load())
		}
	})

	t.Run("ungrouped", func(t *testing.T) {
		handler, counts := syntheticShikiLibraryHandler(4, false, 0)
		se := shiki.NewLocal(handler)
		ctx := t.Context()
		if ok, err := se.WorksSupported(ctx); err != nil || !ok {
			t.Fatalf("WorksSupported = %v, %v", ok, err)
		}
		lib, works, err := loadLibraryWithWorks(ctx, se)
		if err != nil {
			t.Fatalf("loadLibraryWithWorks failed: %v", err)
		}
		if len(lib.Manga) != 4 || len(works.Entries) != 0 {
			t.Fatalf("unexpected sizes: manga=%d entries=%d", len(lib.Manga), len(works.Entries))
		}
		if counts.total.Load() != 3 || counts.works.Load() != 1 || counts.lib.Load() != 0 || counts.meta.Load() != 1 || counts.sources.Load() != 1 {
			t.Fatalf("ungrouped load issued total=%d (works=%d lib=%d meta=%d sources=%d), want total=3 (1,0,1,1)",
				counts.total.Load(), counts.works.Load(), counts.lib.Load(), counts.meta.Load(), counts.sources.Load())
		}
	})
}

func BenchmarkLoadLibraryWithWorksShiki(b *testing.B) {
	for _, tc := range []struct {
		name  string
		count int
		rtt   time.Duration
	}{
		{"0manga_0ms", 0, 0},
		{"10manga_0ms", 10, 0},
		{"200manga_0ms", 200, 0},
		{"1000manga_0ms", 1000, 0},
		{"200manga_5msRTT", 200, 5 * time.Millisecond},
		{"1000manga_5msRTT", 1000, 5 * time.Millisecond},
	} {
		b.Run(tc.name, func(b *testing.B) {
			handler, _ := syntheticShikiLibraryHandler(tc.count, tc.count > 0, tc.rtt)
			se := shiki.NewLocal(handler)
			ctx := b.Context()
			if ok, err := se.WorksSupported(ctx); err != nil || !ok {
				b.Fatalf("WorksSupported = %v, %v", ok, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, _, err := loadLibraryWithWorks(ctx, se); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
